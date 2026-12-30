// Package ui draws the installer.
package ui

import (
	"context"
	"os/exec"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/no-dramas/nodramas/internal/steps"
	"github.com/no-dramas/nodramas/internal/term"
)

type Config struct {
	Ctx         context.Context
	Runner      *steps.Runner
	Out         *term.Output
	Interactive func(line string) *exec.Cmd
	OpenLink    func(string)
	Begin       func() // start looking at the machine, and then the work

	// Pane says the output has a terminal of its own, so it isn't drawn here.
	Pane bool
	// Rex is what to say about Rex before starting: "", "missing" or "installed".
	Rex    string
	HasRex func() bool
	Demo   bool
}

type screen int

const (
	rexScreen screen = iota
	looking
	welcome
	working
)

type Model struct {
	Config
	w, h    int
	screen  screen
	list    []steps.View
	focus   string // which of several steps the panel is about, if the person chose
	scroll  int
	resumed bool
	frame   int
}

func New(c Config) *Model {
	m := &Model{Config: c, w: 80, h: 24, screen: looking}
	if c.Rex != "" {
		m.screen = rexScreen
	}
	return m
}

type tick time.Time
type commandEnded struct {
	id  string
	err error
}
type logClosed struct{}

func next() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(t time.Time) tea.Msg { return tick(t) })
}

func (m *Model) Init() tea.Cmd {
	if m.screen == looking {
		m.Begin()
	}
	return next()
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tick:
		m.frame++
		m.refresh()
		return m, next()
	case commandEnded:
		go m.Runner.CommandEnded(m.Ctx, msg.id, msg.err)
	case tea.KeyPressMsg:
		return m, m.key(msg.String())
	}
	return m, nil
}

func (m *Model) refresh() {
	m.list = m.Runner.Steps()
	if m.Pane {
		if w, h, ok := term.ReadPaneSize(m.Out.Path()); ok {
			m.Out.Resize(w, h)
		}
	}
	if m.screen == rexScreen && m.Rex == "missing" && m.frame%7 == 0 && m.HasRex() {
		m.Rex = "installed"
	}
	if m.screen == looking && m.Runner.Ready() {
		m.screen = working
		for _, s := range m.list {
			// Something nodramas itself puts here: this isn't the first time.
			if (s.ID == "settings" || s.ID == "apps") && s.Status == steps.Done {
				m.screen = welcome
			}
		}
		if m.screen == working {
			m.Runner.Resume()
		}
	}
}

// current is the step the panel is about. A failure comes first, then what the
// person hasn't started, then what is only being watched.
func (m *Model) current() (steps.View, bool) {
	if m.focus != "" {
		for _, s := range m.list {
			if s.ID == m.focus && wantsPerson(s) {
				return s, true
			}
		}
	}
	for _, want := range []func(steps.View) bool{
		func(s steps.View) bool { return s.Status == steps.Failed },
		func(s steps.View) bool { return s.Status == steps.Yours && !s.Started },
		func(s steps.View) bool { return s.Status == steps.Yours },
	} {
		for _, s := range m.list {
			if want(s) {
				return s, true
			}
		}
	}
	return steps.View{}, false
}

func wantsPerson(s steps.View) bool { return s.Status == steps.Failed || s.Status == steps.Yours }

func (m *Model) key(k string) tea.Cmd {
	if k == "q" || k == "ctrl+c" {
		return tea.Quit
	}
	if k == "l" {
		return tea.ExecProcess(exec.Command("less", "-R", "+G", m.Out.Path()), func(error) tea.Msg { return logClosed{} })
	}
	switch m.screen {
	case rexScreen:
		switch k {
		case "o":
			if m.Rex == "missing" {
				m.OpenLink(steps.RexPage)
			}
		case "enter":
			m.screen = looking
			m.Begin()
		}
		return nil
	case looking:
		return nil
	case welcome:
		if k == "enter" {
			m.screen = working
			m.Runner.Resume()
		}
		return nil
	}

	switch k {
	case "up", "k":
		m.scroll = max(0, m.scroll-1)
		return nil
	case "down", "j":
		m.scroll++
		return nil
	case "tab":
		m.focusNext()
		return nil
	}
	if m.Runner.Finished() {
		switch k {
		case "r":
			for _, s := range m.list {
				if s.Status == steps.Later {
					m.Runner.Retry(s.ID)
				}
			}
		case "a":
			m.Runner.Again("dotfiles")
		}
		return nil
	}
	s, ok := m.current()
	if !ok {
		return nil
	}
	moved := func() { m.focus, m.scroll = "", 0 }
	switch {
	case s.Status == steps.Failed && k == "r":
		m.Runner.Retry(s.ID)
		moved()
	case k == "s":
		m.Runner.PutOff(s.ID)
		moved()
	case k == "o" && s.Open != "":
		m.OpenLink(s.Open)
	case s.Status != steps.Yours:
	case k == "enter" && s.Kind == steps.Terminal:
		return tea.ExecProcess(m.Interactive(s.Command), func(err error) tea.Msg { return commandEnded{s.ID, err} })
	case k == "enter" && waitsForMachine(s) && !s.Started:
		m.Runner.Start(s.ID)
		moved()
	case k == "enter" && !waitsForMachine(s), k == "d":
		m.Runner.Confirm(s.ID)
		moved()
	}
	return nil
}

// waitsForMachine: return means "I've started it". The licence has a check too,
// but there is nothing to wait for: return is the agreement.
func waitsForMachine(s steps.View) bool {
	return s.Kind == steps.Manual && s.Watched && s.ID != "xcode-licence"
}

func (m *Model) focusNext() {
	now, _ := m.current()
	var ids []string
	at := 0
	for _, s := range m.list {
		if wantsPerson(s) {
			if s.ID == now.ID {
				at = len(ids)
			}
			ids = append(ids, s.ID)
		}
	}
	if len(ids) > 0 {
		m.focus, m.scroll = ids[(at+1)%len(ids)], 0
	}
}
