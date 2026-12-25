package xmltree

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const sample = "\xEF\xBB\xBF<?xml version=\"1.0\"?><!DOCTYPE event [<!ENTITY x \"y\">]><!-- note -->" +
	"<event uid = 'A&amp;1' type=\"a\"><?pi?><!-- c --><detail><![CDATA[<raw>]]></detail ><empty/></event>"

func TestADocumentCutAnywhereIsRefused(t *testing.T) {
	n, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if n.Attr("uid") != "A&1" || n.Find("detail").Text != "<raw>" || n.Child("empty") == nil {
		t.Fatalf("read %s", n)
	}
	for cut := range len(sample) {
		if n, err := Parse([]byte(sample[:cut])); err == nil {
			t.Fatalf("the first %d bytes were read as %s", cut, n)
		}
		if nodes, err := ParseFragment([]byte(sample[:cut])); err == nil && len(nodes) > 0 {
			t.Fatalf("the first %d bytes were read as %d nodes", cut, len(nodes))
		}
	}
}

func TestSyntaxErrorsAreRefused(t *testing.T) {
	for _, text := range []string{"text", "< a/>", "<a /x>", "<a ='1'/>", "<a b/>", "<a b=1/>", "<a></a x>", "<a><!ELEMENT b></a>", "<a>< b/></a>", "<a><b></a>"} {
		if n, err := Parse([]byte(text)); !errors.Is(err, ErrSyntax) && !errors.Is(err, ErrMismatch) {
			t.Errorf("%q gave %v, %v", text, n, err)
		}
	}
}

func TestMissingNodesAreEmpty(t *testing.T) {
	var none *Node
	if none.Attr("a") != "" || none.HasAttr("a") || none.Child("a") != nil || none.All("a") != nil || none.Clone() != nil || none.Find("a", "b") != nil {
		t.Error("a missing node has content")
	}
	none.Walk(func(*Node) bool { t.Error("a missing node was visited"); return true })
}

func TestNodesAreRemovedAndVisited(t *testing.T) {
	root := New("root", "keep", "1", "drop", "2")
	first := root.AddNew("a")
	first.AddNew("inner")
	second := root.AddNew("b")
	root.RemoveAttr("drop")
	if root.HasAttr("drop") || root.Attr("keep") != "1" {
		t.Errorf("attributes are %v", root.Attrs)
	}
	var seen []string
	root.Walk(func(n *Node) bool { seen = append(seen, n.Name); return n != first })
	if strings.Join(seen, " ") != "root a b" {
		t.Errorf("visited %v", seen)
	}
	if !root.Remove(second) || root.Remove(second) || len(root.Children) != 1 {
		t.Errorf("after removing b the children are %v", root.Children)
	}
}

func TestCharactersXMLCannotHoldAreDropped(t *testing.T) {
	bad := "a\x01b\xffc\uFFFEd\u00e9"
	if got := Sanitize(bad); got != "ab\uFFFDcd\u00e9" {
		t.Errorf("cleaned to %q", got)
	}
	n := New("t", "a", "x\x02\t\n\r\"<>&")
	n.Text = "y\x02\uFFFE\r\"<>&\u00e9"
	if want := "<t a=\"x&#9;&#10;&#13;&quot;&lt;&gt;&amp;\">y&#13;\"&lt;&gt;&amp;\u00e9</t>"; n.String() != want {
		t.Errorf("wrote %s\nwant  %s", n, want)
	}
	for in, want := range map[string]string{"&#65;&#x42;&#X43;": "ABC", "&#;&#x;&#xZ;&#1114112;&nope;&": "&#;&#x;&#xZ;&#1114112;&nope;&", "&#1;": "\x01"} {
		if got := Unescape([]byte(in)); got != want {
			t.Errorf("%s became %q", in, got)
		}
	}
}

func TestManyAmpersandsAreReadQuickly(t *testing.T) {
	const count, limit = 2 << 20, 5 * time.Second
	started := time.Now()
	n, err := Parse([]byte("<a>" + strings.Repeat("&", count) + "</a>"))
	if err != nil || len(n.Text) != count {
		t.Fatal(err)
	}
	if took := time.Since(started); took > limit {
		t.Errorf("reading took %v", took)
	}
}
