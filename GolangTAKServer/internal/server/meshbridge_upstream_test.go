package server

import (
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/meshtastic"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/mqtt"
)

const (
	ridgeNode  = 0x0a0b0c0d
	viperNode  = 0x0a0b0c0e
	radioGroup = "Radios"
	meshSecret = "open-sesame"
)

// startUpstream runs an MQTT broker the bridge can sign in to and passes on what the bridge publishes.
func startUpstream(t *testing.T, port int, published chan<- mqtt.Message) (*mqtt.Broker, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	b := &mqtt.Broker{
		Auth: func(_, user, pass string, _ net.Addr) (func() bool, bool) {
			return nil, user == "gate" && pass == meshSecret
		},
		OnPublish: func(m mqtt.Message) { published <- m },
	}
	go b.Serve(ln)
	stop := sync.OnceFunc(func() {
		ln.Close()
		b.Close()
	})
	t.Cleanup(stop)
	return b, stop
}

// tlsDevice connects a device with a user's certificate and reports its position.
func tlsDevice(t *testing.T, s *Server, user, uid, callsign string) *testClient {
	t.Helper()
	pair, _ := clientPair(t, s, user)
	c, err := dialTLS(t, s, pair)
	if err != nil {
		t.Fatal(err)
	}
	c.send(saXML(uid, callsign, 1, 1))
	waitFor(t, callsign+" to connect", 5*time.Second, func() bool { return s.hub.ByUID(uid) != nil })
	return c
}

func meshPacket(from, to, id uint32, d *meshtastic.Data, channel string, hash uint32) *meshtastic.Envelope {
	enc, _ := meshtastic.Crypt(meshtastic.DefaultKey, id, from, d.Marshal())
	return &meshtastic.Envelope{
		Packet:    &meshtastic.Packet{From: from, To: to, ID: id, Channel: hash, Encrypted: enc},
		ChannelID: channel,
		GatewayID: "!1",
	}
}

func TestMeshUpstreamBrokerIsJoinedAndRejoined(t *testing.T) {
	port := freePort(t)
	s := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{
			Enabled: true, Root: "msh/US", Group: radioGroup, Downlink: true, IntervalSec: 10,
			Upstream: "mqtt://gate:" + meshSecret + "@127.0.0.1:" + strconv.Itoa(port),
			Channels: []MeshtasticChannel{{Name: "Open", Key: "none"}, {Name: "LongFast", Key: "AQ=="}},
		}
	})
	state := func(want string) func() bool { return func() bool { return s.meshStatus().UpstreamState == want } }
	waitFor(t, "the bridge to notice that the broker is off", 5*time.Second, state("waiting"))
	sent := make(chan mqtt.Message, 64)
	up, stop := startUpstream(t, port, sent)
	waitFor(t, "the upstream broker", 10*time.Second, state("connected"))
	if st := s.meshStatus(); strings.Contains(st.Upstream, meshSecret) || st.UpstreamError != "" {
		t.Errorf("the status is %+v", st)
	}
	waitFor(t, "a position from upstream", 5*time.Second, func() bool {
		up.Publish("msh/US/2/json/LongFast/!1", []byte(`{"from":7,"type":"position","payload":{"latitude_i":475000000,"longitude_i":-1225000000}}`))
		return s.hub.CachedEvent("MESHTASTIC-!00000007", anyMessage) != nil
	})
	s.mesh.announce()
	select {
	case m := <-sent:
		env, err := meshtastic.ParseEnvelope(m.Payload)
		if err != nil || env.ChannelID != "Open" || env.Packet.Decoded == nil {
			t.Errorf("an open channel got %+v %v", env, err)
		}
	case <-time.After(5 * time.Second):
		t.Error("nothing went to the upstream broker")
	}
	stop()
	waitFor(t, "the bridge to notice the lost broker", 10*time.Second, func() bool { return s.meshStatus().UpstreamState != "connected" })
	startUpstream(t, port, sent)
	waitFor(t, "the bridge to come back", 10*time.Second, state("connected"))
}

