package steps

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/no-dramas/nodramas/internal/term"
	"github.com/no-dramas/nodramas/scripts"
)

const (
	engineURL    = "https://github.com/no-dramas/nodramas.git"
	brewURL      = "https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh"
	xcodeStore   = "macappstore://apps.apple.com/app/id497799835"
	xcodeLicence = "https://www.apple.com/legal/sla/docs/xcode.pdf"
	RexPage      = "https://www.superlogical.com/rex/docs/installation"
)

// Options are what the command line said.
type Options struct {
	Engine     string // a checkout to use as it is; empty means our own, kept current
	Config     string // a config repo already on disk
	ConfigRepo string // one to clone
	StateDir   string
}

// Machine is the real Mac.
type Machine struct {
	Options
	Shell *term.Shell
	Store *Store

	home, askpass string
	updated       map[string]bool
	xcodeApp      string
}

func NewMachine(o Options, out *term.Output, store *Store) (*Machine, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	m := &Machine{Options: o, Store: store, home: home, updated: map[string]bool{}, xcodeApp: "/Applications/Xcode.app"}
	m.askpass = filepath.Join(o.StateDir, "sudo-askpass.sh")
	if err := os.WriteFile(m.askpass, scripts.SudoAskpass, 0o700); err != nil {
		return nil, err
	}
	if m.ConfigRepo == "" {
		m.ConfigRepo = store.ConfigRepo()
	} else {
		store.SetConfigRepo(m.ConfigRepo)
	}
	m.Shell = &term.Shell{Out: out, Env: m.env}
	return m, nil
}

func (m *Machine) brew() string {
	for _, p := range []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"} {
		if _, err := os.Stat(p + "/bin/brew"); err == nil {
			return p
		}
	}
	return ""
}

// env is worked out for every command, because the steps change it: Homebrew
// isn't there for the first one and is for the second.
func (m *Machine) env() []string {
	path := os.Getenv("PATH")
	if b := m.brew(); b != "" {
		path = b + "/bin:" + b + "/sbin:" + path
	}
	path = m.home + "/.local/bin:" + path + ":" + m.home + "/.local/share/mise/shims"
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PATH=") && !strings.HasPrefix(kv, "SUDO_ASKPASS=") {
			env = append(env, kv)
		}
	}
	return append(env, "PATH="+path, "SUDO_ASKPASS="+m.askpass,
		"GIT_TERMINAL_PROMPT=0", "HOMEBREW_NO_ENV_HINTS=1")
}

// Interactive prepares a command that takes over the terminal.
func (m *Machine) Interactive(line string) *exec.Cmd {
	c := exec.Command("/bin/bash", "-c", line)
	c.Env, c.Dir = m.env(), m.home
	return c
}

