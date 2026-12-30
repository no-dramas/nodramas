package secretsui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/no-dramas/nodramas/internal/secrets"
)

const pw = "correct horse battery q"

func home(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	for _, d := range []string{".ssh", "Downloads", "Library/CloudStorage/GoogleDrive-someone@example.com/My Drive", "repo"} {
		if err := os.MkdirAll(filepath.Join(h, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{".ssh/id_test", ".netrc"} {
		if err := os.WriteFile(filepath.Join(h, f), []byte("SECRET-"+f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// send does what the program would: hands over the message, then whatever its
// command answers. The clock is left out.
func send(m *Model, msg tea.Msg) {
	_, cmd := m.Update(msg)
	if cmd == nil {
		return
	}
	if answer := cmd(); answer != nil {
		if _, quit := answer.(tea.QuitMsg); !quit {
			send(m, answer)
		}
	}
}

func typed(m *Model, s string) {
	for _, r := range s {
		send(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func press(m *Model, code rune) { send(m, tea.KeyPressMsg{Code: code}) }

func backUp(t *testing.T, h string) *Model {
	t.Helper()
	m := New(Config{Home: h, StateDir: filepath.Join(h, "state"), ListFile: filepath.Join(h, "repo", secrets.ListName), Status: secrets.Status{Never: true}})
	press(m, tea.KeyEnter) // everything found is ticked
	press(m, tea.KeyEnter) // the first place is Google Drive
	typed(m, pw)
	press(m, tea.KeyEnter)
	typed(m, pw)
	press(m, tea.KeyEnter)
	if m.screen != done {
		t.Fatalf("on screen %d: %s", m.screen, m.problem)
	}
	return m
}

func TestBackUpAndRestoreByKeyboard(t *testing.T) {
	h := home(t)
	m := backUp(t, h)
	file := filepath.Join(h, "Library/CloudStorage/GoogleDrive-someone@example.com/My Drive/secrets.enc")
	if m.result.File != file || m.result.Files != 2 {
		t.Fatalf("%+v", m.result)
	}
	if b, _ := os.ReadFile(filepath.Join(h, "repo", secrets.ListName)); !strings.HasSuffix(string(b), "\n.ssh\n.netrc\n") {
		t.Errorf("list: %q", b)
	}
	if err := os.RemoveAll(filepath.Join(h, ".ssh")); err != nil {
		t.Fatal(err)
	}

	r := New(Config{Home: h, StateDir: filepath.Join(h, "state"), Restore: true})
	press(r, tea.KeyEnter)
	typed(r, "not the password")
	press(r, tea.KeyEnter)
	if r.screen != password || r.problem == "" || r.typed != "" {
		t.Fatalf("a wrong password left it on %d, %q", r.screen, r.problem)
	}
	send(r, tea.PasteMsg{Content: pw + "\n"})
	press(r, tea.KeyEnter)
	press(r, tea.KeyEnter)
	if r.screen != done || r.count != 1 {
		t.Fatalf("on screen %d with %d back: %s", r.screen, r.count, r.problem)
	}
	if b, _ := os.ReadFile(filepath.Join(h, ".ssh/id_test")); string(b) != "SECRET-.ssh/id_test" {
		t.Errorf("%q", b)
	}
}

func TestPasswordsMustMatchAndBeLong(t *testing.T) {
	m := New(Config{Home: home(t), StateDir: t.TempDir()})
	press(m, tea.KeyEnter)
	press(m, tea.KeyEnter)
	typed(m, "short")
	press(m, tea.KeyEnter)
	if m.screen != password || m.problem == "" {
		t.Error("took a short one")
	}
	typed(m, " but longer now")
	press(m, tea.KeyEnter)
	typed(m, "another one entirely")
	press(m, tea.KeyEnter)
	if m.screen != password || m.typed != "" || m.first != "" {
		t.Error("took two different ones")
	}
}

func TestAddAFileAndPushTheList(t *testing.T) {
	h := home(t)
	repo, remote := filepath.Join(h, "repo"), t.TempDir()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	_ = os.WriteFile(cfg, []byte("[user]\nname = T\nemail = t@example.com\n"), 0o600)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	git := func(dir string, args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", args, out)
		}
		return string(out)
	}
	git(remote, "init", "-q", "--bare")
	git(repo, "init", "-q", "-b", "main")
	git(repo, "remote", "add", "origin", remote)
	_ = os.WriteFile(filepath.Join(h, "quiet"), []byte("SECRET"), 0o600)

	m := New(Config{Home: h, StateDir: filepath.Join(h, "state"), ListFile: filepath.Join(repo, secrets.ListName), Status: secrets.Status{Never: true}})
	typed(m, "a~/nope")
	press(m, tea.KeyEnter)
	if m.screen != adding || m.problem == "" {
		t.Fatal("added something that isn't there")
	}
	send(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typed(m, "~/quiet") // with a q, which quits elsewhere
	press(m, tea.KeyEnter)
	press(m, tea.KeyEnter)
	press(m, tea.KeyEnter)
	typed(m, pw)
	press(m, tea.KeyEnter)
	typed(m, pw)
	press(m, tea.KeyEnter)
	if m.screen != done || !strings.Contains(m.content(), "[c]") {
		t.Fatalf("on screen %d: %s", m.screen, m.content())
	}
	typed(m, "c")
	if m.saved == "" || strings.Contains(m.content(), "[c]") {
		t.Fatal(m.content())
	}
	if got := git(remote, "show", "main:secrets.txt"); !strings.HasSuffix(got, "\n.ssh\n.netrc\nquiet\n") {
		t.Errorf("%q", got)
	}
}

// Every size, every screen: a row too wide or one too many wrecks the picture.
// And no screen may show a password or what is in a file.
func TestScreensFitTheWindowAndShowNoSecrets(t *testing.T) {
	h := home(t)
	b := backUp(t, h)
	if err := os.WriteFile(filepath.Join(h, ".netrc"), []byte("SECRET-new"), 0o600); err != nil {
		t.Fatal(err)
	}
	o, err := secrets.Open(h, b.result.File, pw)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		o.Different = append(o.Different, strings.Repeat("long/", 10+i))
		b.items = append(b.items, secrets.Item{Path: strings.Repeat("long/", 10+i), On: true})
	}
	_ = os.WriteFile(filepath.Join(h, "config.yml"), []byte("dotfiles_files: [{src: a, dest: '{{ home_dir }}/.ssh/id'}, {src: a, dest: '{{ home_dir }}/.netrc'}]"), 0o600)
	b.Managed = secrets.ReadManaged(h, h)
	b.path = strings.Repeat("long/", 40)
	b.repo = secrets.Repo{Git: true, Unsaved: true, Branch: strings.Repeat("long", 40), Remote: "origin", Others: 3}
	for _, restore := range []bool{false, true} {
		for s := choose; s <= done; s++ {
			for _, problem := range []string{"", strings.Repeat("Something went wrong. ", 8)} {
				for _, w := range []int{40, 50, 80, 131} {
					for _, hh := range []int{12, 16, 24, 50} {
						b.Restore, b.File, b.screen, b.problem, b.opened, b.w, b.h, b.cursor = restore, b.result.File, s, problem, o, w, hh, 1
						b.typed, b.first = pw, pw
						text := b.content()
						if strings.Contains(text, "horse") || strings.Contains(text, "SECRET") {
							t.Fatalf("screen %d shows a secret", s)
						}
						lines := strings.Split(text, "\n")
						if len(lines) != hh {
							t.Fatalf("screen %d at %dx%d is %d rows", s, w, hh, len(lines))
						}
						for _, l := range lines {
							if lipgloss.Width(l) != w {
								t.Fatalf("screen %d at %dx%d has a row %d wide: %q", s, w, hh, lipgloss.Width(l), l)
							}
						}
					}
				}
			}
		}
	}
}
