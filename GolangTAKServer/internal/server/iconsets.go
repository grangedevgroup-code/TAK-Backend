package server

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

const maxCachedIcons = 512

type IconRecord struct {
	Group string `json:"group"`
	Name  string `json:"name"`
	Hash  string `json:"hash"`
	Mime  string `json:"mime"`
	// Type is the CoT type ATAK gives a marker placed with this icon, from iconset.xml's type2525b.
	Type string `json:"type,omitempty"`
}

type Iconset struct {
	UID             string       `json:"uid"`
	Name            string       `json:"name"`
	Version         string       `json:"version"`
	DefaultFriendly string       `json:"defaultFriendly,omitempty"`
	DefaultHostile  string       `json:"defaultHostile,omitempty"`
	DefaultNeutral  string       `json:"defaultNeutral,omitempty"`
	DefaultUnknown  string       `json:"defaultUnknown,omitempty"`
	SelectedGroup   string       `json:"selectedGroup,omitempty"`
	SkipResize      bool         `json:"skipResize,omitempty"`
	Icons           []IconRecord `json:"icons"`
	Uploaded        time.Time    `json:"uploaded"`
}

type iconStore struct {
	sets  *store.Collection[Iconset]
	blobs *store.Blobs
	mu    sync.Mutex
	cache map[string][]byte
}

func openIconsets(dataDir string) (*iconStore, error) {
	sets, err := store.Open[Iconset](filepath.Join(dataDir, "db", "iconsets.jsonl"), true)
	if err != nil {
		return nil, err
	}
	blobs, err := store.OpenBlobs(filepath.Join(dataDir, "iconsets"))
	if err != nil {
		sets.Close()
		return nil, err
	}
	return &iconStore{sets: sets, blobs: blobs, cache: map[string][]byte{}}, nil
}

const maxIconBytes = 4 << 20

func parseIconsetZip(data []byte, blobs *store.Blobs, used *requestMemory) (Iconset, error) {
	zr, err := used.openArchive(bytes.NewReader(data), int64(len(data)))
	if errors.Is(err, memory.ErrShort) {
		return Iconset{}, err
	}
	if err != nil {
		return Iconset{}, errors.New("the iconset is not a zip file")
	}
	var set Iconset
	var meta *xmltree.Node
	for _, file := range zr.File {
		if strings.EqualFold(path.Base(file.Name), "iconset.xml") {
			rc, err := file.Open()
			if err != nil {
				return set, err
			}
			b, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
			rc.Close()
			if err := used.findMore(maxIconBytes + int64(len(b))*lineCopies + xmltree.ParsedBytes(b)); err != nil {
				return set, err
			}
			if meta, err = xmltree.Parse(b); err != nil {
				return set, errors.New("iconset.xml could not be read")
			}
		}
	}
	if meta == nil || meta.Attr("uid") == "" {
		return set, errors.New("the zip has no iconset.xml with a uid")
	}
	set = Iconset{
		UID:     meta.Attr("uid"),
		Name:    firstNonEmpty(meta.Attr("name"), meta.Attr("uid")),
		Version: meta.Attr("version"),
		DefaultFriendly: meta.Attr(
			"default_friendly",
		),
		DefaultHostile: meta.Attr("default_hostile"),
		DefaultNeutral: meta.Attr("default_neutral"),
		DefaultUnknown: meta.Attr(
			"default_unknown",
		),
		SelectedGroup: meta.Attr("selected_group"),
		SkipResize:    strings.EqualFold(meta.Attr("skipResize"), "true"),
		Uploaded:      time.Now().UTC(),
		Icons:         []IconRecord{},
	}
	types := map[string]string{}
	for _, ic := range meta.All("icon") {
		types[ic.Attr("name")] = ic.Attr("type2525b")
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.UncompressedSize64 > maxIconBytes {
			continue
		}
		ext := strings.ToLower(path.Ext(f.Name))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".gif" && ext != ".svg" && ext != ".bmp" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(rc, maxIconBytes))
		rc.Close()
		if err != nil {
			continue
		}
		hash, err := blobs.PutBytes(b)
		if err != nil {
			return set, err
		}
		dir := path.Dir(strings.ReplaceAll(f.Name, "\\", "/"))
		group := path.Base(dir)
		if dir == "." {
			group = ""
		}
		set.Icons = append(
			set.Icons,
			IconRecord{
				Group: group,
				Name:  path.Base(f.Name),
				Hash:  hash,
				Mime:  firstNonEmpty(mime.TypeByExtension(ext), "image/png"),
				Type:  types[path.Base(f.Name)],
			},
		)
	}
	sort.Slice(set.Icons, func(i, j int) bool {
		return set.Icons[i].Group+"/"+set.Icons[i].Name < set.Icons[j].Group+"/"+set.Icons[j].Name
	})
	return set, nil
}

