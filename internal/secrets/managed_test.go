package secrets

import (
	"path/filepath"
	"regexp"
	"testing"
)

func TestClash(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	write(t, root, "config.yml", `
dotfiles_files:
  - {src: a, dest: "{{ home_dir }}/.netrc"}
  - {src: b, dest: "{{ home_dir }}/.ssh/config"}
  - {src: c, dest: "{{ home_dir }}/.aws/config"}
dotfiles_trees:
  - {src: d, dest: "{{ home_dir }}/.config/tool/private"}
claude_files:
  - {src: e, dest: "{{ claude_home }}/.credentials.json"}
claude_skill_dir: {source: x, dest: y}
`, 0o644)
	m := ReadManaged(root, home)
	for p, want := range map[string]string{
		".netrc": ".netrc", ".ssh": "", ".ssh/config": ".ssh/config", ".aws/config": ".aws/config",
		".config/tool": ".config/tool/private", ".config/too": "", ".claude/.credentials.json": ".claude/.credentials.json",
		".config/tool/private/key": "", // the folder is saved, but pull leaves this out of it
	} {
		if got := m.Clash(p); got != want {
			t.Errorf("%s: %q", p, got)
		}
	}
	if ReadManaged(filepath.Join(root, "none"), home).Clash(".netrc") != "" {
		t.Error("no config.yml clashed")
	}
}

func TestKnownIsUsable(t *testing.T) {
	for _, k := range usual {
		if p, ok := inHome(k.Path); !ok || p != k.Path || k.What == "" {
			t.Errorf("%+v", k)
		}
		regexp.MustCompile(k.Only)
	}
	if len(usual) < 40 {
		t.Errorf("only %d", len(usual))
	}
}
