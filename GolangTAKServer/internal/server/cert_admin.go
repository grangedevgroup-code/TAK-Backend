package server

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type certEntry struct {
	User string
	Rec  CertRecord
}

func certID(serial string) int64 {
	sum := sha256.Sum256([]byte(strings.ToLower(serial)))
	n, _ := strconv.ParseInt(hex.EncodeToString(sum[:6]), 16, 64)
	return n
}

func (s *Server) allCerts() []certEntry {
	var out []certEntry
	for _, u := range s.dir.Users() {
		for _, c := range u.Certs {
			out = append(out, certEntry{User: u.Name, Rec: c})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rec.Created.After(out[j].Rec.Created) })
	return out
}

func (s *Server) replacedSet(all []certEntry) map[string]bool {
	latest := map[string]time.Time{}
	for _, e := range all {
		if e.Rec.ClientUID == "" {
			continue
		}
		k := e.User + "\x00" + e.Rec.ClientUID
		if e.Rec.Created.After(latest[k]) {
			latest[k] = e.Rec.Created
		}
	}
	out := map[string]bool{}
	for _, e := range all {
		if e.Rec.ClientUID == "" {
			continue
		}
		if e.Rec.Created.Before(latest[e.User+"\x00"+e.Rec.ClientUID]) {
			out[e.Rec.Serial] = true
		}
	}
	return out
}

func (s *Server) certJSON(e certEntry) map[string]any {
	c := e.Rec
	out := map[string]any{
		"id": certID(
			c.Serial,
		), "creatorDn": firstNonEmpty(c.Issuer, "CN="+s.Config().Name+" CA"), "subjectDn": firstNonEmpty(c.Subject, "CN="+e.User),
		"userDn": e.User, "hash": c.Hash, "clientUid": c.ClientUID, "issuanceDate": isoTime(c.Created), "effectiveDate": isoTime(c.Created),
		"expirationDate": isoTime(c.Expires), "token": "", "serialNumber": c.Serial, "certificate": "",
	}
	if len(c.DER) > 0 {
		out["certificate"] = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.DER}))
	}
	if c.Revoked {
		out["revocationDate"] = isoTime(firstTime(c.RevokedAt, c.Created))
	}
	return out
}

func firstTime(a, b time.Time) time.Time {
	if !a.IsZero() {
		return a
	}
	return b
}

func (s *Server) findCerts(keys []string) []certEntry {
	var out []certEntry
	for _, e := range s.allCerts() {
		for _, k := range keys {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			if strings.EqualFold(e.Rec.Hash, k) || strings.EqualFold(e.Rec.Serial, k) ||
				strconv.FormatInt(certID(e.Rec.Serial), 10) == k {
				out = append(out, e)
				break
			}
		}
	}
	return out
}

func (s *Server) martiCertAdmin(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	a, b := r.PathValue("a"), r.PathValue("b")
	all := s.allCerts()
	list := func(keep func(certEntry) bool) {
		out := []map[string]any{}
		for _, e := range all {
			if keep(e) {
				out = append(out, s.certJSON(e))
			}
		}
		writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.remote.groups.Certificate", out))
	}
	now := time.Now()
	if r.Method == http.MethodGet {
		switch {
		case a == "":
			user := r.URL.Query().Get("username")
			list(func(e certEntry) bool { return user == "" || e.User == user })
		case a == "active" && b == "":
			replaced := s.replacedSet(all)
			list(
				func(e certEntry) bool { return !e.Rec.Revoked && e.Rec.Expires.After(now) && !replaced[e.Rec.Serial] },
			)
		case a == "revoked" && b == "":
			list(func(e certEntry) bool { return e.Rec.Revoked })
		case a == "expired" && b == "":
			list(func(e certEntry) bool { return !e.Rec.Expires.After(now) })
		case a == "replaced" && b == "":
			replaced := s.replacedSet(all)
			list(func(e certEntry) bool { return replaced[e.Rec.Serial] })
		case a == "download" && b != "":
			s.downloadCerts(w, s.findCerts(strings.Split(b, ",")))
		case b == "download":
			s.downloadCerts(w, s.findCerts([]string{a}))
		case b == "":
			found := s.findCerts([]string{a})
			if len(found) == 0 {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "certificate not found"})
				return
			}
			writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.remote.groups.Certificate", s.certJSON(found[0])))
		default:
			s.martiUnknown(w, r)
		}
		return
	}
	var targets []certEntry
	del := true
	switch {
	case a == "revoke" && b != "":
		targets, del = s.findCerts(strings.Split(b, ",")), false
	case a == "delete" && b != "":
		targets = s.findCerts(strings.Split(b, ","))
	case b == "":
		targets = s.findCerts([]string{a})
	}
	if len(targets) == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "certificate not found"})
		return
	}
	var errs []error
	for _, e := range targets {
		errs = append(errs, s.dir.RevokeCert(e.Rec.Serial))
		s.dropCertClients(e.Rec.Serial)
		if del {
			_, err := s.dir.UpdateUser(e.User, func(u *User) error {
				for i := range u.Certs {
					if u.Certs[i].Serial == e.Rec.Serial {
						u.Certs = append(u.Certs[:i], u.Certs[i+1:]...)
						break
					}
				}
				return nil
			})
			errs = append(errs, err)
		}
		s.log.Info(
			"certificate revoked through the TAK certificate API",
			"serial",
			e.Rec.Serial,
			"user",
			e.User,
			"deleted",
			del,
			"by",
			identityOf(r).Name,
		)
	}
	if err := errors.Join(errs...); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) downloadCerts(w http.ResponseWriter, list []certEntry) {
	var withDER []certEntry
	for _, e := range list {
		if len(e.Rec.DER) > 0 {
			withDER = append(withDER, e)
		}
	}
	if len(withDER) == 0 {
		writeJSON(
			w,
			http.StatusNotFound,
			map[string]string{"error": "certificate not found or issued before certificates were kept"},
		)
		return
	}
	if len(withDER) == 1 {
		w.Header().Set("Content-Type", "application/x-pem-file")
		w.Header().Set("Content-Disposition", `attachment; filename="`+asciiFileName(withDER[0].User, "certificate")+`.pem"`)
		w.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: withDER[0].Rec.DER}))
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="certificates.zip"`)
	zw := zip.NewWriter(w)
	for _, e := range withDER {
		f, err := zw.Create(asciiFileName(e.User, "certificate") + "-" + e.Rec.Serial + ".pem")
		if err != nil {
			return
		}
		f.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: e.Rec.DER}))
	}
	zw.Close()
}
