package server

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestGroupMasksOfDifferentLengthsJoin(t *testing.T) {
	short, long := GroupMask{1}, GroupMask{2, 4}
	if got := short.Union(long); !slices.Equal(got, GroupMask{3, 4}) {
		t.Errorf("short with long is %v", got)
	}
	if got := long.Union(short); !slices.Equal(got, GroupMask{3, 4}) || !slices.Equal(long, GroupMask{2, 4}) {
		t.Errorf("long with short is %v, and long became %v", got, long)
	}
}

func TestADeletedGroupLosesItsMembers(t *testing.T) {
	s := newTestServer(t, nil)
	for _, name := range []string{"Night", "Day"} {
		if _, err := s.dir.EnsureGroup(name, "", false); err != nil {
			t.Fatal(err)
		}
	}
	addMember(t, s, "owl", "Night")
	addMember(t, s, "lark", "Day")
	if err := s.dir.DeleteGroup("Night"); err != nil {
		t.Fatal(err)
	}
	owl, _ := s.dir.User("owl")
	lark, _ := s.dir.User("lark")
	if slices.Contains(owl.In, "Night") || slices.Contains(owl.Out, "Night") || !slices.Contains(lark.In, "Day") {
		t.Errorf("owl is in %v and %v, lark is in %v", owl.In, owl.Out, lark.In)
	}
	if err := s.dir.DeleteGroup("Night"); !errors.Is(err, ErrNoGroup) {
		t.Errorf("deleting it again: %v", err)
	}
	if err := s.dir.DeleteGroup(s.dir.AnonGroup()); err == nil {
		t.Error("the default group was deleted")
	}
	breakStorage(t, s)
	if err := s.dir.DeleteGroup("Day"); err == nil {
		t.Error("a group whose members could not be saved was reported as deleted")
	}
}

func TestTokensStopWhenTheyExpireOrAreUsedUp(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "mia", "Red")
	expired, old, err := s.dir.CreateToken("mia", "api", "old", time.Nanosecond, 0)
	if err != nil {
		t.Fatal(err)
	}
	once, single, err := s.dir.CreateToken("mia", "enroll", "once", time.Hour, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.dir.CheckToken("192.0.2.50", expired); err == nil {
		t.Error("an expired token was accepted")
	}
	if _, err := s.dir.useToken(once, "mia", "api"); err == nil {
		t.Error("a token was accepted for something else")
	}
	if _, err := s.dir.useToken(once, "owl", "enroll"); err == nil {
		t.Error("a token was accepted for someone else")
	}
	if _, err := s.dir.useToken(once, "mia", "enroll"); err != nil {
		t.Errorf("a new token was refused: %v", err)
	}
	if !s.dir.ConsumeToken(single.ID) || s.dir.ConsumeToken(single.ID) || s.dir.ConsumeToken(old.ID) {
		t.Error("a one-time token can be used other than once")
	}
	if len(s.dir.Tokens()) != 0 {
		t.Errorf("the tokens left are %v", s.dir.Tokens())
	}
	kept, _, err := s.dir.CreateToken("mia", "api", "kept", time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.dir.UpdateUser("mia", func(u *User) error { u.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.dir.CheckToken("192.0.2.50", kept); !errors.Is(err, ErrNoUser) {
		t.Errorf("a token of an account that is turned off: %v", err)
	}
	for range s.dir.limiter.max {
		s.dir.CheckToken("192.0.2.51", "guess")
	}
	if _, err := s.dir.CheckToken("192.0.2.51", "guess"); !errors.Is(err, ErrThrottled) {
		t.Errorf("guessing went on: %v", err)
	}
}

func TestDamagedPasswordHashesAreRefused(t *testing.T) {
	good := HashPassword("right-password")
	if !checkHash(good, "right-password") || checkHash(good, "wrong-password") {
		t.Fatal("an ordinary hash is not checked")
	}
	for _, hash := range []string{"", "plain", "md5$1$AAAA$AAAA", "pbkdf2-sha256$x$AAAA$AAAA", "pbkdf2-sha256$0$AAAA$AAAA", "pbkdf2-sha256$99999999999$AAAA$AAAA",
		"pbkdf2-sha256$1$?$AAAA", "pbkdf2-sha256$1$AAAA$?", "pbkdf2-sha256$1$AAAA$"} {
		if checkHash(hash, "") || checkHash(hash, "right-password") {
			t.Errorf("%q let someone in", hash)
		}
	}
}

func TestFailedSignInsAreCountedPerNetwork(t *testing.T) {
	l := newLimiter(2, time.Hour)
	for _, address := range []string{"2001:db8:1:2::1", "2001:db8:1:2:ffff::2"} {
		l.fail(address)
	}
	if !l.blocked("2001:db8:1:2::3") || l.blocked("2001:db8:1:3::1") || l.blocked("") {
		t.Error("addresses of one IPv6 network are not counted together")
	}
	l.fail("")
	if len(l.hits) != 1 {
		t.Errorf("%d networks are remembered", len(l.hits))
	}
}

func TestOldFailedSignInsMakeRoom(t *testing.T) {
	l := newLimiter(2, time.Minute)
	for i := range limiterSweepAt + 1 {
		l.hits[strconv.Itoa(i)] = []time.Time{time.Now().Add(-time.Hour)}
	}
	l.fail("192.0.2.1")
	if len(l.hits) != 1 {
		t.Errorf("%d addresses are remembered", len(l.hits))
	}
}

func TestSessionsEndWhenTheyShould(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "mia", "Red")
	u, _ := s.dir.User("mia")
	short := s.dir.NewSession(u, -time.Second)
	long := s.dir.NewSession(u, time.Hour)
	if _, ok := s.dir.sessions[short.ID]; ok {
		t.Error("a session past its end was kept")
	}
	if _, ok := s.dir.SessionFor(long.ID); !ok {
		t.Error("a new session does not work")
	}
	if _, ok := s.dir.SessionFor("unknown"); ok {
		t.Error("an unknown session works")
	}
	s.dir.EndSessions("mia")
	if _, ok := s.dir.SessionFor(long.ID); ok {
		t.Error("a session works after signing out everywhere")
	}
}

func TestOldRevokedCertificatesMakeRoom(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "mia", "Red")
	for i := range maxUserCerts {
		rec := CertRecord{Serial: strconv.Itoa(i), Revoked: i > 0, Created: time.Now().Add(-revokedCertKeep - time.Hour)}
		if err := s.dir.RecordCert("mia", rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.dir.RecordCert("mia", CertRecord{Serial: "newest", Created: time.Now()}); err != nil {
		t.Fatal(err)
	}
	u, _ := s.dir.User("mia")
	if len(u.Certs) != 2 || u.Certs[0].Serial != "0" || u.Certs[1].Serial != "newest" {
		t.Errorf("the certificates kept are %+v", u.Certs)
	}
	if err := s.dir.RecordCert("nobody", CertRecord{}); !errors.Is(err, ErrNoUser) {
		t.Errorf("a certificate for nobody: %v", err)
	}
	if n, err := s.dir.RevokeAll("nobody"); n != 0 || err != nil {
		t.Errorf("revoking for nobody: %d %v", n, err)
	}
	if n, err := s.dir.RevokeAll("mia"); n != 2 || err != nil || !s.dir.IsRevoked("newest") {
		t.Errorf("revoking everything: %d %v", n, err)
	}
}
