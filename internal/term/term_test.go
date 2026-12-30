package term

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testShell(t *testing.T) *Shell {
	t.Helper()
	out, err := NewOutput(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	return &Shell{Out: out, Env: os.Environ}
}

func TestRunShowsTheCommandAndItsColours(t *testing.T) {
	sh := testShell(t)
	if err := sh.Run(context.Background(), Script(`test -t 1 && printf '\033[31mred\033[0m\n'`)); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(sh.Out.Path())
	if !bytes.Contains(b, []byte("\x1b[31mred")) {
		t.Errorf("no colour, so the command had no terminal: %q", b)
	}
	if got := sh.Out.Render(); !strings.Contains(got, "red") || !strings.Contains(got, "$") {
		t.Errorf("screen: %q", got)
	}
	if sh.Out.Last() != "red" {
		t.Errorf("last line: %q", sh.Out.Last())
	}
}

func TestACommandThatAsksFailsInsteadOfHanging(t *testing.T) {
	sh := testShell(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sh.Run(ctx, Script("read -r x </dev/tty")); err == nil || ctx.Err() != nil {
		t.Errorf("err=%v ctx=%v", err, ctx.Err())
	}
}

func TestStoppingStopsWhatTheCommandStarted(t *testing.T) {
	sh := testShell(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	begin := time.Now()
	if err := sh.Run(ctx, Script("sleep 30; echo no")); err == nil {
		t.Error("no error")
	}
	if time.Since(begin) > 4*time.Second {
		t.Error("it kept going")
	}
}

func TestExitCodeIsInTheError(t *testing.T) {
	err := testShell(t).Run(context.Background(), Script("exit 7"))
	if err == nil || !strings.Contains(err.Error(), "7") {
		t.Error(err)
	}
}

// Stands in for Rex: a program called rex that starts what follows "--".
func TestTheRexPaneFollowsTheOutputAndCloses(t *testing.T) {
	sh := testShell(t)
	if err := os.WriteFile(sh.Out.Path(), []byte("an earlier run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	owner := exec.Command("sleep", "30")
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	read, write, _ := os.Pipe()
	stdout := os.Stdout
	os.Stdout = write
	defer func() { os.Stdout = stdout }()
	done := make(chan error, 1)
	go func() { done <- Follow(sh.Out.Path(), owner.Process.Pid) }()
	time.Sleep(200 * time.Millisecond)
	sh.Out.Say("hello")
	time.Sleep(200 * time.Millisecond)
	_ = owner.Process.Kill()
	_ = owner.Wait()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("it stayed open after the installer went away")
	}
	write.Close()
	var got bytes.Buffer
	_, _ = got.ReadFrom(read)
	if !strings.Contains(got.String(), "hello") || strings.Contains(got.String(), "earlier") {
		t.Errorf("%q", got.String())
	}
}

func TestOpenRexPaneAsksRexForASplit(t *testing.T) {
	sh := testShell(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	if err := os.WriteFile(filepath.Join(dir, "rex"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REX_BLOCK", "b1")
	t.Setenv("REX_BIN_DIR", dir)
	if !InRex() {
		t.Fatal("not in Rex")
	}
	if err := OpenRexPane(context.Background(), sh.Out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	args := strings.Split(strings.TrimSpace(string(b)), "\n")
	if args[0] != "split" || !strings.Contains(string(b), "--focus=false") || args[len(args)-3] != "follow" || args[len(args)-2] != sh.Out.Path() {
		t.Errorf("%q", args)
	}
}
