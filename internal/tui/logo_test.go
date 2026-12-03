package tui

import (
	"io/fs"
	"math"
	"strings"
	"testing"

	spawny "github.com/looons404/spawny"
	"github.com/looons404/spawny/internal/harness"
)

func TestEveryBuiltinHarnessHasALogo(t *testing.T) {
	r, err := harness.Load(spawny.Harnesses, "harnesses", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range r.All() {
		if _, err := fs.Stat(spawny.Logos, "logos/"+h.ID+".png"); err != nil {
			t.Errorf("%s: no logos/%s.png", h.ID, h.ID)
		}
		if s := loadLogo(h.ID, true); s == nil || s.w != 24 || s.h != 24 {
			t.Errorf("%s: bad logo", h.ID)
		}
	}
	if loadLogo("no-such-harness", true) == nil {
		t.Error("unknown harnesses should get the default logo")
	}
}

func count(ok [canvasH][canvasW]bool) (n, minX, maxX int) {
	minX, maxX = canvasW, -1
	for y := range ok {
		for x := range ok[y] {
			if ok[y][x] {
				n++
				minX, maxX = min(minX, x), max(maxX, x)
			}
		}
	}
	return
}

func TestSpinNarrowsAndMirrors(t *testing.T) {
	s := loadLogo("default", true)
	_, front := s.frame(0)
	nFront, l0, r0 := count(front)
	if nFront == 0 || r0-l0+1 < 20 {
		t.Fatalf("front view too small: %d pixels, width %d", nFront, r0-l0+1)
	}
	_, turned := s.frame(math.Pi / 3) // 60°: about half as wide
	_, l1, r1 := count(turned)
	if w := r1 - l1 + 1; w < 9 || w > 16 {
		t.Errorf("width at 60° = %d", w)
	}
	_, edge := s.frame(math.Pi / 2)
	if n, l, r := count(edge); n == 0 || r-l > 1 {
		t.Errorf("edge-on should be a thin rim: %d pixels, %d..%d", n, l, r)
	}
	// The back is the mirror image of the front (the play triangle points left).
	_, back := s.frame(math.Pi)
	for y := 0; y < canvasH; y++ {
		for x := 0; x < canvasW; x++ {
			if back[y][x] != front[y][canvasW-1-x] {
				t.Fatalf("back side is not the mirrored front at %d,%d", x, y)
			}
		}
	}
	if r := s.render(0.4); strings.Count(r, "\n") != canvasH/2-1 {
		t.Errorf("render has %d lines", strings.Count(r, "\n")+1)
	}
}
