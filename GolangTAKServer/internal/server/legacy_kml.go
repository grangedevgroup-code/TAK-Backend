package server

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func affiliationKMLColor(t string) string {
	switch {
	case strings.HasPrefix(t, "a-f") || strings.HasPrefix(t, "a-a"):
		return "ffffff00"
	case strings.HasPrefix(t, "a-h") || strings.HasPrefix(t, "a-s") || strings.HasPrefix(t, "a-j") || strings.HasPrefix(t, "a-k"):
		return "ff0000ff"
	case strings.HasPrefix(t, "a-n"):
		return "ff00ff00"
	}
	return "ff00ffff"
}

func (s *Server) latestKML(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	q := r.Form
	secago := int64(0)
	if v := q.Get("secago"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeText(w, http.StatusBadRequest, `Illegal value for parameter "secago"`)
			return
		}
		secago = n
	}
	types := splitList(q.Get("cotType"))
	id := identityOf(r)
	var b strings.Builder
	b.WriteString(
		`<?xml version="1.0" encoding="UTF-8"?><kml xmlns="http://www.opengis.net/kml/2.2"><Document><name>` + kmlEscape(
			s.Config().Name,
		) + ` latest</name>`,
	)
	msgs := s.hub.Cached()
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].Event.UID < msgs[j].Event.UID })
	for _, m := range msgs {
		e := m.Event
		if !m.Everyone && !s.visibleTo(id, m.Groups) {
			continue
		}
		if secago > 0 && time.Since(e.Time) > time.Duration(secago)*time.Second {
			continue
		}
		if len(types) > 0 && !typeMatchesPrefix(e.Type, types) {
			continue
		}
		if e.Point.Lat == 0 && e.Point.Lon == 0 {
			continue
		}
		name := firstNonEmpty(e.Callsign(), e.UID)
		b.WriteString(
			`<Placemark><name>` + kmlEscape(
				name,
			) + `</name><description>` + kmlEscape(
				e.Type+" "+cot.FormatTime(e.Time),
			) + `</description>`,
		)
		b.WriteString(
			`<Style><IconStyle><color>` + affiliationKMLColor(
				e.Type,
			) + `</color><Icon><href>` + kmlEscape(
				s.baseURL(r)+"/Marti/api/iconimage?cotType="+url.QueryEscape(e.Type),
			) + `</href></Icon></IconStyle></Style>`,
		)
		b.WriteString(
			fmt.Sprintf(
				`<Point><coordinates>%s,%s,%s</coordinates></Point></Placemark>`,
				cot.FormatFloat(e.Point.Lon),
				cot.FormatFloat(e.Point.Lat),
				cot.FormatFloat(e.Point.Hae),
			),
		)
	}
	b.WriteString(`</Document></kml>`)
	w.Header().Set("Content-Type", "application/vnd.google-earth.kml+xml")
	w.Header().Set("Content-Disposition", `attachment; filename="LatestKML.kml"`)
	w.Write([]byte(b.String()))
}

func typeMatchesPrefix(t string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(t, strings.TrimSuffix(p, "*")) {
			return true
		}
	}
	return false
}

func (s *Server) kmlMasterSA(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	secago := r.Form.Get("secago")
	if secago != "" {
		if n, err := strconv.Atoi(secago); err != nil || n < 0 {
			writeText(w, http.StatusBadRequest, `Illegal value for parameter "secago"`)
			return
		}
	}
	base := s.baseURL(r) + "/Marti/LatestKML?"
	link := func(name, typ string) string {
		v := url.Values{"cotType": {typ}}
		if secago != "" {
			v.Set("secago", secago)
		}
		return `<NetworkLink><name>` + name + `</name><open>0</open><Link><href>` + kmlEscape(
			base+v.Encode(),
		) + `</href><refreshMode>onInterval</refreshMode><refreshInterval>10</refreshInterval></Link></NetworkLink>`
	}
	var b strings.Builder
	b.WriteString(
		`<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><kml xmlns="http://www.opengis.net/kml/2.2"><Folder><name>` + kmlEscape(
			s.Config().Name,
		) + `</name><open>1</open>`,
	)
	b.WriteString(
		link(
			"Friendlies",
			"a-f",
		) + link(
			"Hostiles",
			"a-h",
		) + link(
			"Neutrals",
			"a-n",
		) + link(
			"Unknowns",
			"a-u",
		) + link(
			"Routes",
			"b-m-r",
		),
	)
	b.WriteString(`</Folder></kml>`)
	w.Header().Set("Content-Type", "application/vnd.google-earth.kml+xml")
	w.Header().Set("Content-Disposition", "filename=TAK-Master-Links.kml")
	w.Write([]byte(b.String()))
}
