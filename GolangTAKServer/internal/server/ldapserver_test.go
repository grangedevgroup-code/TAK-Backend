package server

import (
	"encoding/asn1"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	ldapSuccess      = 0
	ldapBadPassword  = 49
	ldapEntryExists  = 68
	testDirectoryPw  = "directory-password"
	testDirectoryDN  = "cn=admin,dc=x"
	ldapScopeOneItem = 0
)

// testDirectory is a small LDAP server that keeps its entries in memory.
type testDirectory struct {
	mu      sync.Mutex
	entries map[string]map[string][]string
	// refuse answers a write with this result code when it is not zero.
	refuse int
	// hideMembers leaves the member list out of answers, as Active Directory does for large groups.
	hideMembers bool
	// noTAKSchema refuses the takUser class.
	noTAKSchema bool
	// dropAfterModify closes the connection once a change was saved.
	dropAfterModify bool
	url             string
}

func newTestDirectory(t *testing.T) *testDirectory {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	d := &testDirectory{entries: map[string]map[string][]string{}, url: "ldap://" + ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go d.serve(c)
		}
	}()
	return d
}

func (d *testDirectory) put(dn string, attrs map[string][]string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.entries[dn] = attrs
}

func (d *testDirectory) get(dn, attr string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.attr(d.find(dn), attr)
}

func (d *testDirectory) has(dn string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.find(dn) != ""
}

func (d *testDirectory) find(dn string) string {
	for k := range d.entries {
		if strings.EqualFold(k, dn) {
			return k
		}
	}
	return ""
}

func (d *testDirectory) attr(dn, name string) []string {
	if strings.EqualFold(name, "memberOf") {
		var groups []string
		for g, attrs := range d.entries {
			if slices.ContainsFunc(attrs["member"], func(m string) bool { return strings.EqualFold(m, dn) }) {
				groups = append(groups, g)
			}
		}
		slices.Sort(groups)
		return groups
	}
	for k, v := range d.entries[dn] {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return nil
}

func berParts(b []byte) []asn1.RawValue {
	var out []asn1.RawValue
	for len(b) > 0 {
		var v asn1.RawValue
		rest, err := asn1.Unmarshal(b, &v)
		if err != nil {
			return out
		}
		out, b = append(out, v), rest
	}
	return out
}

func ber(tag byte, content ...[]byte) []byte {
	body := slices.Concat(content...)
	v := asn1.RawValue{Class: int(tag >> 6), IsCompound: tag&0x20 != 0, Tag: int(tag & 0x1f), Bytes: body}
	b, err := asn1.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func berString(s string) []byte { return ber(0x04, []byte(s)) }

func (d *testDirectory) serve(c net.Conn) {
	defer c.Close()
	var pending []byte
	buf := make([]byte, 64<<10)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return
		}
		pending = append(pending, buf[:n]...)
		for {
			var msg asn1.RawValue
			rest, err := asn1.Unmarshal(pending, &msg)
			if err != nil {
				break
			}
			pending = slices.Clone(rest)
			parts := berParts(msg.Bytes)
			if len(parts) < 2 {
				return
			}
			replies, stay := d.answer(parts[1])
			for _, reply := range replies {
				c.Write(ber(0x30, parts[0].FullBytes, reply))
			}
			if !stay {
				return
			}
		}
	}
}

func ldapAnswer(tag byte, code int) []byte {
	return ber(tag, ber(0x0a, []byte{byte(code)}), berString(""), berString(""))
}

func (d *testDirectory) answer(op asn1.RawValue) (replies [][]byte, stay bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := berParts(op.Bytes)
	switch op.Tag {
	case 0:
		code := ldapBadPassword
		dn, password := string(p[1].Bytes), string(p[2].Bytes)
		if (dn == testDirectoryDN && password == testDirectoryPw) || slices.Contains(d.attr(d.find(dn), "userPassword"), password) {
			code = ldapSuccess
		}
		return [][]byte{ldapAnswer(0x61, code)}, true
	case 3:
		return d.search(p), true
	case 6:
		code := d.modify(string(p[0].Bytes), berParts(p[1].Bytes))
		return [][]byte{ldapAnswer(0x67, code)}, !d.dropAfterModify
	case 8:
		return [][]byte{ldapAnswer(0x69, d.add(string(p[0].Bytes), berParts(p[1].Bytes)))}, true
	case 10:
		dn := d.find(string(op.Bytes))
		code := d.refuse
		if dn == "" {
			code = ldapNoSuchObject
		}
		if code == ldapSuccess {
			delete(d.entries, dn)
		}
		return [][]byte{ldapAnswer(0x6b, code)}, true
	}
	return nil, false
}

