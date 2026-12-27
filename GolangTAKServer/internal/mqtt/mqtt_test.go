package mqtt

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestTopicFiltersMatchWildcards(t *testing.T) {
	cases := []struct {
		f, t string
		ok   bool
	}{
		{"msh/#", "msh/US/2/e/LongFast/!abcd", true},
		{"msh/+/2/e/+/+", "msh/US/2/e/LongFast/!abcd", true},
		{"msh/+/2/e/+/+", "msh/US/2/json/LongFast/!abcd", false},
		{"a/b", "a/b", true},
		{"a/b", "a/b/c", false},
		{"a/#", "a", true},
		{"#", "$SYS/x", false},
		{"+/x", "/x", true},
	}
	for _, c := range cases {
		if Match(c.f, c.t) != c.ok {
			t.Fatalf("%s vs %s", c.f, c.t)
		}
	}
	for f, ok := range map[string]bool{"a/#": true, "a/#/b": false, "a/b#": false, "+": true, "a+/b": false, "": false} {
		if validFilter(f) != ok {
			t.Fatalf("filter %q", f)
		}
	}
}

func startBroker(t *testing.T, b *Broker) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go b.Serve(ln)
	t.Cleanup(func() {
		ln.Close()
		b.Close()
	})
	return "mqtt://" + ln.Addr().String()
}

