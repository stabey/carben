// Package app is what the desktop window calls: the Library service bound
// to the frontend, its events, and the watch that keeps the index fresh.
package app

import (
	"context"
	"errors"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents"
	"github.com/stabey/carben/internal/agents/opencode"
	"github.com/stabey/carben/internal/config"
	"github.com/stabey/carben/internal/indexer"
	"github.com/stabey/carben/internal/paths"
	"github.com/stabey/carben/internal/pricing"
	"github.com/stabey/carben/internal/resume"
	"github.com/stabey/carben/internal/sessions"
	"github.com/stabey/carben/internal/store"
)

// IndexProgress is sent while the index is being updated.
var IndexProgress = mygo.NewEvent[indexer.Progress]("index:progress")

// LibraryChanged is sent when an update changed what the index holds.
var LibraryChanged = mygo.NewEvent[Status]("library:changed")

// IndexUpdated is sent when an update finished, changes or not.
var IndexUpdated = mygo.NewEvent[Status]("index:updated")

// Status describes the index.
type Status struct {
	Ready     bool          `json:"ready"`    // the database is open
	Indexing  bool          `json:"indexing"` // an update is running
	LastRun   int64         `json:"lastRun"`  // Unix milliseconds of the last finished update
	LastStats indexer.Stats `json:"lastStats"`
	LastError string        `json:"lastError"`
	Database  string        `json:"database"`
	Platform  string        `json:"platform"` // runtime.GOOS
}

// SessionPage is a page of the session list.
type SessionPage struct {
	Sessions []store.Session `json:"sessions"`
	Total    int             `json:"total"`
}

// AgentInfo names an agent.
type AgentInfo struct {
	Name    string `json:"name"`
	Display string `json:"display"`
}

// PricingStatus describes the active model pricing catalog and user overrides.
type PricingStatus struct {
	Source         string              `json:"source"`
	UpdatedAt      int64               `json:"updatedAt"`
	ModelCount     int                 `json:"modelCount"`
	Overrides      []config.ModelPrice `json:"overrides"`
	UnpricedModels []string            `json:"unpricedModels"`
}

// Library lists, searches and reads the indexed sessions.
type Library struct {
	ready chan struct{}
	dir   string
	st    *store.Store
	ix    *indexer.Indexer
	book  *pricing.Book
	err   error

	nodes *Nodes

	mu           sync.Mutex
	priceMu      sync.Mutex
	status       Status
	progress     indexer.Progress
	pendingFull  bool                      // another full update was asked for while one ran
	pendingHints map[int64]map[string]bool // scoped watch hints queued while an update ran
	onUpdate     func()
}

func (l *Library) lastProgress() indexer.Progress {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.progress
}

func (l *Library) setOnUpdate(fn func()) {
	l.mu.Lock()
	l.onUpdate = fn
	l.mu.Unlock()
}

func (l *Library) notify() {
	l.mu.Lock()
	fn := l.onUpdate
	l.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// NewLibrary returns a library that is ready once Open is called.
func NewLibrary() *Library {
	return &Library{ready: make(chan struct{})}
}

// watchPause is how long watch waits after an update before the next: an
// agent at work writes its session every second or two.
const watchPause = 5 * time.Second

// pageWait is how long Open waits for the window's page at most.
const pageWait = 15 * time.Second

// Open opens the database in the data directory dir for l and starts
// keeping it up to date, with the sessions of this machine and of the
// nodes. It is called once, when the app is ready. It is not a method, so
// that the page cannot call it.
//
// The updating starts once shown is closed, when the window's page is
// ready, or after pageWait: a first index takes every core and the disk
// for minutes, and a web view starting cold beside it, as WebView2 does
// on a first run, left the window blank for half a minute.
func Open(l *Library, dir string, shown <-chan struct{}) {
	l.dir = dir
	book := &pricing.Book{}
	if err := book.LoadFile(paths.Pricing(dir)); err != nil {
		log.Printf("carben: pricing cache: %v", err)
	}
	if book.Info().ModelCount == 0 {
		book = pricing.NewDefaultBook()
	}
	if cfg, err := config.Load(dir); err == nil {
		book.SetOverrides(cfg.Prices)
	}
	l.book = book
	path := paths.Database(dir)
	st, err := store.Open(path)
	if err != nil {
		l.err = err
		l.status.LastError = err.Error()
		close(l.ready)
		return
	}
	st.SetPricing(l.book)
	l.st = st
	l.ix = &indexer.Indexer{Store: st, Env: agent.CurrentEnv()}
	l.status.Ready = true
	l.status.Database = path
	if err := l.ix.AddLocalSources(); err != nil {
		log.Printf("carben: sources: %v", err)
	}
	if l.nodes != nil {
		l.nodes.load(dir)
	}
	close(l.ready)
	l.notify()
	select {
	case <-shown:
	case <-time.After(pageWait):
		log.Printf("carben: the window's page is not ready after %v; updating the index all the same", pageWait)
	}
	go l.Refresh()
	go l.watch()
	if l.nodes != nil {
		go l.nodes.keepSyncing()
	}
}

func (l *Library) store() (*store.Store, error) {
	<-l.ready
	if l.err != nil {
		return nil, l.err
	}
	return l.st, nil
}

// Status returns the state of the index.
func (l *Library) Status() Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.status
	s.Platform = runtime.GOOS
	return s
}

