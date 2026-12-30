// Package secretsui is the screens for making and restoring a secrets backup.
package secretsui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/no-dramas/nodramas/internal/secrets"
)

type Config struct {
	Home     string
	StateDir string
	// ListFile is secrets.txt in the config repo, or "" when there is no repo.
	ListFile string
	List     []string
	Status   secrets.Status
	Managed  secrets.Managed // what the config repo saves

	Restore bool
	File    string // the backup to restore, if the person named one

	Reveal func(path string) // show a file in Finder
}

type screen int

const (
	choose screen = iota // what to back up
	adding               // something it didn't find
	place                // where to keep it
	pick                 // which backup to restore
	password
	again
	working
	plan // what a restore would do
	done
)

type Model struct {
	Config
	w, h   int
	screen screen
	cursor int
	frame  int

	items   []secrets.Item
	places  []secrets.Place
	backups []string

	typed, first string
	problem      string
	task         string

	opened  *secrets.Opened
	replace bool
	result  secrets.Result
	count   int
	listErr error

	path  string // being typed on the adding screen
	repo  secrets.Repo
	saved string // what came of saving the list to git
}

func New(c Config) *Model {
	m := &Model{Config: c, w: 80, h: 24}
	if !c.Restore {
		m.items = secrets.Items(c.Home, c.List)
		m.places = secrets.Places(c.Home)
		return m
	}
	m.screen = pick
	if c.File != "" {
		m.screen = password
	}
	m.backups = secrets.Backups(c.Home)
	return m
}

type tick time.Time
type backedUp struct {
	result  secrets.Result
	listErr error
	repo    secrets.Repo
	err     error
}
type listSaved struct {
	committed, pushed bool
	err               error
}
type opened struct {
	o   *secrets.Opened
	err error
}
type restored struct {
	n   int
	err error
}

func next() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(t time.Time) tea.Msg { return tick(t) })
}

func (m *Model) Init() tea.Cmd { return next() }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tick:
		m.frame++
		if m.screen == pick && m.frame%14 == 0 {
			// It may still be downloading.
			m.backups = secrets.Backups(m.Home)
			m.cursor = min(m.cursor, max(0, len(m.backups)-1))
		}
		return m, next()
	case tea.PasteMsg:
		if m.typing() {
			m.typed += strings.TrimRight(msg.Content, "\r\n")
		}
		if m.screen == adding {
			m.path += strings.TrimRight(msg.Content, "\r\n")
		}
	case tea.KeyPressMsg:
		return m, m.key(msg.String(), msg.Key().Text)
	case backedUp:
		m.forget()
		if msg.err != nil {
			m.screen, m.problem = place, msg.err.Error()
			return m, nil
		}
		m.screen, m.result, m.listErr, m.repo = done, msg.result, msg.listErr, msg.repo
	case listSaved:
		m.screen = done
		m.listSaved(msg)
	case opened:
		m.forget()
		if msg.err != nil {
			m.problem = msg.err.Error()
			m.screen = password
			if !errors.Is(msg.err, secrets.ErrPassword) {
				m.screen, m.File = pick, ""
			}
			return m, nil
		}
		m.screen, m.opened = plan, msg.o
	case restored:
		m.count = msg.n
		if msg.err != nil {
			m.screen, m.problem = plan, msg.err.Error()
			return m, nil
		}
		m.screen = done
	}
	return m, nil
}

func (m *Model) typing() bool { return m.screen == password || m.screen == again }

func (m *Model) forget() { m.typed, m.first = "", "" }

func (m *Model) chosen() (paths []string) {
	for _, i := range m.items {
		if i.On {
			paths = append(paths, i.Path)
		}
	}
	return
}

