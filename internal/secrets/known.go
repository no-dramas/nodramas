package secrets

import (
	_ "embed"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"go.yaml.in/yaml/v3"
)

// known is a place where tools keep keys and tokens. known.yml says what each part
// is for.
type known struct {
	Path   string
	What   string
	SignIn bool `yaml:"sign_in"`
	Only   string
	Fine   []string
}

// known.yml is data because scripts/secret_paths.py reads it too.
//
//go:embed known.yml
var knownYAML []byte

var usual = func() (out []known) {
	if err := yaml.Unmarshal(knownYAML, &out); err != nil {
		panic(err)
	}
	return
}()

// here says whether there is something worth offering. What it reads goes nowhere.
func (k known) here(home string) bool {
	full := filepath.Join(home, k.Path)
	if k.Only == "" {
		_, err := os.Lstat(full)
		return err == nil
	}
	// Stat first: opening a pipe would wait for ever.
	if st, err := os.Stat(full); err != nil || !st.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(full)
	if err != nil {
		return false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	return err == nil && regexp.MustCompile(k.Only).Match(b)
}
