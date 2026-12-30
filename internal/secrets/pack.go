package secrets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// limit is far more than keys and tokens need. Past it, somebody listed a folder
// that isn't secrets, and it would all be held in memory.
const limit = 200 << 20

type file struct {
	name string // relative to the home folder
	mode fs.FileMode
	time time.Time
	data []byte
	link string // where a symlink points, in a backup made with tar
}

func (f file) sum() string {
	h := sha256.Sum256(f.data)
	return hex.EncodeToString(h[:])
}

// ownState is what a tool writes for itself and makes again.
func ownState(name string) bool {
	base := path.Base(name)
	return base == ".DS_Store" || strings.HasPrefix(base, "._") ||
		strings.Contains(name, ".gnupg/") &&
			(base == "random_seed" || strings.HasPrefix(base, "S.") || strings.HasSuffix(base, ".lock") || strings.HasPrefix(base, ".#lk"))
}

// collect reads everything under the listed paths. A link is followed: what
// matters is the secret, not where this machine happens to keep it.
func collect(home string, paths []string) (files, dirs []file, skipped []string, err error) {
	seen, walked := map[string]bool{}, map[string]bool{}
	size := 0
	addDir := func(name string) error {
		if name == "." || seen[name] {
			return nil
		}
		st, err := os.Stat(filepath.Join(home, name))
		if err != nil {
			return err
		}
		seen[name] = true
		dirs = append(dirs, file{name: name, mode: st.Mode().Perm(), time: st.ModTime()})
		return nil
	}
	var add func(name string, top bool) error
	add = func(name string, top bool) error {
		if ownState(name) {
			return nil
		}
		full := filepath.Join(home, name)
		st, err := os.Stat(full)
		if err != nil {
			if l, lerr := os.Lstat(full); lerr == nil && l.Mode()&fs.ModeSymlink != 0 {
				skipped = append(skipped, name+" (a link to nothing)")
				return nil
			}
			return err
		}
		switch {
		case st.IsDir():
			// Not seen: that is also true of a folder only here as a file's parent.
			if walked[name] {
				return nil
			}
			walked[name] = true
			if l, err := os.Lstat(full); err == nil && l.Mode()&fs.ModeSymlink != 0 && !top {
				// Following these could go round in circles.
				skipped = append(skipped, name+" (a link to another folder)")
				return nil
			}
			if err := addDir(name); err != nil {
				return err
			}
			entries, err := os.ReadDir(full)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if err := add(path.Join(name, e.Name()), false); err != nil {
					return err
				}
			}
		case st.Mode().IsRegular():
			if seen[name] {
				return nil
			}
			if size += int(st.Size()); size > limit {
				return fmt.Errorf("that is more than %d MB. Is there something in the list that isn't a secret?", limit>>20)
			}
			b, err := os.ReadFile(full)
			if err != nil {
				return err
			}
			seen[name] = true
			files = append(files, file{name: name, mode: st.Mode().Perm(), time: st.ModTime(), data: b})
		}
		return nil // sockets and the like
	}
	for _, p := range paths {
		if _, err := os.Lstat(filepath.Join(home, p)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		// The folders above it, so ~/.aws comes back as private as it was.
		for i, c := range p {
			if c == '/' {
				if err := addDir(p[:i]); err != nil {
					return nil, nil, nil, err
				}
			}
		}
		if err := add(p, true); err != nil {
			return nil, nil, nil, err
		}
	}
	return files, dirs, skipped, nil
}

func pack(files, dirs []file) ([]byte, error) {
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	all := append(append([]file{}, dirs...), files...)
	// A folder has to come before what is in it.
	isDir := map[string]bool{}
	for _, d := range dirs {
		isDir[d.name] = true
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].name < all[j].name })
	for _, f := range all {
		h := &tar.Header{Name: f.name, Mode: int64(f.mode), ModTime: f.time.Truncate(time.Second), Size: int64(len(f.data)), Typeflag: tar.TypeReg}
		if isDir[f.name] {
			h.Name, h.Typeflag = f.name+"/", tar.TypeDir
		}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func unpack(plain []byte) (files, dirs []file, err error) {
	gz, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return nil, nil, ErrPassword
	}
	// A Mac's tar pads its output with zeros, which aren't another gzip stream.
	gz.Multistream(false)
	broken := func(err error) error { return fmt.Errorf("the backup is damaged: %w", err) }
	limited := &io.LimitedReader{R: gz, N: 2 * limit}
	tr := tar.NewReader(limited)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, broken(err)
		}
		name := path.Clean(h.Name)
		if name == "." || ownState(name) {
			continue
		}
		if !filepath.IsLocal(name) {
			return nil, nil, fmt.Errorf("the backup has a path outside the home folder: %s", h.Name)
		}
		f := file{name: name, mode: fs.FileMode(h.Mode).Perm(), time: h.ModTime}
		switch h.Typeflag {
		case tar.TypeDir:
			dirs = append(dirs, f)
		case tar.TypeReg:
			if f.data, err = io.ReadAll(tr); err != nil {
				return nil, nil, broken(err)
			}
			files = append(files, f)
		case tar.TypeSymlink:
			f.link = h.Linkname
			files = append(files, f)
		}
	}
	// To the very end, where gzip keeps its checksum.
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return nil, nil, broken(err)
	}
	return files, dirs, nil
}
