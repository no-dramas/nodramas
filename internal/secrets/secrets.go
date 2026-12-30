package secrets

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// ListName is the list in a config repo: one path a line, under the home
	// folder. Only paths, so it is fine to commit.
	ListName = "secrets.txt"
	FileName = "secrets.enc"
	// MinPassword is short for a sentence and long for a guess.
	MinPassword = 12
)

type Item struct {
	Path    string // relative to the home folder
	What    string // for the places we know
	SignIn  bool   // signing in again replaces it
	Listed  bool   // in secrets.txt, not only a suggestion
	Missing bool
	On      bool
}

// ReadList says nothing about a list that isn't there: that is a first run.
func ReadList(file string) ([]string, error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	in := bufio.NewScanner(f)
	for n := 1; in.Scan(); n++ {
		line := strings.TrimSpace(in.Text())
		if notAPath(line) {
			continue
		}
		p, ok := inHome(line)
		if !ok {
			return nil, fmt.Errorf("%s, line %d: %q has to be a path inside your home folder, like .ssh", file, n, line)
		}
		out = append(out, p)
	}
	return out, in.Err()
}

// notAPath is a line that lists nothing: empty, a comment, or !path, which tells
// scripts/secret_paths.py that a usual place holds no secret for this person.
func notAPath(line string) bool {
	return line == "" || line[0] == '#' || line[0] == '!'
}

func inHome(s string) (string, bool) {
	p := path.Clean(strings.TrimPrefix(s, "~/"))
	return p, filepath.IsLocal(p) && p != "." && !strings.HasPrefix(p, "~") && !strings.HasPrefix(p, "#") && !strings.HasPrefix(p, "!")
}

var escaped = regexp.MustCompile(`\\(.)`)

// Path reads what a person typed, or dropped on the window from Finder, as
// something the list can hold.
func Path(home, typed string) (string, error) {
	s := strings.TrimSpace(typed)
	if len(s) > 1 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
		s = s[1 : len(s)-1]
	} else {
		s = escaped.ReplaceAllString(s, "$1")
	}
	if rel, err := filepath.Rel(home, s); err == nil && filepath.IsAbs(s) {
		s = rel
	}
	p, ok := inHome(s)
	if s == "" || !ok || strings.ContainsAny(p, "\n\r") {
		return "", errors.New("it has to be a file or folder inside your home folder, like ~/.ssh")
	}
	if _, err := os.Stat(filepath.Join(home, p)); err != nil {
		return "", fmt.Errorf("there is no ~/%s", p)
	}
	return p, nil
}

const listHeader = `# What "nodramas secrets" puts in the encrypted backup: one file or folder a line,
# relative to the home folder. Only the paths are in this repo, never the contents.
`

// WriteList keeps the comments and order somebody gave the file.
func WriteList(file string, paths []string) error {
	want := map[string]bool{}
	for _, p := range paths {
		want[p] = true
	}
	old, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text := listHeader
	if err == nil {
		text = ""
		for _, line := range strings.Split(strings.TrimRight(string(old), "\n"), "\n") {
			t := strings.TrimSpace(line)
			p := path.Clean(strings.TrimPrefix(t, "~/"))
			if !notAPath(t) {
				if !want[p] {
					continue
				}
				delete(want, p)
			}
			text += line + "\n"
		}
	}
	for _, p := range paths {
		if want[p] {
			text += p + "\n"
		}
	}
	return os.WriteFile(file, []byte(text), 0o644)
}

// Items is the list, then the usual places that aren't in it. The suggestions are
// ticked only when there is no list yet.
func Items(home string, list []string) []Item {
	about := map[string]known{}
	for _, k := range usual {
		about[k.Path] = k
	}
	var out []Item
	for _, p := range list {
		_, err := os.Lstat(filepath.Join(home, p))
		out = append(out, Item{Path: p, What: about[p].What, SignIn: about[p].SignIn, Listed: true, Missing: err != nil, On: true})
	}
next:
	for _, k := range usual {
		for _, l := range list {
			if k.Path == l || strings.HasPrefix(k.Path, l+"/") || strings.HasPrefix(l, k.Path+"/") {
				continue next
			}
		}
		if k.here(home) {
			out = append(out, Item{Path: k.Path, What: k.What, SignIn: k.SignIn, On: len(list) == 0 && !k.SignIn})
		}
	}
	return out
}

// Unlisted is what a backup of the list would leave out, and signing in again
// wouldn't bring back.
func Unlisted(home string, list []string) (out []Item) {
	for _, i := range Items(home, list) {
		if !i.Listed && !i.SignIn {
			out = append(out, i)
		}
	}
	return
}

// Place is a folder to keep the backup in.
type Place struct {
	Name  string
	Dir   string
	Cloud bool // it uploads by itself
}

