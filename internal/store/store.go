// Package store keeps the index in SQLite: sources, the files read from them,
// the sessions they hold and every message, with full-text search over the
// messages. The database can be deleted at any time and rebuilt from the
// sources.
package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"github.com/stabey/carben/internal/model"
	"github.com/stabey/carben/internal/pricing"
	"github.com/stabey/carben/internal/textindex"
)

// schemaVersion changes when the tables change or a parser reads files
// differently; an older database is dropped and rebuilt, since it holds
// nothing that the sources do not.
const schemaVersion = 15

// Limits on what is kept of a message, in bytes.
const (
	MaxStoredText = 256 << 10   // user, assistant and thinking text
	MaxToolText   = 16 << 10    // tool calls, results and context
	MaxIndexTool  = MaxToolText // index all stored tool text so errors late in output are searchable
)

const schema = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE sources (
	id INTEGER PRIMARY KEY,
	host TEXT NOT NULL,
	agent TEXT NOT NULL,
	root TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	UNIQUE (host, agent, root)
);
CREATE TABLE files (
	id INTEGER PRIMARY KEY,
	source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
	rel_path TEXT NOT NULL,
	size INTEGER NOT NULL,
	mtime_ns INTEGER NOT NULL,
	parsed_bytes INTEGER NOT NULL DEFAULT 0,
	head_len INTEGER NOT NULL DEFAULT 0,
	head_hash BLOB,
	tail_hash BLOB,
	checkpoint BLOB,
	indexed_at INTEGER NOT NULL,
	error TEXT NOT NULL DEFAULT '',
	UNIQUE (source_id, rel_path)
);
CREATE TABLE sessions (
	id INTEGER PRIMARY KEY,
	uid TEXT NOT NULL UNIQUE,
	file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
	host TEXT NOT NULL,
	agent TEXT NOT NULL,
	native_id TEXT NOT NULL,
	title TEXT NOT NULL,
	workspace TEXT NOT NULL,
	started_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	message_count INTEGER NOT NULL,
	user_turns INTEGER NOT NULL,
	tool_calls INTEGER NOT NULL,
	model TEXT NOT NULL,
	tokens_in INTEGER NOT NULL,
	tokens_out INTEGER NOT NULL,
	parent_id TEXT NOT NULL,
	subagent TEXT NOT NULL
);
CREATE INDEX sessions_file ON sessions(file_id);
CREATE INDEX sessions_updated ON sessions(updated_at DESC, id DESC);
CREATE TABLE contexts (
	id INTEGER PRIMARY KEY,
	digest BLOB NOT NULL UNIQUE,
	body BLOB NOT NULL
);
CREATE TABLE messages (
	id INTEGER PRIMARY KEY,
	session_id INTEGER NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	seq INTEGER NOT NULL,
	role TEXT NOT NULL,
	kind TEXT NOT NULL,
	tool_name TEXT NOT NULL,
	call_id TEXT NOT NULL,
	text TEXT NOT NULL,
	context_id INTEGER REFERENCES contexts(id),
	ts INTEGER NOT NULL,
	truncated INTEGER NOT NULL
);
CREATE INDEX messages_session ON messages(session_id, seq);
CREATE INDEX messages_meta ON messages(id, session_id, role, seq);
CREATE INDEX messages_context ON messages(context_id) WHERE context_id IS NOT NULL;
CREATE TRIGGER release_context AFTER DELETE ON messages WHEN old.context_id IS NOT NULL BEGIN
	DELETE FROM contexts WHERE id = old.context_id AND NOT EXISTS (SELECT 1 FROM messages WHERE context_id = old.context_id);
