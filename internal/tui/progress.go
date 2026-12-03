package tui

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// BuildProgress shows an image build as an animated progress bar instead of
// podman's raw output. Podman's output is written to it: the STEP n/m lines
// move the bar and the latest line is shown under it. The whole output is
// kept and shown (its end, plus a log file) only if the build fails.
//
//	⠹ Installing Claude Code  12s
//	  ■■■■■■■■■■■■■■■■■⬝⬝⬝⬝⬝■■■■⬝⬝⬝⬝⬝⬝⬝⬝⬝⬝⬝⬝⬝  57%  step 4/7
//	  › running install script · added 3 packages in 9s
type BuildProgress struct {
	out   *os.File
	r     *lipgloss.Renderer
	title string // "Installing Claude Code"
	done  string // "Installed Claude Code"

	mu       sync.Mutex
	step     int // current step, 1-based; 0 before the first STEP line
	steps    int
	action   string // what the current step does
	activity string // latest output line of the current step
	partial  []byte
	log      []byte
	start    time.Time
	frame    int
	fill     float64 // filled cells shown, eased toward the real value
	drawn    int     // lines currently on screen
	cancel   bool

	stop    chan struct{}
	stopped chan struct{}
	sigs    chan os.Signal
}

const (
	progressFrame = 80 * time.Millisecond
	barMaxWidth   = 36
	barMinWidth   = 10
	logKeep       = 4 << 20 // bytes of build output kept for the failure report
	tailLines     = 20
)

var (
	spinnerFrames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	// The bar goes from purple to pink, like the picker's title.
	barFrom  = rgb{0x7d, 0x56, 0xf4}
	barTo    = rgb{0xff, 0x6a, 0xd5}
	barEmpty = rgb{0x4a, 0x4a, 0x58}

	stepLine = regexp.MustCompile(`STEP (\d+)/(\d+): (.*)`)
)

// NewBuildProgress prepares a progress display on out (a terminal).
// title is shown while it runs, done once it succeeded.
func NewBuildProgress(out *os.File, title, done string) *BuildProgress {
	return &BuildProgress{
		out: out, r: lipgloss.NewRenderer(out),
		title: title, done: done,
	}
}

// Start draws the bar and animates it until Finish.
func (p *BuildProgress) Start() {
	p.start = time.Now()
	p.stop, p.stopped = make(chan struct{}), make(chan struct{})
	// Ctrl+C also reaches podman, which stops the build: keep Spawny alive
	// until then so the display is cleaned up. A second Ctrl+C exits.
	p.sigs = make(chan os.Signal, 2)
	signal.Notify(p.sigs, os.Interrupt)
	fmt.Fprint(p.out, "\x1b[?25l") // hide the cursor
	go p.loop()
}

func (p *BuildProgress) loop() {
	defer close(p.stopped)
	t := time.NewTicker(progressFrame)
	defer t.Stop()
	p.redraw()
	for {
		select {
		case <-p.stop:
			return
		case <-p.sigs:
			p.mu.Lock()
			again := p.cancel
			p.cancel = true
			p.mu.Unlock()
			if again {
				fmt.Fprint(p.out, "\r\n\x1b[?25h")
				os.Exit(130)
			}
		case <-t.C:
			p.redraw()
		}
	}
}

// Write receives podman's output.
func (p *BuildProgress) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.log = append(p.log, b...)
	if len(p.log) > logKeep {
		p.log = p.log[len(p.log)-logKeep:]
	}
	p.partial = append(p.partial, b...)
	for {
		i := bytes.IndexAny(p.partial, "\r\n")
		if i < 0 {
			break
		}
		p.line(string(p.partial[:i]))
		p.partial = p.partial[i+1:]
	}
	return len(b), nil
}

// line handles one line of build output. Callers hold p.mu.
func (p *BuildProgress) line(s string) {
	s = strings.TrimSpace(clean(s))
	if s == "" {
		return
	}
	if m := stepLine.FindStringSubmatch(s); m != nil {
		p.step, _ = strconv.Atoi(m[1])
		p.steps, _ = strconv.Atoi(m[2])
		p.action = stepLabel(m[3])
		p.activity = ""
		return
	}
	switch {
	case strings.HasPrefix(s, "--> Using cache"):
		p.activity = "cached"
	case strings.HasPrefix(s, "-->"), strings.HasPrefix(s, "COMMIT"),
		strings.HasPrefix(s, "Successfully tagged"), isImageID(s):
		// podman bookkeeping, not worth showing
	default:
		p.activity = s
	}
}

