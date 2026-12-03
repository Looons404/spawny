// Package config reads and writes Spawny's user configuration
// (~/.config/spawny/config.yaml on Linux, %AppData%\spawny on Windows).
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

// Config is the user configuration.
type Config struct {
	// Podman overrides the podman executable.
	Podman string `yaml:"podman,omitempty"`
	// Env holds values (usually API keys) passed to harnesses that ask for
	// them, when the variable is not already set in the host environment.
	Env map[string]string `yaml:"env,omitempty"`
	// Harnesses holds per-harness settings.
	Harnesses map[string]HarnessConfig `yaml:"harnesses,omitempty"`
	// AutoLink, when false, stops Spawny from putting a harness's command
	// (claude, codex...) on PATH when it is installed. Default true.
	AutoLink *bool `yaml:"auto_link,omitempty"`
}

// HarnessConfig holds settings for one harness.
type HarnessConfig struct {
	// Env is extra variables for this harness only (forwarded unconditionally).
	Env map[string]string `yaml:"env,omitempty"`
	// Args are prepended to the arguments given on the command line.
	Args []string `yaml:"args,omitempty"`
	// NoLink is set by `spawny unlink`: the harness's command is not put
	// back on PATH automatically.
	NoLink bool `yaml:"no_link,omitempty"`
}

// Dir returns the configuration directory.
func Dir() (string, error) {
	if d := os.Getenv("SPAWNY_CONFIG_DIR"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "spawny"), nil
}

// HarnessDir is where user harness manifests live.
func HarnessDir() string {
	d, err := Dir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "harnesses")
}

func path() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.yaml"), nil
}

// Load reads the configuration; a missing file yields an empty config.
func Load() (*Config, error) {
	c := &Config{}
	p, err := path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return c, nil
}

// Save writes the configuration with owner-only permissions, since it may hold API keys.
func (c *Config) Save() error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Path returns the config file location (for messages).
func Path() string {
	p, _ := path()
	return p
}

// EnvFor resolves the variables to give a harness.
// passEnv are names set on the host (podman copies them itself), and
// secret holds values that come from the config file.
func (c *Config) EnvFor(harnessID string, wanted []string, lookup func(string) (string, bool)) (passEnv []string, secret map[string]string) {
	secret = map[string]string{}
	for _, k := range wanted {
		if v, ok := lookup(k); ok && v != "" {
			passEnv = append(passEnv, k)
			continue
		}
		if v, ok := c.Env[k]; ok && v != "" {
			secret[k] = v
		}
	}
	if hc, ok := c.Harnesses[harnessID]; ok {
		for k, v := range hc.Env {
			secret[k] = v
		}
	}
	sort.Strings(passEnv)
	return passEnv, secret
}

// ArgsFor returns the configured default arguments of a harness.
func (c *Config) ArgsFor(harnessID string) []string {
	return c.Harnesses[harnessID].Args
}

// AutoLinks reports whether installing harnessID should also link its command.
func (c *Config) AutoLinks(harnessID string) bool {
	if c.AutoLink != nil && !*c.AutoLink {
		return false
	}
	return !c.Harnesses[harnessID].NoLink
}

// SetNoLink records whether a harness was unlinked by the user.
func (c *Config) SetNoLink(harnessID string, v bool) {
	hc := c.Harnesses[harnessID]
	if hc.NoLink == v {
		return
	}
	hc.NoLink = v
	if c.Harnesses == nil {
		c.Harnesses = map[string]HarnessConfig{}
	}
	if !v && hc.Env == nil && hc.Args == nil {
		delete(c.Harnesses, harnessID)
		return
	}
	c.Harnesses[harnessID] = hc
}
