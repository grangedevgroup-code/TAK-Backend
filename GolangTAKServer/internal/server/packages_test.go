package server

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http/httptest"
	"path"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var prefPattern = regexp.MustCompile(`<entry key="([^"]*)" class="[^"]*">([^<]*)</entry>`)

// packageContents returns the files of a data package by name and the settings in its preference file.
func packageContents(t *testing.T, data []byte) (files map[string][]byte, prefs map[string]string) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files, prefs = map[string][]byte{}, map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[path.Base(f.Name)] = content
		if strings.HasSuffix(f.Name, ".pref") {
			for _, entry := range prefPattern.FindAllStringSubmatch(string(content), -1) {
				prefs[entry[1]] = entry[2]
			}
		}
	}
	return files, prefs
}

// ATAK deletes each certificate file as it imports it, so two settings that name one file leave the second without a certificate.
func TestEveryCertificateSettingHasAFileOfItsOwn(t *testing.T) {
	s := newTestServer(t, nil)
	if _, err := s.dir.AddUser("bob", "password-123", false, nil); err != nil {
		t.Fatal(err)
	}
	settings := map[PackageKind][]string{
		PackageEnroll: {"caLocation0", "caLocation"},
		PackageCert:   {"caLocation0", "caLocation", "certificateLocation0", "certificateLocation"},
	}
	for kind, keys := range settings {
		data, _, err := s.BuildPackage(kind, "bob", "tak.example.org")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		files, prefs := packageContents(t, data)
		usedBy := map[string]string{}
		for _, key := range keys {
			file := path.Base(prefs[key])
			if len(files[file]) == 0 {
				t.Errorf("%s: %s names %q, which is not in the package", kind, key, prefs[key])
			}
			if other, taken := usedBy[file]; taken {
				t.Errorf("%s: %s and %s both name %s", kind, other, key, file)
			}
			usedBy[file] = key
		}
	}
}

// ATAK keeps the ports of the server it was given before, so usual ports have to be named as well.
func TestPackagesAndProfilesNameTheWebAndEnrollmentPorts(t *testing.T) {
	s := newTestServer(t, nil)
	if _, err := s.dir.AddUser("bob", "password-123", false, nil); err != nil {
		t.Fatal(err)
	}
	ports := s.Config().Ports
	wanted := map[string]int{
		"apiSecureServerPort":   ports.HTTPS,
		"apiUnsecureServerPort": ports.HTTP,
		"apiCertEnrollmentPort": ports.Enroll,
	}
	check := func(name string, data []byte) {
		t.Helper()
		_, prefs := packageContents(t, data)
		for key, port := range wanted {
			if port == 0 {
				t.Fatalf("the test server has no port for %s", key)
			}
			if prefs[key] != strconv.Itoa(port) {
				t.Errorf("%s: %s is %q instead of %d", name, key, prefs[key], port)
			}
		}
	}
	for _, kind := range []PackageKind{PackageCert, PackageEnroll, PackageTCP} {
		data, _, err := s.BuildPackage(kind, "bob", "tak.example.org")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		check(string(kind), data)
	}
	entries, err := s.buildProfile(httptest.NewRequest("GET", "/Marti/api/tls/profile/enrollment", nil), true, 0)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := buildZip(entries)
	if err != nil {
		t.Fatal(err)
	}
	check("enrollment profile", profile)
}

func TestAPortThatIsOffIsNotNamed(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Ports.Enroll = 0 })
	data, _, err := s.BuildPackage(PackageTCP, "", "tak.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if _, prefs := packageContents(t, data); prefs["apiCertEnrollmentPort"] != "" {
		t.Errorf("the package names enrollment port %q, which is off", prefs["apiCertEnrollmentPort"])
	}
}
