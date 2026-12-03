// Package app ties manifests, configuration and podman together: it builds
// harness images and launches containers.
package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	spawny "github.com/looons404/spawny"
	"github.com/looons404/spawny/internal/browser"
	"github.com/looons404/spawny/internal/config"
	"github.com/looons404/spawny/internal/harness"
	"github.com/looons404/spawny/internal/image"
	"github.com/looons404/spawny/internal/runtime"
	"github.com/looons404/spawny/internal/tui"
)

// App is the Spawny engine.
type App struct {
	Registry *harness.Registry
	Config   *config.Config
	Podman   *runtime.Podman
	Base     *image.Context
	// Log receives progress messages.
	Log io.Writer
	// Installed, when set, is called after a harness image is built.
	Installed func(*harness.Harness)
}

// New loads manifests and configuration.
func New() (*App, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	reg, err := harness.Load(spawny.Harnesses, "harnesses", config.HarnessDir())
	if err != nil {
		return nil, err
	}
	base, err := image.BaseContext(spawny.BaseImage, "images/base")
	if err != nil {
		return nil, err
	}
	bin := os.Getenv("SPAWNY_PODMAN")
	if bin == "" {
		bin = cfg.Podman
	}
	return &App{Registry: reg, Config: cfg, Podman: runtime.New(bin), Base: base, Log: os.Stderr}, nil
}

func (a *App) logf(format string, args ...any) {
	fmt.Fprintf(a.Log, "spawny: "+format+"\n", args...)
}

// BaseTag is the tag of the current base image.
func (a *App) BaseTag() string { return image.BaseTag(a.Base) }

// Tag is the tag of a harness image.
func (a *App) Tag(h *harness.Harness) string { return image.HarnessTag(h, a.BaseTag()) }

// Built reports whether the current image of a harness exists.
func (a *App) Built(h *harness.Harness) bool { return a.Podman.ImageExists(a.Tag(h)) }

// LoggedIn reports whether a harness has a persistent home (it has been used).
func (a *App) HasHome(h *harness.Harness) bool {
	return a.Podman.VolumeExists(image.HomeVolume(h.ID))
}

// BuildOptions control EnsureImage.
type BuildOptions struct {
	// Force rebuilds the harness layer without cache (fetches the latest release).
	Force bool
	// ForceBase also rebuilds the base image and pulls a newer upstream image.
	ForceBase bool
}

// EnsureBase builds the base image if needed.
func (a *App) EnsureBase(force bool) error {
	tag := a.BaseTag()
	if !force && a.Podman.ImageExists(tag) {
		return nil
	}
	pull := "missing"
	if force {
		pull = "newer"
	}
	return a.build(a.Base, tag, force, pull, map[string]string{
		image.LabelManaged: "true",
		image.LabelHarness: "base",
	}, buildText{
		plain: fmt.Sprintf("building base image %s (first run only, this takes a minute)", tag),
		title: "Preparing the base image (first run only)",
		done:  "Base image ready",
	})
}

// EnsureImage builds the base and harness images if needed and returns the harness tag.
func (a *App) EnsureImage(h *harness.Harness, o BuildOptions) (string, error) {
	if _, err := a.Podman.LookPath(); err != nil {
		return "", err
	}
	if err := a.EnsureBase(o.ForceBase); err != nil {
		return "", err
	}
	tag := a.Tag(h)
	if !o.Force && !o.ForceBase && a.Podman.ImageExists(tag) {
		return tag, nil
	}
	text := buildText{
		plain: fmt.Sprintf("installing %s into image %s", h.Name, tag),
		title: "Installing " + h.Name,
		done:  "Installed " + h.Name,
	}
	if (o.Force || o.ForceBase) && a.Podman.ImageExists(tag) {
		text.title, text.done = "Updating "+h.Name, "Updated "+h.Name
	}
	ctx := image.HarnessContext(h, a.BaseTag())
	if err := a.build(ctx, tag, o.Force || o.ForceBase, "never", nil, text); err != nil {
		return "", err
	}
	if a.Installed != nil {
		a.Installed(h)
	}
	return tag, nil
}

// buildText is what is shown while an image builds: plain is the log line
// when the output is not a terminal, title and done label the progress bar.
type buildText struct{ plain, title, done string }

