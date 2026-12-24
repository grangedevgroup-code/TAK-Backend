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

	// FullSignIn is set when the token came from a sign-in with every step the account uses.
	FullSignIn bool `json:"full_sign_in,omitempty"`

	// Stamp ties the token to the password in use when it was issued.
	Stamp string `json:"pwd_stamp,omitempty"`
}

// oauthIdentity is the user a token stands for, unless the account's password changed since.
func (s *Server) oauthIdentity(c oauthClaims) (*Identity, error) {
	u, ok := s.dir.User(c.Sub)
	if !ok {
		return nil, ErrNoUser
	}
	if c.Stamp != "" && c.Stamp != passwordStamp(u) {
		return nil, errors.New("the password changed after this token was issued; sign in again")
	}
	via := viaOAuthPassword
	if c.FullSignIn {
		via = viaOAuth
	}
	return s.dir.Identity(c.Sub, via)
}

func (s *Server) signOAuthToken(user string, ttl time.Duration, fullSignIn bool) (string, oauthClaims) {
	now := time.Now()
	u, _ := s.dir.User(user)
	c := oauthClaims{
		Sub: user,
		Aud: oauthAudience,
		Nbf: now.Unix() - 5,
		Exp: now.Add(ttl).Unix(),
		Iat: now.Unix(),
		Jti: NewSecret(tokenIDBytes),

		FullSignIn: fullSignIn,
		Stamp:      passwordStamp(u),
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
		if _, err := s.oauthIdentity(c); err != nil {
			writeJSON(
				w,
				http.StatusBadRequest,
				map[string]string{"error": "invalid_grant", "error_description": "Bad credentials"},
			)
			return
		}
		s.writeOAuth(w, c.Sub, c.FullSignIn)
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
	s.writeOAuth(w, id.Name, false)
}

func (s *Server) writeOAuth(w http.ResponseWriter, user string, fullSignIn bool) {
	tok, c := s.signOAuthToken(user, oauthTTL, fullSignIn)
	refresh, rc := s.signOAuthToken(user, 7*24*time.Hour, fullSignIn)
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