func (d *testDirectory) search(p []asn1.RawValue) [][]byte {
	base, scope := strings.ToLower(string(p[0].Bytes)), int(p[1].Bytes[0])
	if scope == ldapScopeOneItem && d.find(base) == "" {
		return [][]byte{ldapAnswer(0x65, ldapNoSuchObject)}
	}
	var names []string
	for dn := range d.entries {
		inScope := strings.EqualFold(dn, base) || (scope != ldapScopeOneItem && strings.HasSuffix(strings.ToLower(dn), ","+base))
		if inScope && d.matches(dn, p[6]) {
			names = append(names, dn)
		}
	}
	slices.Sort(names)
	var out [][]byte
	for _, dn := range names {
		var attrs [][]byte
		for _, want := range berParts(p[7].Bytes) {
			name := string(want.Bytes)
			values := d.attr(dn, name)
			if len(values) == 0 || (name == "member" && d.hideMembers) {
				continue
			}
			var set [][]byte
			for _, v := range values {
				set = append(set, berString(v))
			}
			attrs = append(attrs, ber(0x30, berString(name), ber(0x31, set...)))
		}
		out = append(out, ber(0x64, berString(dn), ber(0x30, attrs...)))
	}
	return append(out, ldapAnswer(0x65, ldapSuccess))
}

func (d *testDirectory) matches(dn string, f asn1.RawValue) bool {
	test := func(name string, ok func(v string) bool) bool {
		return slices.ContainsFunc(d.attr(dn, name), func(v string) bool { return ok(strings.ToLower(v)) })
	}
	switch f.Tag {
	case 0:
		return !slices.ContainsFunc(berParts(f.Bytes), func(x asn1.RawValue) bool { return !d.matches(dn, x) })
	case 1:
		return slices.ContainsFunc(berParts(f.Bytes), func(x asn1.RawValue) bool { return d.matches(dn, x) })
	case 3:
		p := berParts(f.Bytes)
		return test(string(p[0].Bytes), func(v string) bool { return v == strings.ToLower(string(p[1].Bytes)) })
	case 4:
		p := berParts(f.Bytes)
		piece := strings.ToLower(string(berParts(p[1].Bytes)[0].Bytes))
		return test(string(p[0].Bytes), func(v string) bool { return strings.Contains(v, piece) })
	case 7:
		return true
	}
	return false
}

func readAttr(v asn1.RawValue) (string, []string) {
	p := berParts(v.Bytes)
	var values []string
	for _, x := range berParts(p[1].Bytes) {
		values = append(values, string(x.Bytes))
	}
	return string(p[0].Bytes), values
}

func (d *testDirectory) add(dn string, list []asn1.RawValue) int {
	attrs := map[string][]string{}
	for _, item := range list {
		name, values := readAttr(item)
		attrs[name] = values
	}
	switch {
	case d.refuse != ldapSuccess:
		return d.refuse
	case d.find(dn) != "":
		return ldapEntryExists
	case d.noTAKSchema && slices.Contains(attrs["objectClass"], "takUser"):
		return ldapObjectClassViolation
	}
	d.entries[dn] = attrs
	return ldapSuccess
}

func (d *testDirectory) modify(name string, changes []asn1.RawValue) int {
	dn := d.find(name)
	if dn == "" {
		return ldapNoSuchObject
	}
	if d.refuse != ldapSuccess {
		return d.refuse
	}
	for _, ch := range changes {
		p := berParts(ch.Bytes)
		attr, values := readAttr(p[1])
		have := d.entries[dn][attr]
		switch p[0].Bytes[0] {
		case 0:
			if slices.Contains(have, values[0]) {
				return ldapAttributeExists
			}
			d.entries[dn][attr] = append(have, values...)
		case 1:
			if len(have) == 0 || (len(values) > 0 && !slices.Contains(have, values[0])) {
				return ldapNoSuchAttribute
			}
			left := slices.DeleteFunc(slices.Clone(have), func(v string) bool { return len(values) == 0 || slices.Contains(values, v) })
			if attr == "member" && len(left) == 0 {
				return ldapObjectClassViolation
			}
			d.entries[dn][attr] = left
		case 2:
			d.entries[dn][attr] = values
		}
	}
	return ldapSuccess
}
