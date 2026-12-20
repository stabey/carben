package indexer

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents/opencode"
	"github.com/stabey/carben/internal/store"
)

func TestOpenCodeLocalDB(t *testing.T) {
	home := t.TempDir()
	env := agent.Env{Home: home, Getenv: func(string) string { return "" }}
	fixture := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("..", "agents", "opencode", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	path := opencode.DatabasePath(env)
	exportDir := filepath.Join(home, ".carben", "opencode")
	for _, dir := range []string{filepath.Dir(path), exportDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(exportDir, "ses_demo1.json"), fixture("ses_demo1.json"), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ix := &Indexer{Store: st, Env: env}
	if err := ix.AddLocalSources(); err != nil {
		t.Fatal(err)
	}
	run := func(h HintMap, n int) {
		t.Helper()
		stats, err := ix.RunHints(t.Context(), h, nil)
		if err != nil || stats.Failed != 0 || stats.Changed != n {
			t.Fatalf("run: %+v %v", stats, err)
		}
	}
	check := func(term string, want int) {
		t.Helper()
		r, err := st.Search(term, store.Filter{Agents: []string{"opencode"}}, 10)
		if err != nil || len(r.Sessions) != want {
			t.Fatalf("search %s: %d results, want %d, err %v", term, len(r.Sessions), want, err)
		}
	}
	run(nil, 1)
	check("检查分页游标", 1)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("PRAGMA journal_mode=WAL;" + string(fixture("database.sql")))
	if err := ix.AddLocalSources(); err != nil {
		t.Fatal(err)
	}
	run(nil, 2)
	check("检查分页游标", 0)
	check("查找分页错误", 1)
	check("核对文件内容", 1)
	check("marker", 0)
	run(nil, 0)
	sources, err := st.Sources()
	if err != nil {
		t.Fatal(err)
	}
	hints := HintMap{}
	for _, s := range sources {
		if IsOpenCodeDB(s) {
			hints[s.ID] = []string{"."}
		}
	}
	if len(hints) != 1 {
		t.Fatal("missing database source")
	}
	exec(`UPDATE part SET time_updated=1796202009000,data='{"type":"text","text":"增量修改"}' WHERE id='prt_3'`)
	run(hints, 1)
	check("增量修改", 1)
	exec("ALTER TABLE session RENAME TO temporarily_unavailable; ALTER TABLE session_v2 RENAME TO migrating")
	if _, err := ix.Run(t.Context(), nil); err == nil {
		t.Fatal("missing schema accepted")
	}
	check("增量修改", 1)
	exec("ALTER TABLE temporarily_unavailable RENAME TO session; ALTER TABLE migrating RENAME TO session_v2; DELETE FROM session")
	run(hints, 1)
	check("增量修改", 0)
	check("检查分页游标", 1)
	run(nil, 0)
}