// Agents lists the supported agents.
func (l *Library) Agents() []AgentInfo {
	var out []AgentInfo
	for _, a := range agents.All {
		out = append(out, AgentInfo{Name: a.Name(), Display: a.Display()})
	}
	return out
}

// Sources lists the indexed session directories.
func (l *Library) Sources() ([]store.Source, error) {
	st, err := l.store()
	if err != nil {
		return nil, err
	}
	return st.Sources()
}

// Facets returns the values to filter by, counting sub-agent sessions
// when subagents is set.
func (l *Library) Facets(subagents bool) (store.Facets, error) {
	st, err := l.store()
	if err != nil {
		return store.Facets{}, err
	}
	return st.Facets(subagents)
}

// ProjectSummary returns project usage for the session list.
func (l *Library) ProjectSummary(filter store.StatsFilter) (store.ProjectSummary, error) {
	st, err := l.store()
	if err != nil {
		return store.ProjectSummary{}, err
	}
	return st.ProjectSummary(filter)
}

// Stats sums the sessions' activity and tokens, by local day.
func (l *Library) Stats(filter store.StatsFilter) (store.Stats, error) {
	st, err := l.store()
	if err != nil {
		return store.Stats{}, err
	}
	return st.Stats(filter)
}

// Pulse returns today's totals and the last 7 local days for the tray panel.
func (l *Library) Pulse() (store.Pulse, error) {
	st, err := l.store()
	if err != nil {
		return store.Pulse{}, err
	}
	return st.Pulse(time.Now())
}

func (l *Library) releaseIdleMemory() {
	select {
	case <-l.ready:
	default:
		return
	}
	if l.ix != nil {
		l.ix.PurgeCaches()
	}
	if l.st != nil && l.err == nil {
		l.st.ShrinkMemory()
	}
	runtime.GC()
	debug.FreeOSMemory()
}

// PricingStatus returns the active pricing catalog info, user overrides, and
// any indexed models that currently have no known rate.
func (l *Library) PricingStatus() (PricingStatus, error) {
	st, err := l.store()
	if err != nil {
		return PricingStatus{}, err
	}
	info := l.book.Info()
	overrides := l.book.Overrides()
	if overrides == nil {
		overrides = []config.ModelPrice{}
	}
	unpriced := []string{}
	if models, err := st.DistinctModels(); err == nil {
		for _, m := range models {
			if _, ok := l.book.Lookup(m, "", 0); !ok {
				unpriced = append(unpriced, m)
			}
		}
	}
	return PricingStatus{
		Source:         info.Source,
		UpdatedAt:      info.UpdatedAt,
		ModelCount:     info.ModelCount,
		Overrides:      overrides,
		UnpricedModels: unpriced,
	}, nil
}

