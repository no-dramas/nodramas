package steps

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/no-dramas/nodramas/internal/term"
)

// TestRealMac runs the installer, minus its screens, on a Mac that can be thrown
// away. It rewrites $HOME, so it only runs when asked.
func TestRealMac(t *testing.T) {
	if os.Getenv("NODRAMAS_E2E") == "" || runtime.GOOS != "darwin" {
		t.Skip("set NODRAMAS_E2E=1 on a Mac that can be thrown away")
	}
	engine, _ := filepath.Abs("../..")
	config := t.TempDir()
	if out, err := exec.Command("cp", "-R", engine+"/tests/fixtures/config/.", config).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(config, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// One that doesn't exist, first, so it would take the others with it if they
	// were installed together.
	const good = "homebrew:\n  formulae: [%s jq, hello]\n  casks: [%s font-hack]\n"
	broken := strings.NewReplacer("[%s jq", "[nodramas-no-such-formula, jq", "[%s font", "[font").Replace(good)
	write("packages.yml", broken)
	write("steps.yml", "xcode: true\nsteps:\n  - {title: Marker, run: 'touch ~/nodramas-marker', check: 'test -e ~/nodramas-marker'}\n")

	state := t.TempDir()
	out, err := term.NewOutput(filepath.Join(state, "out"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			b, _ := os.ReadFile(out.Path())
			t.Logf("%s", b)
		}
	})
	store, _ := OpenStore(filepath.Join(state, "s"))
	m, err := NewMachine(Options{Engine: engine, Config: config, StateDir: state}, out, store)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(store, nil)
	r.Pause = func(int) time.Duration { return time.Second }
	r.Add(m.List(func(s ...Step) { r.Add(s...) })...)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); r.Settle(10 * time.Second) }()
	go func() { r.Look(ctx); r.Run(ctx) }()

	wait := func(what string, f func() bool) {
		t.Helper()
		for end := time.Now().Add(18 * time.Minute); time.Now().Before(end); time.Sleep(time.Second) {
			if f() {
				return
			}
			if status(r, "xcode-licence") == Yours {
				r.Confirm("xcode-licence")
			}
		}
		for _, s := range r.Steps() {
			t.Logf("%s: status %d %s", s.ID, s.Status, s.Err)
		}
		t.Fatalf("never happened: %s", what)
	}

	wait("the package that doesn't exist fails", func() bool { return status(r, "apps") == Failed })
	for _, s := range r.Steps() {
		if s.ID == "apps" && !strings.HasPrefix(s.Err, "nodramas-no-such-formula didn't install") {
			t.Errorf("it said: %s", s.Err)
		}
	}
	for _, p := range [][]string{{"--formula", "hello"}, {"--cask", "font-hack"}} {
		if exec.Command("brew", "list", p[0], p[1]).Run() != nil {
			t.Errorf("%s wasn't installed because of another package", p[1])
		}
	}
	write("packages.yml", strings.ReplaceAll(good, "%s ", ""))
	r.Retry("apps")
	wait("everything", r.Finished)
	for _, s := range r.Steps() {
		if s.Status != Done {
			t.Errorf("%s: status %d %s", s.ID, s.Status, s.Err)
		}
	}
	home, _ := os.UserHomeDir()
	if !exists(home+"/nodramas-marker") || !exists(home+"/.zshrc") {
		t.Error("the settings aren't here")
	}

	// And coming back finds all of it.
	again := NewRunner(store, nil)
	m2, _ := NewMachine(Options{Engine: engine, Config: config, StateDir: state}, out, store)
	again.Add(m2.List(func(s ...Step) { again.Add(s...) })...)
	again.Look(ctx)
	for _, s := range again.Steps() {
		// The copy of the fixture isn't a git repo, so its version is unknowable.
		if s.Status != Done && s.ID != "dotfiles" {
			t.Errorf("%s isn't seen as done", s.ID)
		}
	}
}
