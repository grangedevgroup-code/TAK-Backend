//go:build linux

package firewall

import (
	"encoding/json"
	"testing"
)

func TestNftBlockingChains(t *testing.T) {
	raw := `{"nftables":[
{"metainfo":{"version":"1.1.6"}},
{"chain":{"family":"inet","table":"filter","name":"input","hook":"input","policy":"drop"}},
{"chain":{"family":"inet","table":"filter","name":"forward","hook":"forward","policy":"drop"}},
{"chain":{"family":"ip","table":"filter","name":"INPUT","hook":"input","policy":"drop"}},
{"chain":{"family":"inet","table":"firewalld","name":"filter_INPUT","hook":"input","policy":"accept"}},
{"chain":{"family":"inet","table":"host","name":"in","hook":"input","policy":"accept"}},
{"rule":{"family":"inet","table":"host","chain":"in","handle":7,"expr":[{"reject":null}]}},
{"chain":{"family":"inet","table":"open","name":"in","hook":"input","policy":"accept"}},
{"rule":{"family":"inet","table":"open","chain":"in","handle":3,"expr":[{"match":{}},{"drop":null}]}}
]}`
	var rs nftRuleset
	if err := json.Unmarshal([]byte(raw), &rs); err != nil {
		t.Fatal(err)
	}
	got := nftBlockingChains(rs)
	if len(got) != 2 || got[0].Table != "filter" || got[0].Name != "input" || got[1].Table != "host" {
		t.Fatalf("chains %+v", got)
	}
}
