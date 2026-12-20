// Package indexer keeps the store in step with the session files: it finds
// the files of every source, parses the new and changed ones in parallel,
// and forgets the ones that are gone.
package indexer

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents"
	"github.com/stabey/carben/internal/agents/omp"
	"github.com/stabey/carben/internal/agents/opencode"
	"github.com/stabey/carben/internal/model"
	"github.com/stabey/carben/internal/nodesync"
	"github.com/stabey/carben/internal/store"
)

// LocalHost is the host name of sessions on this machine.
const LocalHost = "local"

// Progress reports how far a run has got.
type Progress struct {
	Phase   string `json:"phase"` // "scan", "parse", "done"
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current"`
}

// Stats sums up a run.
type Stats struct {
	Files    int           `json:"files"`   // session files found
	Changed  int           `json:"changed"` // parsed because new or changed
	Removed  int           `json:"removed"`
	Failed   int           `json:"failed"`
	Duration time.Duration `json:"duration"`
}

// Indexer updates a store from its sources. Runs do not overlap.
type Indexer struct {
	Store   *store.Store
	Env     agent.Env
	Workers int

	mu sync.Mutex
}

// AddLocalSources registers the default directories of every agent that
// exist on this machine.
func (ix *Indexer) AddLocalSources() error {
	for _, a := range agents.All {
		for _, root := range a.DefaultRoots(ix.Env) {
			if st, err := os.Stat(root); err != nil || !st.IsDir() {
				continue
			}
			if _, err := ix.Store.EnsureSource(LocalHost, a.Name(), root, a.Display()); err != nil {
				return err
			}
		}
	}
	_, err := ix.EnsureOpenCodeDB()
	return err
}

