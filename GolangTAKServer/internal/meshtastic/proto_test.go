package meshtastic

import (
	"bytes"
	"encoding/base64"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestEveryPacketValueSurvives(t *testing.T) {
	want := &Envelope{ChannelID: "LongFast", GatewayID: "!0000002a", Packet: &Packet{
		From: 42, To: Broadcast, Channel: 8, ID: 7, RxTime: 1_800_000_000, HopLimit: 3, WantAck: true, ViaMQTT: true, HopStart: 5,
		Decoded: &Data{Portnum: 1, Payload: []byte("hi"), Dest: 1, Source: 2, RequestID: 3, ReplyID: 4, Emoji: 5},
	}}
	got, err := ParseEnvelope(want.Marshal())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("the envelope became %+v, packet %+v, %v", got, got.Packet, err)
	}
	place := &Position{LatI: 1, LonI: -1, HasPosition: true, Altitude: -20, HasAltitude: true, Time: 9,
		GroundSpeed: 3, HasSpeed: true, GroundTrack: 9000, HasTrack: true}
	if p, err := ParsePosition(putVarint(place.Marshal(), positionSatsInView, 11)); err != nil || p.Sats != 11 || p.Altitude != -20 || p.Time != 9 {
		t.Errorf("the position became %+v, %v", p, err)
	}
	user := &User{ID: "!0000002a", LongName: "Hill", ShortName: "H", HWModel: 9, Role: 2}
	if u, err := ParseUser(user.Marshal()); err != nil || !reflect.DeepEqual(u, user) {
		t.Errorf("the user became %+v, %v", u, err)
	}
	var metrics []byte
	metrics = putVarint(metrics, deviceMetricsBattery, 80)
	metrics = putFixed32(metrics, deviceMetricsVoltage, math.Float32bits(3.7))
	metrics = putVarint(metrics, deviceMetricsUptime, 600)
	dm, err := ParseDeviceMetrics(putBytes(putVarint(nil, 1, 5), telemetryDeviceMetrics, metrics))
	if err != nil || dm.Battery != 80 || dm.Voltage != 3.7 || dm.Uptime != 600 {
		t.Errorf("the radio status became %+v, %v", dm, err)
	}
}

func TestDamagedMeshMessagesAreRefused(t *testing.T) {
	endless := bytes.Repeat([]byte{0xff}, 11)
	broken := map[string][]byte{
		"a number that does not end":    append([]byte{1 << 3}, endless...),
		"a key that does not end":       endless,
		"field zero":                    {0, 1},
		"an unknown wire type":          {1<<3 | 3},
		"a cut off 4 byte value":        {1<<3 | wireFixed32, 1, 2},
		"a cut off 8 byte value":        {1<<3 | wireFixed64, 1, 2, 3, 4},
		"a length that does not end":    append([]byte{1<<3 | wireBytes}, endless...),
		"a length longer than the rest": {1<<3 | wireBytes, 9, 1},
	}
	for name, b := range broken {
		if _, err := ParseData(b); err == nil {
			t.Errorf("%s was read", name)
		}
		packet := putBytes(nil, packetDecoded, b)
		if _, err := ParseEnvelope(putBytes(nil, envelopePacket, packet)); err == nil {
			t.Errorf("%s inside a packet was read", name)
		}
		if _, err := ParseEnvelope(b); err == nil {
			t.Errorf("%s as an envelope was read", name)
		}
		if _, err := ParseDeviceMetrics(b); err == nil {
			t.Errorf("%s as radio status was read", name)
		}
		if _, err := ParseDeviceMetrics(putBytes(nil, telemetryDeviceMetrics, b)); err == nil {
			t.Errorf("%s inside radio status was read", name)
		}
		for _, part := range []int{takPacketContact, takPacketGroup, takPacketStatus, takPacketPLI, takPacketChat} {
			if _, err := ParseTAK(putBytes(nil, part, b)); err == nil {
				t.Errorf("%s inside part %d of a TAK packet was read", name, part)
			}
		}
	}
	if _, err := ParseEnvelope(putString(nil, envelopeChannelID, "LongFast")); err == nil {
		t.Error("an envelope without a packet was read")
	}
	if d, err := ParseData(append([]byte{15<<3 | wireFixed64}, make([]byte, 8)...)); err != nil || d.Portnum != 0 {
		t.Errorf("an unknown 8 byte value gave %+v, %v", d, err)
	}
}

func TestDetailInATAKPacketSurvives(t *testing.T) {
	packet := &TAKPacket{Detail: []byte("<detail/>")}
	if got, err := ParseTAK(packet.Marshal()); err != nil || string(got.Detail) != "<detail/>" {
		t.Errorf("the packet became %+v, %v", got, err)
	}
}

func TestChannelKeysOfEveryLength(t *testing.T) {
	text := func(n int) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, n)) }
	for name, c := range map[string]struct {
		key  string
		size int
	}{
		"no key":        {"none", 0},
		"empty":         {"", 16},
		"zero":          {"AA==", 0},
		"short":         {text(5), 16},
		"long":          {text(20), 32},
		"full":          {text(32), 32},
		"web safe text": {"-_-_", 16},
	} {
		if key, err := ParseKey(c.key); err != nil || len(key) != c.size {
			t.Errorf("%s: got a key of %d bytes, %v, want %d", name, len(key), err, c.size)
		}
	}
	for name, key := range map[string]string{"too long": text(33), "not base64": "???"} {
		if _, err := ParseKey(key); err == nil {
			t.Errorf("a key that is %s was accepted", name)
		}
	}
	if _, err := Crypt(make([]byte, 5), 1, 2, []byte("x")); err == nil {
		t.Error("a key of 5 bytes was used")
	}
	if out, err := Crypt(nil, 1, 2, []byte("open")); err != nil || string(out) != "open" {
		t.Errorf("without a key the text became %q, %v", out, err)
	}
	if n := TeamNumber("Plaid"); !strings.EqualFold(TeamName(n), "Cyan") {
		t.Errorf("an unknown team became number %d", n)
	}
	if n := RoleNumber("Juggler"); RoleName(n) != "Team Member" {
		t.Errorf("an unknown role became number %d", n)
	}
}