func (a *App) build(c *image.Context, tag string, noCache bool, pull string, labels map[string]string, text buildText) error {
	dir, err := os.MkdirTemp("", "spawny-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := c.WriteTo(dir); err != nil {
		return err
	}
	opts := runtime.BuildOptions{
		ContextDir: dir, Tag: tag, NoCache: noCache, Pull: pull, Labels: labels,
	}
	f, isFile := a.Log.(*os.File)
	if !isFile || !colorOK(a.Log) || os.Getenv("SPAWNY_BUILD_OUTPUT") == "raw" {
		a.logf("%s", text.plain)
		return a.Podman.Build(opts)
	}
	p := tui.NewBuildProgress(f, text.title, text.done)
	opts.Stdout, opts.Stderr = p, p
	p.Start()
	err = a.Podman.Build(opts)
	p.Finish(err)
	return err
}

// Mode is what a launch runs.
type Mode int

const (
	// ModeRun runs the harness command.
	ModeRun Mode = iota
	// ModeShell opens bash in the harness container.
	ModeShell
	// ModeLogin runs the headless login flow when there is one.
	ModeLogin
	// ModeLoginBrowser runs the browser login with the callback bridge.
	ModeLoginBrowser
)

// Launch describes one container start.
type Launch struct {
	Harness *harness.Harness
	Mode    Mode
	Args    []string
	// Dir is the host project directory (default: current directory).
	Dir string
}

// Plan is the resolved launch: everything needed to call podman.
type Plan struct {
	Spec     runtime.RunSpec
	Secrets  map[string]string
	Warnings []string
	OpenURL  string
	OpenPort int
}

// Host describes the machine Spawny runs on; it is a parameter so the launch
// plan can be tested for Linux and Windows on any machine.
type Host struct {
	OS       string
	Rootless bool
	SELinux  bool
	TTY      bool
	LookEnv  func(string) (string, bool)
	PortFree func(int) bool
}

// CurrentHost probes the real host.
func (a *App) CurrentHost() Host {
	h := Host{
		OS:       goruntime.GOOS,
		TTY:      term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())),
		LookEnv:  os.LookupEnv,
		PortFree: browser.PortFree,
	}
	if h.OS == "linux" {
		out, err := a.Podman.Output("info", "--format", "{{.Host.Security.Rootless}}")
		h.Rootless = err == nil && out == "true"
		_, err = os.Stat("/sys/fs/selinux/enforce")
		h.SELinux = err == nil
	}
	return h
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// WorkspacePath is where the project directory is mounted in the container.
// Keeping the folder name helps agents that key sessions by directory.
func WorkspacePath(dir string) string {
	name := unsafeName.ReplaceAllString(filepath.Base(filepath.Clean(dir)), "-")
	name = strings.Trim(name, "-.")
	if name == "" {
		name = "project"
	}
	return "/workspace/" + name
}

