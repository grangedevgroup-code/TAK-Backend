package server

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/meshtastic"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/mqtt"
)

func meshPublish(t *testing.T, c *mqtt.Client, from, id uint32, port uint32, payload []byte) {
	t.Helper()
	d := &meshtastic.Data{Portnum: port, Payload: payload}
	enc, err := meshtastic.Crypt(meshtastic.DefaultKey, id, from, d.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	env := &meshtastic.Envelope{
		Packet: &meshtastic.Packet{
			From:      from,
			To:        meshtastic.Broadcast,
			ID:        id,
			Channel:   8,
			HopLimit:  3,
			Encrypted: enc,
		},
		ChannelID: "LongFast",
		GatewayID: meshtastic.NodeID(from),
	}
	if err := c.Publish("msh/US/2/e/LongFast/"+meshtastic.NodeID(from), env.Marshal()); err != nil {
		t.Fatal(err)
	}
}

func TestMeshtasticBridge(t *testing.T) {
	port := freePort(t)
	s := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{
			Enabled:         true,
			BrokerPort:      port,
			BrokerAnonymous: true,
			Root:            "msh/US",
			Downlink:        true,
			IntervalSec:     10,
			Channels:        []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}},
		}
	})
	gw, err := mqtt.Dial(
		context.Background(),
		"mqtt://127.0.0.1:"+strconv.Itoa(port),
		mqtt.ClientOptions{ClientID: "!0a0b0c0d"},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	if err := gw.Subscribe("msh/US/2/e/LongFast/+"); err != nil {
		t.Fatal(err)
	}
	tak := dialTCP(t, s)
	const node = 0x0a0b0c0d
	user := meshtastic.User{ID: meshtastic.NodeID(node), LongName: "Ridge Relay", ShortName: "RR"}
	meshPublish(t, gw, node, 1001, meshtastic.PortNodeInfo, user.Marshal())
	pos := meshtastic.Position{LatI: 389000000, LonI: -770100000, Altitude: 120, GroundSpeed: 2, GroundTrack: 9000000}
	meshPublish(t, gw, node, 1002, meshtastic.PortPosition, pos.Marshal())
	meshPublish(t, gw, node, 1002, meshtastic.PortPosition, pos.Marshal())
	e := tak.expect(uidIs("MESHTASTIC-!0a0b0c0d"), "mesh node position")
	if e.Callsign() != "Ridge Relay" || e.Point.Lat < 38.89 || e.Point.Lat > 38.91 || e.Point.Hae != 120 {
		t.Fatalf("mesh SA %s", e)
	}
	meshPublish(t, gw, node, 1003, meshtastic.PortText, []byte("hello from mesh"))
	chat := tak.expect(func(e *cot.Event) bool { return e.IsChat() }, "mesh chat")
	if chat.Remarks() != "hello from mesh" || !strings.Contains(chat.String(), `senderCallsign="Ridge Relay"`) {
		t.Fatalf("chat %s", chat)
	}

	private := `<marti><dest callsign="OTHER"/></marti></detail>`
	tak.send(strings.Replace(saXML("ANDROID-private", "PRIVATE", 38.92, -77.03), "</detail>", private, 1))
	tak.send(cot.Chat("ANDROID-tak1", "TAK-ONE", "All Chat Rooms", "All Chat Rooms", "for one person", []cot.Dest{{Callsign: "OTHER"}}).String())
	tak.send(saXML("ANDROID-tak1", "TAK-ONE", 38.91, -77.02))
	tak.send(cot.Chat("ANDROID-tak1", "TAK-ONE", "All Chat Rooms", "All Chat Rooms", "copy, from TAK", nil).String())
	gotPLI, gotText := false, false
	deadline := time.After(10 * time.Second)
	for !(gotPLI && gotText) {
		select {
		case m := <-gw.Messages():
			env, err := meshtastic.ParseEnvelope(m.Payload)
			if err != nil {
				t.Fatalf("downlink envelope: %v", err)
			}
			if env.ChannelID != "LongFast" || env.Packet.Channel != 8 || env.Packet.To != meshtastic.Broadcast ||
				!strings.HasSuffix(m.Topic, env.GatewayID) {
				t.Fatalf("downlink envelope %+v %+v", env, env.Packet)
			}
			plain, _ := meshtastic.Crypt(meshtastic.DefaultKey, env.Packet.ID, env.Packet.From, env.Packet.Encrypted)
			d, err := meshtastic.ParseData(plain)
			if err != nil {
				t.Fatalf("downlink data: %v", err)
			}
			switch d.Portnum {
			case meshtastic.PortATAK:
				tp, err := meshtastic.ParseTAK(d.Payload)
				if err != nil || tp.PLI == nil {
					t.Fatalf("TAK packet %+v %v", tp, err)
				}
				if tp.Callsign != "TAK-ONE" || tp.DeviceCallsign != "ANDROID-tak1" || tp.Battery != 90 ||
					meshtastic.TeamName(tp.Team) != "Cyan" {
					t.Fatalf("TAK packet %+v", tp)
				}
				gotPLI = true
			case meshtastic.PortText:
				if string(d.Payload) != "TAK-ONE: copy, from TAK" {
					t.Fatalf("text %q", d.Payload)
				}
				gotText = true
			}
		case <-deadline:
			t.Fatalf("downlink incomplete: position %v text %v", gotPLI, gotText)
		}
	}
	tak.expectNone(func(e *cot.Event) bool {
		return e.Remarks() == "copy, from TAK" && strings.Contains(e.UID, "MESHTASTIC")
	}, "chat echoed back from the mesh", 500*time.Millisecond)

	for _, c := range s.hub.Clients() {
		if c.Kind == KindMeshtastic && (!c.Relay || !c.Internal()) {
			t.Fatal("the Meshtastic bridge must be a built-in relay client")
		}
	}
	if owner := s.hub.ByUID("MESHTASTIC-!0a0b0c0d"); owner == nil || owner.Kind != KindMeshtastic || !owner.Relay {
		t.Fatalf("mesh node uid must route through the bridge, got %v", owner)
	}
	st := s.meshStatus()
	if !st.Enabled || st.BrokerClients != 1 || st.PacketsIn != 3 || st.PacketsOut < 2 || len(st.Nodes) != 1 ||
		st.Nodes[0].Name != "Ridge Relay" {
		t.Fatalf("status %+v", st)
	}

	other, _ := meshtastic.ParseKey("Ag==")
	d := &meshtastic.Data{Portnum: meshtastic.PortText, Payload: []byte("secret channel")}
	enc, _ := meshtastic.Crypt(other, 5000, node, d.Marshal())
	env := &meshtastic.Envelope{
		Packet:    &meshtastic.Packet{From: node, To: meshtastic.Broadcast, ID: 5000, Channel: 99, Encrypted: enc},
		ChannelID: "Private",
		GatewayID: "!0a0b0c0d",
	}
	gw.Publish("msh/US/2/e/Private/!0a0b0c0d", env.Marshal())
	tak.expectNone(
		func(e *cot.Event) bool { return e.Remarks() == "secret channel" },
		"message from an unknown channel key",
		700*time.Millisecond,
	)
	if s.meshStatus().Undecryptable == 0 {
		t.Fatal("undecryptable packet not counted")
	}
}