func (m *Machine) engine() string {
	if m.Engine != "" {
		return m.Engine
	}
	if e := os.Getenv("NODRAMAS_ENGINE"); e != "" {
		return e
	}
	return m.home + "/nodramas"
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// configRoot resolves the config repo in the order inventory/group_vars/all.yml
// does. With nothing there yet, it is where a clone will go.
func (m *Machine) configRoot() string {
	switch env := os.Getenv("NODRAMAS_CONFIG"); {
	case m.Config != "":
		return m.Config
	case env != "":
		return env
	case exists(m.engine()+"/config") && m.ConfigRepo == "":
		return m.engine() + "/config"
	default:
		return m.home + "/nodramas-config"
	}
}

func (m *Machine) haveConfig() bool { return exists(m.configRoot() + "/config.yml") }

// HasSettings says whether there is anywhere to get settings from at all.
func (m *Machine) HasSettings() bool { return m.haveConfig() || m.ConfigRepo != "" }

func (m *Machine) WantsRex() bool {
	if !m.haveConfig() {
		return false
	}
	f, err := ReadFile(m.configRoot())
	return err == nil && f.Rex
}

func (m *Machine) HasRex() bool {
	return exists("/Applications/Rex.app") || exists(m.home+"/Applications/Rex.app")
}

// git ignores the person's own git config, which on a second run is the one
// nodramas installed: it may rewrite https to ssh before there is a key. GitHub
// is reached over https with the sign-in from gh, whatever form the URL has.
func (m *Machine) git(args ...string) term.Cmd {
	c := term.Command("git", append([]string{
		"-c", "url.https://github.com/.insteadOf=git@github.com:",
		"-c", "url.https://github.com/.insteadOf=ssh://git@github.com/",
		"-c", "credential.https://github.com.helper=!gh auth git-credential",
	}, args...)...)
	c.Env = []string{"GIT_CONFIG_GLOBAL=/dev/null"}
	c.Show = "git " + strings.Join(args, " ")
	return c
}

func (m *Machine) clone(ctx context.Context, url, dir string) error {
	if exists(dir) {
		return Permanent{fmt.Errorf("%s is in the way: it exists but isn't what I expected. Move it aside, then try again", dir)}
	}
	if err := m.Shell.Run(ctx, m.git("clone", url, dir)); err != nil {
		return fmt.Errorf("couldn't clone %s: %w", url, err)
	}
	m.updated[dir] = true
	return nil
}

// update brings a checkout up to date, once per run and only if that is safe.
// Local edits and commits are the person's own, so it uses what is there.
func (m *Machine) update(ctx context.Context, dir string) {
	if m.updated[dir] {
		return
	}
	m.updated[dir] = true
	if !m.Shell.OK(ctx, m.git("-C", dir, "remote", "get-url", "origin")) {
		return // never had anywhere to update from
	}
	if !m.Shell.OK(ctx, m.git("-C", dir, "pull", "--ff-only")) {
		m.Shell.Out.Say("Using %s as it is: it couldn't be updated (local changes, or no access).", dir)
	}
}

// needsGitHub: only to clone. Settings already here may have come over ssh.
func (m *Machine) needsGitHub() bool {
	return !m.haveConfig() && strings.Contains(m.ConfigRepo, "github.com")
}

func (m *Machine) sudo(args ...string) term.Cmd {
	return term.Command("sudo", append([]string{"-A"}, args...)...)
}

// List is everything built in. add receives the rest once the settings are here.
func (m *Machine) List(add func(...Step)) []Step {
	sh := m.Shell
	list := []Step{{
		ID: "homebrew", Title: "Homebrew",
		Check: func(ctx context.Context) bool {
			return m.brew() != "" && (runtime.GOOS != "darwin" || sh.OK(ctx, term.Command("xcode-select", "-p")))
		},
		Run: func(ctx context.Context, p func(Progress)) error {
			p(Progress{Now: "Installing Apple's command line tools and Homebrew. A window will ask for your password"})
			file := filepath.Join(m.StateDir, "homebrew-install.sh")
			if err := sh.Run(ctx, term.Command("curl", "-fsSL", "-o", file, brewURL)); err != nil {
				return fmt.Errorf("couldn't download Homebrew: %w", err)
			}
			c := term.Command("/bin/bash", file)
			c.Env = []string{"NONINTERACTIVE=1"}
			return sh.Run(ctx, c)
		},
	}, {
		ID: "ansible", Title: "Ansible", Needs: []string{"homebrew"},
		Check: func(ctx context.Context) bool {
			return sh.Has("ansible-playbook") && sh.Has("gh") &&
				sh.OK(ctx, term.Command("ansible-doc", "-t", "module", "community.general.homebrew"))
		},
		Run: func(ctx context.Context, _ func(Progress)) error {
			for tool, bin := range map[string]string{"ansible": "ansible-playbook", "gh": "gh"} {
				if sh.Has(bin) {
					continue
				}
				if err := sh.Run(ctx, term.Command("brew", "install", tool)); err != nil {
					return err
				}
			}
			if sh.OK(ctx, term.Command("ansible-doc", "-t", "module", "community.general.homebrew")) {
				return nil
			}
			return sh.Run(ctx, term.Command("ansible-galaxy", "collection", "install", "community.general"))
		},
	}}
	engine := Step{
		ID: "engine", Title: "nodramas", Needs: []string{"homebrew"},
		Check: func(ctx context.Context) bool {
			if !exists(m.engine() + "/playbooks/main.yml") {
				return false
			}
			if m.Engine == "" {
				m.update(ctx, m.engine())
			}
			return true
		},
		Run: func(ctx context.Context, _ func(Progress)) error {
			url := engineURL
			if u := os.Getenv("NODRAMAS_ENGINE_URL"); u != "" {
				url = u
			}
			return m.clone(ctx, url, m.engine())
		},
	}
	settings := Step{
		ID: "settings", Title: "Your settings", Needs: []string{"ansible", "engine"},
		Check: func(ctx context.Context) bool {
			if !m.haveConfig() {
				return false
			}
			m.update(ctx, m.configRoot())
			_, err := ReadFile(m.configRoot())
			return err == nil
		},
		Run: func(ctx context.Context, _ func(Progress)) error {
			if !m.haveConfig() {
				if err := m.clone(ctx, m.ConfigRepo, m.configRoot()); err != nil {
					return err
				}
			}
			if !m.haveConfig() {
				return Permanent{fmt.Errorf("%s has no config.yml, so it isn't a settings repo", m.configRoot())}
			}
			if _, err := ReadFile(m.configRoot()); err != nil {
				return Permanent{err}
			}
			return nil
		},
		OnDone: func() { add(m.fromSettings()...) },
	}
	list = append(list, engine)
	if m.needsGitHub() {
		settings.Needs = append(settings.Needs, "github")
		list = append(list, Step{
			ID: "github", Title: "GitHub sign-in", Kind: Terminal, Needs: []string{"ansible"},
			Text: "Your settings are on GitHub, so this Mac needs to sign in.\n\n" +
				"Press return, answer the questions, and finish in the browser window that opens.",
			Command: "gh auth login --hostname github.com --web",
			Check: func(ctx context.Context) bool {
				return sh.OK(ctx, term.Command("gh", "auth", "status", "--hostname", "github.com"))
			},
		})
	}
	return append(list, settings)
}

func (m *Machine) fromSettings() []Step {
	f, err := ReadFile(m.configRoot())
	if err != nil { // the settings step has already refused this
		return nil
	}
	sh := m.Shell
	list := []Step{{
		ID: "apps", Title: "Apps and tools", Needs: []string{"settings"},
		Check:    m.appsInstalled,
		TrustRun: true, // a package can be listed under a name brew has since changed
		Run: func(ctx context.Context, p func(Progress)) error {
			return m.playbook(ctx, "packages", p)
		},
	}, {
		ID: "dotfiles", Title: "Dotfiles and agents", Needs: []string{"settings"}, After: []string{"apps"},
		// Not checked against the files: apps rewrite their own settings all the
		// time, and coming back after a restart must not undo that.
		Fingerprint: m.configVersion,
		Run: func(ctx context.Context, p func(Progress)) error {
			return m.playbook(ctx, "dotfiles,agents", p)
		},
	}}
	last := "dotfiles"
	if f.Rex {
		list = append(list, Step{
			ID: "rex", Title: "Install Rex", Kind: Manual, Open: RexPage, Needs: []string{"settings"},
			Text:  "1. Press o to open the Rex download page\n2. Drag Rex into Applications\n\nNext time, run this from Rex.",
			Check: func(context.Context) bool { return m.HasRex() },
		})
	}
	if f.Xcode && runtime.GOOS == "darwin" {
		list = append(list, m.xcode()...)
		last = "xcode-finish"
	}
	return append(list, f.own(sh, []string{last})...)
}

func (m *Machine) xcode() []Step {
	sh := m.Shell
	dev := m.xcodeApp + "/Contents/Developer"
	build := dev + "/usr/bin/xcodebuild"
	selected := func(ctx context.Context) bool {
		p, err := sh.Quiet(ctx, term.Command("xcode-select", "-p"))
		return err == nil && real(p) == real(dev)
	}
	firstLaunch := func(ctx context.Context) bool {
		return sh.OK(ctx, term.Command(build, "-checkFirstLaunchStatus"))
	}
	simulator := func(ctx context.Context) bool {
		c := term.Command("xcrun", "simctl", "list", "runtimes", "available", "-j")
		c.Env = []string{"DEVELOPER_DIR=" + dev}
		out, err := sh.Quiet(ctx, c)
		return err == nil && hasIOS(out)
	}
	licence := func(ctx context.Context) bool { return sh.OK(ctx, term.Command(build, "-license", "check")) }

	return []Step{{
		ID: "xcode", Title: "Install Xcode", Kind: Manual, Open: xcodeStore, Needs: []string{"settings"},
		Text: "1. Press o to open Xcode in the App Store\n2. Sign in, then press Get and Install\n" +
			"3. Come back here and press return\n\nIt's a big download. I'll watch for it and carry on with everything else.",
		Check: func(ctx context.Context) bool { return m.xcodeInstalled(ctx, build) },
	}, {
		ID: "xcode-licence", Title: "Xcode licence", Kind: Manual, Open: xcodeLicence, Needs: []string{"xcode"},
		Text: "Apple needs you to agree to the Xcode licence. Press o to read it.\n\n" +
			"If you agree, press return and I'll accept it on this Mac for you.",
		Check: licence,
	}, {
		ID: "xcode-finish", Title: "Finish Xcode", Needs: []string{"xcode", "xcode-licence"},
		// After the packages: switching to Xcode in the middle of a brew install
		// changes the compiler under it.
		After: []string{"apps", "dotfiles"},
		Check: func(ctx context.Context) bool {
			return licence(ctx) && selected(ctx) && firstLaunch(ctx) && simulator(ctx)
		},
		Run: func(ctx context.Context, p func(Progress)) error {
			const total = 4
			for i, s := range []struct {
				now  string
				done func(context.Context) bool
				cmd  term.Cmd
			}{
				// The licence first, and with Xcode's own xcodebuild: once Xcode is
				// the selected one, an unaccepted licence stops Homebrew and git.
				{"Accepting the licence", licence, m.sudo(build, "-license", "accept")},
				{"Switching to the full Xcode", selected, m.sudo("xcode-select", "-s", m.xcodeApp)},
				{"Installing the parts Xcode adds at first launch", firstLaunch, m.sudo(build, "-runFirstLaunch")},
				{"Downloading the iOS simulator, a big one", simulator, term.Command(build, "-downloadPlatform", "iOS")},
			} {
				p(Progress{Now: s.now, Done: i, Total: total})
				if s.done(ctx) {
					continue
				}
				if err := sh.Run(ctx, s.cmd); err != nil {
					return fmt.Errorf("%s: %w", strings.ToLower(s.now[:1])+s.now[1:], err)
				}
			}
			return nil
		},
	}}
}

// xcodeInstalled waits for the App Store to stop writing: the app can be in place
// before all of it is.
func (m *Machine) xcodeInstalled(ctx context.Context, build string) bool {
	look := func() (string, bool) {
		if exists(strings.TrimSuffix(m.xcodeApp, ".app") + ".appdownload") {
			return "", false
		}
		st, err := os.Stat(build)
		if err != nil || st.Mode()&0o111 == 0 || !exists(m.xcodeApp+"/Contents/_CodeSignature/CodeResources") {
			return "", false
		}
		app, err := os.Stat(m.xcodeApp + "/Contents")
		if err != nil {
			return "", false
		}
		return fmt.Sprint(st.Size(), app.ModTime()), true
	}
	before, ok := look()
	if !ok {
		return false
	}
	if app, err := os.Stat(m.xcodeApp); err == nil && time.Since(app.ModTime()) > time.Hour {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(2 * time.Second):
	}
	after, ok := look()
	return ok && before == after
}

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func hasIOS(simctl string) bool {
	var list struct {
		Runtimes []struct {
			Identifier  string `json:"identifier"`
			IsAvailable bool   `json:"isAvailable"`
		} `json:"runtimes"`
	}
	if json.Unmarshal([]byte(simctl), &list) != nil {
		return false
	}
	for _, r := range list.Runtimes {
		if r.IsAvailable && strings.Contains(r.Identifier, ".iOS-") {
			return true
		}
	}
	return false
}

func (m *Machine) appsInstalled(ctx context.Context) bool {
	b, err := os.ReadFile(m.configRoot() + "/packages.yml")
	if err != nil {
		return false
	}
	var f struct {
		Homebrew struct {
			Formulae, Casks []string
			MacFormulae     []string `yaml:"macos_formulae"`
		}
	}
	if yaml.Unmarshal(b, &f) != nil {
		return false
	}
	want := map[string][]string{"--formula": f.Homebrew.Formulae}
	if runtime.GOOS == "darwin" {
		want["--formula"] = append(want["--formula"], f.Homebrew.MacFormulae...)
		want["--cask"] = f.Homebrew.Casks
	}
	for kind, names := range want {
		out, err := m.Shell.Quiet(ctx, term.Command("brew", "list", kind, "-1"))
		if err != nil && len(names) > 0 {
			return false
		}
		have := map[string]bool{}
		for _, n := range strings.Fields(out) {
			have[n] = true
		}
		for _, n := range names {
			if !have[n[strings.LastIndex(n, "/")+1:]] {
				return false
			}
		}
	}
	return true
}

// configVersion changes whenever the config repo does, committed or not.
func (m *Machine) configVersion() string {
	h := sha256.New()
	ctx := context.Background()
	for _, args := range [][]string{
		{"rev-parse", "HEAD"}, {"diff", "HEAD"}, {"status", "--porcelain", "-uall"},
	} {
		out, err := m.Shell.Quiet(ctx, m.git(append([]string{"-C", m.configRoot()}, args...)...))
		if err != nil {
			// Not a git repo, so there is no telling. Never the same twice.
			return time.Now().String()
		}
		fmt.Fprintln(h, out)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// playbook runs part of main.yml and follows it through the lines that
// callback_plugins/nodramas_progress.py writes.
func (m *Machine) playbook(ctx context.Context, tags string, report func(Progress)) error {
	events := filepath.Join(m.StateDir, "progress.jsonl")
	if err := os.WriteFile(events, nil, 0o600); err != nil {
		return err
	}
	c := term.Command("ansible-playbook", "playbooks/main.yml", "--tags", tags, "-e", "config_root="+m.configRoot())
	c.Dir = m.engine()
	c.Env = []string{
		"NODRAMAS_PROGRESS=" + events,
		"ANSIBLE_CALLBACK_PLUGINS=" + m.engine() + "/callback_plugins",
		"ANSIBLE_CALLBACKS_ENABLED=nodramas_progress",
		"ANSIBLE_FORCE_COLOR=1",
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	var t tracker
	go func() {
		defer close(stopped)
		f, err := os.Open(events)
		if err != nil {
			return
		}
		defer f.Close()
		r := bufio.NewReader(f)
		part, ended := "", false
		for {
			line, err := r.ReadString('\n')
			part += line
			if err == nil {
				if t.read(part) {
					report(t.Progress)
				}
				part = ""
				continue
			}
			if ended {
				return
			}
			select {
			case <-stop:
				// The reason it failed is often the last thing written, so read
				// once more.
				ended = true
			case <-time.After(200 * time.Millisecond):
			}
		}
	}()
	err := m.Shell.Run(ctx, c)
	close(stop)
	<-stopped
	if err != nil && len(t.failed) > 0 {
		return errors.New(t.failure())
	}
	if err != nil && t.message != "" {
		return errors.New(t.message)
	}
	return err
}

// tracker turns the playbook's events into "installing jq, 4 of 45".
type tracker struct {
	Progress
	plan    []string
	failed  []string
	message string
}

func (t *tracker) read(line string) bool {
	var e struct {
		Event, Task, Item, Message string
		Items                      []string
		OK                         bool
	}
	if json.Unmarshal([]byte(line), &e) != nil {
		return false
	}
	switch e.Event {
	case "plan":
		t.plan, t.Done, t.Total = e.Items, 0, len(e.Items)
		t.next()
	case "item":
		if t.Total == 0 {
			return false
		}
		t.Done++
		if !e.OK {
			t.failed = append(t.failed, e.Item)
			t.message = e.Message
		}
		t.next()
	case "task":
		if t.Total == 0 || t.Done >= t.Total {
			t.Now = e.Task
		}
	case "failed":
		t.message = e.Message
	}
	return true
}

func (t *tracker) next() {
	if t.Done < len(t.plan) {
		t.Now = "Installing " + t.plan[t.Done]
	}
}

var spaces = regexp.MustCompile(`\s+`)

func (t *tracker) failure() string {
	msg := spaces.ReplaceAllString(strings.TrimSpace(t.message), " ")
	if r := []rune(msg); len(r) > 200 {
		msg = string(r[:200]) + "…"
	}
	return fmt.Sprintf("%s didn't install. Everything else did. %s", strings.Join(t.failed, ", "), msg)
}
