package server

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unicode/utf16"
)

func chunk(kind, headerSize int, body []byte) []byte {
	const prefix = 8
	b := binary.LittleEndian.AppendUint16(nil, uint16(kind))
	b = binary.LittleEndian.AppendUint16(b, uint16(headerSize))
	b = binary.LittleEndian.AppendUint32(b, uint32(prefix+len(body)))
	return append(b, body...)
}

func words(values ...int) []byte {
	var b []byte
	for _, v := range values {
		b = binary.LittleEndian.AppendUint32(b, uint32(v))
	}
	return b
}

func stringPool(texts []string, utf8 bool) []byte {
	const headerSize, longText = 28, 0x7f
	var offsets, data []byte
	flags := 0
	if utf8 {
		flags = 0x100
	}
	for _, text := range texts {
		offsets = append(offsets, words(len(data))...)
		if !utf8 {
			units := utf16.Encode([]rune(text))
			data = binary.LittleEndian.AppendUint16(data, uint16(len(units)))
			for _, u := range units {
				data = binary.LittleEndian.AppendUint16(data, u)
			}
			continue
		}
		size := []byte{byte(len(text))}
		if len(text) > longText {
			size = []byte{byte(len(text)>>8) | 0x80, byte(len(text))}
		}
		data = append(append(append(data, size...), size...), text...)
	}
	body := append(words(len(texts), 0, flags, headerSize+len(offsets), 0), offsets...)
	return chunk(0x0001, headerSize, append(body, data...))
}

type axmlAttribute struct{ name, raw, kind, value int }

func element(name int, attributes ...axmlAttribute) []byte {
	const headerSize, attributeStart, attributeSize = 16, 20, 20
	body := words(1, -1, -1, name)
	for _, v := range []int{attributeStart, attributeSize, len(attributes), 0, 0, 0} {
		body = binary.LittleEndian.AppendUint16(body, uint16(v))
	}
	for _, a := range attributes {
		body = append(body, words(-1, a.name, a.raw, a.kind<<24|8, a.value)...)
	}
	return chunk(0x0102, headerSize, body)
}

func TestPluginPackageDetails(t *testing.T) {
	const text, number = 0x03, 0x10
	label := "Route planner with a name that needs two length bytes " + string(make([]byte, 100))
	names := []string{"manifest", "package", "org.example.tool", "versionName", "5.4", "versionCode", "uses-sdk", "minSdkVersion", "application", "label", label}
	for _, utf8 := range []bool{true, false} {
		tree := stringPool(names, utf8)
		tree = append(tree, element(0, axmlAttribute{1, 2, text, 2}, axmlAttribute{3, -1, text, 4}, axmlAttribute{5, -1, number, 77})...)
		tree = append(tree, element(6, axmlAttribute{7, -1, number, 26})...)
		tree = append(tree, element(8, axmlAttribute{9, -1, text, 10})...)
		manifest := chunk(0x0003, 8, tree)
		apk, err := buildZip([]zipEntry{{Name: "classes.dex", Data: nil}, {Name: "AndroidManifest.xml", Data: manifest}})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "tool.apk")
		if err := os.WriteFile(path, apk, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, want := apkInfo(path), (apkMeta{"org.example.tool", "5.4", "77", "26", label}); got != want {
			t.Errorf("utf8 %v: got %+v", utf8, got)
		}
		for cut := range manifest {
			var meta apkMeta
			parseAXML(manifest[:cut], &meta)
			damaged := append([]byte(nil), manifest...)
			damaged[cut] ^= 0xff
			parseAXML(damaged, &meta)
		}
	}
	if got := apkInfo(filepath.Join(t.TempDir(), "none.apk")); got != (apkMeta{}) {
		t.Errorf("a missing file gave %+v", got)
	}
}

func TestAPartCannotClaimToBeLongerThanTheFile(t *testing.T) {
	texts := stringPool([]string{"manifest", "package", "app"}, true)
	binary.LittleEndian.PutUint32(texts[4:], math.MaxInt32)
	binary.LittleEndian.PutUint32(texts[8:], math.MaxInt32)
	var meta apkMeta
	parseAXML(chunk(0x0003, 8, append(texts, element(math.MaxInt16)...)), &meta)
	if meta != (apkMeta{}) {
		t.Errorf("details from a damaged file: %+v", meta)
	}
}

func TestManyEntriesThatShareOneTextCostNothing(t *testing.T) {
	const entries, headerSize, maxGrowthBytes = 99_000, 28, 64 << 20
	text := bytes.Repeat([]byte("manifest"), 4000)
	size := []byte{byte(len(text)>>8) | 0x80, byte(len(text))}
	body := append(words(entries, 0, 0x100, headerSize+entries*axmlEntryBytes, 0), make([]byte, entries*axmlEntryBytes)...)
	body = append(append(append(body, size...), size...), text...)
	file := chunk(0x0003, 8, append(chunk(0x0001, headerSize, body), element(0, axmlAttribute{1, 2, 3, 2})...))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	var meta apkMeta
	parseAXML(file, &meta)
	runtime.ReadMemStats(&after)
	if grown := after.TotalAlloc - before.TotalAlloc; grown > maxGrowthBytes {
		t.Errorf("reading a %d byte file used %d bytes of memory", len(file), grown)
	}
	if meta != (apkMeta{}) {
		t.Errorf("details from a file without names: %+v", meta)
	}
}