// Places are the cloud folders on this machine, then Downloads.
func Places(home string) []Place {
	var out []Place
	add := func(name, dir string, cloud bool) {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			out = append(out, Place{name, dir, cloud})
		}
	}
	drives, _ := filepath.Glob(filepath.Join(home, "Library/CloudStorage/*"))
	for _, d := range drives {
		service, account, _ := strings.Cut(filepath.Base(d), "-")
		name := map[string]string{"GoogleDrive": "Google Drive"}[service]
		if name == "" {
			name = service
		}
		if account != "" {
			name += " (" + account + ")"
		}
		if service == "GoogleDrive" {
			// The top of a Google drive holds nothing itself, and the folder's name
			// is translated. Shared drives are the other folder there.
			subs, _ := filepath.Glob(filepath.Join(d, "*"))
			for _, s := range subs {
				if b := filepath.Base(s); !strings.HasPrefix(b, "Shared") && !strings.HasPrefix(b, "Other") {
					add(name, s, true)
					break
				}
			}
			continue
		}
		add(name, d, true)
	}
	add("iCloud Drive", filepath.Join(home, "Library/Mobile Documents/com~apple~CloudDocs"), true)
	add("Dropbox", filepath.Join(home, "Dropbox"), true)
	add("Downloads", filepath.Join(home, "Downloads"), false)
	if len(out) == 0 {
		add("Home folder", home, false)
	}
	return out
}

// Backups are the encrypted files in those places, newest first.
func Backups(home string) []string {
	type found struct {
		path string
		time time.Time
	}
	var all []found
	for _, p := range append(Places(home), Place{Dir: home}) {
		files, _ := filepath.Glob(filepath.Join(p.Dir, "*.enc"))
		for _, f := range files {
			if st, err := os.Stat(f); err == nil && st.Mode().IsRegular() {
				all = append(all, found{f, st.ModTime()})
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].time.After(all[j].time) })
	var out []string
	for _, f := range all {
		out = append(out, f.path)
	}
	return out
}

func CheckPassword(p string) error {
	if utf8.RuneCountInString(p) < MinPassword {
		return fmt.Errorf("use at least %d characters. Four or more random words work well", MinPassword)
	}
	return nil
}

type Result struct {
	File    string
	Files   int
	Skipped []string
	Kept    string // where the backup that was there before went
}

// Backup writes the file only once it has opened it again and found everything.
func Backup(home, stateDir string, paths []string, password, dir string) (Result, error) {
	var r Result
	if err := CheckPassword(password); err != nil {
		return r, err
	}
	if inGit(dir) {
		return r, fmt.Errorf("%s is in a git repo. Keep the backup somewhere else", dir)
	}
	files, dirs, skipped, err := collect(home, paths)
	if err != nil {
		return r, err
	}
	if len(files) == 0 {
		return r, errors.New("there is nothing to back up in those places")
	}
	plain, err := pack(files, dirs)
	if err != nil {
		return r, err
	}
	sealed, err := seal(plain, password)
	if err != nil {
		return r, err
	}
	tmp, err := os.CreateTemp(dir, ".nodramas-*.tmp")
	if err != nil {
		return r, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(sealed)
	if err := errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return r, err
	}
	if err := verify(tmp.Name(), password, files); err != nil {
		return r, fmt.Errorf("the new backup didn't open properly, so it was thrown away: %w", err)
	}

	r = Result{File: filepath.Join(dir, FileName), Files: len(files), Skipped: skipped}
	if _, err := os.Lstat(r.File); err == nil {
		kept := filepath.Join(dir, "secrets.previous.enc")
		if err := os.Rename(r.File, kept); err != nil {
			return r, err
		}
		r.Kept = kept
	}
	if err := os.Rename(tmp.Name(), r.File); err != nil {
		if r.Kept != "" {
			_ = os.Rename(r.Kept, r.File)
		}
		return r, err
	}
	return r, remember(stateDir, r.File, files)
}

func verify(name, password string, want []file) error {
	b, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	plain, err := open(b, password)
	if err != nil {
		return err
	}
	got, _, err := unpack(plain)
	if err != nil {
		return err
	}
	sums := map[string]string{}
	for _, f := range got {
		sums[f.name] = f.sum()
	}
	for _, f := range want {
		if sums[f.name] != f.sum() {
			return fmt.Errorf("%s isn't in it as it should be", f.name)
		}
	}
	return nil
}

func inGit(dir string) bool {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return true
		}
		if d == filepath.Dir(d) {
			return false
		}
	}
}

// Opened is a backup that has been decrypted, in memory only.
type Opened struct {
	File        string
	files, dirs []file
	New         []string
	Same        []string
	Different   []string // on this machine already, with other contents
}

