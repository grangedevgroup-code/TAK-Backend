package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

type VideoFeed struct {
	UID            string    `json:"uid"`
	Alias          string    `json:"alias"`
	Protocol       string    `json:"protocol"`
	Address        string    `json:"address"`
	Port           int       `json:"port"`
	Path           string    `json:"path"`
	RoverPort      string    `json:"roverPort"`
	IgnoreKLV      bool      `json:"ignoreEmbeddedKLV"`
	PreferredMAC   string    `json:"preferredMacAddress"`
	PreferredIface string    `json:"preferredInterfaceAddress"`
	Buffer         string    `json:"buffer"`
	Timeout        string    `json:"timeout"`
	RTSPReliable   string    `json:"rtspReliable"`
	Classification string    `json:"classification"`
	Thumbnail      string    `json:"thumbnail"`
	Lat            string    `json:"latitude"`
	Lon            string    `json:"longitude"`
	FOV            string    `json:"fov"`
	Heading        string    `json:"heading"`
	Range          string    `json:"range"`
	Groups         []string  `json:"groups"`
	Creator        string    `json:"creator"`
	Updated        time.Time `json:"updated"`
	Active         bool      `json:"active"`
}

// The port each video protocol uses when a source address leaves it out.
var defaultVideoPorts = map[string]int{
	"rtsp": 554, "rtsps": 554,
	"rtmp": 1935, "rtmps": 443,
	"srt":  8890,
	"http": 80, "hls": 80, "https": 443,
	"udp": 1234, "rtp": 1234,
}

func defaultPort(proto string) int { return defaultVideoPorts[strings.ToLower(proto)] }

func (v VideoFeed) URL() string {
	proto := firstNonEmpty(strings.ToLower(v.Protocol), "rtsp")
	host := v.Address
	if host == "" {
		return ""
	}
	if strings.Contains(host, "://") {
		return host
	}
	signIn := ""
	if at := strings.LastIndex(host, "@"); at >= 0 {
		signIn, host = host[:at+1], host[at+1:]
	}
	u := proto + "://" + signIn + HostForURL(host)
	if v.Port > 0 && v.Port != defaultPort(proto) {
		u += ":" + strconv.Itoa(v.Port)
	}
	p := v.Path
	if p != "" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return u + p
}

func feedFromURL(raw string) VideoFeed {
	var v VideoFeed
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		v.Address = raw
		return v
	}
	v.Protocol = u.Scheme
	v.Address = u.Hostname()
	if u.User != nil {
		v.Address = u.User.String() + "@" + u.Hostname()
	}
	v.Port, _ = strconv.Atoi(u.Port())
	if v.Port == 0 {
		v.Port = defaultPort(u.Scheme)
	}
	v.Path = u.EscapedPath()
	if u.RawQuery != "" {
		v.Path += "?" + u.RawQuery
	}
	return v
}

type Videos struct {
	db *store.Collection[VideoFeed]
}

func OpenVideos(dataDir string) (*Videos, error) {
	db, err := store.Open[VideoFeed](filepath.Join(dataDir, "db", "video.jsonl"), true)
	if err != nil {
		return nil, err
	}
	return &Videos{db: db}, nil
}

func (v *Videos) Close() { v.db.Close() }

func (v *Videos) All() []VideoFeed { return v.db.All() }

func (v *Videos) Put(f VideoFeed) error {
	f = withoutVideoPass(f)
	if f.UID == "" {
		f.UID = cot.NewUID()
	}
	f.Updated = time.Now().UTC()
	return v.db.Put(f.UID, f)
}

func (v *Videos) Delete(uid string) error { return v.db.Delete(uid) }

func (v *Videos) Get(uid string) (VideoFeed, bool) { return v.db.Get(uid) }

var errNotYourFeed = errors.New("only the creator or an administrator can change this feed")

func mayEditFeed(id *Identity, f VideoFeed) bool {
	return id != nil && (id.Admin || (!id.Anon && id.Name == f.Creator) || (id.Anon && f.Creator == ""))
}

// saveFeed stores a feed unless it would replace one that belongs to someone else.
func (s *Server) saveFeed(id *Identity, f VideoFeed) error {
	if f.UID == "" {
		f.UID = cot.NewUID()
	}
	f = withoutVideoPass(f)
	f.Updated = time.Now().UTC()
	_, err := s.videos.db.Update(f.UID, func(old VideoFeed, exists bool) (VideoFeed, bool, error) {
		if exists && !mayEditFeed(id, old) {
			return old, true, errNotYourFeed
		}
		return f, true, nil
	})
	return err
}

// feedSaveStatus is the response code for a feed that could not be saved.
func feedSaveStatus(err error) int {
	if errors.Is(err, errNotYourFeed) {
		return http.StatusForbidden
	}
	return http.StatusInternalServerError
}

