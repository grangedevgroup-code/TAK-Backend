package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// storeTestFile saves a file as if this user had uploaded it for these groups.
func storeTestFile(t *testing.T, s *Server, uid, content, submitter string, groups ...string) Resource {
	t.Helper()
	never := func(Resource) bool { return false }
	res, err := s.res.Add(strings.NewReader(content), 0, never, func(hash string, _ int64) (Resource, error) {
		return Resource{UID: firstNonEmpty(uid, hash), Name: "file.txt", Groups: groups, Submitter: submitter, Expiration: -1}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func fileContent(t *testing.T, s *Server, key string) string {
	t.Helper()
	res, ok := s.res.Get(key)
	if !ok {
		return ""
	}
	data, err := s.res.blobs.Read(res.Hash)
	if err != nil {
		return ""
	}
	return string(data)
}

func TestAnUploadCannotReplaceSomeoneElsesFile(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("POST", "/Marti/sync/upload?uid=plan&name=plan.txt", "first plan", "")
	if st, b := bob("POST", "/Marti/sync/upload?uid=plan&name=plan.txt", "forged plan", ""); st != http.StatusOK {
		t.Fatalf("upload: %d %s", st, b)
	}
	if got := fileContent(t, s, "plan"); got != "first plan" {
		t.Errorf("the file now holds %q", got)
	}
	alice("POST", "/Marti/sync/upload?uid=plan&name=plan.txt", "second plan", "")
	if got := fileContent(t, s, "plan"); got != "second plan" {
		t.Errorf("the owner's new version was not saved, the file holds %q", got)
	}
}

func TestAnUploadCannotPoseAsAnotherHash(t *testing.T) {
	s := newTestServer(t, nil)
	bob := missionCaller(t, s, "bob")
	target := strings.Repeat("ab", 32)
	if st, b := bob("POST", "/Marti/sync/missionupload?filename=x.zip&hash="+target, "not that content", ""); st == http.StatusOK && strings.Contains(b, target) {
		t.Errorf("the content was stored under a hash it does not have: %s", b)
	}
	if _, ok := s.res.Get(target); ok {
		t.Error("a file exists under the wrong hash")
	}
}

func TestReplacedFilesStayWhileAMissionListsThem(t *testing.T) {
	s := newTestServer(t, nil)
	alice := missionCaller(t, s, "alice")
	alice("PUT", "/Marti/api/missions/ops?creatorUid=A", "", "")
	alice("POST", "/Marti/sync/upload?uid=kept&name=a.txt", "listed version", "")
	alice("POST", "/Marti/sync/upload?uid=dropped&name=b.txt", "unlisted version", "")
	kept, _ := s.res.Get("kept")
	dropped, _ := s.res.Get("dropped")
	if st, b := alice("PUT", "/Marti/api/missions/ops/contents?creatorUid=A", `{"hashes":["`+kept.Hash+`"]}`, ""); st != http.StatusOK {
		t.Fatalf("contents: %d %s", st, b)
	}
	alice("POST", "/Marti/sync/upload?uid=kept&name=a.txt", "newer", "")
	alice("POST", "/Marti/sync/upload?uid=dropped&name=b.txt", "newer still", "")
	if got := fileContent(t, s, kept.Hash); got != "listed version" {
		t.Errorf("the mission lost its file, found %q", got)
	}
	if s.res.blobs.Exists(dropped.Hash) {
		t.Error("the replaced content is still on disk")
	}
}

func TestOnlyTheSubmitterChangesKeywords(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("POST", "/Marti/sync/upload?uid=plan&name=plan.txt", "plan", "")
	res, _ := s.res.Get("plan")
	path := "/Marti/api/sync/metadata/" + res.Hash + "/keywords"
	if st, _ := bob("PUT", path, `["forged"]`, ""); st != http.StatusForbidden {
		t.Errorf("another user changed the keywords: %d", st)
	}
	if st, _ := alice("PUT", path, `["mine"]`, ""); st != http.StatusOK {
		t.Errorf("the submitter could not change the keywords: %d", st)
	}
}

func TestTheSameContentInTwoGroupsIsFoundForBoth(t *testing.T) {
	s := newTestServer(t, nil)
	bob := missionCaller(t, s, "bob")
	s.dir.EnsureGroup("Red", "", false)
	storeTestFile(t, s, "mine", "same content", "someone", accessTestGroup)
	hash := storeTestFile(t, s, "theirs", "same content", "admin", "Red").Hash
	if st, b := bob("GET", "/Marti/sync/content?hash="+hash, "", ""); st != http.StatusOK || b != "same content" {
		t.Errorf("content: %d %q", st, b)
	}
}

func TestUsersCannotUploadIntoOtherGroups(t *testing.T) {
	s := newTestServer(t, nil)
	bob := missionCaller(t, s, "bob")
	s.dir.EnsureGroup("Red", "", false)
	bob("POST", "/api/files?name=x.txt&groups=Red", "hello", "")
	for _, res := range s.res.All() {
		if containsFold(res.Groups, "Red") {
			t.Errorf("%s was shared with %v", res.Name, res.Groups)
		}
	}
}

func TestACleanupLeavesAnUploadInProgressAlone(t *testing.T) {
	s := newTestServer(t, nil)
	old := storeTestFile(t, s, "old", "shared content", "alice")
	_, err := s.res.Add(strings.NewReader("shared content"), 0, func(Resource) bool { return true }, func(hash string, _ int64) (Resource, error) {
		if err := s.res.Delete(old.UID); err != nil {
			t.Fatal(err)
		}
		return Resource{UID: "new", Name: "new.txt"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.res.blobs.Open(old.Hash)
	if err != nil {
		t.Fatal("the new file lost its content")
	}
	defer f.Close()
	if data, _ := io.ReadAll(f); string(data) != "shared content" {
		t.Errorf("content %q", data)
	}
}