func (p *BuildProgress) redraw() {
	p.mu.Lock()
	defer p.mu.Unlock()
	width := 80
	if w, _, err := term.GetSize(int(p.out.Fd())); err == nil && w > 0 {
		width = w
	}
	p.frame++
	p.paint(p.view(width, time.Since(p.start)))
}

// paint replaces the lines drawn last time with lines. Callers hold p.mu.
func (p *BuildProgress) paint(lines []string) {
	var b strings.Builder
	if p.drawn > 1 {
		fmt.Fprintf(&b, "\x1b[%dA", p.drawn-1)
	}
	b.WriteString("\r")
	for i, l := range lines {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("\x1b[2K" + l)
	}
	// Clear lines left over from a taller previous frame.
	for i := len(lines); i < p.drawn; i++ {
		b.WriteString("\n\x1b[2K")
	}
	if extra := p.drawn - len(lines); extra > 0 {
		fmt.Fprintf(&b, "\x1b[%dA", extra)
	}
	p.drawn = len(lines)
	fmt.Fprint(p.out, b.String())
}

// view renders one frame. Callers hold p.mu.
func (p *BuildProgress) view(width int, elapsed time.Duration) []string {
	accent := p.r.NewStyle().Foreground(lipgloss.Color(barTo.hex()))
	bold := p.r.NewStyle().Bold(true)
	dim := p.r.NewStyle().Foreground(lipgloss.Color("245"))
	faint := p.r.NewStyle().Foreground(lipgloss.Color("240"))

	spin := string(spinnerFrames[p.frame%len(spinnerFrames)])
	head := accent.Render(spin) + " " + bold.Render(p.title) + "  " + faint.Render(clock(elapsed))
	if p.cancel {
		head += "  " + dim.Render("stopping…")
	}

	barW := min(barMaxWidth, max(barMinWidth, width-24))
	done := 0.0
	if p.steps > 0 {
		done = float64(p.step-1) / float64(p.steps)
	}
	target := done * float64(barW)
	p.fill += (target - p.fill) * 0.35
	if math.Abs(target-p.fill) < 0.05 {
		p.fill = target
	}
	stats := fmt.Sprintf("%3d%%", int(math.Round(done*100)))
	if p.steps > 0 {
		stats += fmt.Sprintf("  step %d/%d", p.step, p.steps)
	}
	bar := "  " + p.bar(barW, int(math.Round(p.fill))) + "  " + dim.Render(stats)

	act := p.action
	if act == "" {
		act = "starting podman build"
	}
	info := "  " + accent.Render("›") + " " + dim.Render(act)
	if p.activity != "" {
		info += faint.Render(" · " + p.activity)
	}

	lines := []string{head, bar, info}
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, width-1, "…")
	}
	return lines
}

// bar renders width cells: filled ones as a gradient, then a scanner
// sweeping back and forth over the rest while the build works.
func (p *BuildProgress) bar(width, filled int) string {
	filled = min(max(filled, 0), width)
	rest := width - filled
	head, dir := -1, 1
	if rest > 0 {
		if rest == 1 {
			head = 0
		} else {
			period := 2 * (rest - 1)
			pos := p.frame % period
			head = pos
			if pos >= rest {
				head, dir = period-pos, -1
			}
		}
	}
	const trail = 5
	var b strings.Builder
	for i := range width {
		c := barFrom.mix(barTo, float64(i)/float64(max(width-1, 1)))
		if i < filled {
			b.WriteString(p.cell("■", c))
			continue
		}
		j := i - filled
		// distance behind the scanner's head, in its direction of travel
		d := (head - j) * dir
		if head >= 0 && d >= 0 && d < trail {
			k := float64(d) / trail
			b.WriteString(p.cell("■", c.mix(barEmpty, k*k)))
			continue
		}
		b.WriteString(p.cell("⬝", barEmpty))
	}
	return b.String()
}

