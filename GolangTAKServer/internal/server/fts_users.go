package server

import (
	"net/http"
	"slices"
	"strings"
)

func ftsList(b ftsBody, key string) []ftsBody {
	raw, _ := b[key].([]any)
	var out []ftsBody
	for _, v := range raw {
		if m, ok := v.(map[string]any); ok {
			out = append(out, ftsBody(m))
		}
	}
	return out
}

func (b ftsBody) any(keys ...string) string {
	for _, k := range keys {
		if v := b.str(k); v != "" {
			return v
		}
	}
	return ""
}

func ftsGroups(v string) []string {
	var out []string
	for _, g := range strings.Split(v, ",") {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out
}

func (s *Server) ftsSystemUserPost(w http.ResponseWriter, r *http.Request) {
	b, err := readFTS(r)
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	users := ftsList(b, "systemUsers")
	if len(users) == 0 {
		writeText(w, http.StatusBadRequest, "systemUsers is required")
		return
	}
	var out []map[string]any
	for _, u := range users {
		name := u.any("Name", "name")
		pw := u.any("Password", "password", "Token", "token")
		generated := ""
		if pw == "" {
			generated = FriendlySecret()
			pw = generated
		}
		groups := ftsGroups(u.any("Group", "group"))
		for _, g := range groups {
			_, err := s.dir.EnsureGroup(g, "", false)
			if s.saveFailed(w, "group", err) {
				return
			}
		}
		if _, err := s.dir.AddUser(name, pw, false, groups); err != nil {
			writeText(w, http.StatusBadRequest, name+": "+err.Error())
			return
		}
		res := map[string]any{"Name": name, "Uid": name}
		if generated != "" {
			res["Password"] = generated
		}
		if strings.EqualFold(u.any("Certs", "certs"), "true") {
			res["CertificatePackage"] = s.packageLink(PackageCert, name, "", 24*60, false)
		}
		out = append(out, res)
		s.log.Info("user created through the FreeTAKServer API", "user", name, "by", identityOf(r).Name)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"message": "user created", "systemUsers": out})
}

func (s *Server) ftsSystemUserPut(w http.ResponseWriter, r *http.Request) {
	b, err := readFTS(r)
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, u := range ftsList(b, "systemUsers") {
		name := u.any("uid", "Uid", "Name", "name")
		if _, ok := s.dir.User(name); !ok {
			writeText(w, http.StatusNotFound, "no user "+name)
			return
		}
		if pw := u.any("password", "Password", "token", "Token"); pw != "" {
			if err := s.dir.SetPassword(name, pw); err != nil {
				writeText(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		if g := u.any("group", "Group"); g != "" {
			groups := ftsGroups(g)
			for _, x := range groups {
				_, err := s.dir.EnsureGroup(x, "", false)
				if s.saveFailed(w, "group", err) {
					return
				}
			}
			if err := s.dir.SetGroups(name, groups, groups); err != nil {
				writeText(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	}
	writeText(w, http.StatusOK, "user updated")
}

func (s *Server) ftsSystemUserDelete(w http.ResponseWriter, r *http.Request) {
	b, err := readFTS(r)
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	me := identityOf(r).Name
	for _, u := range ftsList(b, "systemUsers") {
		name := u.any("uid", "Uid", "Name", "name")
		if name == me {
			writeText(w, http.StatusBadRequest, "you cannot delete your own account")
			return
		}
		if _, err := s.dir.DeleteUser(name); err != nil {
			writeText(w, http.StatusNotFound, name+": "+err.Error())
			return
		}
		s.dir.EndUserSessions(name)
	}
	writeText(w, http.StatusOK, "user deleted")
}
