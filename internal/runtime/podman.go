// Package runtime is a thin wrapper around the podman command line.
package runtime

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// Podman runs podman commands.
type Podman struct {
	// Bin is the podman executable (name or path).
	Bin string
	// Stdout and Stderr receive build output. Defaults to os.Stdout/os.Stderr.
	Stdout, Stderr io.Writer
}

// New returns a Podman using bin, or "podman" when empty.
func New(bin string) *Podman {
	if bin == "" {
		bin = "podman"
	}
	return &Podman{Bin: bin, Stdout: os.Stdout, Stderr: os.Stderr}
}

// ErrNotFound is returned when the podman binary cannot be found.
var ErrNotFound = errors.New("podman was not found on PATH (install it from https://podman.io, or set SPAWNY_PODMAN)")

// LookPath checks podman is installed.
func (p *Podman) LookPath() (string, error) {
	path, err := exec.LookPath(p.Bin)
	if err != nil {
		return "", ErrNotFound
	}
	return path, nil
}

// Output runs podman and returns trimmed stdout.
func (p *Podman) Output(args ...string) (string, error) {
	cmd := exec.Command(p.Bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", ErrNotFound
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("podman %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimSpace(out.String()), nil
}

// Quiet runs podman and only reports whether it exited 0.
func (p *Podman) Quiet(args ...string) bool {
	cmd := exec.Command(p.Bin, args...)
	return cmd.Run() == nil
}

// ImageExists reports whether an image tag is present locally.
func (p *Podman) ImageExists(tag string) bool {
	return p.Quiet("image", "exists", tag)
}

// VolumeExists reports whether a named volume exists.
func (p *Podman) VolumeExists(name string) bool {
	return p.Quiet("volume", "exists", name)
}

// VolumeRemove deletes a named volume.
func (p *Podman) VolumeRemove(name string) error {
	_, err := p.Output("volume", "rm", "--force", name)
	return err
}

// BuildOptions configures an image build.
type BuildOptions struct {
	ContextDir string
	Tag        string
	NoCache    bool
	// Pull is passed as --pull=<value> (e.g. "missing", "never", "newer").
	Pull   string
	Labels map[string]string
	// Stdout and Stderr, when set, receive the build output instead of the
	// Podman's own writers (e.g. a progress display).
	Stdout, Stderr io.Writer
}

// Build builds an image, streaming output to Stdout/Stderr.
func (p *Podman) Build(o BuildOptions) error {
	args := []string{"build", "-t", o.Tag, "-f", "Containerfile"}
	if o.NoCache {
		args = append(args, "--no-cache")
	}
	if o.Pull != "" {
		args = append(args, "--pull="+o.Pull)
	}
	for k, v := range o.Labels {
		args = append(args, "--label", k+"="+v)
	}
	args = append(args, ".")
	cmd := exec.Command(p.Bin, args...)
	cmd.Dir = o.ContextDir
	cmd.Stdout, cmd.Stderr = p.Stdout, p.Stderr
	if o.Stdout != nil {
		cmd.Stdout = o.Stdout
	}
	if o.Stderr != nil {
		cmd.Stderr = o.Stderr
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building %s: %w", o.Tag, err)
	}
	return nil
}

// Mount is a bind or volume mount.
type Mount struct {
	Type     string // "bind" or "volume"
	Source   string
	Target   string
	ReadOnly bool
}

func (m Mount) flag() string {
	s := "type=" + m.Type + ",src=" + m.Source + ",dst=" + m.Target
	if m.ReadOnly {
		s += ",ro=true"
	}
	return s
}

// Port publishes a container port on the host loopback interface.
type Port struct {
	Host, Container int
}

// RunSpec describes a container launch.
type RunSpec struct {
	Image    string
	Name     string
	Hostname string
	Workdir  string
	Mounts   []Mount
	// PassEnv are variable names copied from the host environment by podman
	// itself (values never appear on the command line).
	PassEnv []string
	// SetEnv are non-secret variables set explicitly.
	SetEnv map[string]string
	// EnvFile holds secret values from the Spawny config.
	EnvFile string
	Ports   []Port
	TTY     bool
	// KeepID maps the host user to the container's agent user (Linux rootless).
	KeepID bool
	// NoLabel disables SELinux labelling so the project dir is not relabelled.
	NoLabel bool
	Labels  map[string]string
	Command []string
}

// Args renders the `podman run` arguments for a spec.
func (s RunSpec) Args() []string {
	args := []string{"run", "--rm", "-i", "--init"}
	if s.TTY {
		args = append(args, "-t")
	}
	if s.Name != "" {
		args = append(args, "--name", s.Name)
	}
	if s.Hostname != "" {
		args = append(args, "--hostname", s.Hostname)
	}
	if s.KeepID {
		args = append(args, "--userns=keep-id:uid=1000,gid=1000")
	}
	if s.NoLabel {
		args = append(args, "--security-opt", "label=disable")
	}
	for _, k := range sortedKeys(s.Labels) {
		args = append(args, "--label", k+"="+s.Labels[k])
	}
	for _, m := range s.Mounts {
		args = append(args, "--mount", m.flag())
	}
	if s.Workdir != "" {
		args = append(args, "-w", s.Workdir)
	}
	for _, k := range s.PassEnv {
		args = append(args, "-e", k)
	}
	for _, k := range sortedKeys(s.SetEnv) {
		args = append(args, "-e", k+"="+s.SetEnv[k])
	}
	if s.EnvFile != "" {
		args = append(args, "--env-file", s.EnvFile)
	}
	for _, p := range s.Ports {
		args = append(args, "-p", "127.0.0.1:"+strconv.Itoa(p.Host)+":"+strconv.Itoa(p.Container))
	}
	args = append(args, s.Image)
	args = append(args, s.Command...)
	return args
}

// Run starts a container attached to the current terminal and returns its exit code.
func (p *Podman) Run(s RunSpec) (int, error) {
	cmd := exec.Command(p.Bin, s.Args()...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
