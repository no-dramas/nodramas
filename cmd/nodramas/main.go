// nodramas sets up a Mac and stays until it is finished: it installs what it can,
// tries again when something fails, and walks a person through the rest.
//
// It is one file that needs nothing but macOS, because it runs before Homebrew.
// Ansible still does the installing and copying; see internal/steps.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	xterm "github.com/charmbracelet/x/term"

	"github.com/no-dramas/nodramas/internal/steps"
	"github.com/no-dramas/nodramas/internal/term"
	"github.com/no-dramas/nodramas/internal/ui"
)

func main() {
	if len(os.Args) == 4 && os.Args[1] == "follow" {
		pid, err := strconv.Atoi(os.Args[3])
		if err == nil {
			err = term.Follow(os.Args[2], pid)
		}
		if err != nil {
			fail(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "secrets" {
		if err := runSecrets(os.Args[2:]); err != nil {
			fail(err)
		}
		return
	}
	if err := run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "nodramas:", err)
	os.Exit(1)
}

func run() error {
	var o steps.Options
	flag.StringVar(&o.ConfigRepo, "config-repo", "", "git URL of your settings, to clone")
	flag.StringVar(&o.Config, "config", "", "your settings, already on this Mac")
	flag.StringVar(&o.Engine, "engine", "", "use this nodramas checkout as it is, without updating it")
	isDemo := flag.Bool("demo", false, "show the screens without changing anything")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("I don't know what %q means. See --help", flag.Arg(0))
	}
	if o.Config != "" && o.ConfigRepo != "" {
		return errors.New("pass --config for settings already here, or --config-repo to clone them, not both")
	}
	if runtime.GOOS != "darwin" && !*isDemo {
		return errors.New("the guided install is for macOS. On Linux, run ./bootstrap.sh")
	}
	if os.Getuid() == 0 && !*isDemo {
		return errors.New("don't run this with sudo. It asks for your password when it needs it")
	}
	if !xterm.IsTerminal(os.Stdin.Fd()) || !xterm.IsTerminal(os.Stdout.Fd()) {
		return errors.New("this needs a terminal to show its screens in")
	}
	for _, p := range []*string{&o.Config, &o.Engine} {
		if *p != "" {
			abs, err := filepath.Abs(*p)
			if err != nil {
				return err
			}
			if _, err := os.Stat(abs); err != nil {
				return err
			}
			*p = abs
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	o.StateDir = filepath.Join(home, ".local", "state", "nodramas")
	if *isDemo {
		if o.StateDir, err = os.MkdirTemp("", "nodramas-demo"); err != nil {
			return err
		}
		defer os.RemoveAll(o.StateDir)
	}
	if err := os.MkdirAll(o.StateDir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(o.StateDir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("it's already running in another window")
	}

	out, err := term.NewOutput(filepath.Join(o.StateDir, "output.log"))
	if err != nil {
		return err
	}
	store, err := steps.OpenStore(filepath.Join(o.StateDir, "state.json"))
	if err != nil {
		return err
	}
	machine, err := steps.NewMachine(o, out, store)
	if err != nil {
		return err
	}
	if !*isDemo && !machine.HasSettings() {
		return errors.New("I need your settings. Pass --config-repo with their git URL, or --config with their folder.\n" +
			"No settings yet? See https://github.com/no-dramas/nodramas#quickstart")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runner := steps.NewRunner(store, nil)
	if *isDemo {
		runner.Pause = func(int) time.Duration { return 2 * time.Second }
		runner.Add(demo(machine.Shell)...)
	} else {
		runner.Add(machine.List(func(s ...steps.Step) { runner.Add(s...) })...)
	}
	runner.Hold()

	c := ui.Config{
		Ctx: ctx, Runner: runner, Out: out, Demo: *isDemo,
		Interactive: machine.Interactive, OpenLink: openLink, HasRex: machine.HasRex,
	}
	stopped := make(chan struct{})
	started := false
	c.Begin = func() {
		started = true
		go func() {
			defer close(stopped)
			runner.Look(ctx)
			runner.Run(ctx)
		}()
	}
	pane := ""
	if term.InRex() {
		term.ForgetPaneSize(out.Path())
		if pane, err = term.OpenRexPane(ctx, out); err != nil {
			out.Say("Couldn't open a second Rex terminal, so the output is here instead: %v", err)
		} else {
			c.Pane = paneOpened(out)
		}
	} else if !*isDemo && machine.WantsRex() {
		c.Rex = "missing"
		if machine.HasRex() {
			c.Rex = "installed"
		}
	}
	if !c.Pane && os.Getenv("TERM_PROGRAM") == "Apple_Terminal" {
		// A new Mac's window is 80 by 24, too small for two halves.
		if w, h, err := xterm.GetSize(os.Stdout.Fd()); err == nil && (w < 100 || h < 40) {
			fmt.Printf("\x1b[8;%d;%dt", max(h, 40), max(w, 100))
		}
	}
	if runtime.GOOS == "darwin" {
		// A Mac that falls asleep stops downloading.
		_ = exec.Command("caffeinate", "-i", "-w", strconv.Itoa(os.Getpid())).Start()
	}

	_, err = tea.NewProgram(ui.New(c)).Run()
	if pane != "" {
		// The output outlives this. Go there now, to see a running command stop.
		_ = term.FocusRexPane(context.Background(), pane)
	}
	stopping := ""
	for _, s := range runner.Steps() {
		if s.Status == steps.Running {
			stopping = s.Title
		}
	}
	cancel()
	if started {
		// Give a running command the chance to stop cleanly.
		select {
		case <-stopped:
		case <-time.After(6 * time.Second):
		}
		runner.Settle(6 * time.Second)
	}
	if stopping != "" {
		out.Say("\r\nStopped during %s, because you quit. Running this again carries on from here.", stopping)
	}
	if err != nil {
		return err
	}
	if !*isDemo && !runner.Finished() {
		self, _ := os.Executable()
		fmt.Printf("Stopped. Nothing is lost: run %s to carry on.\n", strings.Replace(self, home, "~", 1))
	}
	return nil
}

func paneOpened(out *term.Output) bool {
	for range 30 {
		if _, _, ok := term.ReadPaneSize(out.Path()); ok {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func openLink(what string) {
	args := []string{what}
	if !strings.Contains(what, ":") {
		args = []string{"-a", what}
	}
	_ = exec.Command("open", args...).Start()
}