func TestMeshtasticBrokerRequiresAccount(t *testing.T) {
	port := freePort(t)
	s := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{
			Enabled:    true,
			BrokerPort: port,
			Root:       "msh/US",
			Channels:   []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}},
		}
	})
	if _, err := s.dir.AddUser("meshnode", "mesh-password", false, nil); err != nil {
		t.Fatal(err)
	}
	url := "mqtt://127.0.0.1:" + strconv.Itoa(port)
	if _, err := mqtt.Dial(context.Background(), url, mqtt.ClientOptions{ClientID: "x"}); err == nil {
		t.Fatal("anonymous MQTT client accepted")
	}
	c, err := mqtt.Dial(
		context.Background(),
		url,
		mqtt.ClientOptions{ClientID: "y", Username: "meshnode", Password: "mesh-password"},
	)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestMeshDownlinkIsEncryptedWhenTheChannelNameHasSpaces(t *testing.T) {
	port := freePort(t)
	s := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{
			Enabled: true, BrokerPort: port, BrokerAnonymous: true, Root: "msh/US", Downlink: true, IntervalSec: 10,
			Channels: []MeshtasticChannel{{Name: " LongFast ", Key: "AQ=="}},
		}
	})
	gateway, err := mqtt.Dial(context.Background(), "mqtt://127.0.0.1:"+strconv.Itoa(port), mqtt.ClientOptions{ClientID: "!0a0b0c0d"})
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.Close()
	if err := gateway.Subscribe("msh/US/2/e/#"); err != nil {
		t.Fatal(err)
	}
	s.mesh.announce()
	select {
	case m := <-gateway.Messages():
		env, err := meshtastic.ParseEnvelope(m.Payload)
		if err != nil {
			t.Fatal(err)
		}
		if env.Packet.Decoded != nil || len(env.Packet.Encrypted) == 0 || env.ChannelID != "LongFast" {
			t.Errorf("the packet for channel %q went out unencrypted", env.ChannelID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was sent to the mesh")
	}
}

func TestMeshBridgeNeedsAKnownDownlinkChannel(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{Enabled: true, Root: "msh/US", DownlinkChannel: "Other", Channels: []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}}}
	})
	if s.mesh != nil {
		t.Error("the bridge started with a channel it has no key for")
	}
	if st := s.meshStatus(); !st.Enabled || len(st.Nodes) != 0 {
		t.Errorf("the status is %+v", st)
	}
}

