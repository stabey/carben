package nodesync

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// A node's mirror is a directory of its own: home/ holds the copied files
// where they were under the other machine's home directory, so that the
// agents' parsers find them as they would there, and manifest.json what
// was copied.

// Home returns the directory that mirrors the other machine's home.
func Home(dir string) string { return filepath.Join(dir, "home") }

type fileState struct {
	Agent string `json:"agent"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
}

type manifest struct {
	SyncedAt int64                `json:"syncedAt"` // Unix milliseconds of the last whole sync
	Files    map[string]fileState `json:"files"`    // by path under home
}

func loadManifest(dir string) manifest {
	m := manifest{Files: map[string]fileState{}}
	if b, err := os.ReadFile(filepath.Join(dir, "manifest.json")); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if m.Files == nil {
		m.Files = map[string]fileState{}
	}
	return m
}

func saveManifest(dir string, m manifest) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "manifest.*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, "manifest.json"))
}

// LastSync returns when the mirror in dir was last synced whole, in Unix
// milliseconds, or 0.
func LastSync(dir string) int64 { return loadManifest(dir).SyncedAt }

// SafePath reports whether p, a path from the other machine, names a file
// inside the mirror on this one: relative, clean, without "..", and with
// nothing this system would take as a drive, a stream or a separator.
func SafePath(p string) bool {
	if p == "" || strings.ContainsAny(p, "\x00\\\r\n") || path.IsAbs(p) || path.Clean(p) != p || p == "." {
		return false
	}
	if runtime.GOOS == "windows" && strings.ContainsAny(p, `:<>"|?*`) {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return false
		}
	}
	return filepath.IsLocal(filepath.FromSlash(p))
}

// Session files are kept gzipped in the mirror, with this suffix added to
// their names: JSONL shrinks to a fifth or less, and the indexer reads them
// through gzip. The other files agents read, such as agy's SQLite summaries,
// are kept as they are.
const GzSuffix = ".gz"

// mirrorName is the name of an entry's file in the mirror.
func mirrorName(e entry) string {
	if e.gz {
		return e.path + GzSuffix
	}
	return e.path
}

// extract reads a gzipped tar and writes the files of want into home,
// calling done for each. Entries it did not ask for are skipped. It reads
// up to the end of the gzip stream, whose checksum tells that it came
// whole, and no further.
func extract(r io.Reader, home string, want map[string]entry, done func(entry)) error {
	zr, err := gzip.NewReader(r)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil // nothing was sent: every file was gone
		}
		return fmt.Errorf("reading the archive: %w", err)
	}
	zr.Multistream(false)
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			// tar's padding follows its end, then gzip's checksum.
			if _, err := io.Copy(io.Discard, zr); err != nil {
				return fmt.Errorf("reading the archive: %w", err)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the archive: %w", err)
		}
		e, ok := want[h.Name]
		if !ok || (h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA) || !SafePath(h.Name) {
			continue
		}
		if err := writeFile(home, e, tr); err != nil {
			return err
		}
		done(e)
	}
}

// writeFile replaces an entry's file in the mirror whole: what readers see
// is the old file or the new one, never a part.
func writeFile(home string, e entry, r io.Reader) error {
	rel := mirrorName(e)
	mtime := time.Unix(e.mtime, 0)
	dst := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".carben-*")
	if err != nil {
		return err
	}
	if e.gz {
		zw := gzip.NewWriter(tmp)
		_, err = io.Copy(zw, r)
		if cerr := zw.Close(); err == nil {
			err = cerr
		}
	} else {
		_, err = io.Copy(tmp, r)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chtimes(tmp.Name(), mtime, mtime)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return fmt.Errorf("writing %s: %w", rel, err)
	}
	return nil
}
