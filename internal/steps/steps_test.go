package steps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/no-dramas/nodramas/internal/term"
)

func newRunner(t *testing.T, path string, list ...Step) *Runner {
	t.Helper()
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(store, list)
	r.Pause = func(int) time.Duration { return time.Millisecond }
	r.WatchEvery = time.Millisecond
	return r
}

func start(t *testing.T, r *Runner) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); r.Settle(time.Second) })
	go func() { r.Look(ctx); r.Run(ctx) }()
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func status(r *Runner, id string) Status {
	for _, s := range r.Steps() {
		if s.ID == id {
			return s.Status
		}
	}
	return -1
}

func ok(context.Context, func(Progress)) error { return nil }

func TestAStepIsTriedThreeTimesThenAsks(t *testing.T) {
	tries := 0
	r := newRunner(t, filepath.Join(t.TempDir(), "s"),
		Step{ID: "a", Run: func(context.Context, func(Progress)) error { tries++; return errors.New("no") }},
		Step{ID: "b", After: []string{"a"}, Run: ok},
		Step{ID: "c", Needs: []string{"a"}, Run: ok},
	)
	start(t, r)
	waitFor(t, "a fails, b carries on", func() bool { return status(r, "a") == Failed && status(r, "b") == Done })
	if tries != Tries {
		t.Errorf("%d tries", tries)
	}
	if status(r, "c") != Waiting {
		t.Error("c ran without what it needs")
	}
	if r.Finished() {
		t.Error("finished with a failure nobody has answered")
	}
}

func TestAFailureThatCantBeRetriedIsTriedOnce(t *testing.T) {
	tries := 0
	r := newRunner(t, filepath.Join(t.TempDir(), "s"), Step{ID: "a", Run: func(context.Context, func(Progress)) error {
		tries++
		return Permanent{errors.New("no")}
	}})
	start(t, r)
	waitFor(t, "fail", func() bool { return status(r, "a") == Failed })
	if tries != 1 {
		t.Errorf("%d tries", tries)
	}
}

func TestSuccessIsCheckedOnTheMachine(t *testing.T) {
	r := newRunner(t, filepath.Join(t.TempDir(), "s"),
		Step{ID: "a", Run: ok, Check: func(context.Context) bool { return false }})
	start(t, r)
	waitFor(t, "a run that changed nothing fails", func() bool { return status(r, "a") == Failed })
}

func TestComingBackSkipsWhatIsDone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	runs, version := 0, "1"
	list := []Step{{ID: "a", Fingerprint: func() string { return version },
		Run: func(context.Context, func(Progress)) error { runs++; return nil }}}
	for _, want := range []int{1, 1} {
		r := newRunner(t, path, list...)
		start(t, r)
		waitFor(t, "done", r.Finished)
		if runs != want {
			t.Fatalf("ran %d times, want %d", runs, want)
		}
	}
	version = "2"
	r := newRunner(t, path, list...)
	start(t, r)
	waitFor(t, "done", r.Finished)
	if runs != 2 {
		t.Error("changed settings weren't applied")
	}
}

func TestABrokenStateFileStartsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	if err := os.WriteFile(path, []byte(`{"done": {"a`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRunner(t, path, Step{ID: "a", Run: ok})
	start(t, r)
	waitFor(t, "done", r.Finished)
}

func TestAWatchedStepFinishesByItselfAndDoesntHoldUpTheRest(t *testing.T) {
	there := make(chan struct{})
	r := newRunner(t, filepath.Join(t.TempDir(), "s"),
		Step{ID: "x", Kind: Manual, Check: func(context.Context) bool {
			select {
			case <-there:
				return true
			default:
				return false
			}
		}},
		Step{ID: "auto", Run: ok},
		Step{ID: "after", After: []string{"x"}, Run: ok},
		Step{ID: "finish", Needs: []string{"x"}, Run: ok},
	)
	start(t, r)
	waitFor(t, "auto", func() bool { return status(r, "auto") == Done && status(r, "x") == Yours })
	if status(r, "after") != Waiting {
		t.Error("a step ran before the one it comes after")
	}
	r.Start("x")
	waitFor(t, "after", func() bool { return status(r, "after") == Done })
	if status(r, "finish") != Waiting {
		t.Error("finish ran too early")
	}
	close(there)
	waitFor(t, "everything", r.Finished)
}

func TestWhatIsPutOffIsOfferedOnceMore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	r := newRunner(t, path, Step{ID: "m", Kind: Manual}, Step{ID: "a", Run: ok})
	start(t, r)
	yours := func() bool { return status(r, "m") == Yours }
	waitFor(t, "first offer", yours)
	r.PutOff("m")
	waitFor(t, "second offer", yours)
	r.PutOff("m")
	waitFor(t, "finished without it", r.Finished)
	r.Retry("m")
	waitFor(t, "a change of mind", yours)
	r.Confirm("m")
	waitFor(t, "finished", func() bool { return r.Finished() && status(r, "m") == Done })

	again := newRunner(t, path, Step{ID: "m", Kind: Manual})
	start(t, again)
	waitFor(t, "remembered", again.Finished)
}

// Xcode is a download of hours: the steps after "Finish Xcode" can't wait for it,
// and must not be lost when it is put off for good.
func TestAStepThatCantStartYetDoesntHoldUpTheRest(t *testing.T) {
	list := func() []Step {
		no := func(context.Context) bool { return false }
		return []Step{
			{ID: "xcode", Kind: Manual, Check: no},
			{ID: "licence", Kind: Manual, Check: no, Needs: []string{"xcode"}},
			{ID: "finish", Needs: []string{"xcode", "licence"}, Run: ok},
			{ID: "mine", After: []string{"finish"}, Run: ok},
		}
	}
	for name, act := range map[string]func(*Runner){
		"started": func(r *Runner) { r.Start("xcode") },
		"put off": func(r *Runner) { r.PutOff("xcode") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRunner(t, filepath.Join(t.TempDir(), "s"), list()...)
			start(t, r)
			waitFor(t, "asks for xcode", func() bool { return status(r, "xcode") == Yours })
			time.Sleep(20 * time.Millisecond)
			if status(r, "mine") != Waiting {
				t.Fatal("it went ahead before the person had seen the step before it")
			}
			act(r)
			waitFor(t, "mine runs", func() bool { return status(r, "mine") == Done })
			if status(r, "finish") != Waiting {
				t.Error("finish ran without xcode")
			}
		})
	}
}

func TestSettingsBringTheRestOfTheList(t *testing.T) {
	var r *Runner
	r = newRunner(t, filepath.Join(t.TempDir(), "s"), Step{ID: "settings", Run: ok, OnDone: func() { r.Add(Step{ID: "more", Run: ok}) }})
	start(t, r)
	waitFor(t, "more", func() bool { return status(r, "more") == Done })
}

func TestReadFile(t *testing.T) {
	for name, c := range map[string]struct{ yml, err string }{
		"good":      {"rex: true\nxcode: true\nsteps:\n  - {title: Languages, run: mise install}\n  - {title: Karabiner, do: Allow it}\n", ""},
		"empty":     {"", ""},
		"two kinds": {"steps:\n  - {title: A, run: x, do: y}\n", "exactly one"},
		"no kind":   {"steps:\n  - {title: A, check: x}\n", "exactly one"},
		"no title":  {"steps:\n  - {run: x}\n", "no title"},
		"twice":     {"steps:\n  - {title: A, run: x}\n  - {title: a, run: y}\n", "two steps"},
		"typo":      {"steps:\n  - {title: A, run: x, chekc: y}\n", "chekc"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "steps.yml"), []byte(c.yml), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := ReadFile(dir)
			if (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Error(err)
			}
		})
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "next-steps.md"), []byte("sign in"), 0o600); err != nil {
		t.Fatal(err)
	}
	if f, err := ReadFile(dir); err != nil || len(f.Steps) != 1 || f.Steps[0].Do != "sign in" {
		t.Error("next-steps.md isn't used when there is no steps.yml")
	}
}

