package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/no-dramas/nodramas/internal/steps"
)

// The terminal's own colours, so it suits a light window and a dark one.
var (
	bold   = lipgloss.NewStyle().Bold(true)
	dim    = lipgloss.NewStyle().Faint(true)
	good   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	bad    = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	accent = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	yours  = lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)
	border = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
)

const spin = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"

func (m *Model) View() tea.View {
	v := tea.NewView(m.content())
	v.AltScreen = true
	v.WindowTitle = "nodramas"
	return v
}

func (m *Model) content() string {
	w, h := m.w, m.h
	if w < 50 || h < 16 {
		return fit("Make this window a bit bigger to carry on.\nEverything is still running.", w, h)
	}
	if m.Pane || m.screen != working {
		return m.controls(w, h)
	}
	// Half the screen each: side by side if both halves are readable.
	if w >= 130 {
		left := w / 2
		return lipgloss.JoinHorizontal(lipgloss.Top, m.controls(left, h), m.output(w-left, h))
	}
	top := max(h/2, 14)
	if h < 24 {
		top = h - 6
	}
	return m.controls(w, top) + "\n" + m.output(w, h-top)
}

// output is what the commands print, exactly as a terminal would show it.
func (m *Model) output(w, h int) string {
	m.Out.Resize(w-2, h-2)
	return box("Output", fit(m.Out.Render(), w-2, h-2), dim)
}

// box draws a frame with its name in the top edge around lines that are already
// the right width.
func box(name, body string, style lipgloss.Style) string {
	lines := strings.Split(body, "\n")
	w := lipgloss.Width(lines[0])
	head := "╭─ " + name + " "
	out := []string{style.Render(head + strings.Repeat("─", max(0, w+1-lipgloss.Width(head))) + "╮")}
	for _, l := range lines {
		out = append(out, style.Render("│")+l+style.Render("│"))
	}
	return strings.Join(append(out, style.Render("╰"+strings.Repeat("─", w)+"╯")), "\n")
}

// fit makes s exactly w by h, whatever it was.
func fit(s string, w, h int) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r", ""), "\n")
	out := make([]string, h)
	for i := range out {
		l := ""
		if i < len(lines) {
			l = ansi.Truncate(lines[i], w, "…")
		}
		out[i] = l + "\x1b[0m" + strings.Repeat(" ", max(0, w-ansi.StringWidth(l)))
	}
	return strings.Join(out, "\n")
}

func (m *Model) controls(w, h int) string {
	body, keys := m.page(w-4, h-5)
	title := bold.Render("nodramas")
	if m.Demo {
		title += dim.Render("  demo, nothing is really installed")
	}
	inner := title + "\n\n" + fit(body, w-4, h-5) + "\n" + m.keys(keys, w-4)
	return border.BorderForeground(lipgloss.Color("8")).Render(inner)
}

func (m *Model) keys(keys [][2]string, w int) string {
	keys = append(keys, [2]string{"l", "log"}, [2]string{"q", "quit"})
	var parts []string
	for _, k := range keys {
		parts = append(parts, bold.Render("["+k[0]+"]")+" "+k[1])
	}
	return ansi.Truncate(strings.Join(parts, "  "), w, "…")
}

func wrap(s string, w int) string { return ansi.Wrap(s, w, "") }