END;
CREATE TABLE activity (
	session_id INTEGER NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	hour INTEGER NOT NULL,
	model TEXT NOT NULL,
	tier TEXT NOT NULL DEFAULT '',
	turns INTEGER NOT NULL,
	calls INTEGER NOT NULL,
	input INTEGER NOT NULL,
	cache_read INTEGER NOT NULL,
	cache_write INTEGER NOT NULL,
	output INTEGER NOT NULL,
	PRIMARY KEY (session_id, hour, model, tier)
) WITHOUT ROWID;
CREATE INDEX activity_hour ON activity(hour);
CREATE TABLE tool_activity (
	session_id INTEGER NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	hour INTEGER NOT NULL,
	model TEXT NOT NULL,
	category TEXT NOT NULL,
	tool TEXT NOT NULL,
	calls INTEGER NOT NULL,
	PRIMARY KEY (session_id, hour, model, tool)
) WITHOUT ROWID;
CREATE INDEX tool_activity_hour ON tool_activity(hour);
CREATE VIRTUAL TABLE sessions_fts USING fts5(
	terms, content='', contentless_delete=1, tokenize="unicode61 tokenchars '_'"
);
CREATE TRIGGER sessions_ad AFTER DELETE ON sessions BEGIN
	DELETE FROM sessions_fts WHERE rowid = old.id;
END;
CREATE VIRTUAL TABLE messages_fts USING fts5(
	terms, content='', contentless_delete=1, tokenize="unicode61 tokenchars '_'"
);
CREATE TRIGGER messages_ad AFTER DELETE ON messages WHEN old.role != 'context' BEGIN
	DELETE FROM messages_fts WHERE rowid = old.id;
