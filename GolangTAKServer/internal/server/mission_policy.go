package server

import "regexp"

type MissionPolicy struct {
	CreateGroupsRegex        string `json:"createGroupsRegex,omitempty"`
	DeleteRequiresOwner      bool   `json:"deleteRequiresOwner,omitempty"`
	AllowGroupChange         bool   `json:"allowGroupChange,omitempty"`
	StrictUIDMembership      bool   `json:"strictUidMembership,omitempty"`
	DisableBroadcastMapItems bool   `json:"disableBroadcastMapItems,omitempty"`
}

func (s *Server) mayCreateMission(id *Identity, pol MissionPolicy) bool {
	if pol.CreateGroupsRegex == "" {
		return true
	}
	re, err := regexp.Compile(pol.CreateGroupsRegex)
	if err != nil {
		return false
	}
	for _, g := range s.identityGroups(id) {
		if re.MatchString(g) {
			return true
		}
	}
	return false
}