func (m *Model) page(w, h int) (string, [][2]string) {
	switch m.screen {
	case rexScreen:
		if m.Rex == "missing" {
			return wrap(bold.Render("Install Rex first?")+"\n\nYour settings are meant to be installed from Rex, and it isn't on this Mac.\n\n"+
					"1. Press o to open the Rex download page\n2. Drag Rex into Applications\n3. Open Rex and run this again there\n\n"+
					dim.Render("Or press return to carry on here, with the output on half the screen."), w),
				[][2]string{{"o", "open Rex page"}, {"return", "carry on here"}}
		}
		return wrap(bold.Render("Rex is installed")+"\n\nQuit, open Rex and run this again there to see the output in a terminal of its own.\n\n"+
				dim.Render("Or press return to carry on here, with the output on half the screen."), w),
			[][2]string{{"return", "carry on here"}}
	case looking:
		return accent.Render(m.spinner()) + " Checking what this Mac already has", nil
	case welcome:
		done := m.done()
		text := good.Render("✓") + " " + bold.Render(fmt.Sprintf("%d of %d steps are done", done, len(m.list))) +
			"\n\nI checked this Mac just now.\n\n"
		if done == len(m.list) {
			text += "There is nothing left to do. Press return to see them."
		} else {
			for _, s := range m.list {
				if s.Status != steps.Done {
					text += "Next: " + s.Title
					break
				}
			}
		}
		return wrap(text, w), [][2]string{{"return", "continue"}}
	}

	side, keys := m.panel(w, h)
	if w >= 72 {
		lw := min(34, w*2/5)
		pw := w - lw - 2
		side, keys = m.panel(pw, h)
		return lipgloss.JoinHorizontal(lipgloss.Top, fit(m.steps(lw, h), lw, h), "  ", fit(side, pw, h)), keys
	}
	ph := min(lipgloss.Height(side), h-5)
	return m.steps(w, h-ph-1) + "\n\n" + fit(side, w, ph), keys
}

func (m *Model) done() (n int) {
	for _, s := range m.list {
		if s.Status == steps.Done {
			n++
		}
	}
	return
}

func (m *Model) spinner() string {
	r := []rune(spin)
	return string(r[m.frame%len(r)])
}

// steps is the list. When it doesn't fit, the finished ones at the top fold into
// one line, and whatever is far below folds into another.
func (m *Model) steps(w, h int) string {
	cur, _ := m.current()
	var lines []string
	first := -1
	for i, s := range m.list {
		if first < 0 && s.Status != steps.Done {
			first = i
		}
		mark, note := dim.Render("○"), ""
		title := s.Title
		switch s.Status {
		case steps.Done:
			mark = good.Render("✓")
		case steps.Running:
			mark, title = accent.Render(m.spinner()), bold.Render(title)
			if s.Progress.Total > 0 {
				note = fmt.Sprintf("%d of %d", s.Progress.Done, s.Progress.Total)
			}
		case steps.Yours:
			mark, note = yours.Render("●"), "your turn"
			if s.Started {
				note = "watching"
			}
		case steps.Failed:
			mark, note = bad.Render("✗"), "failed"
		case steps.Later:
			mark, note = yours.Render("○"), "later"
		default:
			title = dim.Render(title)
		}
		if s.ID == cur.ID {
			title = bold.Render(s.Title)
		}
		title = ansi.Truncate(title, max(5, w-3-len(note)-1), "…")
		gap := w - 2 - ansi.StringWidth(title) - len(note)
		lines = append(lines, mark+" "+title+strings.Repeat(" ", max(1, gap))+dim.Render(note))
	}
	if len(lines) <= h {
		return strings.Join(lines, "\n")
	}
	if first > 1 {
		lines = append([]string{good.Render("✓") + dim.Render(fmt.Sprintf(" %d steps done", first))}, lines[first:]...)
	}
	if len(lines) > h && h > 1 {
		more := len(lines) - h + 1
		lines = append(lines[:h-1], dim.Render(fmt.Sprintf("  %d more", more)))
	}
	return strings.Join(lines, "\n")
}