func TestMeshPacketsBecomeContactsAndChats(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{Enabled: true, Root: "msh/US", Group: radioGroup, Channels: []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}}}
	})
	addMember(t, s, "blair", radioGroup)
	addMember(t, s, "casey", radioGroup)
	blair, casey := tlsDevice(t, s, "blair", "ANDROID-BLAIR", "BLAIR"), tlsDevice(t, s, "casey", "ANDROID-CASEY", "CASEY")

	hash := meshtastic.ChannelHash("LongFast", meshtastic.DefaultKey)
	id := uint32(100)
	say := func(from, to uint32, d *meshtastic.Data) {
		id++
		s.mesh.handlePacket(meshPacket(from, to, id, d, "LongFast", hash).Packet, "LongFast")
	}
	tak := func(p *meshtastic.TAKPacket) *meshtastic.Data {
		return &meshtastic.Data{Portnum: meshtastic.PortATAK, Payload: p.Marshal()}
	}
	degrees := func(d float64) int32 { return int32(d * meshtastic.PositionUnitsPerDegree) }
	viper := meshtastic.TAKPacket{
		Callsign: "Viper", DeviceCallsign: "ANDROID-77", Team: meshtastic.TeamNumber("Red"), Role: meshtastic.RoleNumber("Medic"), Battery: 150,
		PLI: &meshtastic.PLI{LatI: degrees(45.5), LonI: degrees(-122.5), Altitude: 30, Speed: 4, Course: 90},
	}
	say(viperNode, meshtastic.Broadcast, tak(&viper))
	say(viperNode, meshtastic.Broadcast, tak(&meshtastic.TAKPacket{Chat: &meshtastic.GeoChat{Message: "only for blair", To: "ANDROID-BLAIR", ToCallsign: "BLAIR"}}))
	say(viperNode, meshtastic.Broadcast, tak(&meshtastic.TAKPacket{Chat: &meshtastic.GeoChat{Message: "also blair", To: "ANDROID-BLAIR"}}))
	say(viperNode, ridgeNode, tak(&meshtastic.TAKPacket{Chat: &meshtastic.GeoChat{Message: "radio to radio"}}))
	say(viperNode, meshtastic.Broadcast, tak(&meshtastic.TAKPacket{Chat: &meshtastic.GeoChat{Message: "bad address", To: "a b"}}))
	say(viperNode, meshtastic.Broadcast, tak(&meshtastic.TAKPacket{Compressed: true, Callsign: "squeezed", Chat: &meshtastic.GeoChat{Message: "squeezed"}}))
	say(viperNode, ridgeNode, &meshtastic.Data{Portnum: meshtastic.PortText, Payload: []byte("private text")})
	say(viperNode, meshtastic.Broadcast, tak(&meshtastic.TAKPacket{Chat: &meshtastic.GeoChat{Message: "for all", To: allChatRooms}}))
	isChat := func(e *cot.Event) bool { return e.IsChat() }
	for _, want := range []string{"only for blair", "also blair", "for all"} {
		if got := blair.expect(isChat, want).Remarks(); got != want {
			t.Errorf("blair got %q instead of %q", got, want)
		}
	}
	if got := casey.expect(isChat, "the public chat").Remarks(); got != "for all" {
		t.Errorf("casey got %q", got)
	}
	contact := s.hub.CachedEvent("ANDROID-77", anyMessage)
	if contact == nil || contact.Event.Callsign() != "Viper" || contact.Event.D("status").Attr("battery") != "100" || contact.Event.Point.Lat != 45.5 {
		t.Fatalf("the contact is %+v", contact)
	}
	if team, role := contact.Event.Team(); team != "Red" || role != "Medic" {
		t.Errorf("the contact is a %s %s", team, role)
	}

	say(ridgeNode, meshtastic.Broadcast, &meshtastic.Data{Portnum: meshtastic.PortTelemetry, Payload: []byte{0x12, 0x02, 0x08, 0x5a}})
	away := meshtastic.Position{LatI: degrees(100), LonI: degrees(10)}
	say(ridgeNode, meshtastic.Broadcast, &meshtastic.Data{Portnum: meshtastic.PortPosition, Payload: away.Marshal()})
	say(ridgeNode, meshtastic.Broadcast, tak(&meshtastic.TAKPacket{PLI: &meshtastic.PLI{LatI: degrees(100), LonI: degrees(10)}}))
	say(ridgeNode, meshtastic.Broadcast, &meshtastic.Data{Portnum: meshtastic.PortATAK, Payload: []byte{0xff}})
	nodes := s.meshStatus().Nodes
	if len(nodes) != 2 || nodes[0].Battery != 90 || nodes[0].Lat != 0 {
		t.Errorf("the nodes are %+v", nodes)
	}

	before := s.meshStatus()
	text := &meshtastic.Data{Portnum: meshtastic.PortText, Payload: []byte("other name")}
	s.mesh.handlePacket(meshPacket(ridgeNode, meshtastic.Broadcast, 1, text, "Renamed", hash).Packet, "Renamed")
	s.mesh.handlePacket(meshPacket(ridgeNode, meshtastic.Broadcast, 2, text, "Renamed", hash+1).Packet, "Renamed")
	s.mesh.handlePacket(meshPacket(ridgeNode, meshtastic.Broadcast, 3, &meshtastic.Data{Portnum: 999, Payload: []byte("x")}, "LongFast", hash).Packet, "LongFast")
	for _, ignored := range []*meshtastic.Packet{nil, {From: 0}, {From: s.mesh.cfg.NodeNum}, {From: ridgeNode, ID: 4}} {
		s.mesh.handlePacket(ignored, "LongFast")
	}
	if st := s.meshStatus(); st.PacketsIn != before.PacketsIn+1 || st.Undecryptable != before.Undecryptable+2 {
		t.Errorf("%+v became %+v", before, st)
	}
}

func TestMeshBridgeReportsWhatStopsIt(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	s := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{Enabled: true, Root: "msh/US", BrokerPort: busy.Addr().(*net.TCPAddr).Port, Channels: []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}}}
	})
	if st := s.meshStatus(); st.BrokerError == "" {
		t.Errorf("a busy port is not reported in %+v", st)
	}
	bad := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{Enabled: true, Root: "msh/US", Channels: []MeshtasticChannel{{Name: "LongFast", Key: "!!"}}}
	})
	if bad.mesh != nil {
		t.Error("the bridge started with an unreadable key")
	}
}
