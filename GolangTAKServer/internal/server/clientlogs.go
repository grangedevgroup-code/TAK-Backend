package server

import (
	"bytes"
	"encoding/base64"
	"errors"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/textcut"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

const (
	maxClientLogs     = 5000
	maxMailedLogBytes = 64 << 10
)

type ClientLog struct {
	ID           int64     `json:"id"`
	UID          string    `json:"uid"`
	Callsign     string    `json:"callsign"`
	Platform     string    `json:"platform"`
	MajorVersion string    `json:"majorVersion"`
	MinorVersion string    `json:"minorVersion"`
	Filename     string    `json:"filename"`
	Hash         string    `json:"hash"`
	Size         int64     `json:"size"`
	User         string    `json:"user,omitempty"`
	Time         time.Time `json:"time"`
}

type clientLogStore struct {
	*store.Collection[ClientLog]
	blobs *store.Blobs
}

func openClientLogs(dataDir string) (*clientLogStore, error) {
	c, err := store.Open[ClientLog](filepath.Join(dataDir, "db", "client-logs.jsonl"), true)
	if err != nil {
		return nil, err
	}
	b, err := store.OpenBlobs(filepath.Join(dataDir, "client-logs"))
	if err != nil {
		c.Close()
		return nil, err
	}
	return &clientLogStore{Collection: c, blobs: b}, nil
}

// add stores a log under the next free number.
func (c *clientLogStore) add(l *ClientLog) error {
	numbering.Lock()
	defer numbering.Unlock()
	l.ID = nextID(c.Collection)
	return c.Put(strconv.FormatInt(l.ID, 10), *l)
}

func (c *clientLogStore) remove(l ClientLog) error {
	if err := c.Delete(strconv.FormatInt(l.ID, 10)); err != nil {
		return err
	}
	for _, other := range c.All() {
		if other.Hash == l.Hash {
			return nil
		}
	}
	c.blobs.Delete(l.Hash)
	return nil
}

// maxLogBytes is how much one upload may unpack to.
const maxLogBytes = 64 << 20

// freeLogName gives the name itself, or one with a number before its extension when the upload already has that name.
func freeLogName(name string, taken map[string][]byte) string {
	ext := path.Ext(name)
	free := name
	for n := 2; ; n++ {
		if _, ok := taken[free]; !ok {
			return free
		}
		free = strings.TrimSuffix(name, ext) + "-" + strconv.Itoa(n) + ext
	}
}

// unpackClientLogs returns the logs of an upload, which is an archive or a single text, also in base64.
func unpackClientLogs(body []byte, used *requestMemory) (map[string][]byte, error) {
	raw := bytes.TrimSpace(body)
	data := raw
	if dec, err := base64.StdEncoding.DecodeString(string(raw)); err == nil && len(dec) > 0 {
		data = dec
	} else if dec, err := base64.URLEncoding.DecodeString(string(raw)); err == nil && len(dec) > 0 {
		data = dec
	}
	out := map[string][]byte{}
	room := int64(maxLogBytes)
	zr, err := used.openArchive(bytes.NewReader(data), int64(len(data)))
	if errors.Is(err, memory.ErrShort) {
		return nil, err
	}
	if err == nil {
		for _, f := range zr.File {
			if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "MANIFEST/") || f.UncompressedSize64 > uint64(room) {
				continue
			}
			size := int64(f.UncompressedSize64)
			if err := used.findMore(size * binaryCopies); err != nil {
				return nil, err
			}
			rc, err := f.Open()
			if err != nil {
				continue
			}
			b, err := io.ReadAll(io.LimitReader(rc, size))
			rc.Close()
			if err == nil {
				out[freeLogName(path.Base(f.Name), out)] = b
				room -= int64(len(b))
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	if len(data) > 0 {
		out["log-"+time.Now().UTC().Format("2006-01-02_15-04-05")+".txt"] = data
	}
	return out, nil
}

func (s *Server) clientLogPost(w http.ResponseWriter, r *http.Request) {
	binaryBody(r)
	body, err := io.ReadAll(io.LimitReader(r.Body, s.uploadLimit()))
	if err != nil {
		writeText(w, http.StatusBadRequest, "could not read the log upload")
		return
	}
	r.ParseForm()
	q := r.Form
	if q.Get("uid") == "" {
		writeText(w, http.StatusBadRequest, "uid is required")
		return
	}
	files, err := unpackClientLogs(body, requestMemoryOf(r.Context()))
	if err != nil {
		writeText(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if len(files) == 0 {
		writeText(w, http.StatusBadRequest, "the upload contained no logs")
		return
	}
	user := ""
	if id := identityOf(r); id != nil && !id.Anon {
		user = id.Name
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		hash, err := s.clientLogs.blobs.PutBytes(files[name])
		if err != nil {
			writeText(w, http.StatusInternalServerError, err.Error())
			return
		}
		l := ClientLog{
			UID:      q.Get("uid"),
			Callsign: q.Get("callsign"),
			Platform: q.Get("platform"),
			MajorVersion: q.Get(
				"majorVersion",
			),
			MinorVersion: q.Get("minorVersion"),
			Filename:     safeFileName(name),
			Hash:         hash,
			Size:         int64(len(files[name])),
			User:         user,
			Time:         time.Now().UTC(),
		}
		if err := s.clientLogs.add(&l); err != nil {
			writeText(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.alertClientLog(l, files[name])
	}
	s.trimClientLogs()
	s.log.Info("client logs received", "uid", q.Get("uid"), "callsign", q.Get("callsign"), "files", len(names))
	w.WriteHeader(http.StatusOK)
}

func (s *Server) alertClientLog(l ClientLog, data []byte) {
	ec := s.Config().Email
	if !ec.Enabled || !ec.LogAlertsEnabled || len(ec.LogAlertsTo) == 0 {
		return
	}
	if len(ec.LogAlertsExtensions) > 0 && !slices.ContainsFunc(ec.LogAlertsExtensions, func(ext string) bool {
		return strings.HasSuffix(strings.ToLower(l.Filename), strings.ToLower("."+strings.TrimPrefix(ext, ".")))
	}) {
		return
	}
	subject := firstNonEmpty(ec.LogAlertsSubject, s.Config().Name+": log from "+firstNonEmpty(l.Callsign, l.UID))
	text := string(data)
	if len(text) > maxMailedLogBytes {
		text = textcut.Bytes(text, maxMailedLogBytes) + "\n..."
	}
	body := "Device: " + l.Callsign + " (" + l.UID + ")\n" +
		"Platform: " + l.Platform + " " + l.MajorVersion + " " + l.MinorVersion + "\n" +
		"File: " + l.Filename + "\n\n" + text
	go func() {
		for _, to := range ec.LogAlertsTo {
			if err := s.sendMail(to, subject, body); err != nil {
				s.log.Warn("log alert email failed", "to", to, "err", err)
			}
		}
	}()
}

func (s *Server) trimClientLogs() {
	all := s.clientLogs.All()
	if len(all) <= maxClientLogs {
		return
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	for _, l := range all[:len(all)-maxClientLogs] {
		if err := s.clientLogs.remove(l); err != nil {
			s.log.Error("an old client log could not be removed", "id", l.ID, "err", err)
			return
		}
	}
}

func (s *Server) selectClientLogs(r *http.Request) []ClientLog {
	q := r.URL.Query()
	ids := splitList(firstNonEmpty(q.Get("id"), r.PathValue("id")))
	all := s.clientLogs.All()
	sort.Slice(all, func(i, j int) bool { return all[i].ID > all[j].ID })
	var out []ClientLog
	for _, l := range all {
		if len(ids) > 0 && !slices.Contains(ids, "ALL") && !slices.Contains(ids, strconv.FormatInt(l.ID, 10)) {
			continue
		}
		if v := q.Get("uid"); v != "" && l.UID != v {
			continue
		}
		if v := q.Get("callsign"); v != "" && !strings.EqualFold(l.Callsign, v) {
			continue
		}
		if v := q.Get("platform"); v != "" && !strings.EqualFold(l.Platform, v) {
			continue
		}
		out = append(out, l)
	}
	return out
}

func (s *Server) clientLogGet(w http.ResponseWriter, r *http.Request) {
	list := s.selectClientLogs(r)
	ids := firstNonEmpty(r.URL.Query().Get("id"), r.PathValue("id"))
	if ids == "" {
		if list == nil {
			list = []ClientLog{}
		}
		writeJSON(w, http.StatusOK, list)
		return
	}
	if len(list) == 0 {
		writeText(w, http.StatusNotFound, "no such log")
		return
	}
	if len(list) == 1 && ids != "ALL" {
		f, err := s.clientLogs.blobs.Open(list[0].Hash)
		if err != nil {
			writeText(w, http.StatusNotFound, "log content missing")
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+list[0].Filename+`"`)
		s.answerFile(w, r, f)
		return
	}
	var entries []zipEntry
	for _, l := range list {
		name := strconv.FormatInt(l.ID, 10) + "_" + safeFileName(firstNonEmpty(l.Callsign, l.UID)) + "_" + l.Filename
		if entry, ok := storedEntry(name, s.clientLogs.blobs, l.Hash); ok {
			entries = append(entries, entry)
		}
	}
	s.answerZip(w, r, "logs_"+time.Now().UTC().Format("2006-01-02_15-04-05")+".zip", entries)
}

func (s *Server) clientLogDelete(w http.ResponseWriter, r *http.Request) {
	list := s.selectClientLogs(r)
	if firstNonEmpty(r.URL.Query().Get("id"), r.PathValue("id")) == "" {
		writeText(w, http.StatusBadRequest, "id is required")
		return
	}
	for _, l := range list {
		if s.saveFailed(w, "client log list", s.clientLogs.remove(l)) {
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"deleted": len(list)})
}
