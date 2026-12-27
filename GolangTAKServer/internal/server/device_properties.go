package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

const (
	maxSettingKeyChars   = 256
	maxPropertiesPerUser = 1000
	maxPropertyBodyBytes = 64 << 10
)

var (
	errNotYourDevice     = errors.New("this device belongs to someone else")
	errTooManyProperties = fmt.Errorf("you already store %d properties; delete some first", maxPropertiesPerUser)
)

// propertyOwner is the user who stored a property first and the groups that may read it.
type propertyOwner struct {
	User   string   `json:"user,omitempty"`
	Groups []string `json:"groups,omitempty"`
}

type uidProps struct {
	UID    string                   `json:"uid"`
	Props  map[string][]string      `json:"props"`
	Owners map[string]propertyOwner `json:"owners,omitempty"`
}

func openProps(dataDir string) (*store.Collection[uidProps], error) {
	return store.Open[uidProps](filepath.Join(dataDir, "db", "properties.jsonl"), true)
}

func (s *Server) devicePropertyRoutes(m func(string, http.HandlerFunc)) {
	m("GET /Marti/api/properties/uids", s.propsUIDs)
	m("GET /Marti/api/properties/{uid}/{key}", s.propsGet)
	m("PUT /Marti/api/properties/{uid}", s.propsPut)
	m("DELETE /Marti/api/properties/{uid}/{key}", s.propsDelete)
}

// maySeeProperty lets people read what they or their groups stored, and properties from older versions when they see the device.
func (s *Server) maySeeProperty(id *Identity, p uidProps, key string) bool {
	owner, isKnown := p.Owners[key]
	if !isKnown {
		device, isDevice := s.devices.Get(p.UID)
		return id.Admin || isDevice && s.deviceVisible(id, device)
	}
	return signedInAs(id, owner.User) || s.visibleTo(id, s.dir.Mask(owner.Groups))
}

func (s *Server) mayChangeProperties(id *Identity, uid string) bool {
	owner := s.deviceUser(uid)
	return owner == "" || id.Admin || signedInAs(id, owner)
}

// visibleProperties are the properties of a device that the caller may see.
func (s *Server) visibleProperties(id *Identity, p uidProps) map[string][]string {
	out := map[string][]string{}
	for key, values := range p.Props {
		if s.maySeeProperty(id, p, key) {
			out[key] = values
		}
	}
	return out
}

func (s *Server) propsUIDs(w http.ResponseWriter, r *http.Request) {
	uids := []string{}
	for _, p := range s.props.All() {
		if len(s.visibleProperties(identityOf(r), p)) > 0 {
			uids = append(uids, p.UID)
		}
	}
	slices.Sort(uids)
	writeJSON(w, http.StatusOK, s.envelope("UIDs", uids))
}

func (s *Server) propsGet(w http.ResponseWriter, r *http.Request) {
	p, _ := s.props.Get(r.PathValue("uid"))
	visible := s.visibleProperties(identityOf(r), p)
	key := r.PathValue("key")
	if key == "all" {
		writeJSON(w, http.StatusOK, s.envelope("Properties", visible))
		return
	}
	values := visible[key]
	if values == nil {
		values = []string{}
	}
	writeJSON(w, http.StatusOK, s.envelope("Properties", values))
}

// sentProperty reads a property written as {"key": name, "value": text} or as {name: text}.
func sentProperty(body io.Reader) (key, value string, err error) {
	var sent map[string]any
	if err := json.NewDecoder(io.LimitReader(body, maxPropertyBodyBytes)).Decode(&sent); err != nil || len(sent) == 0 {
		return "", "", errors.New(`expected {"key": "value"}`)
	}
	if name, ok := sent["key"].(string); ok {
		key, value = name, jsonString(sent["value"])
	} else {
		for name, v := range sent {
			key, value = name, strings.TrimSpace(strings.Trim(jsonString(v), `"`))
		}
	}
	if key == "" || len(key) > maxSettingKeyChars || len(value) > maxValueBytes {
		return "", "", errors.New("key and value are required")
	}
	return key, value, nil
}

func (s *Server) propsPut(w http.ResponseWriter, r *http.Request) {
	id, uid := identityOf(r), r.PathValue("uid")
	key, value, err := sentProperty(r.Body)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	s.propsMu.Lock()
	defer s.propsMu.Unlock()
	hasRoom := id.Admin || s.propertiesOf(id) < maxPropertiesPerUser
	_, err = s.props.Update(uid, func(p uidProps, _ bool) (uidProps, bool, error) {
		_, exists := p.Props[key]
		if !s.mayChangeProperties(id, uid) || exists && !s.maySeeProperty(id, p, key) {
			return p, false, errNotYourDevice
		}
		if !exists && !hasRoom {
			return p, false, errTooManyProperties
		}
		p.UID = uid
		p.add(key, value, propertyOwner{User: accountName(id), Groups: s.dir.Names(id.In)})
		return p, true, nil
	})
	switch {
	case errors.Is(err, errNotYourDevice):
		apiError(w, http.StatusForbidden, err)
	case errors.Is(err, errTooManyProperties):
		apiError(w, http.StatusConflict, err)
	case !s.saveFailed(w, "device properties", err):
		writeJSON(w, http.StatusOK, s.envelope("KeyValuePair", map[string]string{key: value}))
	}
}

// add puts a value last, and the oldest ones go once the property is full.
func (p *uidProps) add(key, value string, writer propertyOwner) {
	if p.Props == nil {
		p.Props = map[string][]string{}
	}
	if p.Owners == nil {
		p.Owners = map[string]propertyOwner{}
	}
	if _, exists := p.Props[key]; !exists {
		p.Owners[key] = writer
	}
	if slices.Contains(p.Props[key], value) {
		return
	}
	values := append(p.Props[key], value)
	size := 0
	for _, v := range values {
		size += len(v)
	}
	for size > maxValueBytes {
		size -= len(values[0])
		values = values[1:]
	}
	p.Props[key] = values
}

// accountName is the name of a signed-in user and nothing for guests, who count as one.
func accountName(id *Identity) string {
	if id.Anon {
		return ""
	}
	return id.Name
}

func (s *Server) propertiesOf(id *Identity) int {
	count, name := 0, accountName(id)
	s.props.Each(func(_ string, p uidProps) bool {
		for _, owner := range p.Owners {
			if owner.User == name {
				count++
			}
		}
		return true
	})
	return count
}

func (s *Server) propsDelete(w http.ResponseWriter, r *http.Request) {
	id, uid, wanted := identityOf(r), r.PathValue("uid"), r.PathValue("key")
	s.propsMu.Lock()
	defer s.propsMu.Unlock()
	if !s.mayChangeProperties(id, uid) {
		apiError(w, http.StatusForbidden, errNotYourDevice)
		return
	}
	_, err := s.props.Update(uid, func(p uidProps, _ bool) (uidProps, bool, error) {
		for key := range s.visibleProperties(id, p) {
			if wanted == "all" || wanted == key {
				delete(p.Props, key)
				delete(p.Owners, key)
			}
		}
		return p, len(p.Props) > 0, nil
	})
	if s.saveFailed(w, "device properties", err) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func jsonString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}
