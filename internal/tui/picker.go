// Package tui implements the interactive harness picker.
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/looons404/spawny/internal/harness"
)

// Action is what the user chose to do with the selected harness.
type Action int

const (
	ActionNone Action = iota
	ActionRun
	ActionLogin
	ActionShell
	ActionUpdate
)

// Status of one harness, loaded in the background.
type Status struct {
	Built   bool
	HasHome bool
}

// Result is returned when the picker exits.
type Result struct {
	Harness *harness.Harness
	Action  Action
}

type statusMsg map[string]Status

type model struct {
	all      []*harness.Harness
	filter   string
	cursor   int
	status   map[string]Status
	loadErr  string
	result   Result
	statusFn func() (map[string]Status, error)
}

var (
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	selStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("62"))
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	okStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	helpStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	filterStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
)

// Pick shows the picker. statusFn is called in the background to show which
// harnesses are installed.
func Pick(all []*harness.Harness, statusFn func() (map[string]Status, error)) (Result, error) {
	m := model{all: all, status: map[string]Status{}, statusFn: statusFn}
	out, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	if err != nil {
		return Result{}, err
	}
	return out.(model).result, nil
}

func (m model) Init() tea.Cmd {
	return func() tea.Msg {
		st, err := m.statusFn()
		if err != nil {
			return errMsg(err.Error())
		}
		return statusMsg(st)
	}
}

type errMsg string

func (m model) visible() []*harness.Harness {
	if m.filter == "" {
		return m.all
	}
	f := strings.ToLower(m.filter)
	var out []*harness.Harness
	for _, h := range m.all {
		hay := strings.ToLower(h.ID + " " + h.Name + " " + h.Vendor)
		if strings.Contains(hay, f) {
			out = append(out, h)
		}
	}
	return out
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case statusMsg:
		m.status = msg
	case errMsg:
		m.loadErr = string(msg)
	case tea.KeyMsg:
		vis := m.visible()
		choose := func(a Action) (tea.Model, tea.Cmd) {
			if len(vis) == 0 {
				return m, nil
			}
			m.result = Result{Harness: vis[m.cursor], Action: a}
			return m, tea.Quit
		}
		switch msg.Type {
		case tea.KeyCtrlC, tea.KeyEsc:
			if msg.Type == tea.KeyEsc && m.filter != "" {
				m.filter, m.cursor = "", 0
				return m, nil
			}
			return m, tea.Quit
		case tea.KeyUp, tea.KeyCtrlP:
			if m.cursor > 0 {
				m.cursor--
			}
		case tea.KeyDown, tea.KeyCtrlN:
			if m.cursor < len(vis)-1 {
				m.cursor++
			}
		case tea.KeyEnter:
			return choose(ActionRun)
		case tea.KeyCtrlL:
			return choose(ActionLogin)
		case tea.KeyCtrlS:
			return choose(ActionShell)
		case tea.KeyCtrlU:
			return choose(ActionUpdate)
		case tea.KeyBackspace:
			if len(m.filter) > 0 {
				m.filter = m.filter[:len(m.filter)-1]
				m.cursor = 0
			}
		case tea.KeyRunes, tea.KeySpace:
			m.filter += string(msg.Runes)
			m.cursor = 0
		}
	}
	return m, nil
}

func (m model) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("spawny") + dimStyle.Render("  launch a coding agent in an isolated container") + "\n\n")
	if m.filter != "" {
		b.WriteString(filterStyle.Render("filter: "+m.filter) + "\n\n")
	}
	vis := m.visible()
	if len(vis) == 0 {
		b.WriteString(dimStyle.Render("  no harness matches") + "\n")
	}
	nameW, vendorW := 0, 0
	for _, h := range m.all {
		nameW = max(nameW, len(h.Name))
		vendorW = max(vendorW, len(h.Vendor))
	}
	for i, h := range vis {
		st, known := m.status[h.ID]
		mark := dimStyle.Render("·")
		state := dimStyle.Render("not installed")
		if !known && m.loadErr == "" {
			state = dimStyle.Render("…")
		}
		if st.Built {
			mark = okStyle.Render("●")
			state = okStyle.Render("ready")
		}
		if st.HasHome {
			state += dimStyle.Render(", has data")
		}
		line := fmt.Sprintf("%-*s  %-*s", nameW, h.Name, vendorW, h.Vendor)
		if i == m.cursor {
			line = selStyle.Render(" " + line + " ")
		} else {
			line = " " + line + " "
		}
		b.WriteString(fmt.Sprintf(" %s %s  %s\n", mark, line, state))
	}
	if m.loadErr != "" {
		b.WriteString("\n" + dimStyle.Render("status unavailable: "+m.loadErr) + "\n")
	}
	if len(vis) > 0 && m.cursor < len(vis) {
		if d := vis[m.cursor].Description; d != "" {
			b.WriteString("\n" + dimStyle.Render(d) + "\n")
		}
	}
	b.WriteString("\n" + helpStyle.Render("type to filter · ↑/↓ move · enter run · ctrl+l login · ctrl+s shell · ctrl+u update · esc quit") + "\n")
	return b.String()
}