// Resolve computes the podman run spec for a launch.
func (a *App) Resolve(l Launch, tag string, host Host, bridgeDir string) (*Plan, error) {
	h := l.Harness
	p := &Plan{Secrets: map[string]string{}}

	var cmd []string
	bridgeCallbacks := false
	switch l.Mode {
	case ModeRun:
		cmd = append(append(append([]string{}, h.Command...), a.Config.ArgsFor(h.ID)...), l.Args...)
		bridgeCallbacks = true
	case ModeShell:
		cmd = append([]string{"bash"}, l.Args...)
		bridgeCallbacks = true
	case ModeLogin:
		switch {
		case len(h.LoginHeadless) > 0:
			cmd = h.LoginHeadless
		case len(h.Login) > 0:
			cmd = h.Login
			bridgeCallbacks = true
		default:
			return nil, fmt.Errorf("%s has no separate login command: run `spawny run %s` and sign in from inside it", h.Name, h.ID)
		}
		cmd = append(append([]string{}, cmd...), l.Args...)
	case ModeLoginBrowser:
		if len(h.Login) == 0 {
			return nil, fmt.Errorf("%s has no browser login command", h.Name)
		}
		cmd = append(append([]string{}, h.Login...), l.Args...)
		bridgeCallbacks = true
	}

	dir := l.Dir
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return nil, err
		}
	}
	work := WorkspacePath(dir)

	s := runtime.RunSpec{
		Image:    tag,
		Name:     "spawny-" + h.ID + "-" + randomSuffix(),
		Hostname: "spawny-" + h.ID,
		Workdir:  work,
		TTY:      host.TTY,
		KeepID:   host.OS == "linux" && host.Rootless,
		NoLabel:  host.OS == "linux" && host.SELinux,
		Labels:   map[string]string{image.LabelManaged: "true", image.LabelHarness: h.ID},
		Command:  cmd,
		SetEnv: map[string]string{
			"SPAWNY_HARNESS": h.ID,
		},
	}
	s.Mounts = append(s.Mounts,
		runtime.Mount{Type: "bind", Source: dir, Target: work},
		runtime.Mount{Type: "volume", Source: image.HomeVolume(h.ID), Target: "/home/agent"},
	)
	if bridgeDir != "" {
		s.Mounts = append(s.Mounts, runtime.Mount{Type: "bind", Source: bridgeDir, Target: "/run/spawny"})
	}
	for _, sh := range h.Share {
		mnt := "/mnt/spawny/" + sh.Harness
		s.Mounts = append(s.Mounts, runtime.Mount{Type: "volume", Source: image.HomeVolume(sh.Harness), Target: mnt})
		target := mnt
		if sh.Path != "" {
			target = mnt + "/" + strings.TrimPrefix(sh.Path, "/")
		}
		s.SetEnv[sh.Env] = target
	}

	pass, secrets := a.Config.EnvFor(h.ID, h.Env, host.LookEnv)
	s.PassEnv = pass
	p.Secrets = secrets

	for _, port := range h.Ports {
		s.Ports = append(s.Ports, runtime.Port{Host: port, Container: port})
	}
	if h.OpenURL != "" && len(h.Ports) > 0 && l.Mode == ModeRun {
		p.OpenURL, p.OpenPort = h.OpenURL, h.Ports[0]
	}

	if bridgeCallbacks && len(h.CallbackPorts) > 0 {
		var bridged []string
		for _, port := range h.CallbackPorts {
			mustPublish := l.Mode == ModeLogin || l.Mode == ModeLoginBrowser
			if !mustPublish && host.PortFree != nil && !host.PortFree(port) {
				p.Warnings = append(p.Warnings, fmt.Sprintf(
					"port %d is busy on this machine, so browser sign-in from this session will not work; use `spawny login %s` from a single session", port, h.ID))
				continue
			}
			s.Ports = append(s.Ports, runtime.Port{Host: port, Container: port})
			bridged = append(bridged, strconv.Itoa(port))
		}
		if len(bridged) > 0 {
			s.SetEnv["SPAWNY_BRIDGE_PORTS"] = strings.Join(bridged, " ")
		}
	}
	sort.SliceStable(s.Ports, func(i, j int) bool { return s.Ports[i].Host < s.Ports[j].Host })
	p.Spec = s
	return p, nil
}

