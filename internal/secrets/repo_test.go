package secrets

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

// repo is a config repo with one commit, pushed to a bare one beside it.
func repo(t *testing.T) (dir, remote, list string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[user]\nname = T\nemail = t@example.com\n[init]\ndefaultBranch = main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, remote = t.TempDir(), t.TempDir()
	run(t, remote, "init", "-q", "--bare")
	run(t, dir, "init", "-q")
	write(t, dir, "config.yml", "a: 1\n", 0o644)
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "first")
	run(t, dir, "remote", "add", "origin", remote)
	run(t, dir, "push", "-q", "-u", "origin", "main")
	return dir, remote, filepath.Join(dir, ListName)
}

func TestSaveListPushesOnlyTheList(t *testing.T) {
	dir, remote, list := repo(t)
	if r := LookRepo(list); !r.Git || r.Unsaved || r.Branch != "main" || r.Remote != "origin" {
		t.Errorf("before: %+v", r)
	}
	// Work in progress, staged and not. Neither is ours to commit.
	write(t, dir, "config.yml", "a: 2\n", 0o644)
	write(t, dir, "new.yml", "b\n", 0o644)
	run(t, dir, "add", "new.yml")
	for _, paths := range [][]string{{".ssh"}, {".ssh", ".netrc"}} { // a new file, then a changed one
		if err := WriteList(list, paths); err != nil {
			t.Fatal(err)
		}
		if r := LookRepo(list); !r.Unsaved || r.Others != 0 {
			t.Errorf("with a new list: %+v", r)
		}
		if c, p, err := SaveList(list); !c || !p || err != nil {
			t.Fatal(c, p, err)
		}
		if got := run(t, remote, "show", "--format=", "--name-only", "main"); got != ListName {
			t.Errorf("pushed %q", got)
		}
	}
	if s := run(t, dir, "status", "--porcelain"); s != "M config.yml\nA  new.yml" {
		t.Errorf("left %q", s)
	}
	if LookRepo(list).Unsaved {
		t.Error("still something to save")
	}
}

func TestSaveListWhenThePushFails(t *testing.T) {
	dir, remote, list := repo(t)
	other := t.TempDir()
	run(t, other, "clone", "-q", remote, ".")
	run(t, other, "commit", "-q", "--allow-empty", "-m", "theirs")
	run(t, other, "push", "-q")
	_ = WriteList(list, []string{".ssh"})
	if c, p, err := SaveList(list); !c || p || err == nil {
		t.Fatal(c, p, err)
	}
	// The commit is made, and it is still offered.
	if r := LookRepo(list); !r.Unsaved {
		t.Errorf("%+v", r)
	}
	run(t, dir, "pull", "-q", "--rebase")
	if c, p, err := SaveList(list); !c || !p || err != nil {
		t.Fatal(c, p, err)
	}
}

func TestSaveListWithNowhereToPushOrNoRepo(t *testing.T) {
	dir, _, list := repo(t)
	run(t, dir, "remote", "remove", "origin")
	_ = WriteList(list, []string{".ssh"})
	if c, p, err := SaveList(list); !c || p || err != nil {
		t.Error(c, p, err)
	}
	run(t, dir, "checkout", "-q", "--detach")
	_ = WriteList(list, []string{".netrc"})
	if r := LookRepo(list); !r.Unsaved || r.Branch != "" {
		t.Errorf("detached: %+v", r)
	}
	if _, _, err := SaveList(list); err == nil {
		t.Error("committed to no branch")
	}
	if r := LookRepo(filepath.Join(t.TempDir(), ListName)); r.Git {
		t.Errorf("%+v", r)
	}
}

func TestGitErrorsHoldNoLogin(t *testing.T) {
	err := gitError("hint: try\nfatal: unable to access 'https://me:hunter2@example.com/x/': no", os.ErrInvalid)
	if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "hint") || !strings.Contains(err.Error(), "no") {
		t.Error(err)
	}
}

func TestWhatIsOffered(t *testing.T) {
	home := t.TempDir()
	write(t, home, ".ssh/id_test", "k", 0o600)
	write(t, home, ".pgpass", "p", 0o600)
	write(t, home, ".npmrc", "save-exact=true\n", 0o600) // settings, no token
	write(t, home, ".yarnrc.yml", "npmAuthToken: x\n", 0o600)
	write(t, home, ".fly/config.yml", "access_token: x\n", 0o600)
	write(t, home, ".config/gh/hosts.yml", "github.com:\n  user: me\n", 0o600) // as on a Mac
	show := func(items []Item) (s string) {
		for _, i := range items {
			s += i.Path
			if i.On {
				s += "+"
			}
			s += " "
		}
		return
	}
	if got := show(Items(home, nil)); got != ".ssh+ .pgpass+ .yarnrc.yml+ .fly/config.yml " {
		t.Error(got)
	}
	if got := show(Items(home, []string{".ssh"})); got != ".ssh+ .pgpass .yarnrc.yml .fly/config.yml " {
		t.Error(got)
	}
	if got := show(Unlisted(home, []string{".ssh"})); got != ".pgpass .yarnrc.yml " {
		t.Error(got)
	}
}

func TestPath(t *testing.T) {
	home := t.TempDir()
	write(t, home, "my dir/key", "k", 0o600)
	for _, typed := range []string{"my dir/key", "~/my dir/key", home + "/my dir/key", home + `/my\ dir/key `, "'" + home + "/my dir/key'"} {
		if p, err := Path(home, typed); p != "my dir/key" || err != nil {
			t.Errorf("%q: %q %v", typed, p, err)
		}
	}
	for _, typed := range []string{"", "~", "~/", home, "/etc/passwd", "../x", "nothing", "#x"} {
		if p, err := Path(home, typed); err == nil {
			t.Errorf("%q was fine: %q", typed, p)
		}
	}
}
