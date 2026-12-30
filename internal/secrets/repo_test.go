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

// A branch made with "git checkout -b mine origin/main" follows main. Pushing it
// must not put it on main.
func TestSaveListNeverPushesToAnotherBranch(t *testing.T) {
	dir, remote, list := repo(t)
	before := run(t, remote, "rev-parse", "main")
	run(t, dir, "checkout", "-q", "-b", "mine", "origin/main")
	run(t, dir, "commit", "-q", "--allow-empty", "-m", "half done")
	_ = WriteList(list, []string{".ssh"})
	if r := LookRepo(list); r.Branch != "mine" || r.Others != 1 {
		t.Errorf("%+v", r)
	}
	if _, p, err := SaveList(list); !p || err != nil {
		t.Fatal(p, err)
	}
	if run(t, remote, "rev-parse", "main") != before {
		t.Error("main moved")
	}
	if up := run(t, dir, "rev-parse", "--abbrev-ref", "@{upstream}"); up != "origin/main" {
		t.Errorf("it follows %s now", up)
	}
	if r := LookRepo(list); r.Unsaved || r.Others != 0 {
		t.Errorf("after: %+v", r)
	}
}

func TestSaveListPushesWhereTheRepoSays(t *testing.T) {
	dir, remote, list := repo(t)
	fork := t.TempDir()
	run(t, fork, "init", "-q", "--bare")
	run(t, dir, "remote", "add", "fork", fork)
	run(t, dir, "config", "remote.pushDefault", "fork")
	before := run(t, remote, "rev-parse", "main")
	_ = WriteList(list, []string{".ssh"})
	if r := LookRepo(list); r.Remote != "fork" || r.Others != 1 {
		t.Errorf("%+v", r)
	}
	if _, p, err := SaveList(list); !p || err != nil {
		t.Fatal(p, err)
	}
	if run(t, remote, "rev-parse", "main") != before || run(t, fork, "rev-parse", "main") != run(t, dir, "rev-parse", "HEAD") {
		t.Error("went to the wrong one")
	}
}

func TestABranchThatWasNeverPushedSaysWhatGoesAlong(t *testing.T) {
	dir, _, list := repo(t)
	run(t, dir, "checkout", "-q", "-b", "new", "--no-track")
	run(t, dir, "commit", "-q", "--allow-empty", "-m", "one")
	if r := LookRepo(list); r.Others != 1 {
		t.Errorf("%+v", r)
	}
}

// A config folder that isn't a repo, inside one that is.
func TestTheRepoAroundTheFolderIsNotOurs(t *testing.T) {
	dir, _, _ := repo(t)
	write(t, dir, "config/config.yml", "a: 1\n", 0o644)
	list := filepath.Join(dir, "config", ListName)
	_ = WriteList(list, []string{".ssh"})
	if r := LookRepo(list); r.Git {
		t.Errorf("%+v", r)
	}
	if c, _, err := SaveList(list); c || err == nil {
		t.Error("committed to it")
	}
}

func TestASecretInTheListIsNotCommitted(t *testing.T) {
	dir, _, list := repo(t)
	for _, bad := range []string{
		"GITHUB_PAT=abcdefghijklmnop", "# ghp_abcdefghijklmnopqrstuvwxyz0123456789", "export TOKEN='abcdefghijklmnop'",
		"-----BEGIN OPENSSH PRIVATE KEY-----", "sk-ant-api03-abcdefghijklmnopqrstuv",
	} {
		_ = os.WriteFile(list, []byte(".ssh\n"+bad+"\n"), 0o644)
		c, _, err := SaveList(list)
		if c || err == nil {
			t.Fatalf("%q was committed", bad)
		}
		if strings.Contains(err.Error(), bad) || !strings.Contains(err.Error(), "line 2") {
			t.Error(err)
		}
	}
	if got := run(t, dir, "rev-list", "--count", "HEAD"); got != "1" {
		t.Errorf("%s commits", got)
	}
	var all []string
	for _, k := range usual {
		all = append(all, k.path)
	}
	_ = os.Remove(list)
	_ = WriteList(list, all)
	if _, p, err := SaveList(list); !p || err != nil {
		t.Error("a real list was refused:", err)
	}
}

func TestGitVariablesFromOutsideAreIgnored(t *testing.T) {
	dir, _, list := repo(t)
	other := t.TempDir()
	run(t, other, "init", "-q")
	_ = WriteList(list, []string{".ssh"})
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	_, p, err := SaveList(list)
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_WORK_TREE")
	if !p || err != nil || run(t, dir, "show", "--format=", "--name-only") != ListName {
		t.Error(p, err)
	}
}
