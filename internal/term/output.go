// Package term runs commands as if someone had typed them: on a pseudo-terminal,
// so they keep their colours and progress bars, with everything they print going
// to one place that a screen can show.
package term

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// Output is everything the commands print. It keeps a file, which is the log and
// what a second terminal follows, and a small screen for the split view.
type Output struct {
	mu     sync.Mutex
	file   *os.File
	screen *vt.SafeEmulator
	w, h   int
	line   []byte
	last   string
}

func NewOutput(path string) (*Output, error) {
	// 0600: a command can print something private.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	o := &Output{file: f, screen: vt.NewSafeEmulator(80, 24), w: 80, h: 24}
	// The screen answers queries ("where is the cursor?") through a pipe. With
	// nobody reading, the first query would block every later write.
	go func() {
		buf := make([]byte, 256)
		for {
			if _, err := o.screen.Read(buf); err != nil {
				return
			}
		}
	}()
	return o, nil
}

func (o *Output) Path() string { return o.file.Name() }

func (o *Output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, err := o.file.Write(p); err != nil {
		return 0, err
	}
	_, _ = o.screen.Write(p)
	for _, b := range p {
		if b != '\n' && b != '\r' {
			if len(o.line) < 4096 {
				o.line = append(o.line, b)
			}
			continue
		}
		o.keepLine()
	}
	return len(p), nil
}

func (o *Output) keepLine() {
	if s := strings.TrimSpace(ansi.Strip(string(o.line))); s != "" {
		o.last = s
	}
	o.line = o.line[:0]
}

// Say adds a line of the installer's own.
func (o *Output) Say(format string, a ...any) {
	fmt.Fprintf(o, "\x1b[2m%s\x1b[0m\r\n", fmt.Sprintf(format, a...))
}

func (o *Output) Last() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.last
}

func (o *Output) Resize(w, h int) {
	if w < 20 || h < 3 {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if w != o.w || h != o.h {
		o.w, o.h = w, h
		o.screen.Resize(w, h)
	}
}

func (o *Output) Size() (w, h int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.w, o.h
}

func (o *Output) Render() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.screen.Render()
}
