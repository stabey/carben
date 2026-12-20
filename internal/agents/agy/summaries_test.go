package agy

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stabey/carben/internal/agent"
)

func TestSummaries(t *testing.T) {
	root := t.TempDir()
	const parent, child = "44444444-0000-4000-8000-000000000004", "55555555-0000-4000-8000-000000000005"
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(root, "conversation_summaries.db"))+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, title TEXT, workspace_uris TEXT,
		agent_name TEXT, parent_conversation_id TEXT);
		INSERT INTO conversation_summaries VALUES
		('` + parent + `', '重构登录', '["file:///home/ada/my%20app"]', '', ''),
		('` + child + `', '', '["file:///home/ada/my%20app"]', 'verifier', '` + parent + `')`)
	if err != nil {
		t.Fatal(err)
	}
	// Left open, as agy would: its rows may still be in the write-ahead log.
	defer db.Close()

	var a Agent
	for id, want := range map[string]summary{
		parent: {title: "重构登录", workspace: "/home/ada/my app"},
		child:  {workspace: "/home/ada/my app", parent: parent, agent: "verifier"},
	} {
		rel := "brain/" + id + "/.system_generated/logs/transcript_full.jsonl"
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(`{"step_index":0,"type":"PLANNER_RESPONSE","created_at":"2026-12-03T07:00:00Z","content":"ok"}`+"\n"), 0o644)
		r, _ := os.Open(p)
		ss, err := a.Parse(agent.File{Root: root, Rel: rel}, r)
		r.Close()
		if err != nil || len(ss) != 1 {
			t.Fatalf("%d sessions, %v", len(ss), err)
		}
		s := ss[0]
		if got := (summary{s.Title, s.Workspace, s.ParentID, s.Subagent}); got != want {
			t.Errorf("%s: got %+v, want %+v", id, got, want)
		}
	}
}

func TestFilePath(t *testing.T) {
	for in, want := range map[string]string{
		"file:///home/a%20b":      "/home/a b",
		"file:///C:/Users/a":      "C:/Users/a",
		"file://server/share/x":   "//server/share/x",
		"/already/a/path":         "/already/a/path",
		"file:///Users/%E4%B8%AD": "/Users/中",
	} {
		if got := FilePath(in); got != want {
			t.Errorf("FilePath(%q) = %q, want %q", in, got, want)
		}
	}
}
