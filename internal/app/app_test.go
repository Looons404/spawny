package app

import (
	"strings"
	"testing"

	"github.com/looons404/spawny/internal/config"
	"github.com/looons404/spawny/internal/harness"
	"github.com/looons404/spawny/internal/runtime"
)

func codex() *harness.Harness {
	return &harness.Harness{
		ID: "codex", Name: "Codex", Install: "x", Command: []string{"codex"},
		Env:           []string{"OPENAI_API_KEY", "UNSET_KEY", "CONFIG_KEY"},
		LoginHeadless: []string{"codex", "login", "--device-auth"},
		Login:         []string{"codex", "login"},
		CallbackPorts: []int{1455},
	}
}

func testApp() *App {
	return &App{
		Config: &config.Config{
			Env: map[string]string{"CONFIG_KEY": "secret", "OPENAI_API_KEY": "ignored"},
			Harnesses: map[string]config.HarnessConfig{
				"codex": {Args: []string{"--default"}},
			},
		},
		Podman: runtime.New("podman"),
	}
}

func linuxHost(portFree bool) Host {
	return Host{
		OS: "linux", Rootless: true, TTY: true,
		LookEnv: func(k string) (string, bool) {
			if k == "OPENAI_API_KEY" {
				return "sk-host", true
			}
			return "", false
		},
		PortFree: func(int) bool { return portFree },
	}
}

func joined(p *Plan) string { return strings.Join(p.Spec.Args(), " ") }

func TestResolveRunLinux(t *testing.T) {
	a := testApp()
	p, err := a.Resolve(Launch{Harness: codex(), Mode: ModeRun, Args: []string{"--model", "x"}, Dir: "/home/me/My Project"},
		"localhost/spawny-codex:1", linuxHost(true), "/tmp/bridge")
	if err != nil {
		t.Fatal(err)
	}
	args := joined(p)
	for _, want := range []string{
		"run --rm -i --init -t",
		"--userns=keep-id:uid=1000,gid=1000",
		"--mount type=bind,src=/home/me/My Project,dst=/workspace/My-Project",
		"--mount type=volume,src=spawny-home-codex,dst=/home/agent",
		"--mount type=bind,src=/tmp/bridge,dst=/run/spawny",
		"-w /workspace/My-Project",
		"-e OPENAI_API_KEY ",
		"-e SPAWNY_BRIDGE_PORTS=1455",
		"-p 127.0.0.1:1455:1455",
		"localhost/spawny-codex:1 codex --default --model x",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in\n%s", want, args)
		}
	}
	if strings.Contains(args, "sk-host") || strings.Contains(args, "secret") {
		t.Errorf("secret value leaked on the command line: %s", args)
	}
	if p.Secrets["CONFIG_KEY"] != "secret" || len(p.Secrets) != 1 {
		t.Errorf("unexpected secrets: %v", p.Secrets)
	}
	if strings.Contains(args, "label=disable") {
		t.Error("label disabled without SELinux")
	}
}

func TestResolveBusyCallbackPortWarns(t *testing.T) {
	p, err := testApp().Resolve(Launch{Harness: codex(), Mode: ModeRun, Dir: "/p"}, "img", linuxHost(false), "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(joined(p), "1455") {
		t.Error("busy port was published")
	}
	if len(p.Warnings) != 1 {
		t.Errorf("expected a warning, got %v", p.Warnings)
	}
}

func TestResolveLoginModes(t *testing.T) {
	a := testApp()
	p, err := a.Resolve(Launch{Harness: codex(), Mode: ModeLogin, Dir: "/p"}, "img", linuxHost(false), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Spec.Command, " "); got != "codex login --device-auth" {
		t.Errorf("headless login command = %q", got)
	}
	if strings.Contains(joined(p), "-p ") {
		t.Error("headless login should not publish ports")
	}

	p, err = a.Resolve(Launch{Harness: codex(), Mode: ModeLoginBrowser, Dir: "/p"}, "img", linuxHost(false), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Spec.Command, " "); got != "codex login" {
		t.Errorf("browser login command = %q", got)
	}
	// Login always publishes the callback port, even if the probe says busy.
	if !strings.Contains(joined(p), "-p 127.0.0.1:1455:1455") {
		t.Error("browser login must publish the callback port")
	}

	noLogin := &harness.Harness{ID: "x", Name: "X", Install: "x", Command: []string{"x"}}
	if _, err := a.Resolve(Launch{Harness: noLogin, Mode: ModeLogin, Dir: "/p"}, "img", linuxHost(true), ""); err == nil {
		t.Error("expected an error for a harness without login")
	}
}

func TestResolveWindows(t *testing.T) {
	host := Host{OS: "windows", Rootless: true, LookEnv: func(string) (string, bool) { return "", false }}
	p, err := testApp().Resolve(Launch{Harness: codex(), Mode: ModeShell, Dir: `C:\Users\me\app`}, "img", host, "")
	if err != nil {
		t.Fatal(err)
	}
	args := joined(p)
	if strings.Contains(args, "keep-id") {
		t.Error("keep-id must not be used on Windows")
	}
	if strings.Contains(args, " -t ") {
		t.Error("tty requested without a terminal")
	}
	if !strings.Contains(args, `src=C:\Users\me\app,dst=/workspace/`) {
		t.Errorf("windows path not mounted: %s", args)
	}
	if !strings.HasSuffix(args, "img bash") {
		t.Errorf("shell mode should run bash: %s", args)
	}
}

func TestResolveShareAndPorts(t *testing.T) {
	h := &harness.Harness{
		ID: "t3code", Name: "T3", Install: "x", Command: []string{"t3"},
		Ports: []int{3773}, OpenURL: "http://localhost:3773",
		Share: []harness.Share{{Harness: "codex", Env: "CODEX_HOME", Path: ".codex"}},
	}
	p, err := testApp().Resolve(Launch{Harness: h, Mode: ModeRun, Dir: "/p"}, "img", linuxHost(true), "")
	if err != nil {
		t.Fatal(err)
	}
	args := joined(p)
	for _, want := range []string{
		"--mount type=volume,src=spawny-home-codex,dst=/mnt/spawny/codex",
		"-e CODEX_HOME=/mnt/spawny/codex/.codex",
		"-p 127.0.0.1:3773:3773",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	if p.OpenURL != "http://localhost:3773" || p.OpenPort != 3773 {
		t.Errorf("open url not planned: %+v", p)
	}
}

func TestWorkspacePath(t *testing.T) {
	cases := map[string]string{
		"/home/me/proj":   "/workspace/proj",
		"/home/me/a b/c ": "/workspace/c",
		"/":               "/workspace/project",
		"/tmp/..hidden":   "/workspace/hidden",
	}
	for in, want := range cases {
		if got := WorkspacePath(in); got != want {
			t.Errorf("WorkspacePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBanner(t *testing.T) {
	got := Banner(codex(), "/workspace/proj", false)
	if got != "> Codex · running via Spawny (/workspace/proj)" {
		t.Errorf("Banner = %q", got)
	}
	if c := Banner(codex(), "/w", true); !strings.Contains(c, "running via Spawny") || !strings.Contains(c, "\x1b[") {
		t.Errorf("colored banner = %q", c)
	}
}
