package ui

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/no-dramas/nodramas/internal/steps"
	"github.com/no-dramas/nodramas/internal/term"
)

func model(t *testing.T) *Model {
	t.Helper()
	dir := t.TempDir()
	out, err := term.NewOutput(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	store, _ := steps.OpenStore(filepath.Join(dir, "s"))
	never := func(context.Context) bool { return false }
	list := []steps.Step{{ID: "xcode", Title: "Install Xcode", Kind: steps.Manual, Check: never, Open: "x:", Text: strings.Repeat("Some words to wrap. ", 30)}}
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		list = append(list, steps.Step{ID: id, Title: "A step with a rather long name " + id, Kind: steps.Manual, Text: "Do it"})
	}
	r := steps.NewRunner(store, list)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { r.Look(ctx); r.Run(ctx) }()
	m := New(Config{Ctx: ctx, Runner: r, Out: out, HasRex: func() bool { return false },
		Begin: func() {}, OpenLink: func(string) {}, Interactive: func(string) *exec.Cmd { return exec.Command("true") }})
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		m.refresh()
		if s, ok := m.current(); ok && s.Status == steps.Yours {
			return m
		}
	}
	t.Fatal("nothing to do")
	return nil
}

// Every size, every screen: a line too long or a row too many scrolls the
// terminal and wrecks the picture.
func TestScreensFitTheWindow(t *testing.T) {
	m := model(t)
	_, _ = m.Out.Write([]byte("\x1b[31m" + strings.Repeat("long 🍺 ", 60) + "\r\n"))
	for _, pane := range []bool{false, true} {
		for _, s := range []screen{rexScreen, looking, welcome, working} {
			for _, rex := range []string{"missing", "installed"} {
				for _, w := range []int{40, 50, 71, 75, 76, 80, 100, 129, 130, 131, 200} {
					for _, h := range []int{12, 16, 17, 23, 24, 27, 40, 70} {
						m.Pane, m.screen, m.Rex, m.w, m.h = pane, s, rex, w, h
						lines := strings.Split(m.content(), "\n")
						if len(lines) != h {
							t.Fatalf("screen %d at %dx%d is %d rows", s, w, h, len(lines))
						}
						for _, l := range lines {
							if lipgloss.Width(l) != w {
								t.Fatalf("screen %d at %dx%d has a row %d wide: %q", s, w, h, lipgloss.Width(l), l)
							}
						}
					}
				}
			}
		}
	}
}

func TestReturnStartsAWatchedStepAndMovesOn(t *testing.T) {
	m := model(t)
	m.screen = working
	m.key("enter")
	m.refresh()
	if s, _ := m.current(); s.ID != "a" {
		t.Errorf("still on %s", s.ID)
	}
	m.key("enter")
	m.refresh()
	if s, _ := m.current(); s.ID != "b" {
		t.Errorf("still on %s", s.ID)
	}
	m.key("tab")
	if m.focus == "" || m.focus == "b" {
		t.Error("tab didn't move")
	}
}

func TestRexIsNoticedWhenItArrives(t *testing.T) {
	m := model(t)
	m.screen, m.Rex, m.frame = rexScreen, "missing", 0
	if !strings.Contains(m.content(), "Install Rex first") {
		t.Error("doesn't mention Rex")
	}
	m.HasRex = func() bool { return true }
	m.refresh()
	if m.Rex != "installed" {
		t.Error("didn't notice")
	}
}
