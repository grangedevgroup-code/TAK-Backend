package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/textcut"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
)

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	return pki.WriteFileAtomic(path, data, perm)
}

func remoteIP(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

func requestIP(r *http.Request) string {
	ip := remoteIP(r.RemoteAddr)
	if p := net.ParseIP(ip); p != nil && (p.IsLoopback() || p.IsPrivate()) {
		if f := r.Header.Get("X-Forwarded-For"); f != "" {
			return strings.TrimSpace(strings.Split(f, ",")[0])
		}
		if f := r.Header.Get("X-Real-Ip"); f != "" {
			return strings.TrimSpace(f)
		}
	}
	return ip
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

// endRequest returns a function that ends a request whose client is too slow while others wait for memory.
func endRequest(w http.ResponseWriter) func() {
	control := http.NewResponseController(w)
	return func() {
		past := time.Now()
		control.SetReadDeadline(past)
		control.SetWriteDeadline(past)
	}
}

func writeText(w http.ResponseWriter, status int, s string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	w.Write([]byte(s)) // #nosec G705 -- text/plain with nosniff
}

// writeXML sends XML under a sandbox policy, since stored CoT can carry script elements a browser would run.
func writeXML(w http.ResponseWriter, status int, s string) {
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.WriteHeader(status)
	w.Write([]byte(s)) // #nosec G705 -- the sandbox policy above stops scripts in the document
}

func isoTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func boolParam(r *http.Request, name string) bool {
	v := strings.ToLower(r.URL.Query().Get(name))
	return v == "true" || v == "1" || v == "yes"
}

func xmlEscapeASCII(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\'':
			b.WriteString("&apos;")
		case r < 0x20 && r != '\t' && r != '\n' && r != '\r':
		case r > 0x7e:
			b.WriteString("&#")
			b.WriteString(itoa(int(r)))
			b.WriteByte(';')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [maxInt64Digits]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func safeFileName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			return '_'
		case r < 0x20:
			return -1
		}
		return r
	}, s)
	s = strings.Trim(s, ". ")
	if s == "" {
		return "file"
	}
	return textcut.Bytes(s, maxFileNameChars)
}

var nonASCIIFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// asciiFileName keeps only ASCII letters, digits, dots, dashes and underscores, for download headers and zip entries.
func asciiFileName(s, fallback string) string {
	s = nonASCIIFileChars.ReplaceAllString(s, "_")
	if s == "" {
		return fallback
	}
	return s
}

// saveFailed answers with a server error and returns true when a change could not be saved.
func (s *Server) saveFailed(w http.ResponseWriter, what string, err error) bool {
	if err == nil {
		return false
	}
	apiError(w, http.StatusInternalServerError, fmt.Errorf("could not save the %s: %w", what, err))
	return true
}

// isWebURL reports whether the text is an http or https URL with a host.
func isWebURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// missionHasTool reports whether a mission belongs to the tool, where an empty tool matches every mission.
func missionHasTool(missionTool, tool string) bool {
	return tool == "" || strings.EqualFold(firstNonEmpty(missionTool, "public"), tool)
}

// stopping reports whether a listener error only means the server is shutting down.
func (s *Server) stopping(err error) bool {
	return errors.Is(err, net.ErrClosed) || s.ctx.Err() != nil
}

// maxPort is the highest TCP or UDP port number.
const maxPort = 65535

// A signed 64-bit integer has at most 19 digits and a sign.
const maxInt64Digits = 20

// Positions are valid within these latitude and longitude limits in degrees.
const (
	maxLatitudeDegrees  = 90
	maxLongitudeDegrees = 180
)

// onGlobe reports whether a position in degrees is a finite point on the globe.
func onGlobe(lat, lon float64) bool {
	if math.IsNaN(lat) || math.IsNaN(lon) {
		return false
	}
	return math.Abs(lat) <= maxLatitudeDegrees && math.Abs(lon) <= maxLongitudeDegrees
}

// normalizeLongitude wraps a longitude in degrees into the range -180 to 180.
func normalizeLongitude(lon float64) float64 {
	return math.Mod(lon+3*maxLongitudeDegrees, 2*maxLongitudeDegrees) - maxLongitudeDegrees
}

// validArea reports whether south, west, north and east degrees form a box on the globe.
func validArea(south, west, north, east float64) bool {
	return onGlobe(south, west) && onGlobe(north, east) && south < north && west < east
}

// dropFirstToEnd leaves at most this many of the entries that belong together, and drops the ones that end first.
func dropFirstToEnd[K comparable, V any](all map[K]V, most int, belongs func(V) (belongs bool, ends time.Time)) {
	type entry struct {
		key  K
		ends time.Time
	}
	var found []entry
	for key, v := range all {
		if isOne, ends := belongs(v); isOne {
			found = append(found, entry{key, ends})
		}
	}
	slices.SortFunc(found, func(a, b entry) int { return a.ends.Compare(b.ends) })
	for _, e := range found[:max(0, len(found)-most)] {
		delete(all, e.key)
	}
}
