package textcut

import "testing"

func TestBytesKeepsWholeCharacters(t *testing.T) {
	for _, c := range []struct {
		text  string
		limit int
		want  string
	}{{"abc", 3, "abc"}, {"abcd", 3, "abc"}, {"aé", 2, "a"}, {"日本", 5, "日"}, {"日本", 2, ""}, {"abc", 0, ""}, {"abc", -1, ""}} {
		if got := Bytes(c.text, c.limit); got != c.want {
			t.Errorf("%q cut to %d bytes is %q, want %q", c.text, c.limit, got, c.want)
		}
	}
}
