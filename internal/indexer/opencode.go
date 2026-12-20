package indexer

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/stabey/carben/internal/agents/opencode"
	"github.com/stabey/carben/internal/model"
	"github.com/stabey/carben/internal/store"
)

const databaseLabel = "OpenCode SQLite"

// IsOpenCodeDB distinguishes a local database from a directory of exports.
// A mirrored source must never be treated as a database.
func IsOpenCodeDB(src store.Source) bool {
	return src.Host == LocalHost && src.Agent == "opencode" && src.Label == databaseLabel
}

// EnsureOpenCodeDB registers the local database when it first appears.
func (ix *Indexer) EnsureOpenCodeDB() (int64, error) {
	path := opencode.DatabasePath(ix.Env)
	if path == "" {
		return 0, nil
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() {
		return 0, nil
	}
	return ix.Store.EnsureSource(LocalHost, "opencode", path, databaseLabel)
}

// A database session occupies one virtual file in the existing index. Keep
// only a bounded batch of decoded messages alive. Don't purge missing IDs
// unless a complete read transaction succeeded.
func (ix *Indexer) scanOpenCode(ctx context.Context, src store.Source, stats *Stats) (map[string]bool, error) {
	known, err := ix.Store.Files(src.ID)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(known))
	var batch []store.FileResult
	var bytes int
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := ix.Store.Write(batch, time.Now().UnixMilli())
		clear(batch)
		batch = batch[:0]
		bytes = 0
		return err
	}
	err = opencode.ScanDatabase(ctx, src.Root, func(e opencode.Entry) error {
		stats.Files++
		seen[e.ID+".json"] = true
		// Use the number of message/part rows as the virtual file's size.
		mt := time.UnixMilli(e.Updated).UnixNano()
		if k, ok := known[e.ID]; ok && k.Size == e.Count && k.MtimeNs == mt {
			return nil
		}
		s, err := e.Read()
		if err != nil {
			return err
		}
		r := store.FileResult{SourceID: src.ID, Host: src.Host, Agent: src.Agent, Rel: e.ID, Size: e.Count, MtimeNs: mt, Sessions: []model.Session{s}}
		r.Prepare()
		batch = append(batch, r)
		stats.Changed++
		for _, m := range s.Messages {
			bytes += len(m.Text)
		}
		if len(batch) >= 20 || bytes >= 16<<20 {
			return flush()
		}
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// Retain priority over stale exports even if the database is busy.
		for id := range known {
			seen[id+".json"] = true
		}
		stats.Failed++
		return seen, err
	}
	if err := flush(); err != nil {
		return nil, err
	}
	for id, k := range known {
		if !seen[id+".json"] {
			if err := ix.Store.DeleteFile(k.ID); err != nil {
				return nil, err
			}
			stats.Removed++
		}
	}
	return seen, nil
}
