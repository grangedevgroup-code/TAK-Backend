package server

import (
	"crypto/tls"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/websocket"
)

func TestClusterCodesAreChecked(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	runCalls(t, s, admin, []apiCall{{"GET", "/api/cluster", "", 200, `"enabled":false`}, {"POST", "/api/cluster/invite", "", 200, clusterCodePrefix}})
	own, err := s.ClusterInvite()
	if err != nil {
		t.Fatal(err)
	}
	code := func(text string) string {
		return `{"code":"` + clusterCodePrefix + base64.RawURLEncoding.EncodeToString([]byte(text)) + `"}`
	}
	const join = "/api/cluster/join"
	runCalls(t, s, admin, []apiCall{
		{"POST", join, "{", 400, "error"},
		{"POST", join, `{"code":"hello"}`, 400, "not a cluster code"},
		{"POST", join, `{"code":"` + clusterCodePrefix + `*"}`, 400, "damaged"},
		{"POST", join, code("{}"), 400, "damaged"},
		{"POST", join, `{"code":"` + own + `"}`, 400, "created on this server"},
		{"POST", join, code(`{"url":"https://a:1","secret":"s","ca":"x","caKey":"y"}`), 400, "certificate authority is not valid"},
	})
	other, err := newTestServer(t, nil).ClusterInvite()
	if err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{{"POST", join, `{"code":"` + other + `"}`, 200, `"restarting":true`}})
	if len(s.Config().Cluster.Dial) != 1 {
		t.Errorf("after joining, the settings are %+v", s.Config().Cluster)
	}
}

func TestTwoNodesKeepOneLink(t *testing.T) {
	a := newTestServer(t, nil)
	code, err := a.ClusterInvite()
	if err != nil {
		t.Fatal(err)
	}
	b := joinedNode(t, code)
	waitCluster(t, "both nodes in sync", func() bool { return syncedLinks(a) == 1 && syncedLinks(b) == 1 })
	const nobody = "https://127.0.0.1:1"
	if _, err := a.UpdateConfig(func(c *Config) error { c.Cluster.Dial = []string{b.nodeURL(), nobody}; return nil }); err != nil {
		t.Fatal(err)
	}
	a.clusterDialAll()
	a.clusterDialAll()
	waitCluster(t, "the unreachable node's error", func() bool {
		nodes := a.ClusterStatus()["nodes"].([]ClusterNodeStatus)
		return slices.ContainsFunc(nodes, func(n ClusterNodeStatus) bool { return n.URL == nobody && strings.Contains(n.Error, "refused") })
	})
	waitCluster(t, "one link in sync on each node", func() bool { return syncedLinks(a) == 1 && syncedLinks(b) == 1 })
	addMember(t, b, "medic", "Blue")
	c := signedInDevice(t, b, "medic", "M-1", "Medic")
	waitCluster(t, "the device on the other node", func() bool { return a.clusterHas(c.UID()) && a.clusterHasDest(cot.Dest{Callsign: "MEDIC"}) })
	if a.clusterHas("nobody") || a.clusterHasDest(cot.Dest{Callsign: "nobody"}) {
		t.Error("the other node has a device nobody connected")
	}
	runCalls(t, a, adminHeaders(t, a), []apiCall{{"POST", "/api/cluster/leave", "", 200, "ok"}, {"GET", "/api/cluster", "", 200, `"enabled":false`}})
	waitCluster(t, "the links to end", func() bool { return syncedLinks(a) == 0 && syncedLinks(b) == 0 })
	if a.clusterHas(c.UID()) {
		t.Error("a node that left still sees the others' devices")
	}
}