func (s *Server) videoVisible(id *Identity, f VideoFeed) bool {
	if id == nil {
		return false
	}
	if id.Admin || len(f.Groups) == 0 {
		return true
	}
	return s.visibleTo(id, s.dir.Mask(f.Groups))
}

func feedXML(f VideoFeed) *xmltree.Node {
	n := xmltree.New("feed")
	add := func(k, v string) { n.AddNew(k).Text = v }
	add("protocol", firstNonEmpty(f.Protocol, "rtsp"))
	add("alias", firstNonEmpty(f.Alias, f.UID))
	add("uid", f.UID)
	add("address", f.Address)
	add("port", strconv.Itoa(f.Port))
	add("roverPort", firstNonEmpty(f.RoverPort, "-1"))
	add("ignoreEmbeddedKLV", strconv.FormatBool(f.IgnoreKLV))
	add("preferredMacAddress", f.PreferredMAC)
	add("preferredInterfaceAddress", f.PreferredIface)
	add("path", f.Path)
	add("buffer", f.Buffer)
	add("timeout", firstNonEmpty(f.Timeout, "10000"))
	add("rtspReliable", firstNonEmpty(f.RTSPReliable, "1"))
	return n
}

func (s *Server) vcmGet(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	holder := s.videoPassHolder(id)
	root := xmltree.New("videoConnections")
	for _, f := range s.videos.All() {
		if s.videoVisible(id, f) {
			root.Add(feedXML(s.watchableFeed(holder, f)))
		}
	}
	writeXML(w, http.StatusOK, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+root.String())
}

func (s *Server) vcmPost(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeText(w, http.StatusBadRequest, "could not read body")
		return
	}
	root, err := xmltree.Parse(body)
	if err != nil {
		writeText(w, http.StatusBadRequest, "invalid XML")
		return
	}
	feeds := root.All("feed")
	if root.Name == "feed" {
		feeds = []*xmltree.Node{root}
	}
	if len(feeds) == 0 {
		feeds = []*xmltree.Node{root}
	}
	id := identityOf(r)
	for _, fn := range feeds {
		get := func(k string) string {
			if c := fn.Child(k); c != nil {
				return strings.TrimSpace(c.Text)
			}
			return ""
		}
		f := VideoFeed{
			UID: get(
				"uid",
			), Alias: get("alias"), Protocol: get("protocol"), Address: get("address"), Path: get("path"),
			RoverPort: get("roverPort"), IgnoreKLV: strings.EqualFold(get("ignoreEmbeddedKLV"), "true"),
			PreferredMAC: get("preferredMacAddress"), PreferredIface: get("preferredInterfaceAddress"),
			Buffer: get("buffer"), Timeout: get("timeout"), RTSPReliable: get("rtspReliable"),
			Groups: s.identityGroups(id), Creator: id.Name, Active: true,
		}
		f.Port, _ = strconv.Atoi(get("port"))
		if f.Address == "" && f.Path == "" {
			continue
		}
		if f.UID == "" {
			for _, old := range s.videos.All() {
				if old.Alias == f.Alias && f.Alias != "" && mayEditFeed(id, old) {
					f.UID = old.UID
				}
			}
		}
		if err := s.saveFeed(id, f); err != nil {
			writeText(w, feedSaveStatus(err), err.Error())
			return
		}
		s.log.Info("video feed saved", "alias", f.Alias, "by", id.Name)
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) videoJSON(f VideoFeed) map[string]any {
	feed := map[string]any{
		"uuid": f.UID, "active": true, "alias": firstNonEmpty(f.Alias, f.UID), "url": f.URL(), "order": 0,
		"macAddress": f.PreferredMAC, "roverPort": firstNonEmpty(f.RoverPort, "-1"), "ignoreEmbeddedKLV": strconv.FormatBool(f.IgnoreKLV),
		"source": f.URL(), "networkTimeout": firstNonEmpty(f.Timeout, "10000"), "bufferTime": f.Buffer, "rtspReliable": firstNonEmpty(f.RTSPReliable, "1"),
		"thumbnail": f.Thumbnail, "classification": f.Classification, "latitude": f.Lat, "longitude": f.Lon,
		"fov": f.FOV, "heading": f.Heading, "range": f.Range, "width": 0, "height": 0, "bitrate": 0,
	}
	return map[string]any{
		"uuid":           f.UID,
		"active":         true,
		"alias":          firstNonEmpty(f.Alias, f.UID),
		"thumbnail":      f.Thumbnail,
		"classification": f.Classification,
		"feeds":          []any{feed},
	}
}

func (s *Server) videoList(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	holder := s.videoPassHolder(id)
	list := []map[string]any{}
	for _, f := range s.videos.All() {
		if s.videoVisible(id, f) {
			list = append(list, s.videoJSON(s.watchableFeed(holder, f)))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"videoConnections": list})
}