func Open(home, name, password string) (*Opened, error) {
	st, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if st.Size() > 2*limit {
		return nil, ErrNotOurs
	}
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	plain, err := open(b, password)
	if err != nil {
		return nil, err
	}
	o := &Opened{File: name}
	if o.files, o.dirs, err = unpack(plain); err != nil {
		return nil, err
	}
	for _, f := range o.files {
		full := filepath.Join(home, f.name)
		if _, err := os.Lstat(full); errors.Is(err, fs.ErrNotExist) {
			o.New = append(o.New, f.name)
			continue
		}
		same := false
		if f.link != "" {
			to, err := os.Readlink(full)
			same = err == nil && to == f.link
		} else if have, err := os.ReadFile(full); err == nil {
			same = string(have) == string(f.data)
		}
		if same {
			o.Same = append(o.Same, f.name)
		} else {
			o.Different = append(o.Different, f.name)
		}
	}
	return o, nil
}

// Restore puts the files in the home folder. A file that is there with other
// contents is left alone unless replace says otherwise.
func (o *Opened) Restore(home, stateDir string, replace bool) (int, error) {
	// Nothing in the archive can make this write outside the home folder.
	root, err := os.OpenRoot(home)
	if err != nil {
		return 0, err
	}
	defer root.Close()

	modes := map[string]fs.FileMode{}
	for _, d := range o.dirs {
		modes[d.name] = d.mode
	}
	mkdir := func(dir string) error {
		if dir == "." {
			return nil
		}
		at := ""
		for _, part := range strings.Split(dir, "/") {
			at = path.Join(at, part)
			if _, err := root.Stat(at); err == nil {
				continue
			}
			mode, known := modes[at]
			if !known {
				mode = 0o700
			}
			if err := root.Mkdir(at, mode|0o700); err != nil {
				return err
			}
		}
		return nil
	}
	leave := map[string]bool{}
	for _, n := range o.Same {
		leave[n] = true
	}
	if !replace {
		for _, n := range o.Different {
			leave[n] = true
		}
	}
	n := 0
	for _, f := range o.files {
		if leave[f.name] {
			continue
		}
		if err := mkdir(path.Dir(f.name)); err != nil {
			return n, err
		}
		tmp := f.name + ".nodramas-tmp"
		_ = root.Remove(tmp)
		if f.link != "" {
			err = root.Symlink(f.link, tmp)
		} else {
			// Never more open than it was, even for a moment.
			var w *os.File
			if w, err = root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
				_, err = w.Write(f.data)
				err = errors.Join(err, w.Chmod(f.mode), w.Close())
			}
		}
		if err == nil {
			err = root.Rename(tmp, f.name)
		}
		if err != nil {
			_ = root.Remove(tmp)
			return n, fmt.Errorf("couldn't write %s: %w", f.name, err)
		}
		n++
	}
	return n, remember(stateDir, o.File, o.files)
}

// record is what the last backup held, to say later whether it is out of date.
// The sums stay on this machine, beside the secrets themselves.
type record struct {
	Time time.Time         `json:"time"`
	File string            `json:"file"`
	Sums map[string]string `json:"sums"`
}

func recordPath(stateDir string) string { return filepath.Join(stateDir, "secrets.json") }

func remember(stateDir, name string, files []file) error {
	r := record{Time: time.Now(), File: name, Sums: map[string]string{}}
	if st, err := os.Stat(name); err == nil {
		r.Time = st.ModTime()
	}
	for _, f := range files {
		r.Sums[f.name] = f.sum()
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(recordPath(stateDir), b, 0o600)
}

type Status struct {
	Never   bool
	Time    time.Time
	File    string
	Changed []string // changed, added or deleted since
}

// Look compares what is here with the last backup. It needs no password.
func Look(home, stateDir string, list []string) (Status, error) {
	b, err := os.ReadFile(recordPath(stateDir))
	if errors.Is(err, fs.ErrNotExist) {
		return Status{Never: true}, nil
	}
	if err != nil {
		return Status{}, err
	}
	var r record
	if err := json.Unmarshal(b, &r); err != nil {
		return Status{Never: true}, nil
	}
	s := Status{Time: r.Time, File: r.File}
	files, _, _, err := collect(home, list)
	if err != nil {
		return s, err
	}
	// ssh adds to this whenever it meets a server. Nobody needs a new backup for it.
	noise := func(n string) bool { return strings.HasPrefix(path.Base(n), "known_hosts") }
	here := map[string]bool{}
	for _, f := range files {
		here[f.name] = true
		if r.Sums[f.name] != f.sum() && !noise(f.name) {
			s.Changed = append(s.Changed, f.name)
		}
	}
	for n := range r.Sums {
		for _, l := range list {
			if !here[n] && !noise(n) && (n == l || strings.HasPrefix(n, l+"/")) {
				s.Changed = append(s.Changed, n+" (deleted)")
				break
			}
		}
	}
	sort.Strings(s.Changed)
	return s, nil
}

// Line says it in one sentence.
func (s Status) Line() string {
	if s.Never {
		return "No backup has been made on this machine yet."
	}
	line := "Last backup: " + s.Time.Format("2 January 2006") + ". "
	switch len(s.Changed) {
	case 0:
		return line + "Nothing has changed since."
	case 1:
		return line + "1 file has changed since, so make a new one."
	}
	return line + fmt.Sprintf("%d files have changed since, so make a new one.", len(s.Changed))
}
