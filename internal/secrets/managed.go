package secrets

import (
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Managed is what a config repo saves, relative to the home folder.
type Managed struct{ paths []string }

// ReadManaged reads config.yml. One it can't read holds nothing it can warn about;
// the install says what is wrong with it.
func ReadManaged(root, home string) (m Managed) {
	b, err := os.ReadFile(filepath.Join(root, "config.yml"))
	if err != nil {
		return
	}
	var keys map[string]yaml.Node
	if yaml.Unmarshal(b, &keys) != nil {
		return
	}
	fill := strings.NewReplacer("{{ home_dir }}", home, "{{ agents_home }}", home+"/.agents", "{{ claude_home }}", home+"/.claude")
	for name, node := range keys {
		var entries []struct{ Dest string }
		if !strings.HasSuffix(name, "_files") && !strings.HasSuffix(name, "_trees") || node.Decode(&entries) != nil {
			continue
		}
		for _, e := range entries {
			if rel, err := filepath.Rel(home, fill.Replace(e.Dest)); err == nil && filepath.IsLocal(rel) {
				m.paths = append(m.paths, rel)
			}
		}
	}
	return
}

// Clash is the first thing the config repo saves that is p or in it. It would be in
// git unencrypted, so scripts/secret_paths.py stops the install over it.
func (m Managed) Clash(p string) string {
	fine := map[string]bool{}
	for _, k := range usual {
		if k.Path == p {
			for _, f := range k.Fine {
				fine[f] = f != p
			}
		}
	}
	for _, have := range m.paths {
		if (have == p || strings.HasPrefix(have, p+"/")) && !fine[have] {
			return have
		}
	}
	return ""
}
