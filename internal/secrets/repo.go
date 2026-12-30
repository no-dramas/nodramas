package secrets

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Repo is the git side of the config repo, as far as the list is concerned.
type Repo struct {
	Git     bool // the config folder is a git repo
	Unsaved bool // the list isn't committed, or not pushed
	Branch  string
	Remote  string // where it would be pushed, or "" when there is nowhere
	Others  int    // commits already here that a push would take along
}

func git(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	// Nobody can answer a question behind the screens, so a git that has one must
	// fail: no terminal to ask in, neither for git nor for ssh.
	for _, kv := range os.Environ() {
		// These would point it at another repo than the one in dir.
		if name, _, _ := strings.Cut(kv, "="); name != "GIT_DIR" && name != "GIT_WORK_TREE" && name != "GIT_INDEX_FILE" {
			c.Env = append(c.Env, kv)
		}
	}
	c.Env = append(c.Env, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.WaitDelay = time.Second
	var said strings.Builder
	c.Stderr = &said
	out, err := c.Output()
	text := strings.TrimSpace(string(out))
	if ctx.Err() != nil {
		return text, errors.New("git took more than a minute")
	}
	if err != nil {
		return text, gitError(text+"\n"+said.String(), err)
	}
	return text, nil
}

var login = regexp.MustCompile(`//[^/@\s]+@`)

// gitError keeps what git says went wrong, without its hints, and without a token
// that somebody put in the address.
func gitError(text string, err error) error {
	var said []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "hint:") && !strings.HasPrefix(l, "To ") {
			said = append(said, login.ReplaceAllString(l, "//"))
		}
	}
	if len(said) == 0 {
		return fmt.Errorf("git: %w", err)
	}
	return errors.New(strings.Join(said[max(0, len(said)-4):], "\n"))
}

// LookRepo says what is left to do for the list. It changes nothing, and doesn't
// ask the network.
func LookRepo(listFile string) Repo {
	dir, name := filepath.Split(listFile)
	var r Repo
	if _, err := exec.LookPath("git"); err != nil || !inGit(dir) {
		return r
	}
	// Only a repo of its own. One further up, a home folder in git say, is not the
	// config repo, and nobody asked for a commit there.
	if inside, err := git(dir, "rev-parse", "--show-prefix"); err != nil || inside != "" {
		return r
	}
	changed, err := git(dir, "status", "--porcelain", "--", name)
	if err != nil {
		return r
	}
	r.Git, r.Unsaved = true, changed != ""
	r.Branch, _ = git(dir, "branch", "--show-current")
	if r.Branch == "" {
		return r // half way through a rebase, say
	}
	// Where git itself would push it, in git's order.
	for _, key := range []string{"branch." + r.Branch + ".pushRemote", "remote.pushDefault", "branch." + r.Branch + ".remote"} {
		if remote, err := git(dir, "config", key); err == nil && remote != "." {
			r.Remote = remote
			break
		}
	}
	if r.Remote == "" {
		if _, err := git(dir, "remote", "get-url", "origin"); err != nil {
			return r
		}
		r.Remote = "origin"
	}
	count := func(args ...string) int {
		out, _ := git(dir, append([]string{"rev-list", "--count", "HEAD", "--not", "--remotes=" + r.Remote}, args...)...)
		n, _ := strconv.Atoi(out)
		return n
	}
	r.Others = count()
	r.Unsaved = r.Unsaved || count("--", name) > 0
	return r
}

// secretLike is what a token or a key looks like, for somebody who put one in the
// list by mistake. Pushed, it would have to be replaced.
var secretLike = regexp.MustCompile(`PRIVATE KEY|=\s*['"]?[^\s'"]{8}|\b(gh[a-z]_|github_pat_|glpat-|sk-|sk_|rk_|xox[a-z]-|npm_|AKIA|AIza|dp\.)[A-Za-z0-9_.-]{12}`)

func checkList(listFile string) error {
	b, err := os.ReadFile(listFile)
	if err != nil {
		return err
	}
	for n, line := range strings.Split(string(b), "\n") {
		if secretLike.MatchString(line) {
			return fmt.Errorf("line %d of %s looks like a secret, not a path. Take it out first", n+1, ListName)
		}
	}
	return nil
}

// SaveList commits the list, and nothing else that has changed, then pushes the
// branch it is on.
func SaveList(listFile string) (committed, pushed bool, err error) {
	dir, name := filepath.Split(listFile)
	r := LookRepo(listFile)
	if !r.Git || r.Branch == "" {
		return false, false, errors.New("that folder isn't on a git branch")
	}
	if err := checkList(listFile); err != nil {
		return false, false, err
	}
	if changed, err := git(dir, "status", "--porcelain", "--", name); err != nil {
		return false, false, err
	} else if changed != "" {
		if _, err := git(dir, "add", "--", name); err != nil {
			return false, false, err
		}
		if _, err := git(dir, "commit", "-q", "-m", "chore: update the list of secrets to back up", "--only", "--", name); err != nil {
			return false, false, err
		}
	}
	if r.Remote == "" {
		return true, false, nil
	}
	args := []string{"push", "-q", "--no-follow-tags"}
	if _, err := git(dir, "config", "branch."+r.Branch+".merge"); err != nil {
		args = append(args, "-u")
	}
	// To the branch of the same name, never the one it follows: a branch made from
	// origin/main follows main, and its commits don't belong there yet.
	ref := "refs/heads/" + r.Branch
	if _, err := git(dir, append(args, r.Remote, ref+":"+ref)...); err != nil {
		return true, false, err
	}
	return true, true, nil
}