func (s *Server) iconsetPost(w http.ResponseWriter, r *http.Request) {
	binaryBody(r)
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	var data []byte
	if f, _, err := r.FormFile("file"); err == nil {
		data, _ = io.ReadAll(f)
		f.Close()
	} else {
		data, _ = io.ReadAll(r.Body)
	}
	if len(data) == 0 {
		writeText(w, http.StatusBadRequest, "You failed to upload because the file was empty.")
		return
	}
	set, err := parseIconsetZip(data, s.icons.blobs, requestMemoryOf(r.Context()))
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.icons.sets.Put(set.UID, set); err != nil {
		writeText(w, http.StatusInternalServerError, "Error saving file")
		return
	}
	s.log.Info("iconset uploaded", "uid", set.UID, "name", set.Name, "icons", len(set.Icons))
	writeText(w, http.StatusOK, "You successfully uploaded "+set.Name)
}

func (s *Server) iconsetUIDs(w http.ResponseWriter, r *http.Request) {
	uids := s.icons.sets.Keys()
	sort.Strings(uids)
	if uids == nil {
		uids = []string{}
	}
	writeJSON(w, http.StatusOK, s.envelope("java.lang.String", uids))
}

func (s *Server) iconURLBase(r *http.Request) string {
	return s.baseURL(r) + "/Marti/api/icon/"
}

func (s *Server) iconsetURLs(w http.ResponseWriter, r *http.Request) {
	set, ok := s.icons.sets.Get(r.PathValue("uid"))
	if !ok {
		writeJSON(w, http.StatusNotFound, s.envelope("error", "Invalid request: uid: "+r.PathValue("uid")))
		return
	}
	out := []string{}
	for _, ic := range set.Icons {
		out = append(
			out,
			s.iconURLBase(
				r,
			)+url.PathEscape(
				set.UID,
			)+"/"+url.PathEscape(
				firstNonEmpty(ic.Group, "_"),
			)+"/"+url.PathEscape(
				ic.Name,
			),
		)
	}
	writeJSON(w, http.StatusOK, s.envelope("java.lang.String", out))
}

func (s *Server) findIcon(uid, group, name string) (IconRecord, bool) {
	set, ok := s.icons.sets.Get(uid)
	if !ok {
		return IconRecord{}, false
	}
	if group == "_" {
		group = ""
	}
	for _, ic := range set.Icons {
		if strings.EqualFold(ic.Name, name) && (group == "" || strings.EqualFold(ic.Group, group)) {
			return ic, true
		}
	}
	return IconRecord{}, false
}