func (m *Model) panel(w, h int) (string, [][2]string) {
	if m.Runner.Finished() {
		return m.finish(w), m.finishKeys()
	}
	s, ok := m.current()
	run := m.running(w)
	if !ok {
		return run, nil
	}
	var head, text, state string
	var keys [][2]string
	switch {
	case s.Status == steps.Failed:
		head, text = bad.Render("✗ ")+bold.Render(s.Title+" failed"), s.Err
		if s.Try >= steps.Tries {
			state = fmt.Sprintf("Tried %d times. Other steps carry on.", s.Try)
		}
		keys = [][2]string{{"r", "try again"}, {"s", "later"}}
	default:
		head, text = yours.Render("Your turn: ")+bold.Render(s.Title), s.Text
		if s.Err != "" {
			state = s.Err
		}
		if s.Open != "" {
			keys = append(keys, [2]string{"o", "open"})
		}
		switch {
		case s.Kind == steps.Terminal:
			keys = append(keys, [2]string{"return", "start"})
			if state != "" {
				keys = append(keys, [2]string{"d", "it's done"})
			}
		case waitsForMachine(s) && s.Started:
			state = "Watching for it. Not finished yet, " + since(s.Since) + " so far."
			keys = append(keys, [2]string{"d", "it's done"})
		case waitsForMachine(s):
			keys = append(keys, [2]string{"return", "started it"})
		case s.ID == "xcode-licence":
			keys = append(keys, [2]string{"return", "I agree"})
		default:
			keys = append(keys, [2]string{"return", "done"})
		}
		keys = append(keys, [2]string{"s", "later"})
	}
	n := 0
	for _, o := range m.list {
		if wantsPerson(o) {
			n++
		}
	}
	if n > 1 {
		keys = append(keys, [2]string{"tab", "next"})
	}

	tail := ""
	if state != "" {
		tail += "\n\n" + dim.Render(wrap(state, w))
	}
	if run != "" {
		tail += "\n\n" + run
	}
	lines := strings.Split(wrap(text, w), "\n")
	room := max(3, h-2-lipgloss.Height(tail)+1)
	if len(lines) > room {
		m.scroll = min(m.scroll, len(lines)-room+1)
		more := len(lines) - m.scroll - (room - 1)
		lines = lines[m.scroll : m.scroll+room-1]
		note := "↑ to go back up"
		if more > 0 {
			note = fmt.Sprintf("↓ %d more lines", more)
		}
		lines = append(lines, dim.Render(note))
	} else {
		m.scroll = 0
	}
	return ansi.Truncate(head, w, "…") + "\n\n" + strings.Join(lines, "\n") + tail, keys
}

func since(t time.Time) string {
	if d := time.Since(t); d >= time.Minute {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return "less than a minute"
}

func (m *Model) running(w int) string {
	for _, s := range m.list {
		if s.Status != steps.Running {
			continue
		}
		now := s.Progress.Now
		if now == "" {
			now = s.Title
		}
		out := accent.Render(m.spinner()) + " " + ansi.Truncate(now, w-2, "…")
		if s.Try > 1 {
			out += "\n" + dim.Render(fmt.Sprintf("  try %d of %d", s.Try, steps.Tries))
		}
		if t := s.Progress.Total; t > 0 {
			full := min(w, w*s.Progress.Done/t)
			out += "\n" + accent.Render(strings.Repeat("━", full)) + dim.Render(strings.Repeat("─", w-full))
		}
		return out
	}
	return ""
}

func (m *Model) finish(w int) string {
	var left []string
	for _, s := range m.list {
		if s.Status != steps.Done {
			left = append(left, "○ "+s.Title)
		}
	}
	if len(left) == 0 {
		return good.Render("✓ ") + bold.Render("This Mac is set up") + "\n\n" +
			wrap("Open a new terminal window to use it.\n\nRun this again whenever your settings change.", w)
	}
	return bold.Render("Everything else is done") + "\n\nStill to do:\n\n" + strings.Join(left, "\n") +
		"\n\n" + dim.Render(wrap("You can quit. Run this again to come back to them.", w))
}

func (m *Model) finishKeys() [][2]string {
	keys := [][2]string{}
	for _, s := range m.list {
		if s.Status == steps.Later {
			keys = append(keys, [2]string{"r", "do them now"})
			break
		}
	}
	return append(keys, [2]string{"a", "apply settings again"})
}
