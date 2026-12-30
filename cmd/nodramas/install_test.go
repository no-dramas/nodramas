package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/no-dramas/nodramas/internal/secrets"
)

// newMac is a terminal on a machine with nothing on it, where install.sh has just
// arrived on a pipe with these arguments.
type newMac struct {
	t     *testing.T
	cmd   *exec.Cmd
	tty   *os.File
	home  string
	mu    sync.Mutex
	seen  bytes.Buffer
	ended chan error
}

func startOnANewMac(t *testing.T, args ...string) *newMac {
	t.Helper()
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

	c := exec.Command("/bin/bash", append([]string{"-c", `f=$1; shift; cat "$f" | /bin/bash -s -- "$@"`, "-", script}, args...)...)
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
	m := &newMac{t: t, cmd: c, tty: tty, home: home, ended: make(chan error, 1)}
	t.Cleanup(func() { _ = tty.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := tty.Read(buf)
			m.mu.Lock()
			m.seen.Write(buf[:n])
			m.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return m
}

func (m *newMac) screen() string { m.mu.Lock(); defer m.mu.Unlock(); return m.seen.String() }

func (m *newMac) fail(what string) {
	m.t.Helper()
	_ = syscall.Kill(-m.cmd.Process.Pid, syscall.SIGKILL)
	m.t.Fatalf("%s\n%q", what, m.screen())
}

func (m *newMac) waitFor(text string) {
	m.t.Helper()
	for end := time.Now().Add(30 * time.Second); !strings.Contains(m.screen(), text); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			m.fail("never showed " + text)
		}
	}
}

func (m *newMac) press(keys string) {
	m.t.Helper()
	if _, err := io.WriteString(m.tty, keys); err != nil {
		m.t.Fatal(err)
	}
}

func (m *newMac) waitForEnd() {
	m.t.Helper()
	go func() { m.ended <- m.cmd.Wait() }()
	select {
	case err := <-m.ended:
		if err != nil {
			m.fail(err.Error())
		}
	case <-time.After(20 * time.Second):
		m.fail("it never heard the last key")
	}
}

// The whole way in on a new Mac: install.sh downloads the program and hands it the
// terminal. On macOS a program given /dev/tty as its stdin draws its screens and
// never sees a key, so this presses one.
func TestInstallScriptStartsAProgramThatHearsKeys(t *testing.T) {
	m := startOnANewMac(t, "--demo")
	m.waitFor("nothing is really installed")
	m.press("q")
	m.waitForEnd()
}

// The same way in, for the keys a private config repo may need first.
func TestInstallScriptRestoresSecretsFirst(t *testing.T) {
	old, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(old, ".netrc"), []byte("a token"), 0o600); err != nil {
		t.Fatal(err)
	}
	const password = "correct horse battery"
	r, err := secrets.Backup(old, old, []string{".netrc"}, password, dir)
	if err != nil {
		t.Fatal(err)
	}
	m := startOnANewMac(t, "secrets", "restore", r.File)
	m.waitFor("Password for")
	m.press(password + "\r")
	m.waitFor("The password is right")
	m.press("\r")
	m.waitFor("1 file restored")
	m.press("\r")
	m.waitForEnd()
	if b, err := os.ReadFile(filepath.Join(m.home, ".netrc")); string(b) != "a token" {
		t.Errorf("%q %v", b, err)
	}
	if strings.Contains(m.screen(), "horse") {
		t.Error("the password was on the screen")
	}
}

// An agent runs this one, with no terminal, on a Mac whose program may be older.
func TestSecretsStatusReplacesAProgramThatIsTooOld(t *testing.T) {
	m := startOnANewMac(t, "secrets", "status")
	m.waitFor("No backup has been made")
	m.waitForEnd()
	bin := filepath.Join(m.home, ".local", "bin", "nodramas")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho too old >&2; exit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(m.cmd.Args[0], m.cmd.Args[1:]...)
	c.Dir, c.Env = m.cmd.Dir, m.cmd.Env
	out, err := c.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "No backup has been made") {
		t.Errorf("%v\n%s", err, out)
	}
}
