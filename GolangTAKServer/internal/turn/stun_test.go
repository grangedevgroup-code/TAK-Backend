package turn

import (
	"encoding/binary"
	"net"
	"testing"
)

func TestAddressesSurviveMasking(t *testing.T) {
	id := txid()
	for _, ip := range []string{"192.0.2.7", "2001:db8::7"} {
		want := &net.UDPAddr{IP: net.ParseIP(ip), Port: 40000}
		got, err := parseXorAddr(xorAddr(want, id), id)
		if err != nil || !got.IP.Equal(want.IP) || got.Port != want.Port {
			t.Errorf("%s became %v, %v", want, got, err)
		}
	}
	six := xorAddr(&net.UDPAddr{IP: net.ParseIP("2001:db8::7"), Port: 1}, id)
	unknown := append([]byte{0, 9}, six[2:]...)
	for name, v := range map[string][]byte{"a short address": six[:4], "a cut IPv6 address": six[:12], "an unknown family": unknown} {
		if _, err := parseXorAddr(v, id); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestBrokenMessagesAreRefused(t *testing.T) {
	good := newBuilder(methodBinding, classRequest, txid()).add(attrSoftware, []byte("abc")).fingerprint()
	change := func(at int, value uint16) []byte {
		b := append([]byte(nil), good...)
		binary.BigEndian.PutUint16(b[at:], value)
		return b
	}
	if _, err := parse(good); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{
		"a short message": good[:headerLen-1], "a length past the end": change(2, 400), "an odd length": change(2, 3), "a field past the end": change(headerLen+2, 400),
	} {
		if _, err := parse(b); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	unpadded := newBuilder(methodBinding, classRequest, txid()).buf
	unpadded = append(unpadded, 0, 1, 0, 1, 'a', 0, 0, 0)
	binary.BigEndian.PutUint16(unpadded[2:], 8)
	if m, err := parse(unpadded); err != nil || len(m.attrs) != 1 {
		t.Errorf("a padded field was refused: %v", err)
	}
	key := longTermKey("alice", "test", "secret")
	m, err := parse(good)
	if err != nil || m.checkIntegrity(key) {
		t.Error("a message without a signature passed the check")
	}
	m, err = parse(newBuilder(methodBinding, classRequest, txid()).add(attrMessageIntegrity, []byte("short")).fingerprint())
	if err != nil || m.checkIntegrity(key) {
		t.Error("a cut signature passed the check")
	}
}