END;
`

// Store is the index.
type Store struct {
	db   *sql.DB
	book *pricing.Book
}

var defaultPricingBook = sync.OnceValue(pricing.NewDefaultBook)

// Open opens or creates the database at path.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// The directory may have been made by someone else, as mygo makes the
	// app's data directory. On Windows this changes nothing.
	_ = os.Chmod(filepath.Dir(path), 0o700)
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_pragma=cache_size(-2048)&_pragma=journal_size_limit(4194304)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(30 * time.Second)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// SetPricing attaches the pricing book used to compute USD costs at read time.
func (s *Store) SetPricing(b *pricing.Book) {
	if b != nil {
		s.book = b
	}
}

func (s *Store) pricingBook() *pricing.Book {
	if s.book == nil {
		return defaultPricingBook()
	}
	return s.book
}

// ShrinkMemory asks SQLite to release unused page cache memory and passively
// checkpoint WAL frames back into the main database file.
func (s *Store) ShrinkMemory() {
	_, _ = s.db.Exec(`PRAGMA shrink_memory`)
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var v string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'schema'`).Scan(&v)
	if err == nil && v == fmt.Sprint(schemaVersion) {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range []string{"messages_fts", "sessions_fts", "messages", "contexts", "tool_activity", "activity", "sessions", "files", "sources", "meta"} {
		if _, err := tx.Exec("DROP TABLE IF EXISTS " + t); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(schema); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES ('schema', ?)`, fmt.Sprint(schemaVersion)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if v != "" {
		// Dropping tables leaves the previous index on the freelist. Reclaim
		// those pages while the database is empty, before indexing resumes.
		if _, err := s.db.Exec("VACUUM"); err != nil {
			return err
		}
	}
	return nil
}

// Source is a directory of one agent's sessions on one machine.
type Source struct {
	ID      int64  `json:"id"`
	Host    string `json:"host"`
	Agent   string `json:"agent"`
	Root    string `json:"root"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

// EnsureSource adds a source unless it exists, and returns its id.
func (s *Store) EnsureSource(host, agent, root, label string) (int64, error) {
	_, err := s.db.Exec(`INSERT INTO sources (host, agent, root, label) VALUES (?, ?, ?, ?)
		ON CONFLICT (host, agent, root) DO NOTHING`, host, agent, root, label)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRow(`SELECT id FROM sources WHERE host = ? AND agent = ? AND root = ?`, host, agent, root).Scan(&id)
	return id, err
}

// Sources lists every source.
func (s *Store) Sources() ([]Source, error) {
	rows, err := s.db.Query(`SELECT id, host, agent, root, label, enabled FROM sources ORDER BY host, agent, root`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var x Source
		if err := rows.Scan(&x.ID, &x.Host, &x.Agent, &x.Root, &x.Label, &x.Enabled); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// DeleteSource forgets a source and everything indexed from it.
func (s *Store) DeleteSource(id int64) error {
	_, err := s.db.Exec(`DELETE FROM sources WHERE id = ?`, id)
	return err
}

// FileState is what the index knows of a file.
type FileState struct {
	ID      int64
	Size    int64
	MtimeNs int64
}

// Files returns the indexed files of a source by relative path.
func (s *Store) Files(sourceID int64) (map[string]FileState, error) {
	rows, err := s.db.Query(`SELECT id, rel_path, size, mtime_ns FROM files WHERE source_id = ?`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]FileState{}
	for rows.Next() {
		var rel string
		var f FileState
		if err := rows.Scan(&f.ID, &rel, &f.Size, &f.MtimeNs); err != nil {
			return nil, err
		}
		out[rel] = f
	}
	return out, rows.Err()
}

// DeleteFile forgets a file and its sessions.
func (s *Store) DeleteFile(id int64) error {
	_, err := s.db.Exec(`DELETE FROM files WHERE id = ?`, id)
	return err
}

// FileAnchor holds the saved prefix hashes and parser checkpoint for an
// already-indexed uncompressed file so the indexer can validate the prefix
// and parse only newly appended lines.
type FileAnchor struct {
	FileID      int64
	SessionID   int64
	ParsedBytes int64
	HeadLen     int
	HeadHash    []byte
	TailHash    []byte
	Checkpoint  []byte
}

// FileAnchors returns saved incremental anchors for fileIDs that currently own
// exactly one session row.
func (s *Store) FileAnchors(fileIDs []int64) (map[int64]FileAnchor, error) {
	out := map[int64]FileAnchor{}
	if len(fileIDs) == 0 {
		return out, nil
	}
	ambiguous := map[int64]bool{}
	const chunk = 500
	for start := 0; start < len(fileIDs); start += chunk {
		batch := fileIDs[start:min(start+chunk, len(fileIDs))]
		ph := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		rows, err := s.db.Query(`SELECT f.id, s.id, f.parsed_bytes, f.head_len, f.head_hash, f.tail_hash, f.checkpoint
			FROM files f JOIN sessions s ON s.file_id = f.id
			WHERE f.id IN (`+ph+`) AND f.parsed_bytes > 0`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var a FileAnchor
			if err := rows.Scan(&a.FileID, &a.SessionID, &a.ParsedBytes, &a.HeadLen, &a.HeadHash, &a.TailHash, &a.Checkpoint); err != nil {
				rows.Close()
				return nil, err
			}
			if _, dup := out[a.FileID]; dup {
				ambiguous[a.FileID] = true
				continue
			}
			out[a.FileID] = a
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	for id := range ambiguous {
		delete(out, id)
	}
	return out, nil
}

// Checkpoint holds the compact cross-increment state stored in files.checkpoint.
type Checkpoint struct {
	AgentState   []byte            `json:"a"`
	NativeID     string            `json:"id"`
	DerivedTitle string            `json:"dt,omitempty"`
	HasUserMsg   bool              `json:"um,omitempty"`
	MetaFTS      string            `json:"fts,omitempty"`
	MessageCount int               `json:"mc"`
	UserTurns    int               `json:"tu"`
	ToolCalls    int               `json:"tc"`
	Usage        []model.HourUsage `json:"u,omitempty"`
	Events       []ActEvent        `json:"ev,omitempty"`
}

// EncodeCheckpoint serializes and optionally compresses cp for files.checkpoint.
func EncodeCheckpoint(cp Checkpoint) []byte {
	raw, err := json.Marshal(cp)
	if err != nil {
		return nil
	}
	return packBytes(raw)
}

// DecodeCheckpoint reverses EncodeCheckpoint.
func DecodeCheckpoint(blob []byte) (Checkpoint, error) {
	raw, err := unpackBytes(blob)
	if err != nil {
		return Checkpoint{}, err
	}
	if len(raw) == 0 {
		return Checkpoint{}, errors.New("empty checkpoint")
	}
	var cp Checkpoint
	if err := json.Unmarshal(raw, &cp); err != nil {
		return Checkpoint{}, err
	}
	return cp, nil
}

func mergeHourUsage(prev, add []model.HourUsage) []model.HourUsage {
	if len(add) == 0 {
		return slices.Clone(prev)
	}
	out := make([]model.HourUsage, len(prev), len(prev)+len(add))
	copy(out, prev)
	for _, u := range add {
		if n := len(out); n > 0 && out[n-1].Hour.Equal(u.Hour) && out[n-1].Model == u.Model && out[n-1].Tier == u.Tier {
			out[n-1].Add(u.Usage)
		} else {
			out = append(out, u)
		}
	}
	return out
}

// FileResult is a parsed file, ready to be written.
type FileResult struct {
	SourceID int64
	Host     string
	Agent    string
	Rel      string
	Size     int64
	MtimeNs  int64
	Sessions []model.Session
	Err      error

	// Incremental anchor & append fields (populated for uncompressed local files).
	Append      bool
	SessionID   int64
	PrevCP      *Checkpoint
	AgentState  []byte
	ParsedBytes int64
	HeadLen     int
	HeadHash    []byte
	TailHash    []byte
	Checkpoint  []byte

	rows        [][]row // the sessions' messages as stored, once prepared
	prepared    bool
	title       string
	metaFTS     string
	prevMetaFTS string
	prevMsgCnt  int
	msgCount    int
	userTurns   int
	toolCalls   int
	hours       []hourRow
	tools       []toolRow
}

func (r *FileResult) prepareMeta() {
	if r.prepared {
		return
	}
	r.prepared = true
	if r.Append {
		if r.PrevCP == nil || len(r.Sessions) != 1 {
			return
		}
		sess := r.Sessions[0]
		prev := *r.PrevCP
		derivedTitle, hasUserMsg := prev.DerivedTitle, prev.HasUserMsg
		if !hasUserMsg {
			for _, m := range sess.Messages {
				if m.Role == model.RoleUser && m.Kind == model.KindText {
					hasUserMsg = true
					derivedTitle = DeriveTitle(m.Text)
					break
				}
			}
		}
		if !hasUserMsg && derivedTitle == "" {
			for _, m := range sess.Messages {
				if m.Role == model.RoleContext && m.Kind == model.KindText {
					if dt := DeriveTitle(m.Text); dt != "" {
						derivedTitle = dt
						break
					}
				}
			}
		}
		title := DeriveTitle(sess.Title)
		if title == "" {
			title = derivedTitle
		}
		addTurns, addCalls := 0, 0
		for _, m := range sess.Messages {
			if m.Role == model.RoleUser && m.Kind == model.KindText {
				addTurns++
			} else if m.Role == model.RoleTool && m.Kind == model.KindToolCall {
				addCalls++
			}
		}
		ws := cleanWorkspace(sess.Workspace)
		metaFTS := textindex.Terms(title + " " + ws + " " + r.Agent + " " + r.Host + " " + sess.Model)
		nextUsage := mergeHourUsage(prev.Usage, sess.Usage)
		nextEvents := append(slices.Clone(prev.Events), ExtractActEvents(sess.Messages)...)
		r.hours, r.tools = activityFromEvents(sess.UpdatedAt, sess.Model, sess.Tier, nextUsage, nextEvents)
		r.title = title
		r.metaFTS = metaFTS
		r.prevMetaFTS = prev.MetaFTS
		r.prevMsgCnt = prev.MessageCount
		r.msgCount = prev.MessageCount + len(sess.Messages)
		r.userTurns = prev.UserTurns + addTurns
		r.toolCalls = prev.ToolCalls + addCalls
		r.Checkpoint = EncodeCheckpoint(Checkpoint{
			AgentState:   r.AgentState,
			NativeID:     sess.NativeID,
			DerivedTitle: derivedTitle,
			HasUserMsg:   hasUserMsg,
			MetaFTS:      metaFTS,
			MessageCount: r.msgCount,
			UserTurns:    r.userTurns,
			ToolCalls:    r.toolCalls,
			Usage:        nextUsage,
			Events:       nextEvents,
		})
		return
	}

	if len(r.Sessions) == 1 && len(r.AgentState) > 0 && r.ParsedBytes > 0 {
		sess := r.Sessions[0]
		if sess.NativeID != "" && len(sess.Messages) > 0 {
			hasUserMsg := false
			derivedTitle := ""
			if u := sess.FirstUserText(); u != "" {
				hasUserMsg = true
				derivedTitle = DeriveTitle(u)
			} else {
				derivedTitle = DeriveTitle(titleSource(sess))
			}
			title := DeriveTitle(sess.Title)
			if title == "" {
				title = derivedTitle
			}
			turns, toolCalls := 0, 0
			for _, m := range sess.Messages {
				if m.Role == model.RoleUser && m.Kind == model.KindText {
					turns++
				} else if m.Role == model.RoleTool && m.Kind == model.KindToolCall {
					toolCalls++
				}
			}
			ws := cleanWorkspace(sess.Workspace)
			metaFTS := textindex.Terms(title + " " + ws + " " + r.Agent + " " + r.Host + " " + sess.Model)
			events := ExtractActEvents(sess.Messages)
			r.hours, r.tools = activityFromEvents(sess.UpdatedAt, sess.Model, sess.Tier, sess.Usage, events)
			r.title = title
			r.metaFTS = metaFTS
			r.userTurns = turns
			r.toolCalls = toolCalls
			r.Checkpoint = EncodeCheckpoint(Checkpoint{
				AgentState:   r.AgentState,
				NativeID:     sess.NativeID,
				DerivedTitle: derivedTitle,
				HasUserMsg:   hasUserMsg,
				MetaFTS:      metaFTS,
				MessageCount: len(sess.Messages),
				UserTurns:    turns,
				ToolCalls:    toolCalls,
				Usage:        sess.Usage,
				Events:       events,
			})
		} else {
			r.ParsedBytes = 0
			r.Checkpoint = nil
		}
	}
}

// UID names a session across machines and agents.
func UID(host, agent, nativeID string) string { return host + "/" + agent + "/" + nativeID }

// Write replaces or appends what the index holds of the files in one transaction.
func (s *Store) Write(results []FileResult, now int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	upFile, err := tx.Prepare(`INSERT INTO files (source_id, rel_path, size, mtime_ns, parsed_bytes, head_len, head_hash, tail_hash, checkpoint, indexed_at, error)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (source_id, rel_path) DO UPDATE SET
			size = excluded.size, mtime_ns = excluded.mtime_ns,
			parsed_bytes = excluded.parsed_bytes, head_len = excluded.head_len,
			head_hash = excluded.head_hash, tail_hash = excluded.tail_hash, checkpoint = excluded.checkpoint,
			indexed_at = excluded.indexed_at, error = excluded.error RETURNING id`)
	if err != nil {
		return err
	}
	defer upFile.Close()
	delByFile, err := tx.Prepare(`DELETE FROM sessions WHERE file_id = ?`)
	if err != nil {
		return err
	}
	defer delByFile.Close()
	delByUID, err := tx.Prepare(`DELETE FROM sessions WHERE uid = ?`)
	if err != nil {
		return err
	}
	defer delByUID.Close()
	insSession, err := tx.Prepare(`INSERT INTO sessions (uid, file_id, host, agent, native_id, title, workspace, started_at, updated_at,
		message_count, user_turns, tool_calls, model, tokens_in, tokens_out, parent_id, subagent) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`)
	if err != nil {
		return err
	}
	defer insSession.Close()
	updSession, err := tx.Prepare(`UPDATE sessions SET title = ?, workspace = ?, started_at = ?, updated_at = ?,
		message_count = ?, user_turns = ?, tool_calls = ?, model = ?, tokens_in = ?, tokens_out = ?, parent_id = ?, subagent = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer updSession.Close()
	insContext, err := tx.Prepare(`INSERT INTO contexts(digest, body) VALUES (?, ?)
		ON CONFLICT(digest) DO UPDATE SET digest=excluded.digest RETURNING id`)
	if err != nil {
		return err
	}
	defer insContext.Close()
	insMessage, err := tx.Prepare(`INSERT INTO messages (session_id, seq, role, kind, tool_name, call_id, text, context_id, ts, truncated) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insMessage.Close()
	insFTS, err := tx.Prepare(`INSERT INTO messages_fts (rowid, terms) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	defer insFTS.Close()
	insSessionFTS, err := tx.Prepare(`INSERT INTO sessions_fts (rowid, terms) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	defer insSessionFTS.Close()
	delSessionFTS, err := tx.Prepare(`DELETE FROM sessions_fts WHERE rowid = ?`)
	if err != nil {
		return err
	}
	defer delSessionFTS.Close()
	delActivity, err := tx.Prepare(`DELETE FROM activity WHERE session_id = ?`)
	if err != nil {
		return err
	}
	defer delActivity.Close()
	delToolActivity, err := tx.Prepare(`DELETE FROM tool_activity WHERE session_id = ?`)
	if err != nil {
		return err
	}
	defer delToolActivity.Close()
	insActivity, err := tx.Prepare(`INSERT INTO activity (session_id, hour, model, tier, turns, calls, input, cache_read, cache_write, output) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insActivity.Close()
	insToolActivity, err := tx.Prepare(`INSERT INTO tool_activity (session_id, hour, model, category, tool, calls) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insToolActivity.Close()

	insertMsgs := func(sid int64, baseSeq int, msgs []model.Message, rows []row) error {
		for i, m := range msgs {
			row := rows[i]
			var contextID any
			if row.digest != nil {
				if err := insContext.QueryRow(row.digest, row.text).Scan(&contextID); err != nil {
					return err
				}
				row.text = ""
			}
			result, err := insMessage.Exec(sid, baseSeq+i, m.Role, m.Kind, m.ToolName, m.CallID, row.text, contextID, ms(m.Time.UnixMilli()), row.truncated)
			if err != nil {
				return err
			}
			if terms := row.terms; terms != "" {
				mid, err := result.LastInsertId()
				if err != nil {
					return err
				}
				if _, err := insFTS.Exec(mid, terms); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for _, r := range results {
		r.Prepare()
		errText := ""
		if r.Err != nil {
			errText = r.Err.Error()
		}
		storedSize := r.Size
		if r.ParsedBytes > 0 && r.ParsedBytes < storedSize {
			storedSize = r.ParsedBytes
		}
		var fileID int64
		if err := upFile.QueryRow(r.SourceID, r.Rel, storedSize, r.MtimeNs, r.ParsedBytes, r.HeadLen, r.HeadHash, r.TailHash, r.Checkpoint, now, errText).Scan(&fileID); err != nil {
			return fmt.Errorf("file %s: %w", r.Rel, err)
		}
		if r.Append && len(r.Sessions) == 1 && r.SessionID > 0 {
			sess := r.Sessions[0]
			ws := cleanWorkspace(sess.Workspace)
			if _, err := updSession.Exec(r.title, ws, ms(sess.StartedAt.UnixMilli()), ms(sess.UpdatedAt.UnixMilli()),
				r.msgCount, r.userTurns, r.toolCalls, sess.Model, sess.TokensIn, sess.TokensOut, sess.ParentID, sess.Subagent, r.SessionID); err != nil {
				return fmt.Errorf("append session %d: %w", r.SessionID, err)
			}
			if r.metaFTS != r.prevMetaFTS {
				if _, err := delSessionFTS.Exec(r.SessionID); err != nil {
					return err
				}
				if r.metaFTS != "" {
					if _, err := insSessionFTS.Exec(r.SessionID, r.metaFTS); err != nil {
						return err
					}
				}
			}
			if len(sess.Messages) > 0 || len(sess.Usage) > 0 {
				if _, err := delActivity.Exec(r.SessionID); err != nil {
					return err
				}
				if _, err := delToolActivity.Exec(r.SessionID); err != nil {
					return err
				}
				for _, h := range r.hours {
					if _, err := insActivity.Exec(r.SessionID, h.hour, h.model, h.tier, h.turns, h.calls, h.Input, h.CacheRead, h.CacheWrite, h.Output); err != nil {
						return err
					}
				}
				for _, tr := range r.tools {
					if _, err := insToolActivity.Exec(r.SessionID, tr.hour, tr.model, tr.category, tr.tool, tr.calls); err != nil {
						return err
					}
				}
			}
			if len(sess.Messages) > 0 {
				if err := insertMsgs(r.SessionID, r.prevMsgCnt, sess.Messages, r.rows[0]); err != nil {
					return err
				}
			}
			continue
		}

		if _, err := delByFile.Exec(fileID); err != nil {
			return err
		}
		for si, sess := range r.Sessions {
			if sess.NativeID == "" || len(sess.Messages) == 0 {
				continue
			}
			uid := UID(r.Host, r.Agent, sess.NativeID)
			// The same session can move between files, as Codex archives them.
			if _, err := delByUID.Exec(uid); err != nil {
				return err
			}
			var title, metaFTS string
			var turns, toolCalls int
			var hours []hourRow
			var tools []toolRow
			ws := cleanWorkspace(sess.Workspace)
			if len(r.Sessions) == 1 && r.Checkpoint != nil {
				title, metaFTS, turns, toolCalls, hours, tools = r.title, r.metaFTS, r.userTurns, r.toolCalls, r.hours, r.tools
			} else {
				title = DeriveTitle(sess.Title)
				if title == "" {
					title = DeriveTitle(titleSource(sess))
				}
				for _, m := range sess.Messages {
					if m.Role == model.RoleUser && m.Kind == model.KindText {
						turns++
					} else if m.Role == model.RoleTool && m.Kind == model.KindToolCall {
						toolCalls++
					}
				}
				metaFTS = textindex.Terms(title + " " + ws + " " + r.Agent + " " + r.Host + " " + sess.Model)
				hours, tools = activity(sess)
			}
			var sid int64
			err := insSession.QueryRow(uid, fileID, r.Host, r.Agent, sess.NativeID, title, ws,
				ms(sess.StartedAt.UnixMilli()), ms(sess.UpdatedAt.UnixMilli()), len(sess.Messages), turns, toolCalls,
				sess.Model, sess.TokensIn, sess.TokensOut, sess.ParentID, sess.Subagent).Scan(&sid)
			if err != nil {
				return fmt.Errorf("session %s: %w", uid, err)
			}
			if metaFTS != "" {
				if _, err := insSessionFTS.Exec(sid, metaFTS); err != nil {
					return err
				}
			}
			for _, h := range hours {
				if _, err := insActivity.Exec(sid, h.hour, h.model, h.tier, h.turns, h.calls, h.Input, h.CacheRead, h.CacheWrite, h.Output); err != nil {
					return err
				}
			}
			for _, tr := range tools {
				if _, err := insToolActivity.Exec(sid, tr.hour, tr.model, tr.category, tr.tool, tr.calls); err != nil {
					return err
				}
			}
			if err := insertMsgs(sid, 0, sess.Messages, r.rows[si]); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func ms(v int64) int64 {
	if v < 0 {
		return 0 // the zero time
	}
	return v
}

func limitFor(role string) int {
	switch role {
	case model.RoleUser, model.RoleAssistant, model.RoleThinking:
		return MaxStoredText
	}
	return MaxToolText
}

// indexTerms returns what of a message goes into the full-text index.
func indexTerms(m model.Message, stored string) string {
	switch m.Role {
	case model.RoleContext:
		return ""
	case model.RoleTool:
		t, _ := clip(stored, MaxIndexTool)
		return textindex.Terms(m.ToolName + " " + t)
	}
	return textindex.Terms(stored)
}

// clip cuts s to at most n bytes on a rune boundary.
func clip(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}

// clipJSON cuts a JSON object to at most n bytes by shortening its long
// strings, so that it still parses and keeps every field: a long write keeps
// its path. Anything else is cut as text.
func clipJSON(s string, n int) (string, bool) {
	var v map[string]any
	if json.Unmarshal([]byte(s), &v) != nil {
		return clip(s, n)
	}
	for limit := 4096; limit >= 64; limit /= 2 {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if enc.Encode(shorten(v, limit)) == nil && b.Len()-1 <= n {
			return strings.TrimSuffix(b.String(), "\n"), true
		}
	}
	return clip(s, n)
}

// shorten returns v with every string longer than limit bytes cut to limit.
func shorten(v any, limit int) any {
	switch x := v.(type) {
	case string:
		if t, cut := clip(x, limit); cut {
			return t + "…"
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = shorten(e, limit)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = shorten(e, limit)
		}
		return out
	}
	return v
}

// tag matches a markup tag, or one cut off at the end of the text.
var tag = regexp.MustCompile(`<[^<>]{0,400}(>|$)`)

// titleSource returns the text to name an untitled session by: the first
// prompt, or for a session that automation started, the first injected
// text.
func titleSource(sess model.Session) string {
	if t := sess.FirstUserText(); t != "" {
		return t
	}
	for _, m := range sess.Messages {
		if m.Role == model.RoleContext && m.Kind == model.KindText {
			if DeriveTitle(m.Text) != "" {
				return m.Text
			}
		}
	}
	return ""
}

// DeriveTitle makes a title of text: its first line that is not only
// markup, without tags, cut to 80 characters.
func DeriveTitle(text string) string {
	text = tag.ReplaceAllString(text, "\n")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > 80 {
			return string(r[:80]) + "…"
		}
		return line
	}
	return ""
}

// cleanWorkspace normalizes a working directory path independent of the
// running OS: Windows drive letters become uppercase with backslashes and
// no trailing slash (except drive roots like C:\), UNC paths use backslashes,
// and POSIX paths drop trailing slashes (except /).
func cleanWorkspace(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if len(p) >= 2 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':' {
		drive := strings.ToUpper(p[:1])
		rest := strings.ReplaceAll(p[2:], "/", `\`)
		var parts []string
		for _, seg := range strings.Split(rest, `\`) {
			if seg != "" {
				parts = append(parts, seg)
			}
		}
		if len(parts) == 0 {
			return drive + `:\`
		}
		return drive + `:\` + strings.Join(parts, `\`)
	}
	if strings.HasPrefix(p, `\\`) {
		p = strings.ReplaceAll(p, "/", `\`)
		return strings.TrimRight(p, `\`)
	}
	if p == "/" {
		return "/"
	}
	if trimmed := strings.TrimRight(p, "/"); trimmed != "" {
		return trimmed
	}
	return "/"
}

// ErrNotFound is returned for a session that is not in the index.
var ErrNotFound = errors.New("not found")
