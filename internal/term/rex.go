package term

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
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

// OpenRexPane splits the Rex window and follows the output in the new half, with
// this same program running "follow". It returns the new terminal's id, or "" if
// Rex didn't say.
func OpenRexPane(ctx context.Context, out *Output) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	msg, err := rex(ctx, "split", "--split", "right", "--focus=false", "--label", "nodramas output",
		"--shell", "none", "--json", "--", self, "follow", out.Path(), strconv.Itoa(os.Getpid()))
	if err != nil {
		return "", err
	}
	var made struct {
		BlockIDs []string `json:"block_ids"`
	}
	if json.Unmarshal(msg, &made) != nil || len(made.BlockIDs) == 0 {
		return "", nil
	}
	return made.BlockIDs[0], nil
}

// FocusRexPane moves the keyboard to a terminal OpenRexPane opened.
func FocusRexPane(ctx context.Context, id string) error {
	_, err := rex(ctx, "block", "focus", id)
	return err
}

func rex(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, filepath.Join(os.Getenv("REX_BIN_DIR"), "rex"), args...).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
	}
	return out, err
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

// Follow is the other half: print the file as it grows, until pid is gone. Then it
// stays, so the output can still be read, until return is pressed or the next run
// opens a terminal of its own.
func Follow(path string, pid int) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	me := strconv.Itoa(os.Getpid())
	writeSize := func() {
		if w, h, err := xterm.GetSize(os.Stdout.Fd()); err == nil {
			_ = os.WriteFile(sizeFile(path), []byte(fmt.Sprintf("%d %d %s", w, h, me)), 0o600)
		}
	}
	// Only this run: the file also holds the earlier ones. The installer opens
	// the pane before it runs anything.
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	writeSize()
	// Read all along, so that a return pressed during the install is used up and
	// doesn't close this the moment it ends.
	lines := make(chan bool)
	go func() {
		in := bufio.NewReader(os.Stdin)
		for {
			_, err := in.ReadString('\n')
			lines <- err == nil
			if err != nil {
				return
			}
		}
	}()
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	keyboard := true
	for {
		// Looked at before the copy, so that the last thing printed isn't missed.
		gone := syscall.Kill(pid, 0) != nil
		if _, err := io.Copy(os.Stdout, f); err != nil {
			return err
		}
		if gone {
			break
		}
		select {
		case <-resized:
			writeSize()
		case keyboard = <-lines:
			if !keyboard {
				lines = nil
			}
		case <-time.After(50 * time.Millisecond):
		}
	}
	if !keyboard {
		return nil
	}
	fmt.Print("\r\n\x1b[0m\x1b[1mnodramas has closed.\x1b[0m The output stays here. Press return to close it.\r\n")
	for {
		select {
		case <-lines:
			return nil
		case <-time.After(200 * time.Millisecond):
			// The next run takes this file over. The demo deletes the whole folder
			// as it ends, which is not that.
			b, err := os.ReadFile(sizeFile(path))
			if _, gone := os.Stat(filepath.Dir(path)); gone == nil && (err != nil || !strings.HasSuffix(string(b), " "+me)) {
				return nil
			}
		}
	}
}
