package config

import "testing"

func TestEnvForPrefersHost(t *testing.T) {
	t.Setenv("SPAWNY_CONFIG_DIR", t.TempDir())
	c := &Config{
		Env: map[string]string{"A": "from-config", "B": "from-config"},
		Harnesses: map[string]HarnessConfig{
			"x": {Env: map[string]string{"EXTRA": "1"}},
		},
	}
	look := func(k string) (string, bool) {
		if k == "A" {
			return "from-host", true
		}
		return "", false
	}
	pass, secret := c.EnvFor("x", []string{"A", "B", "C"}, look)
	if len(pass) != 1 || pass[0] != "A" {
		t.Errorf("pass = %v", pass)
	}
	if secret["B"] != "from-config" || secret["EXTRA"] != "1" || len(secret) != 2 {
		t.Errorf("secret = %v", secret)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	t.Setenv("SPAWNY_CONFIG_DIR", t.TempDir())
	c := &Config{Env: map[string]string{"K": "v"}}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Env["K"] != "v" {
		t.Errorf("round trip lost value: %+v", got)
	}
}

func TestAutoLinks(t *testing.T) {
	c := &Config{}
	if !c.AutoLinks("claude") {
		t.Error("auto links are on by default")
	}
	c.SetNoLink("claude", true)
	if c.AutoLinks("claude") || !c.AutoLinks("codex") {
		t.Error("no_link should only affect claude")
	}
	c.SetNoLink("claude", false)
	if !c.AutoLinks("claude") || len(c.Harnesses) != 0 {
		t.Errorf("relink should clear the entry: %+v", c.Harnesses)
	}
	off := false
	c.AutoLink = &off
	if c.AutoLinks("codex") {
		t.Error("auto_link: false turns links off")
	}
}
