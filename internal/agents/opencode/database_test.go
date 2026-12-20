package opencode

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agent/agenttest"
	"github.com/stabey/carben/internal/model"
)

func TestDatabasePath(t *testing.T) {
	home := t.TempDir()
	env := agent.Env{Home: home, Getenv: func(string) string { return "" }}
	if path := DatabasePath(env); path != filepath.Join(home, ".local", "share", "opencode", "opencode.db") {
		t.Error(path)
	}
	vars := map[string]string{"XDG_DATA_HOME": home, "OPENCODE_DB": "preview.db"}
	env.Getenv = func(k string) string { return vars[k] }
	if path := DatabasePath(env); path != filepath.Join(home, "opencode", "preview.db") {
		t.Error(path)
	}
	vars["OPENCODE_DB"] = filepath.Join(home, "other.db")
	if path := DatabasePath(env); path != vars["OPENCODE_DB"] {
		t.Error(path)
	}
}

func TestReadOnlyWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "demo #1.db")
	fixture, err := os.ReadFile("testdata/database.sql")
	if err != nil {
		t.Fatal(err)
	}
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;" + string(fixture)); err != nil {
		t.Fatal(err)
	}
	read := func(suffix string) []byte {
		b, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	main, wal := read(""), read("-wal")
	if len(wal) == 0 {
		t.Fatal("missing WAL data")
	}
	sessions := map[string]model.Session{}
	scan := func() {
		clear(sessions)
		err := ScanDatabase(t.Context(), path, func(e Entry) error {
			s, err := e.Read()
			if err != nil {
				return err
			}
			agenttest.CheckUsage(t, s)
			agenttest.CheckCalls(t, s.Messages)
			for _, m := range s.Messages {
				if strings.Contains(m.Text, "skip-") {
					t.Error("unexpected metadata")
				}
			}
			sessions[e.ID] = s
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(sessions) != 2 {
			t.Fatalf("found %d sessions", len(sessions))
		}
		a, b := sessions["ses_demo1"], sessions["ses_demo2"]
		if a.FirstUserText() != "查找分页错误" || a.Model != "demo-one" || a.TokensIn != 20 || a.TokensOut != 9 || len(a.Messages) != 4 {
			t.Errorf("v1: %+v", a)
		}
		if b.FirstUserText() != "核对文件内容" || b.Model != "demo-two" || b.TokensIn != 3 || b.TokensOut != 2 || len(b.Messages) != 5 || b.Messages[1].Role != model.RoleThinking || b.Messages[4].Text != "文件内容相同。" {
			t.Errorf("v2: %+v", b)
		}
	}
	scan()
	db, err := openDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE must_not_write(x)"); err == nil {
		t.Error("write succeeded")
	}
	db.Close()
	if !bytes.Equal(main, read("")) || !bytes.Equal(wal, read("-wal")) {
		t.Error("source database or WAL changed")
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	main = read("")
	scan()
	if !bytes.Equal(main, read("")) {
		t.Error("changed closed database")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
			t.Errorf("unexpected sidecar %s", suffix)
		}
	}
}

func TestRejectSessionView(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE credential(token TEXT);CREATE VIEW session AS SELECT token AS title FROM credential;CREATE TABLE message(data TEXT);CREATE TABLE part(data TEXT);`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := ScanDatabase(t.Context(), path, func(Entry) error { t.Fatal("read a view"); return nil }); !errors.Is(err, errSchema) {
		t.Fatalf("view not rejected: %v", err)
	}
}
