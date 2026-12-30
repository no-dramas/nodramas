package secrets

import (
	"context"
	"errors"
	"fmt"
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
	c.Env = append(c.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.WaitDelay = time.Second
	out, err := c.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if ctx.Err() != nil {
		return text, errors.New("git took more than a minute")
	}
	if err != nil {
		return text, gitError(text, err)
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
	changed, err := git(dir, "status", "--porcelain", "--", name)
	if err != nil {
		return r
	}
	r.Git, r.Unsaved = true, changed != ""
	r.Branch, _ = git(dir, "branch", "--show-current")
	if r.Branch == "" {
		return r // half way through a rebase, say
	}
	if remote, err := git(dir, "config", "branch."+r.Branch+".remote"); err == nil && remote != "." {
		r.Remote = remote
	} else if _, err := git(dir, "remote", "get-url", "origin"); err == nil {
		r.Remote = "origin"
	}
	count := func(args ...string) int {
		out, err := git(dir, append([]string{"rev-list", "--count", "@{upstream}..HEAD"}, args...)...)
		n, _ := strconv.Atoi(out)
		if err != nil {
			return 0
		}
		return n
	}
	r.Others = count()
	r.Unsaved = r.Unsaved || count("--", name) > 0
	return r
}

// SaveList commits the list, and nothing else that has changed, then pushes the
// branch it is on.
func SaveList(listFile string) (committed, pushed bool, err error) {
	dir, name := filepath.Split(listFile)
	r := LookRepo(listFile)
	if !r.Git || r.Branch == "" {
		return false, false, errors.New("that folder isn't on a git branch")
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
	to := "refs/heads/" + r.Branch
	if up, err := git(dir, "config", "branch."+r.Branch+".merge"); err == nil {
		to = up
	}
	if _, err := git(dir, "push", "-q", "--no-follow-tags", "-u", r.Remote, "HEAD:"+to); err != nil {
		return true, false, err
	}
	return true, true, nil
}
