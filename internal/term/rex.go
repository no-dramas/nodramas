package term

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	xterm "github.com/charmbracelet/x/term"
)

// Rex (superlogical.com/rex) sets these in every terminal it opens.
func InRex() bool { return os.Getenv("REX_BLOCK") != "" && os.Getenv("REX_BIN_DIR") != "" }

// OpenRexPane splits the Rex window and follows the output in the new half. The
// new terminal runs this same program with "follow", which closes when we exit.
func OpenRexPane(ctx context.Context, out *Output) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	msg, err := exec.CommandContext(ctx, filepath.Join(os.Getenv("REX_BIN_DIR"), "rex"),
		"split", "--split", "right", "--focus=false", "--label", "nodramas output", "--shell", "none",
		"--", self, "follow", out.Path(), strconv.Itoa(os.Getpid())).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(msg)))
	}
	return nil
}

func sizeFile(out string) string { return out + ".size" }

// ReadPaneSize is the size of the terminal following the output, so commands can
// be told how wide the place they are shown in is.
func ReadPaneSize(out string) (w, h int, ok bool) {
	b, err := os.ReadFile(sizeFile(out))
	if err != nil {
		return 0, 0, false
	}
	n, _ := fmt.Sscan(string(b), &w, &h)
	return w, h, n == 2
}

// ForgetPaneSize drops the size a previous run's terminal left behind. A new one
// writing it again is also the proof that it really opened.
func ForgetPaneSize(out string) { _ = os.Remove(sizeFile(out)) }

// Follow is the other half: print the file as it grows, until pid is gone.
func Follow(path string, pid int) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	writeSize := func() {
		if w, h, err := xterm.GetSize(os.Stdout.Fd()); err == nil {
			_ = os.WriteFile(sizeFile(path), []byte(fmt.Sprintf("%d %d", w, h)), 0o600)
		}
	}
	// Only this run: the file also holds the earlier ones. The installer opens
	// the pane before it runs anything.
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	writeSize()
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	for {
		if _, err := io.Copy(os.Stdout, f); err != nil {
			return err
		}
		if syscall.Kill(pid, 0) != nil {
			return nil
		}
		select {
		case <-resized:
			writeSize()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
