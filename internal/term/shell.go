package term

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// Shell runs commands. Dir and Env apply to all of them.
type Shell struct {
	Out *Output
	Env func() []string
}

// Cmd is one command. Show is what to print in place of the real arguments.
type Cmd struct {
	Name string
	Args []string
	Dir  string
	Env  []string
	Show string
}

func Command(name string, args ...string) Cmd { return Cmd{Name: name, Args: args} }

// Script is a line for bash, which is how a step in steps.yml is written.
func Script(line string) Cmd {
	return Cmd{Name: "/bin/bash", Args: []string{"-c", line}, Show: line}
}

func (c Cmd) String() string {
	if c.Show != "" {
		return strings.TrimSpace(c.Show)
	}
	words := []string{c.Name}
	for _, a := range c.Args {
		if a == "" || strings.ContainsAny(a, " \t\"$&;|<>*") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		words = append(words, a)
	}
	return strings.Join(words, " ")
}

func (s *Shell) prepare(ctx context.Context, c Cmd) *exec.Cmd {
	env := s.Env()
	// Look the name up on the PATH the command will get, not on ours: Homebrew
	// may have been installed a minute ago.
	name := c.Name
	if !strings.Contains(name, "/") {
		if p, ok := lookPath(name, env); ok {
			name = p
		}
	}
	cmd := exec.CommandContext(ctx, name, c.Args...)
	cmd.Env = append(env, c.Env...)
	cmd.Dir = c.Dir
	if cmd.Dir == "" {
		cmd.Dir, _ = os.UserHomeDir()
	}
	// Its own session, with no controlling terminal: a command that wants to ask
	// something fails instead of waiting where nobody can answer.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGINT) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func lookPath(name string, env []string) (string, bool) {
	path := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	for _, dir := range strings.Split(path, ":") {
		p := dir + "/" + name
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, true
		}
	}
	return "", false
}

// Has says whether a command exists on the PATH steps run with.
func (s *Shell) Has(name string) bool {
	_, ok := lookPath(name, s.Env())
	return ok
}

// Quiet runs a check: nothing it prints is shown.
func (s *Shell) Quiet(ctx context.Context, c Cmd) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := s.prepare(ctx, c).Output()
	return strings.TrimSpace(string(out)), err
}

func (s *Shell) OK(ctx context.Context, c Cmd) bool {
	_, err := s.Quiet(ctx, c)
	return err == nil
}

// Run shows the command and everything it prints.
func (s *Shell) Run(ctx context.Context, c Cmd) error {
	fmt.Fprintf(s.Out, "\x1b[1;32m$\x1b[0m \x1b[1m%s\x1b[0m\r\n", strings.ReplaceAll(c.String(), "\n", "\r\n  "))

	ptmx, tty, err := pty.Open()
	if err != nil {
		return err
	}
	defer ptmx.Close()
	w, h := s.Out.Size()
	_ = pty.Setsize(ptmx, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})

	cmd := s.prepare(ctx, c)
	cmd.Stdout, cmd.Stderr = tty, tty
	if err := cmd.Start(); err != nil {
		tty.Close()
		return err
	}
	tty.Close()

	copied := make(chan struct{})
	go func() {
		_, _ = io.Copy(s.Out, ptmx)
		close(copied)
	}()
	stop, resizing := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(resizing)
		// The pane can be resized while a long install runs.
		for {
			select {
			case <-stop:
				return
			case <-time.After(500 * time.Millisecond):
				if nw, nh := s.Out.Size(); nw != w || nh != h {
					w, h = nw, nh
					_ = pty.Setsize(ptmx, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
				}
			}
		}
	}()
	err = cmd.Wait()
	close(stop)
	<-resizing
	// Something the command left running can hold the terminal open for ever.
	select {
	case <-copied:
	case <-time.After(time.Second):
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && ctx.Err() == nil {
		return fmt.Errorf("it stopped with exit code %d", exit.ExitCode())
	}
	return err
}
