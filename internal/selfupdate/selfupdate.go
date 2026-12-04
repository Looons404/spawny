// Package selfupdate replaces the running spawny binary with a GitHub release,
// the way install.sh and install.ps1 do: same assets, same checksum check.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"
)

// Repo is the GitHub repository releases come from.
const Repo = "looons404/spawny"

// Release is the part of GitHub's release JSON that is used.
type Release struct {
	Tag    string  `json:"tag_name"`
	Assets []Asset `json:"assets"`
}

// Asset is a file attached to a release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"url"` // API URL: download it with Accept: application/octet-stream
}

// Updater downloads releases. Its zero value is not usable: use New.
type Updater struct {
	API       string // https://api.github.com/repos/<owner>/<repo>
	Client    *http.Client
	Token     string // GitHub token, for a private repository
	UserAgent string
	OS, Arch  string
	// GHToken returns a token from the gh CLI, tried once when a request
	// without a token is refused. Nil to never try.
	GHToken func() string
}

// New returns an Updater for this platform. GITHUB_TOKEN or GH_TOKEN is
// used when set; otherwise a logged-in gh CLI is asked when needed.
func New(version string) *Updater {
	tok := os.Getenv("GITHUB_TOKEN")
	if tok == "" {
		tok = os.Getenv("GH_TOKEN")
	}
	return &Updater{
		API:       "https://api.github.com/repos/" + Repo,
		Client:    &http.Client{Timeout: 5 * time.Minute},
		Token:     tok,
		UserAgent: "spawny/" + version,
		OS:        goruntime.GOOS,
		Arch:      goruntime.GOARCH,
		GHToken:   ghAuthToken,
	}
}

func ghAuthToken() string {
	if _, err := exec.LookPath("gh"); err != nil {
		return ""
	}
	out, err := exec.Command("gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// NormalizeTag turns "0.3.0" or "v0.3.0" into "v0.3.0".
func NormalizeTag(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}

// SameVersion reports whether a build version (goreleaser writes "0.3.0",
// `make` writes "v0.3.0") is the release tag.
func SameVersion(version, tag string) bool {
	return version != "" && NormalizeTag(version) == NormalizeTag(tag)
}

// Release fetches a release by tag, or the latest one when tag is empty.
func (u *Updater) Release(tag string) (*Release, error) {
	url := u.API + "/releases/latest"
	if tag != "" {
		url = u.API + "/releases/tags/" + NormalizeTag(tag)
	}
	b, err := u.get(url, "application/vnd.github+json")
	if err != nil {
		var se statusError
		if errors.As(err, &se) && se.code == http.StatusNotFound {
			if tag != "" {
				return nil, fmt.Errorf("no release %s (or the repository is private: set GITHUB_TOKEN or run `gh auth login`)", NormalizeTag(tag))
			}
			return nil, errors.New("no release found (or the repository is private: set GITHUB_TOKEN or run `gh auth login`)")
		}
		return nil, fmt.Errorf("reading release information: %w", err)
	}
	var r Release
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("reading release information: %w", err)
	}
	if r.Tag == "" {
		return nil, errors.New("release information has no tag")
	}
	return &r, nil
}

// ArchiveName is the release archive for this platform, as GoReleaser names it.
func (u *Updater) ArchiveName(tag string) string {
	ext := "tar.gz"
	if u.OS == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("spawny_%s_%s_%s.%s", strings.TrimPrefix(tag, "v"), u.OS, u.Arch, ext)
}

func (r *Release) asset(name string) *Asset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

// Download fetches the release's binary for this platform, checks it against
// checksums.txt and returns the executable's bytes. warn receives non-fatal
// problems (no checksums file).
func (u *Updater) Download(r *Release, warn func(string)) ([]byte, error) {
	name := u.ArchiveName(r.Tag)
	a := r.asset(name)
	if a == nil {
		return nil, fmt.Errorf("release %s has no %s (no build for %s/%s?)", r.Tag, name, u.OS, u.Arch)
	}
	archive, err := u.get(a.URL, "application/octet-stream")
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", name, err)
	}
	if sums := r.asset("checksums.txt"); sums == nil {
		warn("checksums.txt not found: checksum not verified")
	} else if b, err := u.get(sums.URL, "application/octet-stream"); err != nil {
		return nil, fmt.Errorf("downloading checksums.txt: %w", err)
	} else if err := verify(b, name, archive); err != nil {
		return nil, err
	}
	bin := "spawny"
	if u.OS == "windows" {
		bin = "spawny.exe"
		return fromZip(archive, bin)
	}
	return fromTarGz(archive, bin)
}