// SetHostSources makes the sources of another machine be roots: it adds
// the new ones and drops the others, with what was indexed from them.
func (ix *Indexer) SetHostSources(host string, roots []nodesync.Root) error {
	if host == LocalHost {
		return errors.New("not another machine")
	}
	keep := map[string]bool{}
	for _, r := range roots {
		if _, err := ix.Store.EnsureSource(host, r.Agent, r.Dir, host); err != nil {
			return err
		}
		keep[r.Agent+"\x00"+r.Dir] = true
	}
	srcs, err := ix.Store.Sources()
	if err != nil {
		return err
	}
	for _, s := range srcs {
		if s.Host == host && !keep[s.Agent+"\x00"+s.Root] {
			if err := ix.Store.DeleteSource(s.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// HintMap scopes an incremental scan to specific source IDs and slash-separated
// relative subdirectories within each source. An empty slice or "." scans the
// whole source; a nil HintMap scans every enabled source.
type HintMap map[int64][]string

// PurgeCaches releases sidecar metadata caches held in memory by agents.
func (ix *Indexer) PurgeCaches() {
	agents.PurgeCaches()
}

type job struct {
	src     store.Source
	ag      agent.Agent
	rel     string // the file's path under the source's root
	name    string // the path the agent knows it by: rel without a mirror's .gz
	size    int64
	mt      int64
	knownID int64 // existing files.id when known, 0 for new files
}

// Run brings the store up to date across every enabled source. progress may be nil.
func (ix *Indexer) Run(ctx context.Context, progress func(Progress)) (Stats, error) {
	return ix.RunHints(ctx, nil, progress)
}

// RunHints brings the store up to date, optionally restricted to the sources
// and subdirectories named in hints.
func (ix *Indexer) RunHints(ctx context.Context, hints HintMap, progress func(Progress)) (Stats, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	start := time.Now()
	var stats Stats
	report := func(p Progress) {
		if progress != nil {
			progress(p)
		}
	}
	report(Progress{Phase: "scan"})
	sources, err := ix.Store.Sources()
	if err != nil {
		return stats, err
	}
	// DB rows take priority over exports of the same local session. Check
	// both roots when either changes, including when a DB row disappears.
	scanOpenCode := hints == nil
	var dbSource store.Source
	for _, src := range sources {
		if src.Host != LocalHost || src.Agent != "opencode" || !src.Enabled {
			continue
		}
		if _, ok := hints[src.ID]; ok {
			scanOpenCode = true
		}
		if IsOpenCodeDB(src) && src.Root == opencode.DatabasePath(ix.Env) {
			dbSource = src
		}
	}
	var dbSessions map[string]bool
	var dbErr error
	if scanOpenCode && dbSource.ID != 0 {
		dbSessions, dbErr = ix.scanOpenCode(ctx, dbSource, &stats)
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
	}
	var jobs []job
	for _, src := range sources {
		if IsOpenCodeDB(src) {
			continue
		}
		localExport := src.Agent == "opencode" && src.Host == LocalHost
		ag := agents.Get(src.Agent)
		if !src.Enabled || ag == nil {
			continue
		}
		var hintDirs []string
		fullSource := true
		if hints != nil && !(localExport && scanOpenCode) {
			dirs, ok := hints[src.ID]
			if !ok {
				continue
			}
			hintDirs, fullSource = cleanHintDirs(dirs)
		}
		known, err := ix.Store.Files(src.ID)
		if err != nil {
			return stats, err
		}
		seen := map[string]bool{}
		// Mirrors keep session files gzipped; agents' own directories never.
		gz := src.Host != LocalHost
		onFile := func(rel, name string, info fs.FileInfo) {
			if localExport && dbSessions[name] {
				return
			}
			stats.Files++
			seen[rel] = true
			mt := info.ModTime().UnixNano()
			if k, ok := known[rel]; ok {
				if k.Size == info.Size() && k.MtimeNs == mt {
					return
				}
				jobs = append(jobs, job{src: src, ag: ag, rel: rel, name: name, size: info.Size(), mt: mt, knownID: k.ID})
				return
			}
			jobs = append(jobs, job{src: src, ag: ag, rel: rel, name: name, size: info.Size(), mt: mt})
		}
		if fullSource {
			err = walk(src.Root, "", ag, gz, onFile)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return stats, err
			}
		} else {
			for _, d := range hintDirs {
				if !ag.Descend(d) {
					continue
				}
				err = walk(src.Root, d, ag, gz, onFile)
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return stats, err
				}
			}
		}
		for rel, k := range known {
			if seen[rel] {
				continue
			}
			if !fullSource && !underAnyHint(rel, hintDirs) {
				continue
			}
			if err := ix.Store.DeleteFile(k.ID); err != nil {
				return stats, err
			}
			stats.Removed++
		}
	}
	// Biggest first, so the long parses start early.
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].size > jobs[j].size })
	stats.Changed += len(jobs)
	report(Progress{Phase: "parse", Total: len(jobs)})

	var anchorIDs []int64
	for _, j := range jobs {
		if j.knownID > 0 && j.rel == j.name {
			if _, ok := j.ag.(agent.TailParser); ok {
				anchorIDs = append(anchorIDs, j.knownID)
			}
		}
	}
	anchors, err := ix.Store.FileAnchors(anchorIDs)
	if err != nil {
		return stats, err
	}

	workers := ix.Workers
	if workers <= 0 {
		workers = max(1, runtime.NumCPU()-1)
	}
	workers = min(workers, len(jobs))
	in := make(chan job)
	out := make(chan store.FileResult)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range in {
				out <- parse(j, anchors[j.knownID])
			}
		}()
	}
	go func() {
		defer close(in)
		for _, j := range jobs {
			select {
			case in <- j:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { wg.Wait(); close(out) }()

	// One writer, a transaction per batch.
	var batch []store.FileResult
	batchBytes := int64(0)
	done := 0
	var writeErr error
	flush := func() {
		if len(batch) == 0 || writeErr != nil {
			clear(batch)
			batch = batch[:0]
			return
		}
		writeErr = ix.Store.Write(batch, time.Now().UnixMilli())
		clear(batch) // release large parsed sessions even if later batches are smaller
		batch, batchBytes = batch[:0], 0
	}
	for r := range out {
		done++
		if r.Err != nil {
			stats.Failed++
		}
		batch = append(batch, r)
		if r.Append {
			// Appends hold only newly added messages in memory.
			var n int64
			for _, s := range r.Sessions {
				n += int64(len(s.Messages)) * 1024
			}
			batchBytes += n + 4096
		} else {
			batchBytes += r.Size
		}
		if len(batch) >= 20 || batchBytes >= 16<<20 {
			flush()
		}
		report(Progress{Phase: "parse", Done: done, Total: len(jobs), Current: r.Rel})
	}
	flush()
	if len(jobs) > 4 {
		agents.PurgeCaches()
	}
	stats.Duration = time.Since(start)
	report(Progress{Phase: "done", Done: done, Total: len(jobs)})
	if writeErr != nil {
		return stats, writeErr
	}
	return stats, errors.Join(ctx.Err(), dbErr)
}

const anchorWindow = 4096

func parse(j job, anchor store.FileAnchor) store.FileResult {
	r := store.FileResult{SourceID: j.src.ID, Host: j.src.Host, Agent: j.src.Agent, Rel: j.rel, Size: j.size, MtimeNs: j.mt}
	f := agent.File{Root: j.src.Root, Rel: j.name, Modified: time.Unix(0, j.mt).UTC()}
	fh, err := os.Open(filepath.Join(j.src.Root, filepath.FromSlash(j.rel)))
	if err != nil {
		r.Err = err
		return r
	}
	defer fh.Close()
	if j.rel != j.name {
		zr, err := gzip.NewReader(fh)
		if err != nil {
			r.Err = err
			return r
		}
		defer zr.Close()
		r.Sessions, r.Err = j.ag.Parse(f, zr)
		r.Prepare()
		return r
	}

	tp, canTail := j.ag.(agent.TailParser)
	if !canTail {
		r.Sessions, r.Err = j.ag.Parse(f, fh)
		r.Prepare()
		return r
	}

	allowValidEOF := time.Since(time.Unix(0, j.mt)) >= 2*time.Second
	if anchor.FileID > 0 && anchor.ParsedBytes > 0 && j.size >= anchor.ParsedBytes &&
		anchor.HeadLen > 0 && anchor.HeadLen <= anchorWindow &&
		len(anchor.HeadHash) > 0 && len(anchor.TailHash) > 0 && len(anchor.Checkpoint) > 0 {
		if appRes, ok := tryAppend(fh, f, j, tp, anchor, allowValidEOF); ok {
			return appRes
		}
		if _, err := fh.Seek(0, io.SeekStart); err != nil {
			r.Err = err
			return r
		}
	}

	// Full parse from byte 0, recording head/tail hashes and checkpoint for future appends.
	sess, nextState, consumed, ok, err := tp.ParseDelta(f, fh, 0, nil, allowValidEOF)
	if err != nil {
		r.Err = err
		return r
	}
	if sess.NativeID != "" || len(sess.Messages) > 0 {
		r.Sessions = []model.Session{sess}
	}
	if ok && consumed > 0 && len(nextState) > 0 {
		headLen, headHash := readHead(fh, consumed)
		tailHash := readTailHash(fh, consumed, j.ag.Name(), headLen)
		if headLen > 0 && len(headHash) > 0 && len(tailHash) > 0 {
			r.HeadLen = headLen
			r.HeadHash = headHash
			r.TailHash = tailHash
			r.ParsedBytes = consumed
			r.AgentState = nextState
		}
	}
	r.Prepare() // cut, compress and split here, in parallel, not in the one writer
	return r
}

func tryAppend(fh *os.File, f agent.File, j job, tp agent.TailParser, anchor store.FileAnchor, allowValidEOF bool) (store.FileResult, bool) {
	cp, err := store.DecodeCheckpoint(anchor.Checkpoint)
	if err != nil || len(cp.AgentState) == 0 {
		return store.FileResult{}, false
	}
	headBuf := make([]byte, anchor.HeadLen)
	if _, err := fh.ReadAt(headBuf, 0); err != nil {
		return store.FileResult{}, false
	}
	headSum := sha256.Sum256(headBuf)
	headHash := headSum[:]
	agentState := cp.AgentState
	if !bytes.Equal(headHash, anchor.HeadHash) {
		if j.ag.Name() != "omp" || headBuf[len(headBuf)-1] != '\n' {
			return store.FileResult{}, false
		}
		title, ok := omp.ParseHeaderTitle(headBuf)
		if !ok {
			return store.FileResult{}, false
		}
		nextSt, ok := omp.WithHeaderTitle(agentState, title)
		if !ok {
			return store.FileResult{}, false
		}
		agentState = nextSt
	}
	tailHash := readTailHash(fh, anchor.ParsedBytes, j.ag.Name(), anchor.HeadLen)
	if !bytes.Equal(tailHash, anchor.TailHash) {
		return store.FileResult{}, false
	}
	if _, err := fh.Seek(anchor.ParsedBytes, io.SeekStart); err != nil {
		return store.FileResult{}, false
	}
	delta, nextState, consumed, ok, err := tp.ParseDelta(f, fh, anchor.ParsedBytes, agentState, allowValidEOF)
	if err != nil || !ok || len(nextState) == 0 {
		return store.FileResult{}, false
	}
	newParsed := anchor.ParsedBytes + consumed
	newTailHash := anchor.TailHash
	if consumed > 0 {
		newTailHash = readTailHash(fh, newParsed, j.ag.Name(), anchor.HeadLen)
		if len(newTailHash) == 0 {
			return store.FileResult{}, false
		}
	}
	r := store.FileResult{
		SourceID:    j.src.ID,
		Host:        j.src.Host,
		Agent:       j.src.Agent,
		Rel:         j.rel,
		Size:        j.size,
		MtimeNs:     j.mt,
		Sessions:    []model.Session{delta},
		Append:      true,
		SessionID:   anchor.SessionID,
		PrevCP:      &cp,
		AgentState:  nextState,
		ParsedBytes: newParsed,
		HeadLen:     anchor.HeadLen,
		HeadHash:    headHash,
		TailHash:    newTailHash,
	}
	r.Prepare()
	return r, true
}

func readHead(fh *os.File, limit int64) (int, []byte) {
	n := int(min(limit, int64(anchorWindow)))
	if n <= 0 {
		return 0, nil
	}
	buf := make([]byte, n)
	got, err := fh.ReadAt(buf, 0)
	if got == 0 && err != nil {
		return 0, nil
	}
	buf = buf[:got]
	if nl := bytes.IndexByte(buf, '\n'); nl >= 0 {
		buf = buf[:nl+1]
	}
	sum := sha256.Sum256(buf)
	return len(buf), sum[:]
}

func readTailHash(fh *os.File, end int64, agentName string, headLen int) []byte {
	if end <= 0 || int64(headLen) > end {
		return nil
	}
	start := max(int64(0), end-anchorWindow)
	// omp rewrites its fixed-width title. The head check already covers it,
	// so keep it out of the body check even when the file is under 4 KiB.
	if agentName == "omp" {
		start = max(start, int64(headLen))
	}
	buf := make([]byte, end-start)
	if _, err := fh.ReadAt(buf, start); err != nil {
		return nil
	}
	sum := sha256.Sum256(buf)
	return sum[:]
}

func cleanHintDirs(dirs []string) ([]string, bool) {
	if len(dirs) == 0 {
		return nil, true
	}
	var cleaned []string
	for _, d := range dirs {
		d = strings.Trim(filepath.ToSlash(d), "/")
		if d == "" || d == "." {
			return nil, true
		}
		cleaned = append(cleaned, d)
	}
	sort.Slice(cleaned, func(i, j int) bool {
		if a, b := strings.Count(cleaned[i], "/"), strings.Count(cleaned[j], "/"); a != b {
			return a < b
		}
		return cleaned[i] < cleaned[j]
	})
	var out []string
	for _, d := range cleaned {
		covered := false
		for _, prev := range out {
			if d == prev || strings.HasPrefix(d, prev+"/") {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, d)
		}
	}
	return out, false
}

func underAnyHint(rel string, dirs []string) bool {
	for _, d := range dirs {
		if rel == d || strings.HasPrefix(rel, d+"/") {
			return true
		}
	}
	return false
}

// walk calls fn for every session file under root (or root/sub when sub != ""),
// by its relative path and the name the agent knows it by. With gz, a file
// named as a session file plus nodesync.GzSuffix is one too, gzipped.
func walk(root, sub string, ag agent.Agent, gz bool, fn func(rel, name string, info fs.FileInfo)) error {
	startDir := root
	if sub != "" {
		startDir = filepath.Join(root, filepath.FromSlash(sub))
	}
	return filepath.WalkDir(startDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == startDir {
				return err
			}
			return nil // an unreadable directory: skip it
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
				rel = ""
			}
			if !ag.Descend(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		name := rel
		if gz {
			name = strings.TrimSuffix(rel, nodesync.GzSuffix)
			if name == rel {
				// A copy from before mirrors were gzipped, being gzipped now: read the new one.
				if _, err := os.Stat(p + nodesync.GzSuffix); err == nil {
					return nil
				}
			}
		}
		if !d.Type().IsRegular() || !ag.Match(name) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		fn(rel, name, info)
		return nil
	})
}
