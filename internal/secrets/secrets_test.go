package secrets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const pw = "correct horse battery"

func write(t *testing.T, home, name, text string, mode fs.FileMode) {
	t.Helper()
	p := filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, home, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func machine(t *testing.T) (home string, list []string) {
	t.Helper()
	home = t.TempDir()
	write(t, home, ".ssh/id_test", "a key", 0o600)
	write(t, home, ".ssh/id_test.pub", "its public half", 0o644)
	write(t, home, ".ssh/known_hosts", "a server", 0o600)
	write(t, home, ".aws/credentials", "a token", 0o600)
	write(t, home, ".aws/other", "not listed", 0o600)
	write(t, home, ".gnupg/random_seed", "noise", 0o600)
	write(t, home, ".gnupg/private-keys-v1.d/k.key", strings.Repeat("k", 5000), 0o600)
	return home, []string{".ssh", ".aws/credentials", ".gnupg", ".not-here"}
}

func backup(t *testing.T, home string, list []string) Result {
	t.Helper()
	r, err := Backup(home, filepath.Join(home, "state"), list, pw, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestBackupThenRestoreOnANewMachine(t *testing.T) {
	home, list := machine(t)
	r := backup(t, home, list)
	if r.Files != 5 {
		t.Errorf("%d files", r.Files)
	}
	fresh := t.TempDir()
	o, err := Open(fresh, r.File, pw)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := o.Restore(fresh, filepath.Join(fresh, "state"), false); n != 5 || err != nil {
		t.Fatal(n, err)
	}
	if read(t, fresh, ".ssh/id_test") != "a key" || read(t, fresh, ".aws/credentials") != "a token" {
		t.Error("contents changed")
	}
	for name, want := range map[string]fs.FileMode{".ssh": 0o700, ".ssh/id_test": 0o600, ".ssh/id_test.pub": 0o644, ".aws": 0o700} {
		if st, err := os.Stat(filepath.Join(fresh, name)); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v", name, st.Mode(), err)
		}
	}
	for _, gone := range []string{".aws/other", ".gnupg/random_seed"} {
		if _, err := os.Stat(filepath.Join(fresh, gone)); err == nil {
			t.Errorf("%s came along", gone)
		}
	}
	if s, _ := Look(fresh, filepath.Join(fresh, "state"), list); s.Never || len(s.Changed) > 0 {
		t.Errorf("a restored machine isn't up to date: %+v", s)
	}
}

// openssl is the one that comes with the system: on a Mac that is LibreSSL, and it
// is all a new one has.
func openssl(t *testing.T, script string, args ...string) {
	t.Helper()
	c := exec.Command("/bin/bash", append([]string{"-o", "pipefail", "-c", script, "-"}, args...)...)
	c.Env = []string{"PATH=/usr/bin:/bin", "PW=" + pw}
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestTheReadmeCommandOpensABackup(t *testing.T) {
	home, list := machine(t)
	r := backup(t, home, list)
	fresh := t.TempDir()
	openssl(t, `openssl enc -d -aes-256-cbc -pbkdf2 -iter 600000 -pass env:PW -in "$1" | tar xzf - -C "$2"`, r.File, fresh)
	if read(t, fresh, ".ssh/id_test") != "a key" {
		t.Error("contents changed")
	}
	if st, _ := os.Stat(filepath.Join(fresh, ".ssh/id_test")); st.Mode().Perm() != 0o600 {
		t.Errorf("the key is %v", st.Mode())
	}
}

func TestOpensABackupMadeByHand(t *testing.T) {
	home, _ := machine(t)
	for _, iter := range []string{"", "-iter 600000"} {
		file := filepath.Join(t.TempDir(), "secrets.enc")
		openssl(t, `tar czf - -C "$1" ./.ssh .aws/credentials | openssl enc -aes-256-cbc -pbkdf2 `+iter+` -salt -pass env:PW -out "$2"`, home, file)
		fresh := t.TempDir()
		o, err := Open(fresh, file, pw)
		if err != nil {
			t.Fatal(iter, err)
		}
		if n, err := o.Restore(fresh, fresh, false); n != 4 || err != nil {
			t.Fatal(iter, n, err)
		}
	}
}

// A Mac's tar fills its output up with zeros after the end of the gzip data.
func TestOpensWhatAMacsTarMakes(t *testing.T) {
	plain, err := pack([]file{{name: ".netrc", mode: 0o600, data: []byte("a token")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := seal(append(plain, make([]byte, 10240-len(plain))...), pw)
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "x.enc")
	if err := os.WriteFile(f, sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	if o, err := Open(t.TempDir(), f, pw); err != nil || len(o.New) != 1 {
		t.Error(o, err)
	}
}

func TestAWrongPasswordOrADamagedFileOpensNothing(t *testing.T) {
	home, list := machine(t)
	r := backup(t, home, list)
	if _, err := Open(home, r.File, pw+"!"); !errors.Is(err, ErrPassword) {
		t.Error(err)
	}
	b, _ := os.ReadFile(r.File)
	for name, bad := range map[string][]byte{
		"cut short": b[:len(b)/2/16*16],
		"changed":   append(append(bytes.Clone(b[:200]), b[200]^1), b[201:]...),
	} {
		f := filepath.Join(t.TempDir(), "x.enc")
		_ = os.WriteFile(f, bad, 0o600)
		if _, err := Open(home, f, pw); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
	f := filepath.Join(t.TempDir(), "x.enc")
	_ = os.WriteFile(f, []byte("something else entirely"), 0o600)
	if _, err := Open(home, f, pw); !errors.Is(err, ErrNotOurs) {
		t.Error(err)
	}
}

func TestRestoreKeepsWhatIsThereUnlessToldTo(t *testing.T) {
	home, list := machine(t)
	r := backup(t, home, list)
	write(t, home, ".ssh/id_test", "a newer key", 0o600)
	o, err := Open(home, r.File, pw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(o.Different, []string{".ssh/id_test"}) || len(o.New) != 0 {
		t.Fatalf("%v %v", o.Different, o.New)
	}
	if n, err := o.Restore(home, t.TempDir(), false); n != 0 || err != nil || read(t, home, ".ssh/id_test") != "a newer key" {
		t.Error(n, err)
	}
	if n, err := o.Restore(home, t.TempDir(), true); n != 1 || err != nil || read(t, home, ".ssh/id_test") != "a key" {
		t.Error(n, err)
	}
}

func TestNothingIsWrittenOutsideTheHomeFolder(t *testing.T) {
	outside := t.TempDir()
	for name, headers := range map[string][]tar.Header{
		"a path that climbs out": {{Name: "../evil", Typeflag: tar.TypeReg}},
		"a link that leads out":  {{Name: "d", Typeflag: tar.TypeSymlink, Linkname: outside}, {Name: "d/evil", Typeflag: tar.TypeReg}},
	} {
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		tw := tar.NewWriter(gz)
		for _, h := range headers {
			_ = tw.WriteHeader(&h)
		}
		_, _ = tw.Close(), gz.Close()
		sealed, _ := seal(b.Bytes(), pw)
		f := filepath.Join(t.TempDir(), "x.enc")
		_ = os.WriteFile(f, sealed, 0o600)
		home := t.TempDir()
		o, err := Open(home, f, pw)
		if err == nil {
			_, err = o.Restore(home, t.TempDir(), true)
		}
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
		if left, _ := os.ReadDir(outside); len(left) > 0 {
			t.Errorf("%s got out", name)
		}
	}
}

// Reading the file first must not make the folder look finished.
func TestAFolderListedAfterAFileInItIsWhole(t *testing.T) {
	home, _ := machine(t)
	r := backup(t, home, []string{".aws/credentials", ".aws", ".aws"})
	o, err := Open(t.TempDir(), r.File, pw)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".aws/credentials", ".aws/other"}; !reflect.DeepEqual(o.New, want) {
		t.Errorf("it holds %v", o.New)
	}
}

func TestTheBackupBeforeIsKept(t *testing.T) {
	home, list := machine(t)
	dir := t.TempDir()
	for range 2 {
		if _, err := Backup(home, t.TempDir(), list, pw, dir); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 || entries[0].Name() != "secrets.enc" || entries[1].Name() != "secrets.previous.enc" {
		t.Error(entries)
	}
}

func TestBackupRefuses(t *testing.T) {
	home, list := machine(t)
	repo := t.TempDir()
	_ = os.Mkdir(filepath.Join(repo, ".git"), 0o755)
	for name, try := range map[string]func() error{
		"a short password":   func() error { _, err := Backup(home, home, list, "short", t.TempDir()); return err },
		"a git repo":         func() error { _, err := Backup(home, home, list, pw, repo); return err },
		"nothing to back up": func() error { _, err := Backup(home, home, []string{".nope"}, pw, t.TempDir()); return err },
		"a file it can't read": func() error {
			if os.Getuid() == 0 {
				return errors.New("root reads everything")
			}
			write(t, home, ".ssh/locked", "x", 0o000)
			_, err := Backup(home, home, list, pw, t.TempDir())
			return err
		},
	} {
		if try() == nil {
			t.Errorf("%s was fine", name)
		}
	}
}

func TestLookSaysWhatChanged(t *testing.T) {
	home, list := machine(t)
	state := filepath.Join(home, "state")
	if s, _ := Look(home, state, list); !s.Never {
		t.Error("there was no backup")
	}
	backup(t, home, list)
	write(t, home, ".ssh/known_hosts", "another server", 0o600)
	if s, _ := Look(home, state, list); len(s.Changed) != 0 {
		t.Error(s.Changed)
	}
	write(t, home, ".ssh/id_test", "a newer key", 0o600)
	write(t, home, ".ssh/id_new", "another", 0o600)
	_ = os.Remove(filepath.Join(home, ".aws/credentials"))
	s, _ := Look(home, state, list)
	if want := []string{".aws/credentials (deleted)", ".ssh/id_new", ".ssh/id_test"}; !reflect.DeepEqual(s.Changed, want) {
		t.Error(s.Changed)
	}
}

func TestTheList(t *testing.T) {
	f := filepath.Join(t.TempDir(), ListName)
	if l, err := ReadList(f); l != nil || err != nil {
		t.Error(l, err)
	}
	_ = os.WriteFile(f, []byte("# mine\n~/.ssh/\n!.env\n\n.netrc\n"), 0o644)
	l, err := ReadList(f)
	if err != nil || !reflect.DeepEqual(l, []string{".ssh", ".netrc"}) {
		t.Error(l, err)
	}
	if err := WriteList(f, []string{".ssh", ".gnupg"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f); string(b) != "# mine\n~/.ssh/\n!.env\n\n.gnupg\n" {
		t.Errorf("%q", b)
	}
	for _, bad := range []string{"/etc/passwd", "../x", "~other/x", "~/"} {
		_ = os.WriteFile(f, []byte(bad+"\n"), 0o644)
		if _, err := ReadList(f); err == nil {
			t.Errorf("%s was fine", bad)
		}
	}
}
