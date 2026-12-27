package server

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

const (
	webUIDPrefix = "GTS-WEB-"
	webUIDBytes  = 8
	// webContactKept is how long devices that come back are told about somebody who wrote from the web page.
	webContactKept = 7 * 24 * time.Hour
	// webContactShown is how long a device lists somebody on the web page after hearing about them.
	webContactShown = 24 * time.Hour
	maxWebContacts  = 10_000
)

// StoredContact is somebody who wrote from the web page and the device they wrote to, or every device in their groups.
type StoredContact struct {
	UID      string    `json:"uid"`
	Callsign string    `json:"callsign"`
	Device   string    `json:"device,omitempty"`
	Groups   []string  `json:"groups,omitempty"`
	Everyone bool      `json:"everyone,omitempty"`
	Expires  time.Time `json:"expires"`
}

// WebUID is the uid a person's chat messages carry when they are sent from the web page.
func (id *Identity) WebUID() string {
	sum := sha256.Sum256([]byte(id.Name))
	return webUIDPrefix + hex.EncodeToString(sum[:webUIDBytes])
}

func isWebUID(uid string) bool { return strings.HasPrefix(uid, webUIDPrefix) }

// webReader names somebody on the web page among the readers of a message, where a colon keeps it apart from account names.
func webReader(uid string) string { return "uid:" + uid }

// webContact makes somebody on the web page known to devices, because ATAK only answers contacts a server announced this way.
func webContact(uid, callsign string, dests []cot.Dest) *cot.Event {
	e := cot.New(uid, "a-f-G-U-C", "h-g-i-g-o", webContactShown)
	e.Detail.AddNew("contact", "callsign", callsign, "endpoint", "*:-1:stcp")
	if len(dests) > 0 {
		e.SetDests(dests)
	}
	return e
}

// webRecipient returns the uid of the person on the web page a chat message is for, or nothing.
func webRecipient(e *cot.Event) string {
	chat := e.D("__chat")
	if !e.IsChat() || chat == nil || !isWebUID(chat.Attr("id")) {
		return ""
	}
	return chat.Attr("id")
}

// webWriter returns the uid and callsign a chat message from the web page or the API carries.
func (s *Server) webWriter(id *Identity, callsign string) (string, string) {
	if id.Anon || id.Name == "" {
		return s.UID(), firstNonEmpty(callsign, s.Config().Name)
	}
	return id.WebUID(), firstNonEmpty(callsign, id.Name)
}

// announceWriter tells devices who is about to write to them, and remembers it for those that connect later.
func (s *Server) announceWriter(id *Identity, uid, callsign, device string) {
	var dests []cot.Dest
	if device != "" {
		dests = []cot.Dest{{UID: device}}
	}
	m := NewMessage(webContact(uid, callsign, dests), nil, id.In)
	m.Author = id
	m.Everyone = id.Admin
	m.NoReplay = true
	m.NoHistory = true
	s.rememberContact(m)
	s.hub.Publish(m)
}

// rememberRemoteContact keeps the web users of other servers too, because their devices may move to this one.
func (s *Server) rememberRemoteContact(m *Message) {
	isFromAServer := m.Source != nil && m.Source.Relay
	if isFromAServer && isWebUID(m.Event.UID) && m.Event.IsSA() {
		s.rememberContact(m)
	}
}

func (s *Server) rememberContact(m *Message) {
	contact := StoredContact{
		UID:      m.Event.UID,
		Callsign: m.Event.Callsign(),
		Groups:   s.dir.Names(m.Groups),
		Everyone: m.Everyone,
		Expires:  time.Now().Add(webContactKept),
	}
	if dests := m.Event.Dests(); len(dests) > 0 {
		contact.Device = dests[0].UID
	}
	key := contact.UID + "|" + contact.Device
	if !s.webContacts.Has(key) && s.webContacts.Len() >= maxWebContacts {
		s.forgetOldestContact()
	}
	if err := s.webContacts.Put(key, contact); err != nil {
		s.log.Warn("could not save who wrote from the web page, so devices that reconnect cannot answer them", "callsign", contact.Callsign, "err", err)
	}
}

func (s *Server) forgetOldestContact() {
	oldest := ""
	var expires time.Time
	s.webContacts.Each(func(key string, contact StoredContact) bool {
		if oldest == "" || contact.Expires.Before(expires) {
			oldest, expires = key, contact.Expires
		}
		return true
	})
	s.forgetContact(oldest)
}

func (s *Server) forgetContact(key string) {
	if err := s.webContacts.Delete(key); err != nil {
		s.log.Warn("could not delete an old web contact", "err", err)
	}
}

// announceContacts tells a device that connected who wrote to it from the web page.
func (s *Server) announceContacts(c *Client) {
	now := time.Now()
	for _, key := range s.webContacts.Keys() {
		contact, ok := s.webContacts.Get(key)
		if !ok {
			continue
		}
		if now.After(contact.Expires) {
			s.forgetContact(key)
			continue
		}
		isForDevice := contact.Device == "" || contact.Device == c.UID()
		m := NewMessage(webContact(contact.UID, contact.Callsign, nil), nil, s.dir.Mask(contact.Groups))
		m.Everyone = contact.Everyone
		if isForDevice && s.hub.visible(c, m) {
			c.Send(m)
		}
	}
}
