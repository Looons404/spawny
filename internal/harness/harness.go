// Package harness defines the manifest format describing a coding-agent
// harness and loads the built-in and user-supplied manifests.
package harness

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Harness describes how to install and launch one coding agent.
type Harness struct {
	// ID is the short name used on the command line (e.g. "claude").
	ID string `yaml:"id"`
	// Name is the display name (e.g. "Claude Code").
	Name        string `yaml:"name"`
	Vendor      string `yaml:"vendor"`
	Description string `yaml:"description"`
	Homepage    string `yaml:"homepage"`

	// Install is a bash script run as root when the harness image is built.
	// HOME points to /opt/spawny/<id> during the build, so installers that
	// write to ~/.local/bin stay out of the persistent user home.
	Install string `yaml:"install"`
	// Command is what `spawny run` executes inside the container.
	Command []string `yaml:"command"`
	// Bin is the command name `spawny link` puts on the host PATH to start
	// this harness through Spawny (default: the first word of Command).
	Bin string `yaml:"bin"`
	// Version is the command used to check the install (default: Command + --version).
	Version []string `yaml:"version"`

	// Env lists host environment variables forwarded when set (API keys...).
	Env []string `yaml:"env"`
	// SetEnv are fixed variables set inside the container.
	SetEnv map[string]string `yaml:"set_env"`

	// Login is the interactive login command (browser + localhost callback).
	Login []string `yaml:"login"`
	// LoginHeadless is a login flow that needs no callback (device code, paste code).
	LoginHeadless []string `yaml:"login_headless"`
	// CallbackPorts are localhost ports the harness listens on for OAuth
	// redirects. They are published on the host and bridged inside the container.
	CallbackPorts []int `yaml:"callback_ports"`

	// Ports are published as-is (the app must listen on 0.0.0.0).
	Ports []int `yaml:"ports"`
	// OpenURL is opened in the host browser once the first port answers.
	OpenURL string `yaml:"open_url"`

	// Share mounts the home volume of other harnesses so their logins are reused.
	Share []Share `yaml:"share"`

	Notes string `yaml:"notes"`

	// Source is where the manifest was loaded from ("builtin" or a file path).
	Source string `yaml:"-"`
}

// Share reuses another harness's persistent home inside this one.
type Share struct {
	// Harness is the ID whose home volume is mounted.
	Harness string `yaml:"harness"`
	// Env is set to <mount>/<Path> so the tool finds its config there.
	Env  string `yaml:"env"`
	Path string `yaml:"path"`
}

var (
	idPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	binPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// Validate checks that the manifest is usable.
func (h *Harness) Validate() error {
	if !idPattern.MatchString(h.ID) {
		return fmt.Errorf("invalid id %q (lowercase letters, digits and dashes)", h.ID)
	}
	if h.Name == "" {
		return fmt.Errorf("%s: name is required", h.ID)
	}
	if strings.TrimSpace(h.Install) == "" {
		return fmt.Errorf("%s: install is required", h.ID)
	}
	if len(h.Command) == 0 {
		return fmt.Errorf("%s: command is required", h.ID)
	}
	for _, p := range append(append([]int{}, h.Ports...), h.CallbackPorts...) {
		if p < 1 || p > 65535 {
			return fmt.Errorf("%s: invalid port %d", h.ID, p)
		}
	}
	if h.Bin != "" && !binPattern.MatchString(h.Bin) {
		return fmt.Errorf("%s: invalid bin %q", h.ID, h.Bin)
	}
	for _, s := range h.Share {
		if s.Harness == "" || s.Env == "" {
			return fmt.Errorf("%s: share entries need harness and env", h.ID)
		}
	}
	return nil
}

// VersionCommand returns the command that prints the harness version.
func (h *Harness) VersionCommand() []string {
	if len(h.Version) > 0 {
		return h.Version
	}
	return []string{h.Command[0], "--version"}
}

// Binary is the executable the image must provide.
func (h *Harness) Binary() string { return h.Command[0] }

// ShimName is the host command that starts this harness through Spawny.
func (h *Harness) ShimName() string {
	if h.Bin != "" {
		return h.Bin
	}
	return path.Base(h.Command[0])
}

// Parse decodes one manifest.
func Parse(data []byte, source string) (*Harness, error) {
	var h Harness
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&h); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	h.Source = source
	if err := h.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	return &h, nil
}

// Registry is the set of known harnesses.
type Registry struct {
	byID map[string]*Harness
}

// Load reads the built-in manifests from fsys (a directory of *.yaml files),
// then overlays any manifests found in userDir (which may not exist).
func Load(fsys fs.FS, dir string, userDir string) (*Registry, error) {
	r := &Registry{byID: map[string]*Harness{}}
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !isYAML(e.Name()) {
			continue
		}
		data, err := fs.ReadFile(fsys, dir+"/"+e.Name())
		if err != nil {
			return nil, err
		}
		h, err := Parse(data, "builtin:"+e.Name())
		if err != nil {
			return nil, err
		}
		if _, dup := r.byID[h.ID]; dup {
			return nil, fmt.Errorf("duplicate harness id %q", h.ID)
		}
		r.byID[h.ID] = h
	}
	if userDir != "" {
		if err := r.loadDir(userDir); err != nil {
			return nil, err
		}
	}
	for _, h := range r.byID {
		for _, s := range h.Share {
			if _, ok := r.byID[s.Harness]; !ok {
				return nil, fmt.Errorf("%s shares unknown harness %q", h.ID, s.Harness)
			}
		}
	}
	return r, nil
}

func (r *Registry) loadDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !isYAML(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		h, err := Parse(data, path)
		if err != nil {
			return err
		}
		r.byID[h.ID] = h // user manifests override built-ins
	}
	return nil
}

func isYAML(name string) bool {
	return strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")
}

// Get returns the harness with the given ID.
func (r *Registry) Get(id string) (*Harness, error) {
	h, ok := r.byID[strings.ToLower(id)]
	if !ok {
		return nil, fmt.Errorf("unknown harness %q (run `spawny list`)", id)
	}
	return h, nil
}

// All returns every harness sorted by display name.
func (r *Registry) All() []*Harness {
	out := make([]*Harness, 0, len(r.byID))
	for _, h := range r.byID {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}
