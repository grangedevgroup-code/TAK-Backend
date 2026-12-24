package server

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type missionClaims struct {
	JTI     string `json:"jti"`
	IAT     int64  `json:"iat"`
	Sub     string `json:"sub"`
	Iss     string `json:"iss"`
	Mission string `json:"MISSION_NAME"`
	GUID    string `json:"MISSION_GUID"`
	User    string `json:"SUB_USER,omitempty"`
	Version int64  `json:"MISSION_ACCESS,omitempty"`
}

var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

func loadTokenKey(dataDir string) ([]byte, error) {
	p := filepath.Join(certDir(dataDir), "mission-token.key")
	b, err := os.ReadFile(p)
	if err == nil && len(b) >= 32 {
		return b[:32], nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(p, k, 0o600); err != nil {
		return nil, err
	}
	return k, nil
}

func (s *Server) signMissionToken(c missionClaims) string {
	if c.JTI == "" {
		c.JTI = NewSecret(tokenIDBytes)
	}
	if c.IAT == 0 {
		c.IAT = time.Now().Unix()
	}
	c.Iss = "GolangTAKServer"
	payload, _ := json.Marshal(c)
	return s.signToken(payload)
}

func (s *Server) parseMissionToken(t string) (missionClaims, error) {
	var c missionClaims
	payload, err := s.verifyToken(t)
	switch {
	case errors.Is(err, errNotSignedToken):
		return c, errors.New("not a mission token")
	case errors.Is(err, errBadTokenSignature):
		return c, errors.New("bad mission token signature")
	case err != nil:
		return c, err
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		return c, err
	}
	return c, nil
}

func (s *Server) isMissionToken(t string) bool {
	c, err := s.parseMissionToken(t)
	return err == nil && (c.Mission != "" || c.GUID != "")
}
