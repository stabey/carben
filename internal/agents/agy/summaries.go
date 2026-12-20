package agy

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type summary struct {
	title, workspace, parent, agent string
}

// summaryIndex caches conversation_summaries.db by root and modification
// times of the database and its write-ahead log.
type summaryIndex struct {
	mu    sync.Mutex
	roots map[string]summaryFile
}

type summaryFile struct {
	stamp string
	rows  map[string]summary
}

var summaries = &summaryIndex{roots: map[string]summaryFile{}}

func (x *summaryIndex) lookup(root, id string) (summary, bool) {
	db := filepath.Join(root, "conversation_summaries.db")
	stamp := fileStamp(db) + "|" + fileStamp(db+"-wal")
	if strings.HasPrefix(stamp, "|") {
		return summary{}, false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	sf, ok := x.roots[root]
	if !ok || sf.stamp != stamp {
		rows, _ := readSummaries(db)
		sf = summaryFile{stamp: stamp, rows: rows}
		x.roots[root] = sf
	}
	s, ok := sf.rows[id]
	return s, ok
}

func fileStamp(p string) string {
	st, err := os.Stat(p)
	if err != nil {
		return ""
	}
	return st.ModTime().Format(time.RFC3339Nano) + "/" + strconv.FormatInt(st.Size(), 10)
}

// readSummaries copies the database and its log to a temporary directory
// and reads the copy.
func readSummaries(db string) (map[string]summary, error) {
	tmp, err := os.MkdirTemp("", "carben-agy-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	dst := filepath.Join(tmp, "s.db")
	if err := copyFile(db, dst); err != nil {
		return nil, err
	}
	_ = copyFile(db+"-wal", dst+"-wal")
	conn, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dst))
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	defer conn.Close()
	rows, err := conn.Query(`SELECT conversation_id, COALESCE(title, ''), COALESCE(workspace_uris, ''),
		COALESCE(agent_name, ''), COALESCE(parent_conversation_id, '') FROM conversation_summaries`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]summary{}
	for rows.Next() {
		var id, uris string
		var s summary
		if rows.Scan(&id, &s.title, &uris, &s.agent, &s.parent) != nil {
			continue
		}
		s.title = strings.TrimSpace(s.title)
		var list []string
		if json.Unmarshal([]byte(uris), &list) == nil && len(list) > 0 {
			s.workspace = FilePath(list[0])
		}
		out[id] = s
	}
	return out, rows.Err()
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// FilePath turns a file:// URI into a path: file:///home/a%20b is
// /home/a b, file:///C:/Users/a is C:/Users/a. Other strings are returned
// as they are.
func FilePath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return uri
	}
	p := u.Path
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:] // a Windows drive
	}
	if u.Host != "" && u.Host != "localhost" {
		p = "//" + u.Host + p // a UNC share
	}
	return p
}
