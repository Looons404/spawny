package browser

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSafe(t *testing.T) {
	ok := []string{"https://auth.openai.com/oauth/authorize?x=1", "http://localhost:1455/cb"}
	bad := []string{"file:///etc/passwd", "javascript:alert(1)", "calc.exe", "https://", "ms-settings:"}
	for _, u := range ok {
		if !Safe(u) {
			t.Errorf("%s should be allowed", u)
		}
	}
	for _, u := range bad {
		if Safe(u) {
			t.Errorf("%s should be refused", u)
		}
	}
}

func TestWatchOpensAppendedURLs(t *testing.T) {
	b, err := NewBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var mu sync.Mutex
	var got []string
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Watch(ctx, func(u string) error {
		mu.Lock()
		got = append(got, u)
		mu.Unlock()
		return nil
	})
	f, err := os.OpenFile(filepath.Join(b.Dir, "open"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("https://one.example\n")
	f.WriteString("https://two")
	time.Sleep(800 * time.Millisecond)
	f.WriteString(".example\n")
	f.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "https://one.example" || got[1] != "https://two.example" {
		t.Fatalf("got %v", got)
	}
}

func TestHostURL(t *testing.T) {
	cases := map[string]string{
		"http://0.0.0.0:3773/pair#token=x": "http://localhost:3773/pair#token=x",
		"http://[::]:8080/":                "http://localhost:8080/",
		"https://auth.openai.com/a?b=c":    "https://auth.openai.com/a?b=c",
	}
	for in, want := range cases {
		if got := HostURL(in); got != want {
			t.Errorf("HostURL(%q) = %q, want %q", in, got, want)
		}
	}
}