func verify(sums []byte, name string, data []byte) error {
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("checksums.txt has no entry for %s", name)
	}
	h := sha256.Sum256(data)
	if got := hex.EncodeToString(h[:]); got != want {
		return fmt.Errorf("checksum mismatch for %s", name)
	}
	return nil
}

func fromTarGz(data []byte, bin string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("reading archive: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading archive: %w", err)
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == bin {
			return io.ReadAll(tr)
		}
	}
	return nil, fmt.Errorf("archive has no %s", bin)
}

func fromZip(data []byte, bin string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("reading archive: %w", err)
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || filepath.Base(f.Name) != bin {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}
	return nil, fmt.Errorf("archive has no %s", bin)
}

type statusError struct {
	code int
	url  string
}

func (e statusError) Error() string {
	return fmt.Sprintf("%s: %d %s", e.url, e.code, http.StatusText(e.code))
}

// get fetches url, retrying once with the gh CLI's token when the request was
// refused and no token was set.
func (u *Updater) get(url, accept string) ([]byte, error) {
	b, err := u.fetch(url, accept)
	var se statusError
	if err != nil && u.Token == "" && u.GHToken != nil && errors.As(err, &se) &&
		(se.code == http.StatusNotFound || se.code == http.StatusUnauthorized || se.code == http.StatusForbidden) {
		getTok := u.GHToken
		u.GHToken = nil // ask gh once
		if tok := getTok(); tok != "" {
			u.Token = tok
			return u.fetch(url, accept)
		}
	}
	return b, err
}

func (u *Updater) fetch(url, accept string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", u.UserAgent)
	if u.Token != "" {
		// Go drops this header when a download redirects to another host.
		req.Header.Set("Authorization", "Bearer "+u.Token)
	}
	resp, err := u.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError{resp.StatusCode, url}
	}
	return io.ReadAll(resp.Body)
}

// Executable is the path of the running binary, symlinks resolved.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return exe, nil
}

// Replace puts bin in place of the executable at path. The new file is
// written next to it and renamed over it, so the running process (and any
// other spawny already started) keeps working. On Windows, where a running
// exe cannot be overwritten, the old one is moved to path+".old" first;
// CleanupOld deletes it on a later run.
func Replace(path string, bin []byte) error {
	dir := filepath.Dir(path)
	mode := os.FileMode(0o755)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm() | 0o111
	}
	tmp, err := os.CreateTemp(dir, ".spawny-update-*")
	if err != nil {
		return permHint(err, dir)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once renamed
	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	if goruntime.GOOS != "windows" {
		return permHint(os.Rename(tmpName, path), dir)
	}
	old := path + ".old"
	_ = os.Remove(old)
	if err := os.Rename(path, old); err != nil && !os.IsNotExist(err) {
		return permHint(err, dir)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Rename(old, path) // put the old one back
		return permHint(err, dir)
	}
	return nil
}

// CleanupOld removes the binary a Windows update left behind.
func CleanupOld() {
	if goruntime.GOOS != "windows" {
		return
	}
	if exe, err := Executable(); err == nil {
		_ = os.Remove(exe + ".old")
	}
}

func permHint(err error, dir string) error {
	if err != nil && errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("%w (no write access to %s: run it with sudo, or run the install script again)", err, dir)
	}
	return err
}
