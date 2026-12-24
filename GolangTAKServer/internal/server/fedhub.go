package server

import (
	"path"
	"strings"
)

type HubRule struct {
	From  string   `json:"from"`
	To    string   `json:"to"`
	Types []string `json:"types,omitempty"`
}

type FederationHubConfig struct {
	Enabled      bool                `json:"enabled"`
	BrokerOnly   bool                `json:"brokerOnly,omitempty"`
	DenyUnlisted bool                `json:"denyUnlisted,omitempty"`
	Rules        []HubRule           `json:"rules,omitempty"`
	Nodes        []HubNode           `json:"nodes,omitempty"`
	Edges        []HubEdge           `json:"edges,omitempty"`
	GroupSets    map[string][]string `json:"groupSets,omitempty"`
}

func isLinkKind(kind string) bool { return kind == KindFederation || kind == KindPeer }

func linkNameMatches(pattern, name string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	name = strings.ToLower(name)
	if pattern == "" || pattern == "*" {
		return true
	}
	if ok, _ := path.Match(pattern, name); ok {
		return true
	}
	cn, _, _ := strings.Cut(name, " (")
	if ok, _ := path.Match(pattern, cn); ok {
		return true
	}
	return pattern == cn || strings.TrimPrefix(name, "link-") == pattern
}

func (h *Hub) fedHubAllows(m *Message, target *Client) bool {
	cfg := h.fedHub.Load()
	if cfg == nil || !cfg.Enabled || m.Source == nil || !isLinkKind(m.Source.Kind) {
		return true
	}
	if !isLinkKind(target.Kind) {
		return !cfg.relayOnly()
	}
	from, to := hubSide{m.Source.fedPol(), m.Source.Name}, hubSide{target.fedPol(), target.Name}
	return cfg.passes(from, to, h.messageGroupNames(m), m.Event.Type)
}