// Start resolves and runs a launch, returning the container's exit code.
func (a *App) Start(l Launch) (int, error) {
	tag, err := a.EnsureImage(l.Harness, BuildOptions{})
	if err != nil {
		return 1, err
	}
	bridge, err := browser.NewBridge()
	if err != nil {
		return 1, err
	}
	defer bridge.Close()

	plan, err := a.Resolve(l, tag, a.CurrentHost(), bridge.Dir)
	if err != nil {
		return 1, err
	}
	for _, w := range plan.Warnings {
		a.logf("warning: %s", w)
	}
	if l.Mode == ModeRun {
		fmt.Fprintln(a.Log, Banner(l.Harness, plan.Spec.Workdir, colorOK(a.Log)))
	}

	if len(plan.Secrets) > 0 {
		f, err := writeEnvFile(plan.Secrets)
		if err != nil {
			return 1, err
		}
		defer os.Remove(f)
		plan.Spec.EnvFile = f
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go bridge.Watch(ctx, func(u string) error {
		if err := browser.Open(u); err != nil {
			a.logf("could not open browser: %v", err)
		}
		return nil
	})
	if plan.OpenURL != "" {
		a.logf("%s will open at %s", l.Harness.Name, plan.OpenURL)
		go browser.OpenWhenReady(ctx, plan.OpenPort, plan.OpenURL, 3*time.Minute)
	}
	return a.Podman.Run(plan.Spec)
}

// Banner is the line printed when a harness starts, so it is clear that the
// command runs through Spawny (in a container) and not from a local install.
func Banner(h *harness.Harness, workdir string, color bool) string {
	if !color {
		return fmt.Sprintf("> %s · running via Spawny (%s)", h.Name, workdir)
	}
	return fmt.Sprintf("\x1b[35m▶\x1b[0m \x1b[1m%s\x1b[0m \x1b[2m· running via Spawny (%s)\x1b[0m", h.Name, workdir)
}

func colorOK(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || goruntime.GOOS == "windows" || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func writeEnvFile(vars map[string]string) (string, error) {
	f, err := os.CreateTemp("", "spawny-env-")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil && goruntime.GOOS != "windows" {
		return "", err
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := strings.ReplaceAll(vars[k], "\n", "")
		if _, err := fmt.Fprintf(f, "%s=%s\n", k, v); err != nil {
			return "", err
		}
	}
	return f.Name(), nil
}

func randomSuffix() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Reset deletes the persistent home of a harness (logs it out).
func (a *App) Reset(h *harness.Harness) error {
	return a.Podman.VolumeRemove(image.HomeVolume(h.ID))
}

// Prune removes Spawny images that no longer match a current manifest.
func (a *App) Prune() ([]string, error) {
	out, err := a.Podman.Output("images", "--filter", "label="+image.LabelManaged+"=true",
		"--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{a.BaseTag(): true}
	for _, h := range a.Registry.All() {
		keep[a.Tag(h)] = true
	}
	var removed []string
	for _, line := range strings.Split(out, "\n") {
		tag := strings.TrimSpace(line)
		if tag == "" || keep[tag] || strings.Contains(tag, "<none>") {
			continue
		}
		if _, err := a.Podman.Output("rmi", tag); err != nil {
			a.logf("could not remove %s: %v", tag, err)
			continue
		}
		removed = append(removed, tag)
	}
	return removed, nil
}

// Inventory is everything Spawny created in Podman.
type Inventory struct {
	Containers []string // running or stopped spawny containers
	Images     []string // harness and base images
	Volumes    []string // spawny-home-<id>: logins, tokens, settings, history
}

// Empty reports whether there is nothing to remove.
func (inv Inventory) Empty() bool {
	return len(inv.Containers)+len(inv.Images)+len(inv.Volumes) == 0
}

// List finds Spawny's containers, images and volumes. Only objects carrying
// Spawny's label (or its volume name prefix) are listed, never other ones.
func (a *App) List() (Inventory, error) {
	var inv Inventory
	filter := "label=" + image.LabelManaged + "=true"
	out, err := a.Podman.Output("ps", "--all", "--filter", filter, "--format", "{{.Names}}")
	if err != nil {
		return inv, err
	}
	inv.Containers = lines(out)
	if out, err = a.Podman.Output("images", "--filter", filter, "--format", "{{.ID}} {{.Repository}}:{{.Tag}}"); err != nil {
		return inv, err
	}
	seen := map[string]bool{}
	for _, l := range lines(out) {
		id, name, _ := strings.Cut(l, " ")
		if seen[id] {
			continue
		}
		seen[id] = true
		if strings.Contains(name, "<none>") {
			name = id
		}
		inv.Images = append(inv.Images, name)
	}
	if out, err = a.Podman.Output("volume", "ls", "--format", "{{.Name}}"); err != nil {
		return inv, err
	}
	for _, v := range lines(out) {
		if strings.HasPrefix(v, image.HomeVolume("")) {
			inv.Volumes = append(inv.Volumes, v)
		}
	}
	return inv, nil
}

// Remove deletes an inventory: containers first (they hold the volumes and
// images), then volumes and images. It keeps going and returns the failures.
func (a *App) Remove(inv Inventory) []error {
	var errs []error
	run := func(args ...string) {
		if _, err := a.Podman.Output(args...); err != nil {
			errs = append(errs, err)
		}
	}
	if len(inv.Containers) > 0 {
		run(append([]string{"rm", "--force", "--time", "2"}, inv.Containers...)...)
	}
	if len(inv.Volumes) > 0 {
		run(append([]string{"volume", "rm", "--force"}, inv.Volumes...)...)
	}
	if len(inv.Images) > 0 {
		run(append([]string{"rmi", "--force"}, inv.Images...)...)
	}
	return errs
}

func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