// A network drops a connection without a word when a node gets a new address or a router forgets it.
func TestANodeThatWentSilentMayComeBack(t *testing.T) {
	s := newTestServer(t, nil)
	if _, err := s.ClusterInvite(); err != nil {
		t.Fatal(err)
	}
	s.cluster.silence = time.Second
	signOn := func() *websocket.Conn {
		conn, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(plainURL(s, "/api/cluster/ws"), "http"),
			&websocket.DialOptions{Header: http.Header{"Authorization": {"Cluster " + s.Config().Cluster.Secret}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		if err := conn.WriteText(`{"t":"hello","node":"far","name":"far"}`); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	isListed := func() bool { return len(s.ClusterStatus()["nodes"].([]ClusterNodeStatus)) == 1 }
	alive := signOn()
	waitCluster(t, "the node in the list", isListed)
	for range 8 {
		time.Sleep(s.cluster.silence / 4)
		if err := alive.Ping(nil); err != nil {
			t.Fatalf("a node that says something was let go: %v", err)
		}
	}
	if !isListed() {
		t.Fatal("a node that says something left the list")
	}
	waitCluster(t, "the silent node to leave the list", func() bool { return !isListed() })
	signOn()
	waitCluster(t, "the node back in the list", isListed)
}

func TestFilesFromOtherNodesAreChecked(t *testing.T) {
	s := newTestServer(t, nil)
	if _, err := s.ClusterInvite(); err != nil {
		t.Fatal(err)
	}
	wanted, missing := strings.Repeat("a", 64), strings.Repeat("b", 64)
	other := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.clusterAuthorized(r) || strings.HasSuffix(r.URL.Path, missing) {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("something else"))
	}))
	other.TLS = &tls.Config{Certificates: []tls.Certificate{*s.pki.ServerCert()}}
	other.StartTLS()
	t.Cleanup(other.Close)
	for _, c := range []struct{ name, base, hash, want string }{
		{"a file with other content", other.URL, wanted, "does not match its hash"},
		{"a file the node lacks", other.URL, missing, "404"},
		{"a node that is gone", "https://127.0.0.1:1", wanted, "refused"},
		{"a broken address", "https://[", wanted, "parse"},
	} {
		if err := s.clusterDownload(c.base, c.hash); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	secret := map[string]string{"Authorization": "Cluster " + s.Config().Cluster.Secret}
	runCalls(t, s, secret, []apiCall{{"GET", "/api/cluster/blob/" + missing, "", 404, ""}, {"GET", "/api/cluster/ws", "", 426, "websocket"}})
	runCalls(t, s, nil, []apiCall{{"GET", "/api/cluster/ws", "", 403, "forbidden"}})
	quiet := newTestServer(t, nil)
	runCalls(t, quiet, secret, []apiCall{{"GET", "/api/cluster/ws", "", 403, "forbidden"}})
	quiet.copyMissingFiles()
}

func TestChangesFromOtherNodes(t *testing.T) {
	s := newTestServer(t, nil)
	if _, err := s.ClusterInvite(); err != nil {
		t.Fatal(err)
	}
	s.dir.EnsureGroup("Blue", "", false)
	newer := time.Now().Add(time.Hour).UnixNano()
	apply := func(coll, key, value string, deleted bool) {
		s.clusterApply(clusterMsg{T: "kv", C: coll, K: key, V: []byte(value), D: deleted, TS: newer})
	}
	apply("nothing", "x", "{}", false)
	apply("groups", "Broken", "{", false)
	if _, saved := s.cluster.versions.Get(vkey("groups", "Broken")); saved {
		t.Error("a change that could not be read counts as applied")
	}
	bit := s.dir.Mask([]string{"Blue"})
	apply("groups", "Blue", "", true)
	if s.dir.Mask([]string{"Blue"}).Intersects(bit) {
		t.Error("a group deleted on another node is still used here")
	}
	s.dir.EnsureGroup("Green", "", false)
	if s.dir.Mask([]string{"Green"}).Intersects(bit) {
		t.Error("a new group took over the access of the deleted one")
	}

	old := time.Now().Add(-2 * clusterTombstoneAge).UnixNano()
	s.cluster.versions.Put(vkey("users", "gone"), clusterVersion{TS: old, Del: true})
	s.clusterStamp()
	if _, kept := s.cluster.versions.Get(vkey("users", "gone")); kept {
		t.Error("an old deletion was kept")
	}

	slow := &clusterLink{node: "slow", name: "slow", out: memory.NewQueue[*memory.Packet](memory.Waiting, 0), done: make(chan struct{})}
	s.cluster.mu.Lock()
	s.cluster.links["slow"] = slow
	s.cluster.mu.Unlock()
	s.clusterBroadcast(clusterMsg{T: "here"}, slow)
	select {
	case <-slow.done:
		t.Error("a link was closed by its own message")
	default:
	}
	s.clusterBroadcast(clusterMsg{T: "here"}, nil)
	if slow.send(clusterMsg{T: "here"}) {
		t.Error("a link that is too slow was kept")
	}
	s.cluster.mu.Lock()
	delete(s.cluster.links, "slow")
	s.cluster.mu.Unlock()
}
