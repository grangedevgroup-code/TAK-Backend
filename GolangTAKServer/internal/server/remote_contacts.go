package server

import (
	"slices"
	"time"
)

const (
	// maxRemoteContacts is how many devices the server knows behind one link to another server or input.
	maxRemoteContacts = 50_000
	// quietContactLife is how long a device behind a link stays known without a word from it.
	quietContactLife = 24 * time.Hour
)

// remoteContact is a device behind a link to another server or input.
type remoteContact struct {
	callsign string
	heard    time.Time
}

// noteRemote records a device behind a link, which loses the ones it heard longest ago when it brings too many. Both locks are held.
func (h *Hub) noteRemote(c *Client, uid, callsign string) {
	c.remote[uid] = remoteContact{callsign: callsign, heard: time.Now()}
	if len(c.remote) <= maxRemoteContacts {
		return
	}
	heard := make([]time.Time, 0, len(c.remote))
	for _, contact := range c.remote {
		heard = append(heard, contact.heard)
	}
	slices.SortFunc(heard, time.Time.Compare)
	h.dropRemotes(c, heard[maxRemoteContacts/shareFreed])
}

// dropRemotes forgets the devices behind a link that were not heard after this time. Both locks are held.
func (h *Hub) dropRemotes(c *Client, last time.Time) {
	for uid, contact := range c.remote {
		if !contact.heard.After(last) {
			h.dropRemote(c, uid)
		}
	}
}

// dropRemote forgets one device behind a link and returns whether it was known. Both locks are held.
func (h *Hub) dropRemote(c *Client, uid string) bool {
	contact, isKnown := c.remote[uid]
	delete(c.remote, uid)
	if h.byUID[uid] == c {
		delete(h.byUID, uid)
	}
	if contact.callsign != "" && h.byCallsign[contact.callsign] == c {
		delete(h.byCallsign, contact.callsign)
	}
	return isKnown
}

func (h *Hub) dropQuietRemotes(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.clients {
		c.mu.Lock()
		h.dropRemotes(c, now.Add(-quietContactLife))
		c.mu.Unlock()
	}
}