// SyncPricing manually downloads the latest model pricing feeds and updates
// the local pricing cache.
func (l *Library) SyncPricing() (PricingStatus, error) {
	if _, err := l.store(); err != nil {
		return PricingStatus{}, err
	}
	l.priceMu.Lock()
	defer l.priceMu.Unlock()
	cat, err := pricing.Sync(context.Background(), l.dir)
	if err != nil {
		return PricingStatus{}, err
	}
	l.book.SetCatalog(cat)
	LibraryChanged.Broadcast(l.Status())
	return l.PricingStatus()
}

// SaveModelPrice saves a custom USD/1M token rate override in config.json.
func (l *Library) SaveModelPrice(price config.ModelPrice) (PricingStatus, error) {
	if _, err := l.store(); err != nil {
		return PricingStatus{}, err
	}
	if err := price.Validate(); err != nil {
		return PricingStatus{}, err
	}
	l.priceMu.Lock()
	defer l.priceMu.Unlock()
	cfg, err := config.Load(l.dir)
	if err != nil {
		return PricingStatus{}, err
	}
	cfg.PutPrice(price)
	if err := config.Save(l.dir, cfg); err != nil {
		return PricingStatus{}, err
	}
	l.book.SetOverrides(cfg.Prices)
	LibraryChanged.Broadcast(l.Status())
	return l.PricingStatus()
}

// RemoveModelPrice removes a custom model price override from config.json.
func (l *Library) RemoveModelPrice(modelName string) (PricingStatus, error) {
	if _, err := l.store(); err != nil {
		return PricingStatus{}, err
	}
	l.priceMu.Lock()
	defer l.priceMu.Unlock()
	cfg, err := config.Load(l.dir)
	if err != nil {
		return PricingStatus{}, err
	}
	cfg.RemovePrice(modelName)
	if err := config.Save(l.dir, cfg); err != nil {
		return PricingStatus{}, err
	}
	l.book.SetOverrides(cfg.Prices)
	LibraryChanged.Broadcast(l.Status())
	return l.PricingStatus()
}

// Sessions lists sessions, most recently active first.
func (l *Library) Sessions(filter store.Filter, offset, limit int) (SessionPage, error) {
	st, err := l.store()
	if err != nil {
		return SessionPage{}, err
	}
	list, total, err := st.ListSessions(filter, offset, clamp(limit, 1, 500))
	return SessionPage{Sessions: list, Total: total}, err
}

// Session returns one session.
func (l *Library) Session(id int64) (store.Session, error) {
	st, err := l.store()
	if err != nil {
		return store.Session{}, err
	}
	return st.Session(id)
}

// Messages returns a session's messages from position from on.
func (l *Library) Messages(sessionID int64, from, limit int) ([]store.Message, error) {
	st, err := l.store()
	if err != nil {
		return nil, err
	}
	return st.Messages(sessionID, from, clamp(limit, 1, 2000))
}

// FindMessages searches the complete indexed session, including unloaded pages.
func (l *Library) FindMessages(sessionID int64, query string, includeContext bool) ([]int, error) {
	st, err := l.store()
	if err != nil {
		return nil, err
	}
	return st.FindMessages(sessionID, query, includeContext)
}

// Search finds sessions whose messages match query.
func (l *Library) Search(query string, filter store.Filter, limit int) (store.SearchResult, error) {
	st, err := l.store()
	if err != nil {
		return store.SearchResult{}, err
	}
	return st.Search(query, filter, clamp(limit, 1, 500))
}

// ResumeCommand returns the command that resumes a session on this machine
// (PowerShell on Windows, POSIX sh elsewhere; remote SSH and WSL targets
// always run POSIX sh on the target side).
func (l *Library) ResumeCommand(sessionID int64) (string, error) {
	st, err := l.store()
	if err != nil {
		return "", err
	}
	s, err := st.Session(sessionID)
	if err != nil {
		return "", err
	}
	sh := resume.POSIX
	if runtime.GOOS == "windows" {
		sh = resume.PowerShell
	}
	return sessions.ResumeCommand(s, sh, l.nodes.targets())
}

// CopyText puts text on the clipboard.
func (l *Library) CopyText(text string) {
	mygo.Clipboard.WriteText(text)
}