func TestBrokerAndClient(t *testing.T) {
	got := make(chan Message, 10)
	b := &Broker{
		Auth: func(id, user, pass string, _ net.Addr) (func() bool, bool) {
			return nil, user == "node" && pass == "secret"
		},
		OnPublish: func(m Message) {
			got <- m
		},
	}
	url := startBroker(t, b)
	ctx := context.Background()
	if _, err := Dial(ctx, url, ClientOptions{ClientID: "bad", Username: "node", Password: "wrong"}); err == nil ||
		!strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("bad password: %v", err)
	}
	sub, err := Dial(ctx, url, ClientOptions{ClientID: "sub", Username: "node", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err := sub.Subscribe("msh/+/2/e/#"); err != nil {
		t.Fatal(err)
	}
	pub, err := Dial(ctx, "mqtt://node:secret@"+strings.TrimPrefix(url, "mqtt://"), ClientOptions{ClientID: "pub"})
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	if err := pub.Publish("msh/US/2/e/LongFast/!aabbccdd", []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if err := pub.Publish("other/topic", []byte("x")); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-sub.Messages():
		if m.Topic != "msh/US/2/e/LongFast/!aabbccdd" || string(m.Payload) != "\x01\x02\x03" {
			t.Fatalf("message %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("subscriber did not receive the message")
	}
	select {
	case m := <-sub.Messages():
		t.Fatalf("unexpected %s", m.Topic)
	case <-time.After(300 * time.Millisecond):
	}
	for i := 0; i < 2; i++ {
		select {
		case m := <-got:
			if m.Client != "pub" {
				t.Fatalf("hook got %+v", m)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("publish hook not called")
		}
	}
	b.Publish("msh/US/2/e/LongFast/!server", []byte("down"))
	select {
	case m := <-sub.Messages():
		if string(m.Payload) != "down" {
			t.Fatalf("%+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("broker publish not delivered")
	}
	if b.Clients() != 2 {
		t.Fatalf("clients %d", b.Clients())
	}
}

func TestQoS1AndPing(t *testing.T) {
	b := &Broker{}
	url := startBroker(t, b)
	c, err := net.Dial("tcp", strings.TrimPrefix(url, "mqtt://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	c.Write(encode(typeConnect, 0, str("MQTT"), []byte{4, 2}, u16(30), str("raw")))
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	p, err := readPacket(r, 1024, nil)
	if err != nil || p.kind != typeConnack || p.body[1] != 0 {
		t.Fatalf("connack %+v %v", p, err)
	}
	c.Write(publishPacket("a/b", []byte("hi"), 1, 77, false))
	p, err = readPacket(r, 1024, nil)
	if err != nil || p.kind != typePuback || p.body[0] != 0 || p.body[1] != 77 {
		t.Fatalf("puback %+v %v", p, err)
	}
	c.Write(encode(typePingreq, 0))
	p, err = readPacket(r, 1024, nil)
	if err != nil || p.kind != typePingresp {
		t.Fatalf("pingresp %+v %v", p, err)
	}
	c.Write(encode(typeConnect, 0, str("MQTT"), []byte{5, 2}, u16(30), str("v5")))
	c2, _ := net.Dial("tcp", strings.TrimPrefix(url, "mqtt://"))
	defer c2.Close()
	c2.Write(encode(typeConnect, 0, str("MQTT"), []byte{5, 2}, u16(30), str("v5")))
	c2.SetReadDeadline(time.Now().Add(5 * time.Second))
	p, err = readPacket(bufio.NewReader(c2), 1024, nil)
	if err != nil || p.kind != typeConnack || p.body[1] != 1 {
		t.Fatalf("mqtt 5 should be refused with code 1: %+v %v", p, err)
	}
}

func TestPublishHookPanicClosesOnlyThatConnection(t *testing.T) {
	got := make(chan Message, 1)
	b := &Broker{OnPublish: func(m Message) {
		if m.Topic == "boom" {
			panic("hook failed")
		}
		got <- m
	}}
	url := startBroker(t, b)
	ctx := context.Background()
	bad, err := Dial(ctx, url, ClientOptions{ClientID: "bad"})
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	if err := bad.Publish("boom", []byte("x")); err != nil {
		t.Fatal(err)
	}
	good, err := Dial(ctx, url, ClientOptions{ClientID: "good"})
	if err != nil {
		t.Fatal(err)
	}
	defer good.Close()
	if err := good.Publish("fine", []byte("y")); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-got:
		if m.Topic != "fine" || m.Client != "good" {
			t.Fatalf("hook got %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the broker stopped serving after a publish hook panic")
	}
	deadline := time.Now().Add(5 * time.Second)
	for b.Clients() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("clients %d, want 1", b.Clients())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAClientHasALimitedNumberOfSubscriptions(t *testing.T) {
	c, err := Dial(context.Background(), startBroker(t, &Broker{}), ClientOptions{ClientID: "many"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	topic := func(n int) string { return "topic/" + strconv.Itoa(n) }
	for i := range maxSubscriptions {
		if err := c.Subscribe(topic(i)); err != nil {
			t.Fatalf("subscription %d: %v", i, err)
		}
	}
	if err := c.Subscribe(topic(0)); err != nil {
		t.Errorf("asking again for a topic failed: %v", err)
	}
	if err := c.Subscribe(topic(maxSubscriptions)); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("one subscription too many gave %v", err)
	}
	if err := c.Subscribe("bad#filter"); err == nil {
		t.Error("a filter with a misplaced wildcard was accepted")
	}
}

func TestAMistypedAddressKeepsItsPasswordOutOfTheError(t *testing.T) {
	for _, address := range []string{"node:secret@broker:1883", "mqtt://node:secret@broker:port", "http://node:secret@broker", "://node:secret@"} {
		_, err := Dial(context.Background(), address, ClientOptions{})
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s gave %v", address, err)
		}
	}
}

// rawClient is a connection to the broker that sends packets as they are.
type rawClient struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
}

func connectRaw(t *testing.T, url string, connect ...[]byte) *rawClient {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(url, "mqtt://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	c := &rawClient{t: t, conn: conn, r: bufio.NewReader(conn)}
	conn.Write(encode(typeConnect, 0, connect...))
	return c
}

func (c *rawClient) want(kind byte, body ...byte) {
	c.t.Helper()
	p, err := readPacket(c.r, 1024, nil)
	if err != nil || p.kind != kind || !bytes.Equal(p.body, body) {
		c.t.Fatalf("got packet %d %x, %v, want %d %x", p.kind, p.body, err, kind, body)
	}
}

func (c *rawClient) wantClosed(name string) {
	c.t.Helper()
	if p, err := readPacket(c.r, 1024, nil); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		c.t.Errorf("%s: got packet %d and %v instead of a closed connection", name, p.kind, err)
	}
}

func plainConnect(id string) [][]byte {
	return [][]byte{str("MQTT"), {4, 2}, u16(0), str(id)}
}

func TestExactlyOnceMessagesAndUnsubscribe(t *testing.T) {
	b := &Broker{}
	url := startBroker(t, b)
	will := [][]byte{str("MQTT"), {4, 0x06}, u16(30), str("willing"), str("last/words"), str("gone")}
	c := connectRaw(t, url, will...)
	c.want(typeConnack, 0, 0)
	c.conn.Write(publishPacket("a/b", []byte("once"), 2, 9, false))
	c.want(typePubrec, 0, 9)
	c.conn.Write(encode(typePubrel, 2, u16(9)))
	c.want(typePubcomp, 0, 9)
	c.conn.Write(encode(typeSubscribe, 2, u16(3), str("keep/#"), []byte{0}, str("drop/#"), []byte{0}))
	c.want(typeSuback, 0, 3, 0, 0)
	c.conn.Write(encode(typeUnsubscribe, 2, u16(4), str("drop/#"), str("never/there")))
	c.want(typeUnsuback, 0, 4)
	c.conn.Write(encode(typePuback, 0, u16(1)))
	b.Publish("drop/x", []byte("lost"))
	b.Publish("keep/x", []byte("arrives"))
	c.want(typePublish, append(str("keep/x"), "arrives"...)...)
}

func TestBrokenPacketsCloseTheConnection(t *testing.T) {
	url := startBroker(t, &Broker{})
	for name, connect := range map[string][][]byte{
		"other protocol": {str("HTTP"), {4, 2}, u16(30), str("x")},
		"cut off":        {str("MQTT"), {4}},
	} {
		connectRaw(t, url, connect...).wantClosed(name)
	}
	for name, packet := range map[string][]byte{
		"a wildcard topic":        publishPacket("a/#", []byte("x"), 0, 0, false),
		"a missing message ID":    encode(typePublish, 2, str("a")),
		"quality of service 3":    encode(typePublish, 6, str("a"), u16(1)),
		"an empty subscription":   encode(typeSubscribe, 2, u16(1)),
		"a cut off subscription":  encode(typeSubscribe, 2, u16(1), str("a")),
		"a second connect packet": encode(typeConnect, 0, plainConnect("again")...),
		"a too large packet":      {typePublish << 4, 0xff, 0xff, 0xff, 0x7f},
	} {
		c := connectRaw(t, url, plainConnect("broken")...)
		c.want(typeConnack, 0, 0)
		c.conn.Write(packet)
		c.wantClosed(name)
	}
}

// flakyListener fails once before it accepts connections.
type flakyListener struct {
	net.Listener
	failed atomic.Bool
}

func (l *flakyListener) Accept() (net.Conn, error) {
	if l.failed.CompareAndSwap(false, true) {
		return nil, syscall.EMFILE
	}
	return l.Listener.Accept()
}

func TestTheBrokerKeepsAcceptingAfterAnError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &Broker{}
	served := make(chan error, 1)
	go func() { served <- b.Serve(&flakyListener{Listener: ln}) }()
	c := connectRaw(t, "mqtt://"+ln.Addr().String(), plainConnect("patient")...)
	c.want(typeConnack, 0, 0)
	ln.Close()
	b.Close()
	if err := <-served; err != nil {
		t.Errorf("the broker ended with %v", err)
	}
}

// scriptedBroker accepts one client and runs a script against its connection.
func scriptedBroker(t *testing.T, script func(c *rawClient)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		c := &rawClient{t: t, conn: conn, r: bufio.NewReader(conn)}
		if _, err := readPacket(c.r, 1024, nil); err == nil {
			script(c)
		}
	}()
	return "mqtt://" + ln.Addr().String()
}

func TestTheClientAnswersEveryKindOfPacket(t *testing.T) {
	answers := make(chan packet, 3)
	url := scriptedBroker(t, func(c *rawClient) {
		c.conn.Write(encode(typeConnack, 0, []byte{0, 0}))
		c.conn.Write(publishPacket("one", []byte("1"), 1, 11, false))
		c.conn.Write(publishPacket("two", []byte("2"), 2, 12, false))
		c.conn.Write(encode(typePubrel, 2, u16(12)))
		for range cap(answers) {
			p, _ := readPacket(c.r, 1024, nil)
			answers <- p
		}
		c.conn.Write(encode(typeSuback, 0, u16(500), []byte{0}))
		c.conn.Write(encode(typePublish, 0, []byte{0, 9, 'x'}))
		readPacket(c.r, 1024, nil)
	})
	c, err := Dial(t.Context(), url, ClientOptions{ClientID: "all"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"one=1", "two=2"} {
		if m := <-c.Messages(); m.Topic+"="+string(m.Payload) != want {
			t.Errorf("got %s=%s, want %s", m.Topic, m.Payload, want)
		}
	}
	for _, want := range []packet{{kind: typePuback, body: u16(11)}, {kind: typePubrec, body: u16(12)}, {kind: typePubcomp, body: u16(12)}} {
		if p := <-answers; p.kind != want.kind || !bytes.Equal(p.body, want.body) {
			t.Errorf("the client answered %d %x, want %d %x", p.kind, p.body, want.kind, want.body)
		}
	}
	<-c.Done()
	if !errors.Is(c.Err(), ErrMalformed) {
		t.Errorf("a cut off message ended the client with %v", c.Err())
	}
	if err := c.Subscribe("late"); err == nil {
		t.Error("a closed client subscribed")
	}
	if err := c.Publish("a/#", nil); err == nil {
		t.Error("a wildcard topic was published")
	}
}

func TestARepeatedAcknowledgementDoesNotStopTheClient(t *testing.T) {
	url := scriptedBroker(t, func(c *rawClient) {
		c.conn.Write(encode(typeConnack, 0, []byte{0, 0}))
		readPacket(c.r, 1024, nil)
		for range 3 {
			c.conn.Write(encode(typeSuback, 0, u16(1), []byte{0}))
		}
		c.conn.Write(publishPacket("after", []byte("still here"), 0, 0, false))
		readPacket(c.r, 1024, nil)
	})
	c, err := Dial(t.Context(), url, ClientOptions{ClientID: "repeat"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.idMu.Lock()
	held := make(chan []byte, 1)
	c.acks[1] = held
	c.nextID = 1
	c.idMu.Unlock()
	c.write(encode(typeSubscribe, 2, u16(1), str("after"), []byte{0}))
	select {
	case m := <-c.Messages():
		if string(m.Payload) != "still here" {
			t.Errorf("got %q", m.Payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the client stopped reading after a repeated acknowledgement")
	}
}

func TestBrokersThatDoNotAnswerProperlyAreRefused(t *testing.T) {
	for name, script := range map[string]func(c *rawClient){
		"closes at once":   func(*rawClient) {},
		"answers a ping":   func(c *rawClient) { c.conn.Write(encode(typePingresp, 0)) },
		"answers too much": func(c *rawClient) { c.conn.Write(encode(typeConnack, 0, make([]byte, 2000))) },
	} {
		if c, err := Dial(t.Context(), scriptedBroker(t, script), ClientOptions{}); err == nil {
			c.Close()
			t.Errorf("a broker that %s was accepted", name)
		}
	}
}

func TestTheClientPingsAndUsesTLS(t *testing.T) {
	pinged := make(chan byte, 1)
	url := scriptedBroker(t, func(c *rawClient) {
		c.conn.Write(encode(typeConnack, 0, []byte{0, 0}))
		p, _ := readPacket(c.r, 1024, nil)
		pinged <- p.kind
	})
	c, err := Dial(t.Context(), url, ClientOptions{KeepAlive: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if kind := <-pinged; kind != typePingreq {
		t.Errorf("a quiet client sent packet %d, want a ping", kind)
	}
	web := httptest.NewUnstartedServer(nil)
	web.StartTLS()
	defer web.Close()
	pair := web.TLS.Certificates[0]
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}})
	if err != nil {
		t.Fatal(err)
	}
	b := &Broker{}
	go b.Serve(ln)
	defer b.Close()
	defer ln.Close()
	address := "mqtts://" + ln.Addr().String()
	if c, err := Dial(t.Context(), address, ClientOptions{}); err == nil {
		c.Close()
		t.Error("a broker with an unknown certificate was accepted")
	}
	roots := x509.NewCertPool()
	roots.AddCert(web.Certificate())
	secure, err := Dial(t.Context(), address, ClientOptions{TLS: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}})
	if err != nil {
		t.Fatal(err)
	}
	defer secure.Close()
	if err := secure.Subscribe("a/b"); err != nil {
		t.Error(err)
	}
}
