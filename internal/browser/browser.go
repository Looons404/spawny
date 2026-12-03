// Package browser opens URLs in the host browser on behalf of a container.
//
// Inside the container, xdg-open and $BROWSER point to a shim that appends
// the URL to /run/spawny/open. That directory is a host temp dir mounted into
// the container; Watch polls the file and opens new URLs on the host.
package browser

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Bridge is a host directory shared with the container.
type Bridge struct {
	Dir string
}

// NewBridge creates the shared directory.
func NewBridge() (*Bridge, error) {
	dir, err := os.MkdirTemp("", "spawny-run-")
	if err != nil {
		return nil, err
	}
	// The container user may map to another uid (e.g. Windows/podman machine).
	if err := os.Chmod(dir, 0o777); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return &Bridge{Dir: dir}, nil
}

// Close removes the shared directory.
func (b *Bridge) Close() { os.RemoveAll(b.Dir) }

// Watch opens every URL appended to the shared file until ctx is done.
func (b *Bridge) Watch(ctx context.Context, open func(string) error) {
	file := filepath.Join(b.Dir, "open")
	var offset int64
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		f, err := os.Open(file)
		if err != nil {
			continue
		}
		if _, err := f.Seek(offset, 0); err != nil {
			f.Close()
			continue
		}
		r := bufio.NewReader(f)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				break // partial line: read it again next tick
			}
			offset += int64(len(line))
			if u := strings.TrimSpace(line); u != "" {
				_ = open(u)
			}
		}
		f.Close()
	}
}

// Safe reports whether a URL may be opened on the host. Only http(s) URLs are
// accepted, so a container cannot make the host open local files or apps.
func Safe(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// HostURL rewrites a URL printed inside the container so it works on the
// host: servers bound to all interfaces often print 0.0.0.0 as their address.
func HostURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	switch u.Hostname() {
	case "0.0.0.0", "::":
		if p := u.Port(); p != "" {
			u.Host = "localhost:" + p
		} else {
			u.Host = "localhost"
		}
		return u.String()
	}
	return raw
}

// Open opens a URL in the default browser of the host.
func Open(raw string) error {
	if !Safe(raw) {
		return fmt.Errorf("refusing to open %q (only http and https URLs)", raw)
	}
	raw = HostURL(raw)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", raw)
	case "darwin":
		cmd = exec.Command("open", raw)
	default:
		cmd = exec.Command("xdg-open", raw)
	}
	cmd.Stdout, cmd.Stderr = nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// OpenWhenReady waits until the app answers HTTP on the host port, then opens
// url. A plain TCP dial is not enough: podman's port forwarder accepts
// connections before the app inside the container is listening.
func OpenWhenReady(ctx context.Context, port int, raw string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	probe := fmt.Sprintf("http://127.0.0.1:%d/", port)
	client := &http.Client{Timeout: time.Second}
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(700 * time.Millisecond):
		}
		resp, err := client.Get(probe)
		if err == nil {
			resp.Body.Close()
			_ = Open(raw)
			return
		}
	}
}

// PortFree reports whether a TCP port can be bound on the host loopback.
func PortFree(port int) bool {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}
