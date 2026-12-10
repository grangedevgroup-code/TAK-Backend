package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const (
	oauthAudience = "golangtakserver"
	oauthTTL      = 8 * time.Hour
)

type oauthClaims struct {
	Sub string `json:"sub"`
	Aud string `json:"aud"`
	Nbf int64  `json:"nbf"`
	Exp int64  `json:"exp"`
	Iat int64  `json:"iat"`
	Jti string `json:"jti"`
}

func (s *Server) signOAuthToken(user string, ttl time.Duration) (string, oauthClaims) {
	now := time.Now()
	c := oauthClaims{
		Sub: user,
		Aud: oauthAudience,
		Nbf: now.Unix() - 5,
		Exp: now.Add(ttl).Unix(),
		Iat: now.Unix(),
		Jti: NewSecret(tokenIDBytes),
	}
	payload, _ := json.Marshal(c)
	for len(payload)%3 != 0 {
		payload = append(payload[:len(payload)-1], ' ', '}')
	}
	return s.signToken(payload), c
}

func (s *Server) parseOAuthToken(t string) (oauthClaims, error) {
	var c oauthClaims
	payload, err := s.verifyToken(t)
	switch {
	case errors.Is(err, errNotSignedToken):
		return c, errors.New("not an oauth token")
	case errors.Is(err, errBadTokenSignature):
		return c, errors.New("bad token signature")
	case err != nil:
		return c, err
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		return c, err
	}
	now := time.Now().Unix()
	if (c.Aud != oauthAudience && c.Aud != legacyOAuthAudience) || c.Sub == "" || now >= c.Exp || now < c.Nbf {
		return c, errors.New("token expired or not valid here")
	}
	if s.oidc.isRevoked(c.Jti) {
		return c, errors.New("token revoked")
	}
	return c, nil
}

func (s *Server) oauthToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		writeJSON(
			w,
			http.StatusBadRequest,
			map[string]string{"error": "invalid_request", "error_description": "could not read the request"},
		)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch grant := r.Form.Get("grant_type"); grant {
	case "password":
	case "refresh_token":
		c, err := s.parseOAuthToken(r.Form.Get("refresh_token"))
		if err != nil {
			writeJSON(
				w,
				http.StatusBadRequest,
				map[string]string{"error": "invalid_grant", "error_description": "Invalid refresh token"},
			)
			return
		}
		if _, err := s.dir.Identity(c.Sub, "oauth"); err != nil {
			writeJSON(
				w,
				http.StatusBadRequest,
				map[string]string{"error": "invalid_grant", "error_description": "Bad credentials"},
			)
			return
		}
		s.writeOAuth(w, c.Sub)
		return
	default:
		writeJSON(
			w,
			http.StatusBadRequest,
			map[string]string{
				"error":             "unsupported_grant_type",
				"error_description": "Unsupported grant type: " + grant,
			},
		)
		return
	}
	id, err := s.dir.CheckPassword(requestIP(r), r.Form.Get("username"), r.Form.Get("password"))
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrThrottled) {
			status = http.StatusTooManyRequests
		}
		s.log.Warn("oauth sign-in failed", "user", r.Form.Get("username"), "remote", requestIP(r))
		writeJSON(w, status, map[string]string{"error": "invalid_grant", "error_description": "Bad credentials"})
		return
	}
	s.log.Info("oauth sign-in", "user", id.Name, "remote", requestIP(r))
	s.writeOAuth(w, id.Name)
}

func (s *Server) writeOAuth(w http.ResponseWriter, user string) {
	tok, c := s.signOAuthToken(user, oauthTTL)
	refresh, rc := s.signOAuthToken(user, 7*24*time.Hour)
	s.oidc.record(c, "TAK Server", false)
	s.oidc.record(rc, "TAK Server", true)
	writeJSON(
		w,
		http.StatusOK,
		map[string]any{
			"access_token":  tok,
			"token_type":    "bearer",
			"refresh_token": refresh,
			"expires_in":    int(oauthTTL / time.Second),
			"scope":         "read write",
			"jti":           c.Jti,
		},
	)
}
