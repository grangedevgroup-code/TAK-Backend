package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
)

// recordChanges is what a page sends to change parts of a record that others may change too.
type recordChanges struct {
	// Seen holds each list the page replaces as it was when the page loaded it, by its place in the record, such as "federation.federateCAs".
	Seen map[string]any `json:"seen"`
	// Changes holds only what is different now.
	Changes json.RawMessage `json:"changes"`
}

func readChanges(r *http.Request) (recordChanges, error) {
	var sent recordChanges
	if err := decodeBody(r, &sent); err != nil {
		return sent, err
	}
	if len(sent.Changes) == 0 {
		return sent, errors.New(`send what is different in "changes"`)
	}
	return sent, nil
}

// checkSeen fails when a list the page is about to replace is not the one it was made from any more.
func (sent recordChanges) checkSeen(record any) error {
	data, err := json.Marshal(record) // #nosec G117 -- compared, never sent
	if err != nil {
		return err
	}
	var now any
	if err := json.Unmarshal(data, &now); err != nil {
		return err
	}
	for place, seen := range sent.Seen {
		value := valueAt(now, place)
		areBothEmpty := isEmptyValue(value) && isEmptyValue(seen)
		if !areBothEmpty && !reflect.DeepEqual(value, seen) {
			return errChangedMeanwhile
		}
	}
	return nil
}

var errChangedMeanwhile = errors.New("somebody else changed this list in the meantime; reload the page and make your change again")

func valueAt(record any, place string) any {
	for name := range strings.SplitSeq(place, ".") {
		fields, _ := record.(map[string]any)
		record = fields[name]
	}
	return record
}

func isEmptyValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// changeStatus is the answer to a change that was refused.
func changeStatus(err error) int {
	if errors.Is(err, errChangedMeanwhile) {
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

// applyHubChanges replaces the parts of the federation hub's policy that were sent.
func applyHubChanges(hub *FederationHubConfig, changes []byte) error {
	var sent map[string]json.RawMessage
	if err := json.Unmarshal(changes, &sent); err != nil {
		return fmt.Errorf("send the changes of the federation hub policy as JSON: %w", err)
	}
	next := *hub
	for part, clear := range map[string]func(){
		"rules":     func() { next.Rules = nil },
		"nodes":     func() { next.Nodes = nil },
		"edges":     func() { next.Edges = nil },
		"groupSets": func() { next.GroupSets = nil },
	} {
		if _, isSent := sent[part]; isSent {
			clear()
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(changes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&next); err != nil {
		return err
	}
	*hub = next
	return nil
}
