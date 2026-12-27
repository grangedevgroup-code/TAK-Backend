package server

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

type StoredChat struct {
	ID       string    `json:"id"`
	UID      string    `json:"uid,omitempty"`
	Callsign string    `json:"callsign,omitempty"`
	User     string    `json:"user,omitempty"`
	XML      string    `json:"xml"`
	From     string    `json:"from"`
	Created  time.Time `json:"created"`
	Expires  time.Time `json:"expires"`
}

type Chats struct {
	db *store.Collection[StoredChat]
}

func OpenChats(dataDir string) (*Chats, error) {
	db, err := store.Open[StoredChat](filepath.Join(dataDir, "db", "pending-chat.jsonl"), true)
	if err != nil {
		return nil, err
	}
	db.Limit(memory.OfflineChatBytes)
	return &Chats{db: db}, nil
}

// add keeps a message, for which whoever has the most waiting loses the oldest ones when there is no room, and returns how many went.
func (c *Chats) add(sc StoredChat) (int, error) {
	err := c.db.Put(sc.ID, sc)
	if !errors.Is(err, store.ErrFull) {
		return 0, err
	}
	dropped := c.makeRoom(max(memory.OfflineChatBytes()/shareFreed, storedCopies*int64(len(sc.XML))))
	return dropped, c.db.Put(sc.ID, sc)
}

// storedCopies is how much longer a message can get when it is stored as JSON.
const storedCopies = 3

// makeRoom drops messages until this many bytes are free.
func (c *Chats) makeRoom(wanted int64) int {
	bySender := map[string][]StoredChat{}
	bytes := map[string]int64{}
	for _, sc := range c.db.All() {
		bySender[sc.From] = append(bySender[sc.From], sc)
		bytes[sc.From] += int64(len(sc.XML))
	}
	for _, chats := range bySender {
		slices.SortFunc(chats, func(a, b StoredChat) int { return a.Created.Compare(b.Created) })
	}
	dropped := 0
	for freed := int64(0); freed < wanted && len(bySender) > 0; dropped++ {
		greatest, most := "", int64(-1)
		for from, size := range bytes {
			if size > most {
				greatest, most = from, size
			}
		}
		oldest := bySender[greatest][0]
		c.db.Delete(oldest.ID)
		freed += int64(len(oldest.XML))
		bytes[greatest] -= int64(len(oldest.XML))
		bySender[greatest] = bySender[greatest][1:]
		if len(bySender[greatest]) == 0 {
			delete(bySender, greatest)
			delete(bytes, greatest)
		}
	}
	return dropped
}

func (c *Chats) Close() { c.db.Close() }

func (s *Server) storeOffline(d cot.Dest, m *Message) {
	if fromCluster(m) {
		return
	}
	if s.clusterHasDest(d) {
		return
	}
	e := m.Event
	if !e.IsChat() || e.Type != "b-t-f" || isWebUID(d.UID) {
		return
	}
	days := s.Config().Retention.ChatDays
	if days <= 0 {
		return
	}
	if d.UID == "" && d.Callsign != "" {
		if dev, ok := s.devices.ByCallsign(d.Callsign); ok {
			d.UID = dev.UID
		}
	}
	if d.UID == "" && d.Callsign == "" {
		return
	}
	// The account that last used the device is the only one that may collect the message.
	recipient := ""
	if dev, ok := s.devices.Get(d.UID); ok {
		recipient = dev.User
	}
	from := ""
	if m.Source != nil {
		from = m.Source.UID()
	}
	sc := StoredChat{
		ID:       cot.NewUID(),
		UID:      d.UID,
		Callsign: d.Callsign,
		User:     recipient,
		XML:      string(m.XML()),
		From:     from,
		Created:  time.Now().UTC(),
		Expires:  time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour),
	}
	dropped, err := s.chats.add(sc)
	if dropped > 0 {
		s.log.Warn("dropped the oldest chat messages for people who are not connected because too many are waiting", "dropped", dropped)
	}
	if err != nil {
		s.log.Warn("a chat message for somebody who is not connected was not stored", "to", firstNonEmpty(d.Callsign, d.UID), "from", from, "err", err)
		return
	}
	s.log.Info("message stored for offline recipient", "to", firstNonEmpty(d.Callsign, d.UID), "from", from)
}

func (s *Server) deliverStored(c *Client) {
	info := c.Info()
	if info.UID == "" && info.Callsign == "" {
		return
	}
	now := time.Now()
	for _, sc := range s.chats.db.All() {
		if now.After(sc.Expires) {
			s.chats.db.Delete(sc.ID)
			continue
		}
		match := (sc.UID != "" && sc.UID == info.UID) ||
			(sc.UID == "" && sc.Callsign != "" && strings.EqualFold(sc.Callsign, info.Callsign))
		if !match || (sc.User != "" && !signedInAs(c.Identity(), sc.User)) {
			continue
		}
		e, err := cot.Parse([]byte(sc.XML))
		if err != nil {
			s.chats.db.Delete(sc.ID)
			continue
		}
		msg := NewMessage(e, nil, nil)
		msg.NoReplay = true
		if c.Send(msg) {
			s.chats.db.Delete(sc.ID)
		}
	}
}

func signedInAs(id *Identity, user string) bool {
	return id != nil && !id.Anon && id.Name == user
}

func (s *Server) expireChats() {
	now := time.Now()
	for _, sc := range s.chats.db.All() {
		if now.After(sc.Expires) {
			s.chats.db.Delete(sc.ID)
		}
	}
}

func (s *Server) PendingChats() []StoredChat { return s.chats.db.All() }
