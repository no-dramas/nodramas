package steps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/no-dramas/nodramas/internal/term"
)

// File is steps.yml in a config repo: what is left after the packages and the
// dotfiles, in the order it should happen.
type File struct {
	// Rex means these settings expect to be installed from the Rex terminal.
	Rex   bool       `yaml:"rex"`
	Xcode bool       `yaml:"xcode"`
	Steps []FileStep `yaml:"steps"`
}

// FileStep has exactly one of Run, Terminal and Do.
type FileStep struct {
	Title    string `yaml:"title"`
	Run      string `yaml:"run"`      // the installer runs it
	Terminal string `yaml:"terminal"` // it asks questions, so it gets the terminal
	Do       string `yaml:"do"`       // the person does this
	Check    string `yaml:"check"`    // succeeds once the step is done
	Open     string `yaml:"open"`     // a link, or the name of an app
}

func ReadFile(configRoot string) (*File, error) {
	path := filepath.Join(configRoot, "steps.yml")
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		f := &File{}
		if notes, err := os.ReadFile(filepath.Join(configRoot, "next-steps.md")); err == nil {
			f.Steps = []FileStep{{Title: "What's left to do", Do: string(notes)}}
		}
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	f := &File{}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true) // a misspelt key would silently drop a step's check
	if err := dec.Decode(f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	for i, s := range f.Steps {
		n := 0
		for _, v := range []string{s.Run, s.Terminal, s.Do} {
			if strings.TrimSpace(v) != "" {
				n++
			}
		}
		switch {
		case s.Title == "":
			return nil, fmt.Errorf("%s: step %d has no title", path, i+1)
		case n != 1:
			return nil, fmt.Errorf("%s: %q needs exactly one of run, terminal or do", path, s.Title)
		case seen[slug(s.Title)]:
			return nil, fmt.Errorf("%s: two steps are called %q", path, s.Title)
		}
		seen[slug(s.Title)] = true
	}
	return f, nil
}

var notWord = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	return "my-" + strings.Trim(notWord.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// own turns the file's steps into real ones. They come after everything built in.
func (f *File) own(sh *term.Shell, after []string) []Step {
	var out []Step
	for _, s := range f.Steps {
		if len(out) > 0 {
			after = []string{out[len(out)-1].ID}
		}
		st := Step{ID: slug(s.Title), Title: s.Title, Open: s.Open, Needs: []string{"settings"}, After: after}
		if s.Check != "" {
			check := term.Script(s.Check)
			st.Check = func(ctx context.Context) bool { return sh.OK(ctx, check) }
		}
		switch {
		case s.Run != "":
			run := term.Script(s.Run)
			st.Run = func(ctx context.Context, _ func(Progress)) error { return sh.Run(ctx, run) }
			// Remembered until the command itself changes.
			st.Fingerprint = func() string { return s.Run }
		case s.Terminal != "":
			st.Kind, st.Command = Terminal, s.Terminal
			st.Text = "This one asks you questions, so it takes over the screen until it's done:\n\n" + strings.TrimSpace(s.Terminal)
		default:
			st.Kind, st.Text = Manual, strings.TrimSpace(s.Do)
		}
		out = append(out, st)
	}
	return out
}
