package server

import (
	"strings"
	"testing"
	"time"
)

func TestMessageKeysAreHandedOutOnce(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	bob := addMember(t, s, "bob", "Blue")
	const keys = "/Marti/api/signal/identity"
	const ofAlice = "?clientUid=ANDROID-A"
	const bundle = `{"deviceId":2,"registrationId":7,"identityKey":"IK","preKeys":[{"keyId":1,"publicKey":"P1"}],
		"kyberPreKeys":[{"keyId":8,"publicKey":"LAST","lastResort":true},{"keyId":9,"publicKey":"ONCE"}]}`
	runCalls(t, s, alice, []apiCall{
		{"GET", keys + ofAlice, "", 404, ""},
		{"GET", keys + "/preKeyCount" + ofAlice, "", 404, ""},
		{"GET", keys + "/metadata" + ofAlice, "", 404, ""},
		{"POST", keys + ofAlice, "{", 400, ""},
		{"POST", keys, bundle, 400, ""},
		{"POST", keys + ofAlice, `{"deviceId":1}`, 400, ""},
		{"POST", keys + ofAlice, bundle, 200, ""},
		{"POST", keys + ofAlice, `{"deviceId":3,"identityKey":"OTHER"}`, 200, ""},
		{"GET", keys + "/metadata" + ofAlice, "", 200, `"kyberPreKeyCount":2`},
	})
	runCalls(t, s, bob, []apiCall{
		{"POST", keys + ofAlice, strings.Replace(bundle, "IK", "STOLEN", 1), 403, ""},
		{"GET", keys + ofAlice, "", 200, `"kyberPreKeys":[{"keyId":9,"publicKey":"ONCE"`},
		{"GET", keys + ofAlice, "", 200, `"kyberPreKeys":[{"keyId":8,"publicKey":"LAST"`},
		{"GET", keys + ofAlice, "", 200, `"preKeys":[]`},
		{"GET", keys + ofAlice, "", 200, "LAST"},
		{"GET", keys + "/preKeyCount" + ofAlice, "", 200, "0"},
		{"GET", keys + "/metadata" + ofAlice, "", 200, `"identityKey":"IK"`},
	})
	signedInDevice(t, s, "bob", "ANDROID-B", "Bravo")
	runCalls(t, s, alice, []apiCall{{"POST", keys + "?clientUid=ANDROID-B", bundle, 403, ""}})
	if s.mayPublishKeys(nil, "ANDROID-C") {
		t.Error("a caller without an identity may publish keys")
	}
	if err := s.signal.db.Close(); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, alice, []apiCall{
		{"POST", keys + ofAlice, bundle, 500, ""},
		{"GET", keys + ofAlice, "", 500, "could not save the key bundle"},
	})
}

func TestTransferredFilesAreReplacedAndExpire(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	bob := addMember(t, s, "bob", "Blue")
	const photo = "/Marti/api/xmpp/transfer/u1/photo.jpg"
	stored := func(want int) {
		t.Helper()
		if _, files := s.xmpp.blobs.Usage(); files != want {
			t.Errorf("%d files are stored, want %d", files, want)
		}
	}
	runCalls(t, s, alice, []apiCall{
		{"GET", photo, "", 404, "no such file"},
		{"PUT", photo, "first", 200, ""},
		{"PUT", photo, "second", 200, ""},
	})
	stored(1)
	runCalls(t, s, bob, []apiCall{
		{"PUT", photo, "of bob", 403, "another user"},
		{"GET", photo, "", 200, "second"},
		{"PUT", strings.Replace(photo, "u1", "u2", 1), "second", 200, ""},
	})
	stored(1)
	age := func(key string) {
		if _, err := s.xmpp.db.Update(key, func(x xmppTransfer, _ bool) (xmppTransfer, bool, error) {
			x.Created = time.Now().Add(-2 * transferLife)
			return x, true, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	age("u1/photo.jpg")
	runCalls(t, s, bob, []apiCall{{"PUT", "/Marti/api/xmpp/transfer/u3/a.txt", "third", 200, ""}, {"GET", photo, "", 404, "no such file"}})
	stored(2)
	shared, _ := s.xmpp.db.Get("u2/photo.jpg")
	if err := s.xmpp.blobs.Delete(shared.Hash); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, bob, []apiCall{{"GET", strings.Replace(photo, "u1", "u2", 1), "", 404, "file content missing"}})
	if err := s.xmpp.db.Close(); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, alice, []apiCall{{"PUT", photo, "too late", 500, "could not save the file transfer"}})
	stored(2)
	if _, err := s.UpdateConfig(func(c *Config) error { c.Limits.MaxUploadMB = 1; return nil }); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, alice, []apiCall{{"PUT", photo, strings.Repeat("x", 2<<20), 400, ""}})
}
