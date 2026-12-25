package meshtastic

import (
	"math"
	"testing"
)

func TestUnknownTeamsAndRolesHaveAName(t *testing.T) {
	for _, n := range []uint32{0, uint32(len(teams)), 1 << 31, math.MaxUint32} {
		if got := TeamName(n); got != "Cyan" {
			t.Errorf("team %d is %q", n, got)
		}
	}
	for _, n := range []uint32{0, uint32(len(roles)), 1 << 31, math.MaxUint32} {
		if got := RoleName(n); got != "Team Member" {
			t.Errorf("role %d is %q", n, got)
		}
	}
	if TeamName(1) != teams[1] || RoleName(5) != "Medic" {
		t.Errorf("team 1 is %q and role 5 is %q", TeamName(1), RoleName(5))
	}
}
