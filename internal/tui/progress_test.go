package tui

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
)

func testProgress() *BuildProgress {
	return &BuildProgress{r: lipgloss.NewRenderer(io.Discard), title: "Installing Demo", done: "Installed Demo"}
}

func TestStepLabel(t *testing.T) {
	cases := map[string]string{
		"FROM docker.io/library/node:24-trixie-slim":                             "fetching node:24-trixie-slim",
		"FROM localhost/spawny-base:abc AS build":                                "starting from the base image",
		"RUN apt-get update  && apt-get install -y curl":                         "running apt-get update",
		"RUN mkdir -p /opt/x && bash -euo pipefail /opt/x/.spawny-install.sh \\": "running install script",
		"COPY install.sh /opt/x/.spawny-install.sh":                              "copying files",
		"ENV HOME=/home/agent":                                                   "configuring image",
		`LABEL io.spawny.managed="true"`:                                         "configuring image",
	}
	for in, want := range cases {
		if got := stepLabel(in); got != want {
			t.Errorf("stepLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProgressFollowsSteps(t *testing.T) {
	p := testProgress()
	out := "STEP 1/4: FROM localhost/spawny-base:abc\n" +
		"STEP 2/4: RUN bash /opt/x/.spawny-install.sh\n" +
		"downloading\r50%\r100%\n" +
		"\x1b[32madded 3 packages\x1b[0m\n" +
		"--> 0123456789ab\n" +
		"partial line without newline"
	// Write in small chunks, as a pipe would.
	for i := 0; i < len(out); i += 7 {
		if _, err := p.Write([]byte(out[i:min(i+7, len(out))])); err != nil {
			t.Fatal(err)
		}
	}
	if p.step != 2 || p.steps != 4 {
		t.Fatalf("step = %d/%d, want 2/4", p.step, p.steps)
	}
	if p.action != "running install script" {
		t.Errorf("action = %q", p.action)
	}
	if p.activity != "added 3 packages" {
		t.Errorf("activity = %q (escape codes and podman bookkeeping must be dropped)", p.activity)
	}
	if !strings.HasSuffix(string(p.log), "partial line without newline") {
		t.Error("the full output must be kept for the failure report")
	}

	lines := p.view(80, 75*time.Second)
	if len(lines) != 3 {
		t.Fatalf("view has %d lines, want 3", len(lines))
	}
	if !strings.Contains(lines[0], "Installing Demo") || !strings.Contains(lines[0], "1m15s") {
		t.Errorf("title line = %q", lines[0])
	}
	if !strings.Contains(lines[1], "25%") || !strings.Contains(lines[1], "step 2/4") {
		t.Errorf("bar line = %q", lines[1])
	}
	if !strings.Contains(lines[2], "running install script · added 3 packages") {
		t.Errorf("activity line = %q", lines[2])
	}
}

func TestProgressViewFitsWidth(t *testing.T) {
	p := testProgress()
	p.Write([]byte("STEP 3/9: RUN " + strings.Repeat("very-long-command ", 20) + "\n"))
	for _, w := range []int{20, 40, 120} {
		for _, l := range p.view(w, time.Second) {
			if got := lipgloss.Width(l); got >= w {
				t.Errorf("width %d: line is %d cells wide (it would wrap): %q", w, got, l)
			}
		}
	}
}

func TestBarScanner(t *testing.T) {
	p := testProgress()
	const width = 12
	for frame := range 40 {
		p.frame = frame
		bar := p.bar(width, 4)
		if n := strings.Count(bar, "■") + strings.Count(bar, "⬝"); n != width {
			t.Fatalf("frame %d: %d cells, want %d: %q", frame, n, width, bar)
		}
		if !strings.HasPrefix(bar, "■■■■") {
			t.Fatalf("frame %d: filled part missing: %q", frame, bar)
		}
		if !strings.Contains(bar[len("■■■■"):], "■") {
			t.Fatalf("frame %d: no scanner over the unfilled part: %q", frame, bar)
		}
	}
	if bar := p.bar(width, width); strings.Contains(bar, "⬝") {
		t.Errorf("a full bar has empty cells: %q", bar)
	}
}

func TestTail(t *testing.T) {
	got := tail("a\n\nb\rc\n\x1b[31md\x1b[0m\n", 3)
	if strings.Join(got, ",") != "b,c,d" {
		t.Errorf("tail = %q", got)
	}
}