// OpenURL opens a web link from a session in the browser.
func (l *Library) OpenURL(link string) error {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("only web links open")
	}
	return mygo.Shell.OpenExternal(u.String())
}

// RevealWorkspace shows a session's working directory in the file manager.
func (l *Library) RevealWorkspace(sessionID int64) error {
	s, err := l.Session(sessionID)
	if err != nil {
		return err
	}
	if s.Host != indexer.LocalHost {
		return errors.New("the session is on another machine")
	}
	if s.Workspace == "" {
		return errors.New("the session has no working directory")
	}
	return mygo.Shell.OpenPath(s.Workspace)
}

// Refresh updates the index across all sources. A call while an update runs
// queues one more full run after it.
func (l *Library) Refresh() {
	l.runRefresh(nil)
}

func (l *Library) refreshHints(hints indexer.HintMap) {
	if len(hints) == 0 {
		return
	}
	l.runRefresh(hints)
}

func mergeHintSets(dst map[int64]map[string]bool, src indexer.HintMap) map[int64]map[string]bool {
	if dst == nil {
		dst = map[int64]map[string]bool{}
	}
	for id, dirs := range src {
		set := dst[id]
		if set == nil {
			set = map[string]bool{}
			dst[id] = set
		}
		if len(dirs) == 0 {
			set["."] = true
			continue
		}
		for _, d := range dirs {
			set[d] = true
		}
	}
	return dst
}

func flattenHintSets(sets map[int64]map[string]bool) indexer.HintMap {
	if len(sets) == 0 {
		return nil
	}
	out := make(indexer.HintMap, len(sets))
	for id, set := range sets {
		dirs := make([]string, 0, len(set))
		for d := range set {
			dirs = append(dirs, d)
		}
		out[id] = dirs
	}
	return out
}

func (l *Library) runRefresh(hints indexer.HintMap) {
	if _, err := l.store(); err != nil {
		return
	}
	l.mu.Lock()
	if l.status.Indexing {
		if hints == nil {
			l.pendingFull = true
			l.pendingHints = nil
		} else if !l.pendingFull {
			l.pendingHints = mergeHintSets(l.pendingHints, hints)
		}
		l.mu.Unlock()
		return
	}
	l.status.Indexing = true
	l.mu.Unlock()

	curHints := hints
	for {
		var last time.Time
		var lastNotify time.Time
		stats, err := l.ix.RunHints(context.Background(), curHints, func(p indexer.Progress) {
			if p.Phase == "parse" && p.Done > 0 && p.Done < p.Total && time.Since(last) < 100*time.Millisecond {
				return
			}
			now := time.Now()
			last = now
			l.mu.Lock()
			l.progress = p
			l.mu.Unlock()
			IndexProgress.Broadcast(p)
			if p.Phase == "parse" && p.Total > 0 && (lastNotify.IsZero() || now.Sub(lastNotify) >= 500*time.Millisecond) {
				lastNotify = now
				l.notify()
			}
		})
		if stats.Changed > 10 && l.st != nil {
			l.st.ShrinkMemory()
		}
		l.mu.Lock()
		l.progress = indexer.Progress{}
		l.status.LastRun = time.Now().UnixMilli()
		l.status.LastStats = stats
		l.status.LastError = ""
		if err != nil {
			l.status.LastError = err.Error()
			log.Printf("carben: index: %v", err)
		}
		again := false
		if l.pendingFull {
			curHints = nil
			l.pendingFull = false
			l.pendingHints = nil
			again = true
		} else if len(l.pendingHints) > 0 {
			curHints = flattenHintSets(l.pendingHints)
			l.pendingHints = nil
			again = true
		} else {
			l.status.Indexing = false
		}
		l.mu.Unlock()
		IndexUpdated.Broadcast(l.Status())
		if stats.Changed > 0 || stats.Removed > 0 || err != nil {
			LibraryChanged.Broadcast(l.Status())
			l.notify()
		} else if !lastNotify.IsZero() {
			l.notify()
		}
		if !again {
			return
		}
	}
}