func (s *Server) serveIcon(w http.ResponseWriter, r *http.Request, ic IconRecord) {
	f, err := s.icons.blobs.Open(ic.Hash)
	if err != nil {
		writeText(w, http.StatusNotFound, "icon missing")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", ic.Mime)
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Cache-Control", "max-age=86400")
	s.answerFile(w, r, f)
}

func (s *Server) iconGet(w http.ResponseWriter, r *http.Request) {
	ic, ok := s.findIcon(r.PathValue("uid"), r.PathValue("group"), r.PathValue("name"))
	if !ok {
		writeText(w, http.StatusNotFound, "no such icon")
		return
	}
	s.serveIcon(w, r, ic)
}

func splitIconsetPath(p string) (uid, group, name string, ok bool) {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch len(parts) {
	case 2:
		return parts[0], "", parts[1], true
	case 3:
		return parts[0], parts[1], parts[2], true
	}
	return "", "", "", false
}

func iconQueryKey(q url.Values) string {
	keys := []string{"cotType", "medevac", "groupName", "role", "color"}
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + q.Get(k) + "&")
	}
	return b.String()
}

func (s *Server) iconURL(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if p := q.Get("iconsetpath"); p != "" {
		if uid, group, name, ok := splitIconsetPath(p); ok {
			if _, found := s.findIcon(uid, group, name); found {
				writeText(
					w,
					http.StatusOK,
					s.iconURLBase(
						r,
					)+url.PathEscape(
						uid,
					)+"/"+url.PathEscape(
						firstNonEmpty(group, "_"),
					)+"/"+url.PathEscape(
						name,
					),
				)
				return
			}
		}
	}
	if q.Get("cotType") == "" && q.Get("groupName") == "" && q.Get("color") == "" && !boolParam(r, "medevac") {
		writeText(w, http.StatusBadRequest, "not enough information to construct an image url")
		return
	}
	rel := s.baseURL(r)
	if boolParam(r, "relative") {
		rel = ""
	}
	writeText(w, http.StatusOK, rel+"/Marti/api/iconimage?"+q.Encode())
}

func (s *Server) iconImage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if p := q.Get("iconsetpath"); p != "" {
		if uid, group, name, ok := splitIconsetPath(p); ok {
			if ic, found := s.findIcon(uid, group, name); found {
				s.serveIcon(w, r, ic)
				return
			}
		}
	}
	key := iconQueryKey(q)
	s.icons.mu.Lock()
	data, ok := s.icons.cache[key]
	s.icons.mu.Unlock()
	if !ok {
		var buf bytes.Buffer
		png.Encode(&buf, renderTypeIcon(q.Get("cotType"), q.Get("groupName"), q.Get("color"), boolParam(r, "medevac")))
		data = buf.Bytes()
		s.icons.mu.Lock()
		if len(s.icons.cache) > maxCachedIcons {
			s.icons.cache = map[string][]byte{}
		}
		s.icons.cache[key] = data
		s.icons.mu.Unlock()
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "max-age=86400")
	w.Write(data)
}

var teamColors = map[string]color.RGBA{
	"white":      {255, 255, 255, 255},
	"yellow":     {255, 255, 0, 255},
	"orange":     {255, 119, 0, 255},
	"magenta":    {255, 0, 255, 255},
	"red":        {255, 0, 0, 255},
	"maroon":     {127, 0, 0, 255},
	"purple":     {127, 0, 127, 255},
	"dark blue":  {0, 0, 127, 255},
	"blue":       {0, 0, 255, 255},
	"cyan":       {0, 255, 255, 255},
	"teal":       {0, 127, 127, 255},
	"green":      {0, 255, 0, 255},
	"dark green": {0, 127, 0, 255},
	"brown":      {165, 42, 42, 255},
}

// Generated type icons are square images with a filled shape and a dark outline around a center point.
const (
	typeIconSizePx   = 32
	iconOutlinePx    = 1.5
	diamondOutlinePx = 2
	circleRadiusPx   = 14
	diamondRadiusPx  = 15
)

// Half widths and half heights in pixels of the box shapes.
var iconBoxes = map[string][2]float64{
	"rect":   {14, 10},
	"square": {12, 12},
}