func TestTracker(t *testing.T) {
	var tr tracker
	for _, l := range []string{
		`{"event":"task","task":"See which formulae are installed"}`,
		`{"event":"plan","items":["jq","tree","zed"]}`,
		`{"event":"item","item":"jq","ok":true}`,
	} {
		tr.read(l)
	}
	if tr.Now != "Installing tree" || tr.Done != 1 || tr.Total != 3 {
		t.Errorf("%+v", tr)
	}
	tr.read(`{"event":"item","item":"tree","ok":false,"message":"timed\n out"}`)
	tr.read(`{"event":"item","item":"zed","ok":true}`)
	tr.read(`{"event":"failed","message":"These didn't install"}`)
	if !strings.HasPrefix(tr.failure(), "tree didn't install") {
		t.Error(tr.failure())
	}
}

// A package that fails right before the playbook ends is still named.
func TestAFailureAtTheVeryEndIsReported(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(home+"/.local/bin", 0o700); err != nil {
		t.Fatal(err)
	}
	const fake = `#!/bin/bash
echo '{"event":"plan","items":["tree"]}' >> "$NODRAMAS_PROGRESS"
sleep 0.3
echo '{"event":"item","item":"tree","ok":false,"message":"timed out"}' >> "$NODRAMAS_PROGRESS"
exit 2
`
	if err := os.WriteFile(home+"/.local/bin/ansible-playbook", []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := term.NewOutput(home + "/out")
	if err != nil {
		t.Fatal(err)
	}
	store, _ := OpenStore(home + "/s")
	m, err := NewMachine(Options{Engine: home, Config: home, StateDir: home}, out, store)
	if err != nil {
		t.Fatal(err)
	}
	err = m.playbook(context.Background(), "packages", func(Progress) {})
	if err == nil || !strings.HasPrefix(err.Error(), "tree didn't install") {
		t.Errorf("it said: %v", err)
	}
}

func TestHasIOS(t *testing.T) {
	const f = `{"runtimes":[{"identifier":"com.apple.CoreSimulator.SimRuntime.%s","isAvailable":true}]}`
	if !hasIOS(strings.Replace(f, "%s", "iOS-27-1", 1)) || hasIOS(strings.Replace(f, "%s", "watchOS-27-1", 1)) || hasIOS("") {
		t.Error("wrong")
	}
}

// Settings that are already here are used without signing in to GitHub, and a
// checkout that can't be updated is used as it is.
func TestListWithSettingsOnDisk(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("NODRAMAS_CONFIG", "")
	t.Setenv("NODRAMAS_ENGINE", "")
	out, err := term.NewOutput(filepath.Join(home, "out"))
	if err != nil {
		t.Fatal(err)
	}
	store, _ := OpenStore(filepath.Join(home, "s"))
	m, err := NewMachine(Options{StateDir: home, ConfigRepo: "git@github.com:you/config.git"}, out, store)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(l []Step) (s string) {
		for _, x := range l {
			s += x.ID + " "
		}
		return
	}
	if got := ids(m.List(nil)); got != "homebrew ansible engine github settings " {
		t.Error(got)
	}
	_ = os.Mkdir(home+"/nodramas-config", 0o755)
	_ = os.WriteFile(home+"/nodramas-config/config.yml", nil, 0o600)
	_ = os.WriteFile(home+"/nodramas-config/steps.yml", []byte("steps:\n  - {title: One, run: 'true'}\n  - {title: Two, do: it}\n"), 0o600)
	if got := ids(m.List(nil)); got != "homebrew ansible engine settings " {
		t.Error(got)
	}
	rest := m.fromSettings()
	if got := ids(rest); got != "apps dotfiles my-one my-two " {
		t.Error(got)
	}
	if last := rest[len(rest)-1]; last.After[0] != "my-one" {
		t.Error("the config repo's steps don't keep their order")
	}
	if st, err := os.Stat(m.askpass); err != nil || st.Mode().Perm() != 0o700 {
		t.Error("no password window script", err)
	}
}