// watch updates the index soon after session files change, passing scoped
// directory hints to the indexer so unchanged sources and subdirectories are
// not walked. Where the system cannot watch a directory, it looks again every
// minute.
func (l *Library) watch() {
	srcs, err := l.st.Sources()
	if err != nil {
		return
	}
	var dirtyMu sync.Mutex
	dirty := map[int64]map[string]bool{}
	wake := make(chan struct{}, 1)
	poke := func(srcID int64, dirs ...string) {
		dirtyMu.Lock()
		set := dirty[srcID]
		if set == nil {
			set = map[string]bool{}
			dirty[srcID] = set
		}
		if len(dirs) == 0 {
			set["."] = true
		} else {
			for _, d := range dirs {
				set[d] = true
			}
		}
		dirtyMu.Unlock()
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	takeDirty := func() indexer.HintMap {
		dirtyMu.Lock()
		defer dirtyMu.Unlock()
		if len(dirty) == 0 {
			return nil
		}
		out := flattenHintSets(dirty)
		clear(dirty)
		return out
	}

	// Watch only the chosen database and WAL, including first creation.
	// Watching the entire parent directory would include unrelated files.
	if path := opencode.DatabasePath(l.ix.Env); path != "" {
		stamp := openCodeStamp(path)
		go func() {
			var id int64
			for range time.Tick(5 * time.Second) {
				next := openCodeStamp(path)
				if next == stamp {
					continue
				}
				if id == 0 {
					var err error
					id, err = l.ix.EnsureOpenCodeDB()
					if err != nil {
						continue
					}
				}
				stamp = next
				if id != 0 {
					poke(id, ".")
				}
			}
		}()
	}

	for _, src := range srcs {
		ag := agents.Get(src.Agent)
		if ag == nil || !src.Enabled || src.Host != indexer.LocalHost {
			continue // mirrors change when a sync writes them, which indexes them after
		}
		if indexer.IsOpenCodeDB(src) {
			continue
		}
		watchRoot := src.Root
		prefix := ""
		if src.Agent == "agy" {
			// agy session files live exclusively under brain/; watching brain/
			// directly avoids waking on root sidecar writes (history.jsonl,
			// conversation_summaries.db-wal) and keeps subdirectory hints intact.
			brain := filepath.Join(src.Root, "brain")
			if st, err := os.Stat(brain); err == nil && st.IsDir() {
				watchRoot = brain
				prefix = "brain"
			}
		}
		srcID := src.ID
		w, err := mygo.WatchFiles(context.Background(), watchRoot, mygo.FileWatchOptions{
			Recursive: true,
			HintsOnly: true,
			Debounce:  time.Second,
			MaxDelay:  5 * time.Second,
			Ignore: func(rel string, isDir bool) bool {
				if !isDir {
					return false
				}
				if prefix != "" {
					rel = prefix + "/" + rel
				}
				return !ag.Descend(rel)
			},
		})
		if err != nil {
			log.Printf("carben: watch %s: %v; looking every minute", watchRoot, err)
			go func() {
				for range time.Tick(time.Minute) {
					poke(srcID, ".")
				}
			}()
			continue
		}
		go func(id int64, pfx string) {
			for {
				evs, err := w.Next(context.Background())
				if err != nil {
					return
				}
				dirs := make([]string, 0, len(evs))
				for _, ev := range evs {
					p := ev.Path
					if pfx != "" {
						if p == "" || p == "." {
							p = pfx
						} else {
							p = pfx + "/" + p
						}
					}
					if p == "" {
						p = "."
					}
					dirs = append(dirs, p)
				}
				poke(id, dirs...)
			}
		}(srcID, prefix)
	}
	for range wake {
		if hints := takeDirty(); len(hints) > 0 {
			l.refreshHints(hints)
		}
		time.Sleep(watchPause) // a change meanwhile leaves its hints in dirty
	}
}

func openCodeStamp(path string) [4]int64 {
	var stamp [4]int64
	for i, suffix := range []string{"", "-wal"} {
		if st, err := os.Stat(path + suffix); err == nil {
			stamp[i*2], stamp[i*2+1] = st.Size(), st.ModTime().UnixNano()
		}
	}
	return stamp
}

func clamp(v, lo, hi int) int {
	return max(lo, min(v, hi))
}