func (s *Server) videoGet(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	f, ok := s.videos.Get(r.PathValue("uid"))
	if !ok || !s.videoVisible(id, f) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "video not found"})
		return
	}
	writeJSON(w, http.StatusOK, s.videoJSON(s.watchableFeed(s.videoPassHolder(id), f)))
}

// connectionFeedUID keeps the connection's id for its first feed and gives every other feed a lasting id of its own.
func connectionFeedUID(connection, feed string, index int) string {
	if index == 0 {
		return firstNonEmpty(connection, feed, cot.NewUID())
	}
	if feed != "" && feed != connection {
		return feed
	}
	if connection == "" {
		return cot.NewUID()
	}
	return connection + "-" + strconv.Itoa(index+1)
}

func (s *Server) videoPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		VideoConnections []struct {
			UUID           string `json:"uuid"`
			Alias          string `json:"alias"`
			Classification string `json:"classification"`
			Thumbnail      string `json:"thumbnail"`
			Feeds          []struct {
				UUID           string `json:"uuid"`
				Alias          string `json:"alias"`
				URL            string `json:"url"`
				MacAddress     string `json:"macAddress"`
				RoverPort      string `json:"roverPort"`
				IgnoreKLV      string `json:"ignoreEmbeddedKLV"`
				NetworkTimeout string `json:"networkTimeout"`
				BufferTime     string `json:"bufferTime"`
				RTSPReliable   string `json:"rtspReliable"`
				Latitude       string `json:"latitude"`
				Longitude      string `json:"longitude"`
				FOV            string `json:"fov"`
				Heading        string `json:"heading"`
				Range          string `json:"range"`
			} `json:"feeds"`
		} `json:"videoConnections"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	id := identityOf(r)
	for _, vc := range body.VideoConnections {
		for i, fd := range vc.Feeds {
			f := feedFromURL(fd.URL)
			f.UID = connectionFeedUID(vc.UUID, fd.UUID, i)
			f.Alias = firstNonEmpty(fd.Alias, vc.Alias)
			f.Classification, f.Thumbnail = vc.Classification, vc.Thumbnail
			f.PreferredMAC, f.RoverPort = fd.MacAddress, fd.RoverPort
			f.IgnoreKLV = strings.EqualFold(fd.IgnoreKLV, "true")
			f.Timeout, f.Buffer, f.RTSPReliable = fd.NetworkTimeout, fd.BufferTime, fd.RTSPReliable
			f.Lat, f.Lon, f.FOV, f.Heading, f.Range = fd.Latitude, fd.Longitude, fd.FOV, fd.Heading, fd.Range
			f.Groups, f.Creator, f.Active = s.identityGroups(id), id.Name, true
			if err := s.saveFeed(id, f); err != nil {
				writeJSON(w, feedSaveStatus(err), map[string]string{"error": err.Error()})
				return
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) videoDelete(w http.ResponseWriter, r *http.Request) {
	f, ok := s.videos.Get(r.PathValue("uid"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "video not found"})
		return
	}
	id := identityOf(r)
	if !mayEditFeed(id, f) {
		writeJSON(
			w,
			http.StatusForbidden,
			map[string]string{"error": "only the creator or an administrator can delete this feed"},
		)
		return
	}
	if s.saveFailed(w, "video list", s.videos.Delete(f.UID)) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) VideoEvent(f VideoFeed) *cot.Event {
	e := cot.New(f.UID, "b-i-v", "m-g", 24*time.Hour)
	if lat, err := strconv.ParseFloat(f.Lat, 64); err == nil {
		e.Point.Lat = lat
	}
	if lon, err := strconv.ParseFloat(f.Lon, 64); err == nil {
		e.Point.Lon = lon
	}
	e.Detail.AddNew("contact", "callsign", firstNonEmpty(f.Alias, f.UID))
	e.Detail.AddNew("__video", "url", f.URL()).Add(xmltree.New(
		"ConnectionEntry",
		"networkTimeout",
		firstNonEmpty(f.Timeout, "12000"),
		"uid",
		f.UID,
		"path",
		f.Path,
		"protocol",
		firstNonEmpty(f.Protocol, "rtsp"),
		"bufferTime",
		firstNonEmpty(f.Buffer, "-1"),
		"address",
		f.Address,
		"port",
		strconv.Itoa(f.Port),
		"roverPort",
		firstNonEmpty(f.RoverPort, "-1"),
		"rtspReliable",
		firstNonEmpty(f.RTSPReliable, "0"),
		"ignoreEmbeddedKLV",
		strconv.FormatBool(f.IgnoreKLV),
		"alias",
		firstNonEmpty(f.Alias, f.UID),
	))
	return e
}
