package indexer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/store"
)

func TestIncremental(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "-home-ada-proj")
	if err := os.MkdirAll(filepath.Join(dir, "s1", "subagents"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		line := `{"type":"user","sessionId":"` + name + `","cwd":"/home/ada/proj","timestamp":"2026-12-02T09:00:00Z","message":{"role":"user","content":"` + text + `"}}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("s1", "第一个会话")
	write("s2", "第二个会话")
	// Not a session file: sub-agent transcripts are not read.
	os.WriteFile(filepath.Join(dir, "s1", "subagents", "a.jsonl"), []byte("{}\n"), 0o644)

	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ix := &Indexer{Store: st, Env: agent.Env{Home: home, Getenv: func(string) string { return "" }}, Workers: 2}
	if err := ix.AddLocalSources(); err != nil {
		t.Fatal(err)
	}
	run := func(changed, removed int) {
		t.Helper()
		stats, err := ix.Run(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if stats.Changed != changed || stats.Removed != removed {
			t.Errorf("changed %d removed %d, want %d %d", stats.Changed, stats.Removed, changed, removed)
		}
	}
	found := func(q string) int {
		t.Helper()
		r, err := st.Search(q, store.Filter{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(r.Sessions)
	}

	run(2, 0)
	run(0, 0) // nothing changed
	write("s2", "改过的会话")
	future := time.Now().Add(time.Minute)
	os.Chtimes(filepath.Join(dir, "s2.jsonl"), future, future)
	run(1, 0)
	if found("第二个") != 0 || found("改过") != 1 {
		t.Error("changed file not reindexed")
	}
	os.Remove(filepath.Join(dir, "s1.jsonl"))
	run(0, 1)
	if found("第一个") != 0 {
		t.Error("removed file still found")
	}
}

func TestTailAppendPartialAndFallback(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude", "projects", "-home-ada-proj")
	ompDir := filepath.Join(home, ".omp", "agent", "sessions", "--home-ada-proj--")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ompDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(claudeDir, "s1.jsonl")
	line1 := `{"type":"user","sessionId":"s1","cwd":"/home/ada/proj","timestamp":"2026-12-02T09:00:00Z","message":{"role":"user","content":"初始问题"}}` + "\n"
	line2Part1 := `{"type":"assistant","sessionId":"s1","cwd":"/home/ada/proj","timestamp":"2026-12-02T09:00:05Z","message":{"id":"m1","role":"assistant","model":"claude-test","usage":{"input_tokens":50,"output_tokens":10},"content":[{"type":"text","text":"增量`
	line2Part2 := `回答"}]}}` + "\n"
	if err := os.WriteFile(claudePath, []byte(line1), 0o644); err != nil {
		t.Fatal(err)
	}

	ompPath := filepath.Join(ompDir, "2026-12-02T09-00-00-000Z_omp1.jsonl")
	ompHeader1 := `{"type":"title","v":1,"title":"旧标题","pad":"                "}` + "\n"
	ompHeader2 := `{"type":"title","v":1,"title":"新标题","pad":"                "}` + "\n"
	if len(ompHeader1) != len(ompHeader2) {
		t.Fatalf("header lengths differ: %d vs %d", len(ompHeader1), len(ompHeader2))
	}
	ompBody := `{"type":"session","id":"omp1","cwd":"/home/ada/proj","timestamp":"2026-12-02T09:00:00Z"}` + "\n" +
		`{"type":"message","timestamp":"2026-12-02T09:00:01Z","message":{"role":"user","content":"你好 omp"}}` + "\n"
	if err := os.WriteFile(ompPath, []byte(ompHeader1+ompBody), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ix := &Indexer{Store: st, Env: agent.Env{Home: home, Getenv: func(string) string { return "" }}, Workers: 2}
	if err := ix.AddLocalSources(); err != nil {
		t.Fatal(err)
	}

	// Initial index.
	stats, err := ix.Run(context.Background(), nil)
	if err != nil || stats.Changed != 2 {
		t.Fatalf("initial run: stats=%+v err=%v", stats, err)
	}

	// 1. Append an incomplete line without '\n' to claude file: partial line must not corrupt or drop later data.
	if err := os.WriteFile(claudePath, []byte(line1+line2Part1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.Search("增量回答", store.Filter{}, 10); len(r.Sessions) != 0 {
		t.Fatal("partial line should not be indexed yet")
	}

	// 2. Finish writing line2 with '\n': tail append picks up the completed line while keeping original session ID.
	beforeList, _, _ := st.ListSessions(store.Filter{Agents: []string{"claude"}}, 0, 10)
	if len(beforeList) != 1 {
		t.Fatalf("claude sessions = %d", len(beforeList))
	}
	origSID := beforeList[0].ID

	if err := os.WriteFile(claudePath, []byte(line1+line2Part1+line2Part2), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	afterList, _, _ := st.ListSessions(store.Filter{Agents: []string{"claude"}}, 0, 10)
	if len(afterList) != 1 || afterList[0].ID != origSID || afterList[0].MessageCount != 2 || afterList[0].TokensIn != 50 {
		t.Fatalf("after append: %+v (origSID=%d)", afterList, origSID)
	}
	if r, _ := st.Search("增量回答", store.Filter{}, 10); len(r.Sessions) != 1 {
		t.Fatalf("appended message not searchable: %+v", r)
	}

	// 3. omp in-place padded line-1 title rewrite updates title while preserving session row ID.
	ompBefore, _, _ := st.ListSessions(store.Filter{Agents: []string{"omp"}}, 0, 10)
	if len(ompBefore) != 1 || ompBefore[0].Title != "旧标题" {
		t.Fatalf("omp before: %+v", ompBefore)
	}
	ompOrigSID := ompBefore[0].ID
	// Keep a higher rowid alive. Otherwise SQLite can reuse the same ID on
	// delete + insert and mask a full reparse depending on worker order.
	other := strings.ReplaceAll(line1, `"s1"`, `"s2"`)
	other = strings.ReplaceAll(other, "初始问题", "另一个会话")
	if err := os.WriteFile(filepath.Join(claudeDir, "s2.jsonl"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ompPath, []byte(ompHeader2+ompBody), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Minute)
	_ = os.Chtimes(ompPath, future, future)
	if _, err := ix.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	ompAfter, _, _ := st.ListSessions(store.Filter{Agents: []string{"omp"}}, 0, 10)
	if len(ompAfter) != 1 || ompAfter[0].ID != ompOrigSID || ompAfter[0].Title != "新标题" {
		t.Fatalf("omp after title edit: %+v (origSID=%d)", ompAfter, ompOrigSID)
	}
	if r, _ := st.Search("新标题", store.Filter{}, 10); len(r.Sessions) != 1 {
		t.Fatalf("renamed omp title not searchable: %+v", r)
	}
	// A simultaneous equal-length body edit must still trigger a full parse.
	edited := ompHeader1 + strings.Replace(ompBody, "你好", "再见", 1)
	if err := os.WriteFile(ompPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(ompPath, future.Add(time.Minute), future.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if r, err := st.Search("再见", store.Filter{}, 10); err != nil || len(r.Sessions) != 1 {
		t.Fatalf("omp body edit not indexed: %+v, %v", r, err)
	}

	// 4. Truncating/rewriting claude file cleanly falls back to full re-parse.
	rewritten := `{"type":"user","sessionId":"s1","cwd":"/home/ada/proj","timestamp":"2026-12-02T09:10:00Z","message":{"role":"user","content":"全新内容"}}` + "\n"
	if err := os.WriteFile(claudePath, []byte(rewritten), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(claudePath, future.Add(time.Minute), future.Add(time.Minute))
	if _, err := ix.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.Search("初始问题", store.Filter{}, 10); len(r.Sessions) != 0 {
		t.Error("old content survived rewrite fallback")
	}
	if r, _ := st.Search("全新内容", store.Filter{}, 10); len(r.Sessions) != 1 {
		t.Error("new content missing after rewrite fallback")
	}
}

func TestRunHintsScopedScanAndDelete(t *testing.T) {
	home := t.TempDir()
	dirA := filepath.Join(home, ".claude", "projects", "-proj-a")
	dirB := filepath.Join(home, ".claude", "projects", "-proj-b")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(dir, name, text string) {
		t.Helper()
		line := `{"type":"user","sessionId":"` + name + `","cwd":"/w","timestamp":"2026-12-02T09:00:00Z","message":{"role":"user","content":"` + text + `"}}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(dirA, "a1", "苹果香蕉")
	write(dirB, "b1", "西瓜葡萄")

	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ix := &Indexer{Store: st, Env: agent.Env{Home: home, Getenv: func(string) string { return "" }}, Workers: 1}
	if err := ix.AddLocalSources(); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	srcs, _ := st.Sources()
	if len(srcs) != 1 {
		t.Fatalf("sources = %+v", srcs)
	}
	srcID := srcs[0].ID

	// Add a2 in dirA and delete b1 in dirB, then run scoped hint ONLY for -proj-a.
	write(dirA, "a2", "草莓蓝莓")
	os.Remove(filepath.Join(dirB, "b1.jsonl"))
	stats, err := ix.RunHints(context.Background(), HintMap{srcID: {"-proj-a"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Files != 2 || stats.Changed != 1 || stats.Removed != 0 {
		t.Fatalf("scoped hint -proj-a stats = %+v", stats)
	}
	if r, _ := st.Search("草莓蓝莓", store.Filter{}, 10); len(r.Sessions) != 1 {
		t.Fatal("a2 not indexed by hint")
	}
	// b1 should still be present until -proj-b is hinted.
	if r, _ := st.Search("西瓜葡萄", store.Filter{}, 10); len(r.Sessions) != 1 {
		t.Fatal("b1 should not be touched when only -proj-a was hinted")
	}

	// Now hint -proj-b -> b1 deletion is picked up without walking -proj-a.
	stats, err = ix.RunHints(context.Background(), HintMap{srcID: {"-proj-b"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Files != 0 || stats.Removed != 1 {
		t.Fatalf("scoped hint -proj-b stats = %+v", stats)
	}
	if r, _ := st.Search("西瓜葡萄", store.Filter{}, 10); len(r.Sessions) != 0 {
		t.Fatal("b1 not removed when -proj-b was hinted")
	}
}
