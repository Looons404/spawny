package tui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"

	spawny "github.com/looons404/spawny"
)

// Logo canvas in pixels. Each terminal row shows two pixel rows (▀ with
// foreground and background colors), so pixels come out roughly square.
const (
	canvasW = 26
	canvasH = 28
	// perspective strength: how much the near edge grows while turning.
	perspective = 0.15
)

// monoTint colors single-color (white) logos that have a brand color;
// the others follow the terminal's foreground.
var monoTint = map[string]color.NRGBA{
	"kilo": {0xF8, 0xF6, 0x75, 0xFF},
}

// sprite is a decoded logo.
type sprite struct {
	w, h int
	px   []color.NRGBA
}

func (s *sprite) at(x, y int) color.NRGBA { return s.px[y*s.w+x] }

// loadLogo returns the logo of a harness, or the default one.
func loadLogo(id string, dark bool) *sprite {
	f, err := spawny.Logos.Open("logos/" + id + ".png")
	if err != nil {
		if f, err = spawny.Logos.Open("logos/default.png"); err != nil {
			return nil
		}
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil
	}
	b := img.Bounds()
	rgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	s := &sprite{w: b.Dx(), h: b.Dy(), px: make([]color.NRGBA, b.Dx()*b.Dy())}
	mono := true
	for i := range s.px {
		p := rgba.NRGBAAt(i%s.w, i/s.w)
		s.px[i] = p
		if p.A > 0 && (p.R < 200 || p.R != p.G || p.G != p.B) {
			mono = false
		}
	}
	if mono {
		tint, ok := monoTint[id]
		if !ok {
			tint = color.NRGBA{0x1E, 0x1E, 0x1E, 0xFF}
			if dark {
				tint = color.NRGBA{0xEE, 0xEE, 0xEE, 0xFF}
			}
		}
		for i, p := range s.px {
			if p.A > 0 {
				s.px[i] = color.NRGBA{tint.R, tint.G, tint.B, p.A}
			}
		}
	}
	return s
}

// frame computes the canvas pixels of the logo turned by theta radians
// around its vertical axis, like a coin spinning on a table. ok is false
// for transparent pixels.
func (s *sprite) frame(theta float64) (px [canvasH][canvasW]color.NRGBA, ok [canvasH][canvasW]bool) {
	c, sn := math.Cos(theta), math.Sin(theta)
	// Light the face as it turns; the back side is a little darker.
	shade := 0.5 + 0.5*math.Abs(c)
	if c < 0 {
		shade *= 0.8
	}
	hw, hh := float64(s.w)/2, float64(s.h)/2
	for y := 0; y < canvasH; y++ {
		for x := 0; x < canvasW; x++ {
			// Screen position, normalized so the logo spans [-1, 1].
			X := (float64(x) + 0.5 - canvasW/2) / hw
			Y := (float64(y) + 0.5 - canvasH/2) / hh
			// Invert the projection X = u·cos / (1 + u·sin·p), Y = v / (1 + u·sin·p).
			den := c - X*sn*perspective
			if math.Abs(den) < 1e-6 {
				continue
			}
			u := X / den
			v := Y * (1 + u*sn*perspective)
			if u < -1 || u >= 1 || v < -1 || v >= 1 {
				if math.Abs(c) < 0.12 && math.Abs(X) <= 0.6/hw && math.Abs(Y) < 1 {
					// Seen edge-on: draw the coin's rim.
					px[y][x], ok[y][x] = color.NRGBA{0x80, 0x80, 0x88, 0xFF}, true
				}
				continue
			}
			p := s.at(int((u+1)*hw), int((v+1)*hh))
			if p.A < 110 {
				continue
			}
			px[y][x] = color.NRGBA{
				R: uint8(float64(p.R) * shade), G: uint8(float64(p.G) * shade), B: uint8(float64(p.B) * shade), A: 0xFF,
			}
			ok[y][x] = true
		}
	}
	return px, ok
}

// render draws a frame with half-block characters.
func (s *sprite) render(theta float64) string {
	px, ok := s.frame(theta)
	var b strings.Builder
	for y := 0; y < canvasH; y += 2 {
		for x := 0; x < canvasW; x++ {
			top, bot := ok[y][x], ok[y+1][x]
			switch {
			case top && bot:
				b.WriteString(lipgloss.NewStyle().Foreground(hex(px[y][x])).Background(hex(px[y+1][x])).Render("▀"))
			case top:
				b.WriteString(lipgloss.NewStyle().Foreground(hex(px[y][x])).Render("▀"))
			case bot:
				b.WriteString(lipgloss.NewStyle().Foreground(hex(px[y+1][x])).Render("▄"))
			default:
				b.WriteByte(' ')
			}
		}
		if y+2 < canvasH {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func hex(c color.NRGBA) lipgloss.Color {
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B))
}