// Fill colors for friendly, hostile, neutral and unknown units, the same as the map's military symbols.
var (
	friendFill  = color.RGBA{128, 224, 255, 255}
	hostileFill = color.RGBA{255, 128, 128, 255}
	neutralFill = color.RGBA{170, 255, 170, 255}
	unknownFill = color.RGBA{255, 255, 128, 255}
	outlineInk  = color.RGBA{0, 0, 0, 255}
	medevacRed  = color.RGBA{220, 0, 0, 255}
)

// The medevac cross spans these pixel rows and columns, with bars between barFrom and barTo.
const (
	crossFromPx = 9
	crossToPx   = 22
	barFromPx   = 13
	barToPx     = 18
)

func renderTypeIcon(cotType, team, argb string, medevac bool) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, typeIconSizePx, typeIconSizePx))
	fill, shape := unknownFill, "circle"
	parts := strings.Split(cotType, "-")
	if len(parts) > 1 && parts[0] == "a" {
		switch parts[1] {
		case "f", "a":
			fill, shape = friendFill, "rect"
		case "h", "s", "j", "k":
			fill, shape = hostileFill, "diamond"
		case "n":
			fill, shape = neutralFill, "square"
		}
	}
	if c, ok := teamColors[strings.ToLower(team)]; ok {
		fill, shape = c, "circle"
	}
	if u, ok := parseARGB(argb); ok {
		fill = color.RGBA{uint8(u >> 16), uint8(u >> 8), uint8(u), maxChannel}
	}
	center := float64(typeIconSizePx-1) / 2
	for y := 0; y < typeIconSizePx; y++ {
		for x := 0; x < typeIconSizePx; x++ {
			inside, edge := iconPixel(shape, float64(x)-center, float64(y)-center)
			switch {
			case edge:
				img.Set(x, y, outlineInk)
			case inside:
				img.Set(x, y, fill)
			}
		}
	}
	if medevac {
		for i := crossFromPx; i <= crossToPx; i++ {
			for j := barFromPx; j <= barToPx; j++ {
				img.Set(i, j, medevacRed)
				img.Set(j, i, medevacRed)
			}
		}
	}
	return img
}

// iconPixel reports whether a pixel at an offset from the icon center is inside the shape or on its outline.
func iconPixel(shape string, dx, dy float64) (inside, edge bool) {
	ax, ay := math.Abs(dx), math.Abs(dy)
	if box, ok := iconBoxes[shape]; ok {
		inside = ax <= box[0] && ay <= box[1]
		edge = inside && (ax > box[0]-iconOutlinePx || ay > box[1]-iconOutlinePx)
		return inside, edge
	}
	if shape == "diamond" {
		d := ax + ay
		return d <= diamondRadiusPx, d > diamondRadiusPx-diamondOutlinePx
	}
	d := math.Hypot(dx, dy)
	return d <= circleRadiusPx, d > circleRadiusPx-iconOutlinePx
}

func (s *Server) iconRoutes(m, a func(string, http.HandlerFunc)) {
	a("POST /Marti/api/iconset", s.iconsetPost)
	m("GET /Marti/api/iconset/all/uid", s.iconsetUIDs)
	m("GET /Marti/api/iconseturl/{uid}", s.iconsetURLs)
	m("GET /Marti/api/icon/{uid}/{group}/{name}", s.iconGet)
	m("GET /Marti/api/iconurl", s.iconURL)
	m("GET /Marti/api/iconimage", s.iconImage)
}

// iconsetSummary is an icon set as the dashboard's marker dropper lists it.
type iconsetSummary struct {
	UID   string       `json:"uid"`
	Name  string       `json:"name"`
	Icons []IconRecord `json:"icons"`
}

// apiIconsets lists every uploaded icon set with its icons, sorted by name.
func (s *Server) apiIconsets(w http.ResponseWriter, r *http.Request) {
	out := []iconsetSummary{}
	for _, uid := range s.icons.sets.Keys() {
		if set, ok := s.icons.sets.Get(uid); ok {
			out = append(out, iconsetSummary{UID: set.UID, Name: set.Name, Icons: set.Icons})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	writeJSON(w, http.StatusOK, out)
}
