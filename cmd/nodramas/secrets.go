package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	tea "charm.land/bubbletea/v2"
	xterm "github.com/charmbracelet/x/term"

	"github.com/no-dramas/nodramas/internal/secrets"
	"github.com/no-dramas/nodramas/internal/secretsui"
)

const secretsHelp = `nodramas secrets              make an encrypted backup of your keys and tokens
nodramas secrets restore      put them back on a new machine
nodramas secrets status       say whether the last backup is out of date

  --config <folder>           your settings, if they aren't in ~/nodramas-config`

// runSecrets shares nothing with the installer: no state, no log, no lock. A
// password must never end up in output.log.
func runSecrets(args []string) error {
	fs := flag.NewFlagSet("secrets", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprintln(os.Stderr, secretsHelp) }
	what := "backup"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		what, args = args[0], args[1:]
	}
	config := fs.String("config", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if (what != "backup" && what != "restore" && what != "status") || fs.NArg() > 1 || (fs.NArg() == 1 && what != "restore") {
		return errors.New("I don't know that one. There are:\n\n" + secretsHelp)
	}
	if os.Getenv("SUDO_USER") != "" {
		return errors.New("don't run this with sudo: the files would belong to the wrong user")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	c := secretsui.Config{
		Home: home, StateDir: filepath.Join(home, ".local", "state", "nodramas"),
		Restore: what == "restore", File: fs.Arg(0), Reveal: reveal,
	}
	if c.File != "" {
		if c.File, err = filepath.Abs(c.File); err != nil {
			return err
		}
		if _, err := os.Stat(c.File); err != nil {
			return err
		}
	}
	if !c.Restore {
		root, err := secretsConfig(home, *config)
		if err != nil {
			return err
		}
		if root != "" {
			c.ListFile = filepath.Join(root, secrets.ListName)
			c.Managed = secrets.ReadManaged(root, home)
			if c.List, err = secrets.ReadList(c.ListFile); err != nil {
				return err
			}
		}
		if c.Status, err = secrets.Look(home, c.StateDir, c.List); err != nil {
			return err
		}
	}
	if what == "status" {
		fmt.Println(c.Status.Line())
		for _, f := range c.Status.Changed {
			fmt.Println("  ~/" + f)
		}
		for _, p := range c.List {
			if clash := c.Managed.Clash(p); clash != "" {
				fmt.Printf("\nYour config repo saves ~/%s unencrypted, and it is on your secrets list.\nTake it out of config.yml and the repo.\n", clash)
			}
		}
		if left := secrets.Unlisted(home, c.List); len(left) > 0 {
			fmt.Println("\nOn this machine but not in your backup list:")
			for _, i := range left {
				fmt.Printf("  ~/%s (%s)\n", i.Path, i.What)
			}
			fmt.Println("Making a backup offers to add them.")
		}
		return nil
	}
	if !xterm.IsTerminal(os.Stdin.Fd()) || !xterm.IsTerminal(os.Stdout.Fd()) {
		return errors.New("this asks for a password, so run it yourself in a terminal")
	}
	_, err = tea.NewProgram(secretsui.New(c)).Run()
	return err
}

// secretsConfig finds the config repo the way inventory/group_vars/all.yml does.
// None is fine: there is just nowhere to keep the list.
func secretsConfig(home, given string) (string, error) {
	if given != "" {
		if _, err := os.Stat(filepath.Join(given, "config.yml")); err != nil {
			return "", err
		}
		return filepath.Abs(given)
	}
	engine := os.Getenv("NODRAMAS_ENGINE")
	if engine == "" {
		engine = filepath.Join(home, "nodramas")
	}
	places := []string{filepath.Join(engine, "config"), filepath.Join(home, "nodramas-config")}
	if env := os.Getenv("NODRAMAS_CONFIG"); env != "" {
		places = []string{env}
	}
	for _, p := range places {
		if _, err := os.Stat(filepath.Join(p, "config.yml")); err == nil {
			return p, nil
		}
	}
	return "", nil
}

func reveal(file string) {
	if runtime.GOOS == "darwin" {
		_ = exec.Command("open", "-R", file).Start()
		return
	}
	_ = exec.Command("xdg-open", filepath.Dir(file)).Start()
}
