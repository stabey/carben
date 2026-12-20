package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/model"
)

// DatabasePath follows OpenCode's local data directory rules. A relative
// OPENCODE_DB is resolved under the app's data directory, not Carben's cwd.
func DatabasePath(env agent.Env) string {
	base := env.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(base) {
		base = filepath.Join(env.Home, ".local", "share")
	}
	name := env.Getenv("OPENCODE_DB")
	switch name {
	case ":memory:":
		return ""
	case "":
		name = "opencode.db"
	}
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(base, "opencode", name)
}

var errSchema = errors.New("unsupported OpenCode session schema")

// Only ordinary session tables are allowed. Reject a view or virtual table
// masquerading as a transcript source before running any session query.
func layouts(ctx context.Context, tx *sql.Tx) ([]layout, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM main.sqlite_schema
 WHERE type='table' AND sql LIKE 'CREATE TABLE %' AND name IN
 ('session','message','part','session_v2','session_message','session_part')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []layout
	if have["session_v2"] && have["session_message"] && have["session_part"] {
		out = append(out, v2)
	}
	if have["session"] && have["message"] && have["part"] {
		out = append(out, v1)
	}
	if len(out) == 0 {
		return nil, errSchema
	}
	return out, nil
}

// The reader never copies the database or requests a writable connection.
// A closed WAL database has no sidecars. Opening it normally would create
// them. Use a short-lived immutable handle only in that case, never to
// bypass a live WAL (which may contain the latest committed messages).
func openDatabase(path string) (*sql.DB, error) {
	var wal, journal bool
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		st, err := os.Lstat(path + suffix)
		if suffix != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() {
			return nil, errSchema
		}
		switch suffix {
		case "-wal":
			wal = true
		case "-journal":
			journal = true
		}
	}
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	u.RawQuery = "mode=ro&readonly_shm=1&_pragma=query_only(1)&_pragma=trusted_schema(0)&_pragma=busy_timeout(1000)&_pragma=temp_store(2)"
	if !wal && !journal {
		u.RawQuery += "&immutable=1"
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Entry identifies one virtual source file. Read is valid only in the
// callback, on the same snapshot as its change counters.
type Entry struct {
	ID      string
	Updated int64
	Count   int64
	Read    func() (model.Session, error)
}

type layout struct {
	sessions, messages string
}

// Check child timestamps too: a streaming tool result may change without
// changing the session header. These queries never fetch the JSON bodies.
const headerSQL = `SELECT s.id,coalesce(s.title,''),s.directory,coalesce(s.parent_id,''),
 s.time_created,s.time_updated,
 max(s.time_updated,coalesce(m.updated,0),coalesce(p.updated,0)),
 coalesce(m.n,0)+coalesce(p.n,0) FROM `
const v1Headers = headerSQL + `main.session s
 LEFT JOIN (SELECT session_id,max(time_updated) updated,count(*) n FROM main.message GROUP BY session_id) m ON m.session_id=s.id
 LEFT JOIN (SELECT session_id,max(time_updated) updated,count(*) n FROM main.part GROUP BY session_id) p ON p.session_id=s.id`
const v2Headers = headerSQL + `main.session_v2 s
 LEFT JOIN (SELECT session_id,max(time_updated) updated,count(*) n FROM main.session_message GROUP BY session_id) m ON m.session_id=s.id
 LEFT JOIN (SELECT session_id,max(time_updated) updated,count(*) n FROM main.session_part GROUP BY session_id) p ON p.session_id=s.id`

// Project only fields needed by the reader. In particular, do not load
// message-level provider metadata, credential references or attachments.
var v1 = layout{v1Headers, `SELECT m.id,json_extract(m.data,'$.role'),m.time_created,
 json_extract(m.data,'$.modelID'),json_extract(m.data,'$.tokens'),NULL,NULL,p.data
 FROM main.message m LEFT JOIN main.part p ON p.message_id=m.id AND p.session_id=m.session_id
 AND json_extract(p.data,'$.type') IN ('text','reasoning','tool')
 WHERE m.session_id=? ORDER BY m.time_created,m.id,p.id`}
var v2 = layout{v2Headers, `SELECT m.id,m.type,m.time_created,
 json_extract(m.data,'$.model.id'),json_extract(m.data,'$.tokens'),
 CASE WHEN m.type='user' THEN json_extract(m.data,'$.text') END,
 CASE WHEN m.type='assistant' AND p.ordinal IS NULL THEN json_extract(m.data,'$.content') END,p.data
 FROM main.session_message m LEFT JOIN main.session_part p ON p.message_id=m.id AND p.session_id=m.session_id
 WHERE m.session_id=? AND m.type IN ('user','assistant') ORDER BY m.seq,p.ordinal`}

// ScanDatabase reads both generations during migration. Prefer v2 for
// matching IDs. All SQL is fixed, and only the session ID is a parameter.
func ScanDatabase(ctx context.Context, path string, visit func(Entry) error) error {
	db, err := openDatabase(path)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	versions, err := layouts(ctx, tx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, v := range versions {
		rows, err := tx.QueryContext(ctx, v.sessions)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s model.Session
			var created, updated int64
			var e Entry
			if err := rows.Scan(&s.NativeID, &s.Title, &s.Workspace, &s.ParentID, &created, &updated, &e.Updated, &e.Count); err != nil {
				return err
			}
			if !sessionID.MatchString(s.NativeID) || seen[s.NativeID] {
				continue
			}
			e.ID = s.NativeID
			seen[e.ID] = true
			s.StartedAt = time.UnixMilli(created).UTC()
			s.UpdatedAt = time.UnixMilli(updated).UTC()
			e.Read = func() (model.Session, error) { return readSession(ctx, tx, v, s) }
			if err := visit(e); err != nil {
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

func readSession(ctx context.Context, tx *sql.Tx, v layout, s model.Session) (model.Session, error) {
	rows, err := tx.QueryContext(ctx, v.messages, s.NativeID)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	var last, role, name string
	var timestamp time.Time
	var u tokens
	var parts []part
	flush := func() {
		if last != "" {
			applyMessage(&s, timestamp, role, name, u, parts)
		}
	}
	for rows.Next() {
		var id, kind string
		var created int64
		var modelName, text sql.NullString
		var usage, content, raw []byte
		if err := rows.Scan(&id, &kind, &created, &modelName, &usage, &text, &content, &raw); err != nil {
			return s, err
		}
		if id != last {
			flush()
			last, role, name = id, kind, modelName.String
			timestamp = time.UnixMilli(created).UTC()
			u, parts = tokens{}, nil
			if len(usage) > 0 && json.Unmarshal(usage, &u) != nil {
				return s, errSchema
			}
			if len(content) > 0 && json.Unmarshal(content, &parts) != nil {
				return s, errSchema
			}
			if text.Valid {
				parts = []part{{Type: "text", Text: text.String}}
			}
		}
		if len(raw) > 0 {
			var p part
			if err := json.Unmarshal(raw, &p); err != nil {
				return s, errSchema
			}
			parts = append(parts, p)
		}
	}
	if err := rows.Err(); err != nil {
		return s, err
	}
	flush()
	return s, nil
}
