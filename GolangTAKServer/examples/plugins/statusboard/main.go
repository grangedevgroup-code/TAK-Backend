package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/pkg/plugin"
)

const maxBodyBytes = 4096

type device struct {
	UID      string    `json:"uid"`
	Callsign string    `json:"callsign"`
	Team     string    `json:"team"`
	Lat      float64   `json:"lat"`
	Lon      float64   `json:"lon"`
	Last     time.Time `json:"last"`
	Stale    bool      `json:"stale"`
}

//go:embed page.html
var pageHTML string

var page = template.Must(template.New("p").Parse(pageHTML))

func main() {
	p, err := plugin.Load()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	staleAfter := time.Duration(p.SettingInt("staleMinutes", 5)) * time.Minute

	var mu sync.Mutex
	devices := map[string]*device{}
	go p.Events(ctx, false, func(e plugin.Event) {
		if !e.IsDevice() || e.Callsign == "" {
			return
		}
		mu.Lock()
		devices[e.UID] = &device{
			UID:      e.UID,
			Callsign: e.Callsign,
			Team:     e.Team,
			Lat:      e.Lat,
			Lon:      e.Lon,
			Last:     time.Now(),
		}
		mu.Unlock()
	})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		u, _ := plugin.UserOf(r)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		page.Execute(
			w,
			map[string]any{
				"Title":     p.Setting("title", "Status board"),
				"User":      u.Name,
				"Broadcast": p.SettingBool("allowBroadcast", true),
			},
		)
	})
	mux.HandleFunc("GET /devices", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		list := make([]device, 0, len(devices))
		for _, d := range devices {
			c := *d
			c.Stale = time.Since(c.Last) > staleAfter
			list = append(list, c)
		}
		mu.Unlock()
		sort.Slice(
			list,
			func(i, j int) bool { return strings.ToLower(list[i].Callsign) < strings.ToLower(list[j].Callsign) },
		)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(list)
	})
	mux.HandleFunc("POST /broadcast", func(w http.ResponseWriter, r *http.Request) {
		u, ok := plugin.UserOf(r)
		if !ok || !p.SettingBool("allowBroadcast", true) {
			http.Error(w, "not allowed", http.StatusForbidden)
			return
		}
		var body struct {
			Message string `json:"message"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body) != nil ||
			strings.TrimSpace(body.Message) == "" {
			http.Error(w, "message required", http.StatusBadRequest)
			return
		}
		if err := p.Chat(r.Context(), "", u.Name+": "+body.Message); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	p.Log.Printf("status board at %s", p.PagePath(""))
	if err := p.Serve(ctx, mux); err != nil {
		log.Fatal(err)
	}
}
