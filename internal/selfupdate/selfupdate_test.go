package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
)

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// fakeGitHub serves one release; it answers 404 unless the request carries
// wantToken (when set).
func fakeGitHub(t *testing.T, tag string, assets map[string][]byte, wantToken string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantToken != "" && r.Header.Get("Authorization") != "Bearer "+wantToken {
			http.NotFound(w, r)
			return
		}
		switch {
		case r.URL.Path == "/releases/latest" || r.URL.Path == "/releases/tags/"+tag:
			rel := Release{Tag: tag}
			for name := range assets {
				rel.Assets = append(rel.Assets, Asset{Name: name, URL: srv.URL + "/assets/" + name})
			}
			json.NewEncoder(w).Encode(rel)
		case strings.HasPrefix(r.URL.Path, "/assets/"):
			if r.Header.Get("Accept") != "application/octet-stream" {
				t.Errorf("asset requested with Accept %q", r.Header.Get("Accept"))
			}
			b, ok := assets[strings.TrimPrefix(r.URL.Path, "/assets/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testUpdater(srv *httptest.Server, goos string) *Updater {
	return &Updater{API: srv.URL, Client: srv.Client(), UserAgent: "test", OS: goos, Arch: "amd64"}
}

func TestDownloadLinux(t *testing.T) {
	archive := tarGz(t, map[string]string{"README.md": "hi", "spawny": "NEW BINARY"})
	name := "spawny_0.3.0_linux_amd64.tar.gz"
	srv := fakeGitHub(t, "v0.3.0", map[string][]byte{
		name:            archive,
		"checksums.txt": []byte(sum(archive) + "  " + name + "\nabc  other.zip\n"),
	}, "")
	u := testUpdater(srv, "linux")
	rel, err := u.Release("")
	if err != nil {
		t.Fatal(err)
	}
	bin, err := u.Download(rel, func(s string) { t.Errorf("unexpected warning %q", s) })
	if err != nil {
		t.Fatal(err)
	}
	if string(bin) != "NEW BINARY" {
		t.Fatalf("got %q", bin)
	}
}

func TestDownloadWindowsByTag(t *testing.T) {
	archive := zipOf(t, map[string]string{"LICENSE": "x", "spawny.exe": "EXE"})
	srv := fakeGitHub(t, "v0.3.0", map[string][]byte{"spawny_0.3.0_windows_amd64.zip": archive}, "")
	u := testUpdater(srv, "windows")
	rel, err := u.Release("0.3.0")
	if err != nil {
		t.Fatal(err)
	}
	warned := false
	bin, err := u.Download(rel, func(string) { warned = true })
	if err != nil {
		t.Fatal(err)
	}
	if string(bin) != "EXE" || !warned {
		t.Fatalf("got %q, warned=%v", bin, warned)
	}
}

func TestChecksumMismatch(t *testing.T) {
	archive := tarGz(t, map[string]string{"spawny": "NEW"})
	name := "spawny_0.3.0_linux_amd64.tar.gz"
	srv := fakeGitHub(t, "v0.3.0", map[string][]byte{
		name:            archive,
		"checksums.txt": []byte(strings.Repeat("0", 64) + "  " + name + "\n"),
	}, "")
	u := testUpdater(srv, "linux")
	rel, err := u.Release("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.Download(rel, func(string) {}); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v", err)
	}
}

func TestMissingPlatform(t *testing.T) {
	srv := fakeGitHub(t, "v0.3.0", map[string][]byte{"spawny_0.3.0_linux_arm64.tar.gz": nil}, "")
	u := testUpdater(srv, "linux")
	rel, _ := u.Release("")
	if _, err := u.Download(rel, func(string) {}); err == nil || !strings.Contains(err.Error(), "linux/amd64") {
		t.Fatalf("err = %v", err)
	}
}

func TestGHTokenFallback(t *testing.T) {
	srv := fakeGitHub(t, "v0.3.0", nil, "secret")
	u := testUpdater(srv, "linux")
	calls := 0
	u.GHToken = func() string { calls++; return "secret" }
	rel, err := u.Release("")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Tag != "v0.3.0" || calls != 1 {
		t.Fatalf("tag %q, gh asked %d times", rel.Tag, calls)
	}
}

func TestReleaseNotFound(t *testing.T) {
	srv := fakeGitHub(t, "v0.3.0", nil, "")
	u := testUpdater(srv, "linux")
	if _, err := u.Release("v9.9.9"); err == nil || !strings.Contains(err.Error(), "no release v9.9.9") {
		t.Fatalf("err = %v", err)
	}
}

func TestSameVersion(t *testing.T) {
	for _, c := range []struct {
		v, tag string
		want   bool
	}{
		{"0.3.0", "v0.3.0", true},
		{"v0.3.0", "v0.3.0", true},
		{"v0.2.0", "v0.3.0", false},
		{"dev", "v0.3.0", false},
		{"v0.3.0-2-gabcdef", "v0.3.0", false},
	} {
		if got := SameVersion(c.v, c.tag); got != c.want {
			t.Errorf("SameVersion(%q, %q) = %v", c.v, c.tag, got)
		}
	}
}

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "spawny")
	if err := os.WriteFile(exe, []byte("OLD"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := Replace(exe, []byte("NEW")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(exe)
	if string(b) != "NEW" {
		t.Fatalf("content %q", b)
	}
	if goruntime.GOOS != "windows" {
		fi, _ := os.Stat(exe)
		if fi.Mode().Perm() != 0o751 {
			t.Fatalf("mode %v", fi.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
}