func (m *Model) key(k, text string) tea.Cmd {
	if k == "ctrl+c" {
		return tea.Quit
	}
	if m.typing() {
		return m.passwordKey(k, text)
	}
	if m.screen == adding {
		m.addKey(k, text)
		return nil
	}
	if m.screen == working {
		return nil // stopping half way through a write helps nobody
	}
	if k == "q" {
		return tea.Quit
	}
	rows := map[screen]int{choose: len(m.items), place: len(m.places), pick: len(m.backups)}[m.screen]
	switch k {
	case "up", "k":
		m.cursor = max(0, m.cursor-1)
		return nil
	case "down", "j":
		m.cursor = min(max(0, rows-1), m.cursor+1)
		return nil
	}
	switch m.screen {
	case choose:
		switch k {
		case "space", " ":
			if rows > 0 {
				m.items[m.cursor].On = !m.items[m.cursor].On
			}
		case "a":
			m.path, m.problem, m.screen = "", "", adding
		case "enter":
			if len(m.chosen()) == 0 {
				m.problem = "Choose at least one thing to back up."
				return nil
			}
			m.show(place)
		}
	case place:
		switch k {
		case "esc":
			m.show(choose)
		case "enter":
			if rows > 0 {
				m.File = m.places[m.cursor].Dir
				m.show(password)
			}
		}
	case pick:
		if k == "enter" && rows > 0 {
			m.File = m.backups[m.cursor]
			m.show(password)
		}
	case plan:
		switch k {
		case "r":
			if len(m.opened.Different) > 0 {
				m.replace = !m.replace
			}
		case "enter":
			if !m.writes() {
				return tea.Quit
			}
			m.screen, m.task, m.problem = working, "Putting your secrets in place", ""
			return func() tea.Msg {
				n, err := m.opened.Restore(m.Home, m.StateDir, m.replace)
				return restored{n, err}
			}
		}
	case done:
		if k == "o" && m.result.File != "" {
			m.Reveal(m.result.File)
		}
		if k == "c" && m.canSave() {
			m.screen, m.task, m.problem, m.saved = working, "Saving the list to your config repo", "", ""
			return func() tea.Msg {
				c, p, err := secrets.SaveList(m.ListFile)
				return listSaved{c, p, err}
			}
		}
		if k == "enter" {
			return tea.Quit
		}
	}
	return nil
}

// canSave says whether there is a list to commit and a branch to put it on.
func (m *Model) canSave() bool {
	return m.result.File != "" && m.listErr == nil && m.repo.Unsaved && m.repo.Branch != ""
}

func (m *Model) listSaved(r listSaved) {
	byHand := "git -C " + m.short(filepath.Dir(m.ListFile))
	switch {
	case r.err != nil && r.committed:
		m.problem = "The list is committed, but pushing it failed:\n" + r.err.Error() + "\nTry again, or run: " + byHand + " push"
	case r.err != nil:
		m.problem = "The list couldn't be committed:\n" + r.err.Error()
	default:
		m.repo.Unsaved = false
		m.saved = "The list is committed and pushed."
		if !r.pushed {
			m.saved = "The list is committed. That repo is only on this machine. To keep it in a private GitHub repo:\ncd " +
				m.short(filepath.Dir(m.ListFile)) + " && gh repo create --private --source . --push"
		}
	}
}

func (m *Model) addKey(k, text string) {
	switch k {
	case "esc":
		m.screen, m.problem = choose, ""
	case "backspace":
		_, n := utf8.DecodeLastRuneInString(m.path)
		m.path = m.path[:len(m.path)-n]
	case "ctrl+u":
		m.path = ""
	case "enter":
		p, err := secrets.Path(m.Home, m.path)
		if err != nil {
			m.problem = "That can't be added: " + err.Error() + "."
			return
		}
		m.screen, m.problem = choose, ""
		for i := range m.items {
			if m.items[i].Path == p {
				m.items[i].On, m.cursor = true, i
				return
			}
		}
		m.items = append(m.items, secrets.Item{Path: p, On: true})
		m.cursor = len(m.items) - 1
	default:
		m.path += text
	}
}

func (m *Model) writes() bool {
	return len(m.opened.New) > 0 || m.replace && len(m.opened.Different) > 0
}