func (p *BuildProgress) cell(s string, c rgb) string {
	return p.r.NewStyle().Foreground(lipgloss.Color(c.hex())).Render(s)
}

// Finish stops the animation and leaves one summary line, plus the end of
// the build output when err is not nil.
func (p *BuildProgress) Finish(err error) {
	close(p.stop)
	<-p.stopped
	signal.Stop(p.sigs)

	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.partial) > 0 {
		p.line(string(p.partial))
		p.partial = nil
	}
	took := p.r.NewStyle().Foreground(lipgloss.Color("240"))
	elapsed := clock(time.Since(p.start))
	var lines []string
	switch {
	case err == nil:
		ok := p.r.NewStyle().Foreground(lipgloss.Color("42")).Bold(true)
		lines = []string{ok.Render("✓") + " " + p.done + took.Render("  "+elapsed)}
	case p.cancel:
		bad := p.r.NewStyle().Foreground(lipgloss.Color("203")).Bold(true)
		lines = []string{bad.Render("✗") + " Cancelled: " + lowerFirst(p.title) + took.Render("  "+elapsed)}
	default:
		bad := p.r.NewStyle().Foreground(lipgloss.Color("203")).Bold(true)
		dim := p.r.NewStyle().Foreground(lipgloss.Color("245"))
		head := bad.Render("✗") + " " + p.title + " failed"
		if p.steps > 0 {
			head += dim.Render(fmt.Sprintf(" at step %d/%d (%s)", p.step, p.steps, p.action))
		}
		lines = append(lines, head+took.Render("  "+elapsed))
		for _, l := range tail(string(p.log), tailLines) {
			lines = append(lines, dim.Render("  │ ")+l)
		}
		if path := p.saveLog(); path != "" {
			lines = append(lines, dim.Render("  full build log: "+path))
		}
	}
	p.paint(lines[:1])
	if len(lines) > 1 {
		fmt.Fprint(p.out, "\n"+strings.Join(lines[1:], "\n"))
	}
	fmt.Fprint(p.out, "\n\x1b[?25h")
	p.drawn = 0
}

func (p *BuildProgress) saveLog() string {
	f, err := os.CreateTemp("", "spawny-build-*.log")
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := f.Write(p.log); err != nil {
		return ""
	}
	return f.Name()
}

// stepLabel describes a Containerfile instruction in a few words.
func stepLabel(instr string) string {
	verb, rest, _ := strings.Cut(strings.TrimSpace(instr), " ")
	rest = strings.Join(strings.Fields(rest), " ")
	switch strings.ToUpper(verb) {
	case "FROM":
		if strings.HasPrefix(rest, "localhost/spawny-base") {
			return "starting from the base image"
		}
		img := rest
		if i := strings.LastIndex(img, "/"); i >= 0 {
			img = img[i+1:]
		}
		img, _, _ = strings.Cut(img, " ")
		return "fetching " + img
	case "RUN":
		if strings.Contains(rest, ".spawny-install.sh") {
			return "running install script"
		}
		cmd, _, _ := strings.Cut(rest, "&&")
		return "running " + strings.TrimSpace(cmd)
	case "COPY", "ADD":
		return "copying files"
	case "":
		return "working"
	}
	return "configuring image"
}

// clean drops escape sequences and control characters from a line.
func clean(s string) string {
	s = ansi.Strip(s)
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

var imageID = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

func isImageID(s string) bool { return imageID.MatchString(s) }

func tail(s string, n int) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n") {
		if l = strings.TrimRight(clean(l), " "); l != "" {
			out = append(out, l)
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

func clock(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

type rgb struct{ r, g, b uint8 }

func (c rgb) mix(o rgb, t float64) rgb {
	f := func(a, b uint8) uint8 { return uint8(math.Round(float64(a) + (float64(b)-float64(a))*t)) }
	return rgb{f(c.r, o.r), f(c.g, o.g), f(c.b, o.b)}
}

func (c rgb) hex() string { return fmt.Sprintf("#%02x%02x%02x", c.r, c.g, c.b) }
