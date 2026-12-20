// Package nodesync copies the session files of other machines over ssh into
// mirror directories on this one, which are then indexed like local ones.
//
// It needs nothing on the other machine but sh, find, xargs, stat, tar and
// gzip, and nothing on this one but an ssh client: Windows has OpenSSH and
// no rsync. ssh runs with BatchMode, so it uses keys and the agent only and
// never asks for a password.
package nodesync

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/stabey/carben/internal/agent"
)

// Runner runs a sh script on a machine.
type Runner interface {
	// Run gives the script to sh on the machine's standard input and copies
	// what it prints to stdout. It keeps that input open, and so sh waiting
	// for more of the script, until done is closed.
	Run(ctx context.Context, script string, stdout io.Writer, done <-chan struct{}) error
}

// runScript runs a script on the machine and gives what it prints to read,
// which returns once it has seen the end of it. Only then may sh exit and
// the connection close, so that no output is still on its way when it
// does: the OpenSSH that comes with Windows, before 9.2, loses what it has
// not yet passed on when the connection closes, and still exits with 0.
func runScript(ctx context.Context, run Runner, script string, read func(io.Reader) error) error {
	pr, pw := io.Pipe()
	done := make(chan struct{})
	errc := make(chan error, 1)
	go func() {
		err := run.Run(ctx, script, pw, done)
		pw.CloseWithError(err)
		errc <- err
	}()
	rerr := read(pr)
	close(done)
	io.Copy(io.Discard, pr)
	if err := <-errc; err != nil {
		return err
	}
	return rerr
}

// SyncProgress reports how far a sync has got.
type SyncProgress struct {
	Phase string `json:"phase"` // "list", "fetch"
	Done  int    `json:"done"`  // files copied
	Total int    `json:"total"` // files to copy
	Bytes int64  `json:"bytes"` // bytes copied
}

// SyncStats sums up a sync.
type SyncStats struct {
	Files    int           `json:"files"`   // files the mirror holds
	Fetched  int           `json:"fetched"` // copied because new or changed
	Removed  int           `json:"removed"` // gone from the other machine
	Bytes    int64         `json:"bytes"`   // copied
	Duration time.Duration `json:"duration"`
}

// AgentFiles counts an agent's files on a machine.
type AgentFiles struct {
	Agent string `json:"agent"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

// Limits of one fetch, so that progress is kept when a connection drops.
const (
	chunkFiles = 2000
	chunkBytes = 256 << 20
)

func list(ctx context.Context, run Runner, ags []agent.Agent) (map[string]entry, error) {
	var files map[string]entry
	complete := false
	err := runScript(ctx, run, listScript(ags), func(r io.Reader) (err error) {
		files, complete, err = parseListing(r, ags)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !complete {
		return nil, errors.New("the listing of the other machine was cut short")
	}
	return files, nil
}

// Probe counts the agents' files on a machine without copying any.
func Probe(ctx context.Context, run Runner, ags []agent.Agent) ([]AgentFiles, error) {
	files, err := list(ctx, run, ags)
	if err != nil {
		return nil, err
	}
	out := make([]AgentFiles, len(ags))
	idx := map[string]int{}
	for i, a := range ags {
		out[i].Agent = a.Name()
		idx[a.Name()] = i
	}
	for _, e := range files {
		af := &out[idx[e.agent]]
		af.Files++
		af.Bytes += e.size
	}
	return out, nil
}

// Sync makes the mirror in dir hold the agents' files on the machine: it
// copies the new and changed ones and deletes those gone, or those of
// agents no longer asked for. Files copied before an error are kept.
func Sync(ctx context.Context, run Runner, dir string, ags []agent.Agent, progress func(SyncProgress)) (SyncStats, error) {
	start := time.Now()
	var stats SyncStats
	report := func(p SyncProgress) {
		if progress != nil {
			progress(p)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return stats, err
	}
	home := Home(dir)
	man := loadManifest(dir)
	report(SyncProgress{Phase: "list"})
	want, err := list(ctx, run, ags)
	if err != nil {
		return stats, err
	}

	var todo []entry
	for p, e := range want {
		if st, ok := man.Files[p]; ok && st.Size == e.size && st.Mtime == e.mtime {
			if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(mirrorName(e)))); err == nil {
				continue
			}
			if e.gz && compressCopy(home, e) == nil {
				continue
			}
		}
		todo = append(todo, e)
	}
	sort.Slice(todo, func(i, j int) bool { return todo[i].path < todo[j].path })
	total := len(todo)
	report(SyncProgress{Phase: "fetch", Total: total})

	for len(todo) > 0 {
		n, size := 0, int64(0)
		for n < len(todo) && n < chunkFiles && (n == 0 || size+todo[n].size <= chunkBytes) {
			size += todo[n].size
			n++
		}
		chunk := todo[:n]
		todo = todo[n:]
		err := fetch(ctx, run, home, chunk, func(e entry) {
			man.Files[e.path] = fileState{Agent: e.agent, Size: e.size, Mtime: e.mtime}
			stats.Fetched++
			stats.Bytes += e.size
			report(SyncProgress{Phase: "fetch", Done: stats.Fetched, Total: total, Bytes: stats.Bytes})
		})
		if serr := saveManifest(dir, man); err == nil {
			err = serr
		}
		if err != nil {
			stats.Duration = time.Since(start)
			return stats, err
		}
	}

	for p := range man.Files {
		if _, ok := want[p]; ok {
			continue
		}
		file := filepath.Join(home, filepath.FromSlash(p))
		for _, f := range []string{file, file + GzSuffix} {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				return stats, err
			}
		}
		// Directories left empty go too, so that a root gone there is gone here.
		for d := filepath.Dir(file); d != home && strings.HasPrefix(d, home); d = filepath.Dir(d) {
			if os.Remove(d) != nil {
				break
			}
		}
		delete(man.Files, p)
		stats.Removed++
	}
	man.SyncedAt = time.Now().UnixMilli()
	if err := saveManifest(dir, man); err != nil {
		return stats, err
	}
	stats.Files = len(man.Files)
	stats.Duration = time.Since(start)
	return stats, nil
}

// compressCopy gzips a session file copied before mirrors kept them gzipped,
// instead of copying it again.
func compressCopy(home string, e entry) error {
	raw := filepath.Join(home, filepath.FromSlash(e.path))
	f, err := os.Open(raw)
	if err != nil {
		return err
	}
	err = writeFile(home, e, f)
	f.Close()
	if err != nil {
		return err
	}
	return os.Remove(raw)
}

func fetch(ctx context.Context, run Runner, home string, chunk []entry, done func(entry)) error {
	want := make(map[string]entry, len(chunk))
	paths := make([]string, len(chunk))
	for i, e := range chunk {
		want[e.path] = e
		paths[i] = e.path
	}
	return runScript(ctx, run, fetchScript(paths), func(r io.Reader) error {
		return extract(r, home, want, done)
	})
}

// Root is a source directory of a mirror.
type Root struct {
	Agent string
	Dir   string
}

// Roots returns the source directories the mirror in dir holds for the
// agents.
func Roots(dir string, ags []agent.Agent) []Root {
	home := Home(dir)
	var out []Root
	for _, a := range ags {
		for _, pattern := range a.Remote().Dirs {
			matches, _ := filepath.Glob(filepath.Join(home, filepath.FromSlash(pattern)))
			for _, m := range matches {
				if st, err := os.Stat(m); err == nil && st.IsDir() {
					out = append(out, Root{Agent: a.Name(), Dir: m})
				}
			}
		}
	}
	return out
}