func TestMeshJSONMessages(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{Enabled: true, Root: "msh/US", Group: "Mesh", Channels: []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}}}
	})
	say := func(text string) {
		s.mesh.inbound(mqtt.Message{Topic: "msh/US/2/json/LongFast/!1", Payload: []byte(text)})
	}
	for _, bad := range []string{`[`, `{"from":0}`, `{"from":7,"type":"text","payload":[]}`, `{"from":7,"type":"position","payload":[]}`, `{"from":7,"type":"nodeinfo","payload":[]}`, `{"from":7,"type":"other"}`} {
		say(bad)
	}
	if st := s.meshStatus(); st.PacketsIn != 0 {
		t.Errorf("%d unusable messages were counted", st.PacketsIn)
	}
	say(`{"from":7,"id":1,"type":"nodeinfo","payload":{"id":"!7","longname":"Ridge","shortname":"RG"}}`)
	say(`{"from":7,"to":4294967295,"id":2,"type":"position","payload":{"latitude_i":475000000,"longitude_i":-1225000000,"altitude":50}}`)
	say(`{"from":7,"to":4294967295,"id":3,"type":"text","payload":{"text":"all clear"}}`)
	waitFor(t, "the node", 5*time.Second, func() bool { return s.hub.CachedEvent("MESHTASTIC-!00000007", anyMessage) != nil })
	if got := s.hub.CachedEvent("MESHTASTIC-!00000007", anyMessage).Event; got.Callsign() != "Ridge" || got.Point.Lat != 47.5 {
		t.Errorf("the node is %s", got)
	}
	s.mesh.inbound(mqtt.Message{Topic: "msh/US/2/e/LongFast/!1", Payload: []byte{0xff}})
	if st := s.meshStatus(); st.Undecryptable != 1 || st.PacketsIn != 3 {
		t.Errorf("the status is %+v", st)
	}
}

func TestPositionsOffTheGlobeAreNotSentToTheMesh(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Meshtastic = MeshtasticConfig{Enabled: true, Root: "msh/US", Downlink: true, Channels: []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}}}
	})
	device := s.hub.NewClient(KindTCP, "192.0.2.4:1", s.dir.Anonymous())
	sent := func(uid string) bool {
		s.mesh.mu.Lock()
		defer s.mesh.mu.Unlock()
		_, ok := s.mesh.lastSent[uid]
		return ok
	}
	place := func(uid string, lat, lon float64) {
		e := cot.New(uid, "a-f-G-U-C", "m-g", time.Minute)
		e.Point.Lat, e.Point.Lon = lat, lon
		e.Detail.AddNew("contact", "callsign", uid, "endpoint", "*:-1:stcp")
		s.hub.Publish(NewMessage(e, device, device.InMask()))
	}
	waitFor(t, "a position on the globe to reach the mesh", 10*time.Second, func() bool {
		place("NORTH", 91, 10)
		place("EAST", 10, 4000)
		place("HERE", 38.9, -77)
		return sent("HERE")
	})
	if sent("NORTH") || sent("EAST") {
		t.Error("a position off the globe was sent to the mesh")
	}
}