func (m *Model) show(s screen) { m.screen, m.cursor, m.problem = s, 0, "" }

func (m *Model) passwordKey(k, text string) tea.Cmd {
	switch k {
	case "esc":
		m.forget()
		if m.Restore {
			m.show(pick)
		} else {
			m.show(place)
		}
		return nil
	case "backspace":
		_, n := utf8.DecodeLastRuneInString(m.typed)
		m.typed = m.typed[:len(m.typed)-n]
		return nil
	case "ctrl+u":
		m.typed = ""
		return nil
	case "enter":
		if m.Restore {
			if m.typed == "" {
				return nil
			}
			home, file, pw := m.Home, m.File, m.typed
			m.screen, m.task, m.problem = working, "Opening the backup", ""
			return func() tea.Msg {
				o, err := secrets.Open(home, file, pw)
				return opened{o, err}
			}
		}
		if m.screen == password {
			if err := secrets.CheckPassword(m.typed); err != nil {
				m.problem = err.Error()
				return nil
			}
			m.first, m.typed = m.typed, ""
			m.show(again)
			return nil
		}
		if m.typed != m.first {
			m.forget()
			m.show(password)
			m.problem = "Those two were different. Type it again."
			return nil
		}
		pw, dir, paths := m.typed, m.File, m.chosen()
		m.screen, m.task, m.problem = working, "Locking the file and checking that it opens", ""
		return func() tea.Msg {
			r, err := secrets.Backup(m.Home, m.StateDir, paths, pw, dir)
			var listErr error
			if err == nil && m.ListFile != "" && m.listChanged() {
				listErr = secrets.WriteList(m.ListFile, paths)
			}
			var repo secrets.Repo
			if err == nil && m.ListFile != "" {
				repo = secrets.LookRepo(m.ListFile)
			}
			return backedUp{r, listErr, repo, err}
		}
	}
	m.typed += text
	return nil
}

func (m *Model) listChanged() bool {
	for _, i := range m.items {
		if i.On != i.Listed {
			return true
		}
	}
	return false
}

// --- drawing ------------------------------------------------------------------

var (
	bold   = lipgloss.NewStyle().Bold(true)
	dim    = lipgloss.NewStyle().Faint(true)
	good   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	bad    = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	accent = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	border = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("8")).Padding(0, 1)
)

func (m *Model) View() tea.View {
	v := tea.NewView(m.content())
	v.AltScreen = true
	v.WindowTitle = "nodramas secrets"
	return v
}

func (m *Model) content() string {
	if m.w < 50 || m.h < 16 {
		return fit("Make this window a bit bigger to carry on.", m.w, m.h)
	}
	w, h := m.w-4, m.h-5
	body, keys := m.page(w, h)
	title := "Back up your secrets"
	if m.Restore {
		title = "Restore your secrets"
	}
	var parts []string
	for _, k := range keys {
		parts = append(parts, bold.Render("["+k[0]+"]")+" "+k[1])
	}
	foot := ansi.Truncate(strings.Join(parts, "  "), w, "…")
	return border.Render(bold.Render(title) + "\n\n" + fit(body, w, h) + "\n" + foot)
}

