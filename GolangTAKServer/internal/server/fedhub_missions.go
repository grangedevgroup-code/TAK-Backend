package server

import (
	"encoding/json"
	"slices"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

// noEventType stands for missions and files, which only hub rules without event types or with "*" let pass.
const noEventType = ""

// federatePeer is the federate a mission or file came from, as the hub policy knows it.
type federatePeer struct {
	Connection  string `json:"connection,omitempty"`
	Name        string `json:"name,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	CA          string `json:"ca,omitempty"`
	TokenGroup  string `json:"tokenGroup,omitempty"`
}

func peerOf(c *Client) *federatePeer {
	peer := &federatePeer{Connection: c.Name}
	if p := c.fedPol(); p != nil {
		peer.Name, peer.Fingerprint, peer.CA, peer.TokenGroup = p.name, p.id, p.caFP, p.tokenGroup
	}
	return peer
}

func (p *federatePeer) policy() *fedPolicy {
	return &fedPolicy{id: p.Fingerprint, name: p.Name, caFP: p.CA, tokenGroup: p.TokenGroup}
}

func (p *federatePeer) isSameServer(other *federatePeer) bool {
	if p.Fingerprint != "" && other.Fingerprint != "" {
		return p.Fingerprint == other.Fingerprint
	}
	return p.Connection != "" && p.Connection == other.Connection
}

// rolAudience is the groups that may see a change and the federate it came from, nil for this server's own.
type rolAudience struct {
	groups []string
	from   *federatePeer
}

func missionAudience(m Mission) rolAudience {
	from := m.ReceivedFrom
	if from == nil && m.Origin != "" {
		from = &federatePeer{}
	}
	return rolAudience{groups: m.Groups, from: from}
}

// relayOnly reports whether federated traffic only passes through and is not kept for this server's own devices.
func (c FederationHubConfig) relayOnly() bool { return c.Enabled && c.BrokerOnly }

// allowsMission reports whether the hub policy lets a mission or file go to a federate.
func (c FederationHubConfig) allowsMission(a rolAudience, target *Client) bool {
	if !c.Enabled || a.from == nil {
		return true
	}
	to := peerOf(target)
	if a.from.isSameServer(to) {
		return true
	}
	groups := a.groups
	if len(groups) == 0 {
		groups = []string{"__ANON__"}
	}
	from := hubSide{a.from.policy(), a.from.Connection}
	return c.passes(from, hubSide{target.fedPol(), target.Name}, groups, noEventType)
}

// permittedMissions returns the change with only the missions this federate may exchange, or false when nothing is left.
func (p *fedPolicy) permittedMissions(rol takproto.ROL) (takproto.ROL, bool) {
	op, resource, params := parseROL(rol.Program)
	if p == nil || (resource != "mission" && resource != "data_feed") {
		return rol, true
	}
	var named struct {
		MissionName string `json:"missionName"`
		Name        string `json:"name"`
		Parent      string `json:"parentMissionName"`

		LogEntry json.RawMessage `json:"logEntry"`
	}
	if json.Unmarshal(params, &named) != nil {
		return rol, false
	}
	names := []string{named.MissionName, named.Parent}
	if resource == "mission" {
		names = append(names, named.Name)
	}
	for _, name := range names {
		if name != "" && !p.missionAllowed(name) {
			return rol, false
		}
	}
	if named.LogEntry == nil {
		return rol, true
	}
	var logged rolLogUpdate
	if json.Unmarshal(params, &logged) != nil {
		return rol, false
	}
	all := len(logged.LogEntry.MissionNames)
	logged.LogEntry.MissionNames = slices.DeleteFunc(logged.LogEntry.MissionNames, func(name string) bool { return !p.missionAllowed(name) })
	allowed := len(logged.LogEntry.MissionNames)
	if allowed < all {
		rol.Program = rolProgram(op, resource, logged)
	}
	return rol, allowed > 0 || all == 0
}
