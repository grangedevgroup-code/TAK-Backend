//go:build linux

package firewall

import (
	"encoding/json"
	"fmt"
	"strconv"
)

type nftChain struct {
	Family string `json:"family"`
	Table  string `json:"table"`
	Name   string `json:"name"`
	Hook   string `json:"hook"`
	Policy string `json:"policy"`
}

type nftRule struct {
	Family  string            `json:"family"`
	Table   string            `json:"table"`
	Chain   string            `json:"chain"`
	Handle  int               `json:"handle"`
	Comment string            `json:"comment"`
	Expr    []json.RawMessage `json:"expr"`
}

type nftRuleset struct {
	Nftables []struct {
		Chain *nftChain `json:"chain"`
		Rule  *nftRule  `json:"rule"`
	} `json:"nftables"`
}

func nftList() (nftRuleset, bool) {
	var rs nftRuleset
	if !have("nft") {
		return rs, false
	}
	out, err := run("nft", "-j", "list", "ruleset")
	if err != nil || json.Unmarshal([]byte(out), &rs) != nil {
		return rs, false
	}
	return rs, true
}

func chainKey(family, table, chain string) string { return family + " " + table + " " + chain }

// nftBlockingChains returns native nftables input chains that drop traffic not explicitly allowed.
func nftBlockingChains(rs nftRuleset) []nftChain {
	dropAll := map[string]bool{}
	for _, e := range rs.Nftables {
		if r := e.Rule; r != nil && len(r.Expr) == 1 {
			var v map[string]json.RawMessage
			if json.Unmarshal(r.Expr[0], &v) == nil {
				if _, ok := v["drop"]; ok {
					dropAll[chainKey(r.Family, r.Table, r.Chain)] = true
				} else if _, ok := v["reject"]; ok {
					dropAll[chainKey(r.Family, r.Table, r.Chain)] = true
				}
			}
		}
	}
	var out []nftChain
	for _, e := range rs.Nftables {
		c := e.Chain
		if c == nil || c.Hook != "input" {
			continue
		}
		if c.Table == "firewalld" ||
			(c.Name == "INPUT" && c.Table == "filter" && (c.Family == "ip" || c.Family == "ip6")) {
			continue
		}
		if c.Family != "inet" && c.Family != "ip" && c.Family != "ip6" {
			continue
		}
		if c.Policy == "drop" || dropAll[chainKey(c.Family, c.Table, c.Name)] {
			out = append(out, *c)
		}
	}
	return out
}

func nftDeleteTagged(rs nftRuleset, tag string) bool {
	changed := false
	for _, e := range rs.Nftables {
		r := e.Rule
		if r == nil || r.Comment != tag {
			continue
		}
		if _, err := run("nft", "delete", "rule", r.Family, r.Table, r.Chain, "handle", strconv.Itoa(r.Handle)); err == nil {
			changed = true
		}
	}
	return changed
}

func nftOpen(rules []Rule) (bool, error) {
	rs, ok := nftList()
	if !ok {
		return false, nil
	}
	chains := nftBlockingChains(rs)
	if len(chains) == 0 {
		return false, nil
	}
	nftDeleteTagged(rs, comment)
	for _, c := range chains {
		for _, r := range rules {
			args := []string{"insert", "rule", c.Family, c.Table, c.Name, r.Proto,
				"dport", r.Ports("-"), "accept", "comment", strconv.Quote(comment)}
			if out, err := run("nft", args...); err != nil {
				return true, fmt.Errorf(
					"nftables could not open %s in %s: %s",
					r,
					chainKey(c.Family, c.Table, c.Name),
					out,
				)
			}
		}
	}
	return true, nil
}