// fit makes s exactly w by h, whatever it was.
func fit(s string, w, h int) string {
	lines := strings.Split(s, "\n")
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

func (m *Model) short(p string) string {
	if rel, err := filepath.Rel(m.Home, p); err == nil && filepath.IsLocal(rel) {
		return "~/" + rel
	}
	return p
}

// rows shows as much of a list as fits, around the cursor.
func (m *Model) rows(lines []string, h int) string {
	h = max(1, h)
	from := 0
	if len(lines) > h {
		from = min(max(0, m.cursor-h/2), len(lines)-h)
	}
	var out []string
	for i := from; i < min(len(lines), from+h); i++ {
		mark := "  "
		if i == m.cursor {
			mark = accent.Render("› ")
		}
		out = append(out, mark+lines[i])
	}
	return strings.Join(out, "\n")
}

func (m *Model) page(w, h int) (string, [][2]string) {
	wrap := func(s string) string { return ansi.Wrap(s, w, "") }
	problem := ""
	if m.problem != "" {
		problem = "\n\n" + bad.Render(wrap(m.problem))
	}
	list := func(top string, lines []string, bottom string) string {
		top, bottom = wrap(top), problem+bottom
		room := h - lipgloss.Height(top) - 1 - strings.Count(bottom, "\n")
		return top + "\n\n" + m.rows(lines, room) + bottom
	}
	quit := [2]string{"q", "quit"}
	move := [2]string{"↑↓", "move"}

	switch m.screen {
	case choose:
		var lines []string
		for _, i := range m.items {
			box, note, tag := "[ ]", "", ""
			if i.What != "" {
				note = "  " + i.What
			}
			if i.On {
				box = good.Render("[✓]")
			}
			switch {
			case i.Missing:
				note = "  not on this machine"
			case i.SignIn:
				note += " sign-in, or just sign in again"
			}
			if !i.Listed && len(m.List) > 0 {
				tag = accent.Render("  not in your list")
			}
			if m.Managed.Clash(i.Path) != "" {
				tag = bad.Render("  also in your config repo")
			}
			lines = append(lines, box+" ~/"+i.Path+dim.Render(note)+tag)
		}
		top := m.Status.Line() + "\n\nWhat should be in the backup?"
		if len(lines) == 0 {
			top += "\n\nI found nothing in the usual places."
		}
		bottom := ""
		if at := min(m.cursor, len(m.items)-1); at >= 0 {
			if c := m.Managed.Clash(m.items[at].Path); c != "" {
				bottom = "\n\n" + bad.Render(wrap("Your config repo saves ~/"+c+" unencrypted. If it is a secret, take it out of config.yml and the repo. make install stops until then."))
			}
		}
		return list(top, lines, bottom), [][2]string{move, {"space", "tick"}, {"a", "add another"}, {"return", "next"}, quit}

	case adding:
		line := []rune(m.path)
		return wrap("Which file or folder?") + "\n\n" + accent.Render("› ") + string(line[max(0, len(line)-w+4):]) + "█" + "\n\n" +
				dim.Render(wrap("Type its path, like ~/.config/tool/token, or drag it here from Finder.")) + problem,
			[][2]string{{"return", "add"}, {"esc", "back"}, {"ctrl+c", "quit"}}

	case place:
		var lines []string
		for _, p := range m.places {
			note := ""
			if !p.Cloud {
				note = "  you upload it yourself"
			}
			lines = append(lines, p.Name+dim.Render(note))
		}
		return list("Where should "+secrets.FileName+" go? It has to be somewhere other than this machine in the end.", lines, ""),
			[][2]string{move, {"return", "next"}, {"esc", "back"}, quit}

	case pick:
		if len(m.backups) == 0 {
			return wrap("I can't find a backup yet.\n\nDownload "+secrets.FileName+" from your cloud storage into Downloads. It shows up here by itself.") + problem,
				[][2]string{quit}
		}
		var lines []string
		for _, b := range m.backups {
			lines = append(lines, m.short(b))
		}
		return list("Which backup?", lines, ""), [][2]string{move, {"return", "next"}, quit}

	case password, again:
		text := "Choose a password for the backup"
		more := "Nobody can open the file without it, and it can't be reset. Keep it in your password manager or on paper, not only on this machine."
		switch {
		case m.Restore:
			text, more = "Password for "+m.short(m.File), "The one you chose when you made it."
		case m.screen == again:
			text, more = "Type it once more", "So that a slip of the finger doesn't lock you out."
		}
		dots := strings.Repeat("•", min(utf8.RuneCountInString(m.typed), w-3))
		return wrap(text) + "\n\n" + accent.Render("› ") + dots + "█" + "\n\n" + dim.Render(wrap(more)) + problem,
			[][2]string{{"return", "next"}, {"esc", "back"}, {"ctrl+c", "quit"}}

	case working:
		r := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		return accent.Render(string(r[m.frame%len(r)])) + " " + m.task, nil

	case plan:
		o := m.opened
		text := good.Render("✓ ") + "The password is right.\n\n"
		if n := len(o.New); n > 0 {
			text += files(n) + " to put back.\n"
		}
		if n := len(o.Same); n > 0 {
			text += files(n) + " already here and the same.\n"
		}
		keys := [][2]string{{"return", "restore"}, quit}
		if n := len(o.Different); n > 0 {
			what := "Leaving the ones on this machine as they are."
			if m.replace {
				what = bad.Render("Replacing the ones on this machine. They can't be got back.")
			}
			text += "\n" + files(n) + " here with other contents. " + what + "\n"
			keys = [][2]string{{"return", "restore"}, {"r", "replace or leave"}, quit}
			room := max(1, h-lipgloss.Height(wrap(text+problem))-2)
			for i, d := range o.Different {
				if i == room {
					text += fmt.Sprintf("  and %d more\n", len(o.Different)-room)
					break
				}
				text += "  ~/" + d + "\n"
			}
		}
		if !m.writes() {
			text += "\nThere is nothing to restore."
			keys[0] = [2]string{"return", "close"}
		}
		return wrap(text) + problem, keys
	}

	if m.Restore {
		return good.Render("✓ ") + bold.Render(files(m.count)+" restored") + "\n\n" +
			wrap("Delete the copy in Downloads if you made one. The one in your cloud storage is still your backup."), [][2]string{{"return", "close"}}
	}
	r := m.result
	text := good.Render("✓ ") + bold.Render("The backup is made, and it opens") + "\n\n" +
		files(r.Files) + " in " + m.short(r.File) + "\n"
	cloud := false
	for _, p := range m.places {
		cloud = cloud || p.Cloud && p.Dir == filepath.Dir(r.File)
	}
	if cloud {
		text += "Your cloud storage uploads it now. Check that it has before you erase this machine.\n"
	} else {
		text += "\n" + bold.Render("Now upload it to your cloud storage.") + " Until you do, it only exists here.\n"
	}
	if r.Kept != "" {
		text += "\nThe one before it is now " + filepath.Base(r.Kept) + ".\n"
	}
	for i, s := range r.Skipped {
		if i == 3 {
			text += fmt.Sprintf("Left out: %d more\n", len(r.Skipped)-i)
			break
		}
		text += "Left out: ~/" + s + "\n"
	}
	keys := [][2]string{{"o", "show the file"}, {"return", "close"}}
	what := "commit"
	if m.repo.Remote != "" {
		what = "commit and push"
	}
	if m.canSave() {
		keys = append([][2]string{{"c", what + " the list"}}, keys...)
	}
	about := "The list of what is in it is " + m.short(m.ListFile) + ". It has the locations only, never the contents."
	switch {
	case m.listErr != nil:
		text += "\n" + bad.Render("Your choices couldn't be saved: "+m.listErr.Error()) + "\n"
	case m.problem != "":
		text += problem[1:] + "\n"
	case m.saved != "":
		text += "\n" + good.Render("✓ ") + m.saved + "\n"
	case m.canSave():
		where := ""
		if m.repo.Remote != "" {
			where = " to " + m.repo.Remote + "/" + m.repo.Branch
		}
		text += "\n" + about + " Press c to " + what + " it" + where + "."
		if n := m.repo.Others; n > 0 && m.repo.Remote != "" {
			commits := "1 earlier commit"
			if n > 1 {
				commits = fmt.Sprintf("%d earlier commits", n)
			}
			text += " That also pushes " + commits + "."
		}
		text += "\n"
	case m.ListFile != "" && m.listChanged() && !m.repo.Git:
		text += "\n" + about + " That folder isn't a git repo yet: run git init in it to keep its history.\n"
	case m.repo.Unsaved:
		text += "\n" + about + " That repo isn't on a branch, so commit it yourself.\n"
	}
	return wrap(text), keys
}

func files(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}
