package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// The whole way in on a new Mac: install.sh arrives on a pipe, downloads the
// program, and hands it the terminal. On macOS a program given /dev/tty as its
// stdin draws its screens and never sees a key, so this presses one.
func TestInstallScriptStartsAProgramThatHearsKeys(t *testing.T) {
	dir := t.TempDir()
	release, bin, home := filepath.Join(dir, "release"), filepath.Join(dir, "bin"), filepath.Join(dir, "home")
	for _, d := range []string{release, bin, home} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	program := filepath.Join(release, "nodramas-darwin-arm64")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	sum := exec.Command("shasum", "-a", "256", "nodramas-darwin-arm64")
	sum.Dir = release
	b, err := sum.Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program+".sha256", b, 0o600); err != nil {
		t.Fatal(err)
	}
	// So that this also runs on Linux, where install.sh would hand over.
	uname := "#!/bin/sh\n[ \"$1\" = -m ] && echo arm64 || echo Darwin\n"
	if err := os.WriteFile(filepath.Join(bin, "uname"), []byte(uname), 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}

	c := exec.Command("/bin/bash", "-c", `cat "$1" | /bin/bash -s -- --demo`, "-", script)
	c.Dir = home
	for _, kv := range os.Environ() {
		if !bytes.HasPrefix([]byte(kv), []byte("REX_")) {
			c.Env = append(c.Env, kv)
		}
	}
	c.Env = append(c.Env, "HOME="+home, "TERM=xterm-256color",
		"PATH="+bin+":"+os.Getenv("PATH"), "NODRAMAS_RELEASE_URL=file://"+release)
	tty, err := pty.StartWithSize(c, &pty.Winsize{Cols: 140, Rows: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()

	var mu sync.Mutex
	var seen bytes.Buffer
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := tty.Read(buf)
			mu.Lock()
			seen.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	screen := func() string { mu.Lock(); defer mu.Unlock(); return seen.String() }
	fail := func(what string) {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		t.Fatalf("%s\n%q", what, screen())
	}

	for end := time.Now().Add(30 * time.Second); !bytes.Contains([]byte(screen()), []byte("nothing is really installed")); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			fail("the screens never came up")
		}
	}
	if _, err := io.WriteString(tty, "q"); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- c.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			fail(err.Error())
		}
	case <-time.After(20 * time.Second):
		fail("it never heard the q")
	}
}
