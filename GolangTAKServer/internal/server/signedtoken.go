package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

var (
	errNotSignedToken    = errors.New("not a token from this server")
	errBadTokenSignature = errors.New("the token signature does not match")
)

// signToken wraps a JSON payload in a token signed with the server's token key.
func (s *Server) signToken(payload []byte) string {
	body := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(payload)
	m := hmac.New(sha256.New, s.tokenKey)
	m.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// verifyToken checks a token's signature against the server's token key and returns its JSON payload.
func (s *Server) verifyToken(t string) ([]byte, error) {
	parts := strings.Split(t, ".")
	if len(parts) != 3 || parts[0] != jwtHeader || len(s.tokenKey) == 0 {
		return nil, errNotSignedToken
	}
	m := hmac.New(sha256.New, s.tokenKey)
	m.Write([]byte(parts[0] + "." + parts[1]))
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, m.Sum(nil)) {
		return nil, errBadTokenSignature
	}
	return base64.RawURLEncoding.DecodeString(parts[1])
}
