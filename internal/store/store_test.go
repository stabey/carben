package store

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stabey/carben/internal/model"
)

func session(id, ws string, at time.Time, texts ...string) model.Session {
	s := model.Session{NativeID: id, Workspace: ws}
	for i, t := range texts {
		role := model.RoleUser
		if i%2 == 1 {
			role = model.RoleAssistant
		}
		s.Add(model.Message{Role: role, Kind: model.KindText, Text: t, Time: at.Add(time.Duration(i) * time.Second)})
	}
	return s
}

func TestWriteSearchReplace(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, err := st.EnsureSource("local", "omp", "/root", "omp")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	a := session("A", "/w/one", day, "为什么同步插件会丢数据", "因为 SyncEngine 没有落盘")
	a.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: "同步 AGENTS.md 注入", Time: day})
	a.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "read_file", Text: `{"path":"sync_engine.go"}`, Time: day})
	b := session("B", "/w/two", day.Add(time.Hour), "部署脚本报错", "检查 deploy.sh")
	c := session("C", "/w/one", day, "同步审查")
	c.Subagent = "reviewer"
	err = st.Write([]FileResult{
		{SourceID: src, Host: "local", Agent: "omp", Rel: "a.jsonl", Size: 1, MtimeNs: 1, Sessions: []model.Session{a, c}},
		{SourceID: src, Host: "gpu-a", Agent: "omp", Rel: "b.jsonl", Size: 1, MtimeNs: 1, Sessions: []model.Session{b}},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}

	count := func(q string, f Filter) int {
		t.Helper()
		r, err := st.Search(q, f, 10)
		if err != nil {
			t.Fatalf("Search(%q): %v", q, err)
		}
		return len(r.Sessions)
	}
	for q, want := range map[string]int{
		"同步":          1, // two characters
		"插件会丢":        1,
		"丢":           1, // one character
		"syncengine":  1,
		"sync":        1, // prefix of SyncEngine
		"sync_engine": 1, // inside a tool call
		"注入":          0, // context is not indexed
		"部署 报错":       1,
		"同步 部署":       0, // every word must match
		"deploy":      1,
		"!!!":         0,
	} {
		if got := count(q, Filter{}); got != want {
			t.Errorf("Search(%q) = %d sessions, want %d", q, got, want)
		}
	}
	if count("同步", Filter{Hosts: []string{"gpu-a"}}) != 0 || count("部署", Filter{Hosts: []string{"gpu-a"}}) != 1 {
		t.Error("host filter")
	}
	if count("审查", Filter{}) != 0 || count("审查", Filter{Subagents: true}) != 1 {
		t.Error("sub-agent sessions must be hidden unless asked for")
	}
	if count("同步", Filter{Workspace: "/w"}) != 1 || count("同步", Filter{Workspace: "/w/two"}) != 0 {
		t.Error("workspace filter")
	}

	r, _ := st.Search("插件", Filter{}, 10)
	h := r.Sessions[0].Hits[0]
	if got := string([]rune(h.Snippet)[h.Ranges[0].Start:h.Ranges[0].End]); got != "插件" {
		t.Errorf("highlight %q in %q", got, h.Snippet)
	}
	if r.Sessions[0].Session.Title != "为什么同步插件会丢数据" {
		t.Errorf("derived title %q", r.Sessions[0].Session.Title)
	}

	// Rewriting a file replaces its sessions and their index entries.
	a2 := session("A", "/w/one", day, "换了内容")
	if err := st.Write([]FileResult{{SourceID: src, Host: "local", Agent: "omp", Rel: "a.jsonl", Size: 2, MtimeNs: 2, Sessions: []model.Session{a2}}}, 2); err != nil {
		t.Fatal(err)
	}
	if count("同步", Filter{}) != 0 || count("换了", Filter{}) != 1 {
		t.Error("old messages still found after rewrite")
	}
	list, total, err := st.ListSessions(Filter{}, 0, 10)
	if err != nil || total != 2 || list[0].NativeID != "B" {
		t.Errorf("list %v total %d err %v", list, total, err)
	}

	// Deleting the file deletes its session and index entries.
	files, _ := st.Files(src)
	if err := st.DeleteFile(files["a.jsonl"].ID); err != nil {
		t.Fatal(err)
	}
	if count("换了", Filter{}) != 0 {
		t.Error("deleted file still found")
	}
	var orphans int
	st.db.QueryRow(`SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH '"换了"'`).Scan(&orphans)
	if orphans != 0 {
		t.Errorf("%d index entries left behind", orphans)
	}
}

func TestLongTextIsStoredCompressed(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, err := st.EnsureSource("local", "claude", "/root", "claude")
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("构建日志：compile ok, link ok\n", 300) + "最后一行写着 needle"
	sess := session("L", "/w", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), "看下构建日志", long)
	if err := st.Write([]FileResult{{SourceID: src, Host: "local", Agent: "claude", Rel: "l.jsonl", Size: 1, MtimeNs: 1, Sessions: []model.Session{sess}}}, 1); err != nil {
		t.Fatal(err)
	}
	var blobs, size int
	if err := st.db.QueryRow(`SELECT count(*), sum(length(text)) FROM messages WHERE typeof(text) = 'blob'`).Scan(&blobs, &size); err != nil {
		t.Fatal(err)
	}
	if blobs != 1 || size >= len(long)/4 {
		t.Errorf("%d compressed messages of %d bytes, want 1 much smaller than %d", blobs, size, len(long))
	}
	r, err := st.Search("needle", Filter{}, 10)
	if err != nil || len(r.Sessions) != 1 {
		t.Fatalf("search: %v %v", r, err)
	}
	if hit := r.Sessions[0].Hits[0]; !strings.Contains(hit.Snippet, "needle") {
		t.Errorf("snippet %q", hit.Snippet)
	}
	ms, err := st.Messages(r.Sessions[0].Session.ID, 0, 10)
	if err != nil || len(ms) != 2 || ms[1].Text != long || ms[0].Text != "看下构建日志" {
		t.Fatalf("read back %d messages, %v", len(ms), err)
	}
}

func TestClipJSONKeepsFields(t *testing.T) {
	long := strings.Repeat("<svg>线</svg>\n", 4000)
	in, _ := json.Marshal(map[string]any{"Content": long, "Path": "/w/a.svg", "Overwrite": true})
	out, cut := clipJSON(string(in), MaxToolText)
	if !cut || len(out) > MaxToolText {
		t.Fatalf("cut %v, %d bytes", cut, len(out))
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	if v["Path"] != "/w/a.svg" || v["Overwrite"] != true || !strings.HasPrefix(v["Content"].(string), "<svg>线</svg>") {
		t.Errorf("fields lost: %v", v["Path"])
	}
	if s, cut := clipJSON(strings.Repeat("x", MaxToolText+10), MaxToolText); !cut || len(s) != MaxToolText {
		t.Errorf("text not cut as text: %d", len(s))
	}
}

func TestTitleSource(t *testing.T) {
	s := model.Session{}
	s.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: "<wake reason=\"mention\">\n</wake>"})
	s.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: "<scheduled-task name=\"x\">\n每日报告：汇总昨天的错误\n</scheduled-task>"})
	if got := DeriveTitle(titleSource(s)); got != "每日报告：汇总昨天的错误" {
		t.Errorf("title %q", got)
	}
	if got := DeriveTitle(`<paseo-system version="1" kind="agent-message" source-agent-id="5ce3…`); got != "" {
		t.Errorf("a title that is a cut-off tag must be dropped, got %q", got)
	}
	s.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: "<paseo-system kind=\"agent-message\">\n  修复登录\n第二行</paseo-system>"})
	if got := DeriveTitle(titleSource(s)); got != "修复登录" {
		t.Errorf("title %q", got)
	}
}

func TestRebuildExistingIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	src, err := st.EnsureSource("local", "codex", "root", "codex")
	if err != nil {
		t.Fatal(err)
	}
	old := session("old", "/work", time.Now(), "before rebuild")
	old.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: strings.Repeat("rules", 100)})
	if err := st.Write([]FileResult{{SourceID: src, Rel: "old", Sessions: []model.Session{old}}}, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("UPDATE meta SET value='old' WHERE key='schema'"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f, err := st.Facets(true)
	if err != nil || f.Sessions != 0 || f.Messages != 0 {
		t.Errorf("after rebuild: %+v, %v", f, err)
	}
}

func TestSearchRecentAndCapped(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, err := st.EnsureSource("local", "codex", "root", "codex")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	a := session("old", "/work/app", day, "hello")
	for range MaxMatches {
		a.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolResult, Text: "hello", Time: day})
	}
	b := session("new", "/work/apple", day.Add(time.Hour), "hello")
	for _, role := range []string{model.RoleTool, model.RoleThinking, model.RoleAssistant, model.RoleUser} {
		b.Add(model.Message{Role: role, Kind: model.KindText, Text: "ranking"})
	}
	if err := st.Write([]FileResult{{SourceID: src, Rel: "a", Sessions: []model.Session{a, b}}}, 1); err != nil {
		t.Fatal(err)
	}
	r, err := st.Search("hello", Filter{}, 2)
	if err != nil || !r.Capped || r.Messages != MaxMatches || len(r.Sessions) != 2 || r.Sessions[0].Session.NativeID != "new" || r.Sessions[1].Count != MaxMatches-1 {
		t.Errorf("expected recent first, exact cap, got %+v, %v", r, err)
	}
	ranked, err := st.Search("ranking", Filter{}, 1)
	if err != nil || len(ranked.Sessions) != 1 {
		t.Fatalf("ranking: %v, %v", ranked, err)
	}
	hits := ranked.Sessions[0].Hits
	if len(hits) != 3 || hits[0].Seq != 2 || hits[1].Seq != 3 || hits[2].Seq != 4 {
		t.Errorf("expected the three highest priorities in conversation order, got %v", hits)
	}
	_, total, err := st.ListSessions(Filter{Workspace: "/work/app"}, 0, 10)
	if err != nil || total != 1 {
		t.Errorf("workspace matched sibling: %d, %v", total, err)
	}
}

func TestSharedContextLifetime(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, err := st.EnsureSource("local", "codex", "root", "codex")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("shared instructions\n", 1000)
	var batch []FileResult
	for _, name := range []string{"one", "two"} {
		s := session(name, `C:\work\a_b%\`+name, time.Now(), "visible")
		s.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: body})
		batch = append(batch, FileResult{SourceID: src, Host: "local", Agent: "codex", Rel: name, Sessions: []model.Session{s}})
	}
	if err := st.Write(batch, 1); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		var got int
		if err := st.db.QueryRow("SELECT COUNT(*) FROM contexts").Scan(&got); err != nil || got != want {
			t.Fatalf("contexts: %d, want %d: %v", got, want, err)
		}
	}
	check(1)
	files, err := st.Files(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteFile(files["one"].ID); err != nil {
		t.Fatal(err)
	}
	check(1)
	list, total, err := st.ListSessions(Filter{Workspace: `C:\work\a_b%`}, 0, 10)
	if err != nil || total != 1 {
		t.Fatalf("remaining sessions: %d, %v", total, err)
	}
	ms, err := st.Messages(list[0].ID, 1, 1)
	if err != nil || len(ms) != 1 || ms[0].Text != body[:MaxToolText] || !ms[0].Truncated {
		t.Fatalf("shared context lost: %v", err)
	}
	if err := st.DeleteSource(src); err != nil {
		t.Fatal(err)
	}
	check(0)
}

func TestWorkspaceNormalization(t *testing.T) {
	for in, want := range map[string]string{
		`c:/Users/ada/carben/`: `C:\Users\ada\carben`,
		`C:\Users\ada\carben\`: `C:\Users\ada\carben`,
		`d://work//app`:        `D:\work\app`,
		`c:/`:                  `C:\`,
		`C:`:                   `C:\`,
		`/Users/ada/carben/`:   `/Users/ada/carben`,
		`/`:                    `/`,
		`\\srv\share\proj\`:    `\\srv\share\proj`,
	} {
		if got := cleanWorkspace(in); got != want {
			t.Errorf("cleanWorkspace(%q) = %q, want %q", in, got, want)
		}
	}

	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, _ := st.EnsureSource("local", "agy", "r1", "agy")
	src2, _ := st.EnsureSource("local", "claude", "r2", "claude")
	now := time.Now()
	s1 := session("A", "c:/Users/ada/carben/", now, "hello")
	s2 := session("B", `C:\Users\ada\carben`, now.Add(time.Second), "world")
	if err := st.Write([]FileResult{
		{SourceID: src, Host: "local", Agent: "agy", Rel: "a", Sessions: []model.Session{s1}},
		{SourceID: src2, Host: "local", Agent: "claude", Rel: "b", Sessions: []model.Session{s2}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	f, err := st.Facets(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Workspaces) != 1 || f.Workspaces[0].Value != `C:\Users\ada\carben` || f.Workspaces[0].Count != 2 {
		t.Fatalf("facets workspaces = %+v", f.Workspaces)
	}
	_, total, err := st.ListSessions(Filter{Workspace: `c:/Users/ada/carben`}, 0, 10)
	if err != nil || total != 2 {
		t.Fatalf("normalized filter total = %d, err = %v", total, err)
	}
}

func TestMultiKeywordSearchRecall(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, _ := st.EnsureSource("local", "claude", "/r", "claude")
	day := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

	a := session("A", "/work/carben", day, "为什么同步插件会丢数据", "因为 SyncEngine 没有落盘，索引为什么这么慢")
	a.Title = "排查侧边栏滚动条"
	a.Model = "claude-opus-4-6"
	a.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "read_file", Text: `{"path":"cache_read_tokens.go"}`, Time: day.Add(5 * time.Second)})

	b := session("B", "/work/other", day.Add(time.Hour), "部署脚本报错", "检查 deploy.sh")

	if err := st.Write([]FileResult{
		{SourceID: src, Host: "local", Agent: "claude", Rel: "a", Sessions: []model.Session{a}},
		{SourceID: src, Host: "local", Agent: "claude", Rel: "b", Sessions: []model.Session{b}},
	}, 1); err != nil {
		t.Fatal(err)
	}

	search := func(q string) SearchResult {
		t.Helper()
		r, err := st.Search(q, Filter{}, 10)
		if err != nil {
			t.Fatalf("Search(%q): %v", q, err)
		}
		return r
	}

	// 1. Cross-message multi-keyword match: prompt has "插件", reply has "落盘".
	r := search("插件 落盘")
	if len(r.Sessions) != 1 || r.Sessions[0].Session.NativeID != "A" || len(r.Sessions[0].Hits) != 2 {
		t.Fatalf("cross-message hits: %+v", r.Sessions)
	}

	// 2. Metadata (workspace/title/model) + message multi-keyword match.
	for _, q := range []string{"carben 落盘", "opus 丢数据", "侧边栏滚动条"} {
		if r := search(q); len(r.Sessions) != 1 || r.Sessions[0].Session.NativeID != "A" {
			t.Errorf("metadata query %q: got %d sessions", q, len(r.Sessions))
		}
	}
	// Workspace-only metadata hit returns the session even with 0 message hits.
	if r := search("carben"); len(r.Sessions) != 1 || r.Sessions[0].Session.NativeID != "A" {
		t.Errorf("workspace-only query: %+v", r)
	}

	// 3. Word-order independent prefix matching, compound identifiers, trailing CJK char, unspaced CJK.
	for _, q := range []string{
		"sync 丢数据",
		"丢数据 sync",
		"engine",
		"tokens",
		"索引 慢",
		"丢 盘",
		"同步插件丢数据",
	} {
		if r := search(q); len(r.Sessions) != 1 || r.Sessions[0].Session.NativeID != "A" {
			t.Errorf("recall query %q: got %d sessions", q, len(r.Sessions))
		}
	}

	// 4. 2-keyword query across two different sessions must still return 0.
	if r := search("同步 部署"); len(r.Sessions) != 0 {
		t.Errorf("cross-session 2-keyword query should not match: %+v", r.Sessions)
	}

	// 5. 3+ keyword soft fallback (matches K-1 when K/K has 0 hits).
	if r := search("同步 落盘 不存在的词"); len(r.Sessions) != 1 || r.Sessions[0].Session.NativeID != "A" {
		t.Errorf("3-keyword soft fallback: got %d sessions", len(r.Sessions))
	}
}

func TestIncrementalAppendEquivalence(t *testing.T) {
	stFull, err := Open(filepath.Join(t.TempDir(), "full.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer stFull.Close()
	stInc, err := Open(filepath.Join(t.TempDir(), "inc.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer stInc.Close()

	srcFull, _ := stFull.EnsureSource("local", "codex", "/r", "codex")
	srcInc, _ := stInc.EnsureSource("local", "codex", "/r", "codex")

	t0 := time.Date(2026, 12, 18, 10, 5, 0, 0, time.UTC)
	t1 := time.Date(2026, 12, 18, 10, 6, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 18, 11, 2, 0, 0, time.UTC)

	// Full session written in one shot.
	full := model.Session{NativeID: "S1", Workspace: "/w/proj", Model: "gpt-5.4"}
	full.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: strings.Repeat("shared rule\n", 40), Time: t0})
	full.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: "排查增量索引", Time: t0})
	full.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "exec_command", CallID: "c1", Text: `{"cmd":"go test"}`, Time: t1})
	full.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolResult, CallID: "c1", Text: "ok", Time: t1})
	full.Add(model.Message{Role: model.RoleAssistant, Kind: model.KindText, Text: "初始完成", Time: t1})
	full.Use(t1, model.Usage{Input: 100, CacheRead: 400, Output: 50})
	full.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: "继续追加第二轮", Time: t2})
	full.Add(model.Message{Role: model.RoleAssistant, Kind: model.KindText, Text: "追加完成", Time: t2})
	full.Use(t2, model.Usage{Input: 200, CacheRead: 800, Output: 80})
	full.Title = "重命名标题"
	if err := stFull.Write([]FileResult{{SourceID: srcFull, Host: "local", Agent: "codex", Rel: "s1.jsonl", Size: 200, MtimeNs: 2, Sessions: []model.Session{full}}}, 2); err != nil {
		t.Fatal(err)
	}

	// Incremental write: part 1 (context + user prompt, model unknown yet) -> part 2 (tool + assistant + usage) -> part 3 (turn 2 + title rename).
	p1 := model.Session{NativeID: "S1", Workspace: "/w/proj"}
	p1.Add(full.Messages[0])
	p1.Add(full.Messages[1])
	if err := stInc.Write([]FileResult{{
		SourceID: srcInc, Host: "local", Agent: "codex", Rel: "s1.jsonl", Size: 80, MtimeNs: 1,
		Sessions: []model.Session{p1}, AgentState: []byte(`{"v":1}`), ParsedBytes: 80, HeadLen: 10, HeadHash: []byte("h"), TailHash: []byte("t1"),
	}}, 1); err != nil {
		t.Fatal(err)
	}

	files, _ := stInc.Files(srcInc)
	anchors, err := stInc.FileAnchors([]int64{files["s1.jsonl"].ID})
	if err != nil || len(anchors) != 1 {
		t.Fatalf("anchors = %+v, err = %v", anchors, err)
	}
	a1 := anchors[files["s1.jsonl"].ID]
	cp1, err := DecodeCheckpoint(a1.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}

	// Part 2 append.
	p2 := model.Session{
		NativeID: "S1", Workspace: "/w/proj", Model: "gpt-5.4",
		StartedAt: t0, UpdatedAt: t1, TokensIn: 500, TokensOut: 50,
		Messages: full.Messages[2:5],
		Usage:    full.Usage[:1],
	}
	if err := stInc.Write([]FileResult{{
		SourceID: srcInc, Host: "local", Agent: "codex", Rel: "s1.jsonl", Size: 140, MtimeNs: 2,
		Sessions: []model.Session{p2}, Append: true, SessionID: a1.SessionID, PrevCP: &cp1,
		AgentState: []byte(`{"v":2}`), ParsedBytes: 140, HeadLen: 10, HeadHash: []byte("h"), TailHash: []byte("t2"),
	}}, 2); err != nil {
		t.Fatal(err)
	}

	anchors, _ = stInc.FileAnchors([]int64{files["s1.jsonl"].ID})
	a2 := anchors[files["s1.jsonl"].ID]
	cp2, err := DecodeCheckpoint(a2.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}

	// Part 3 append + title change.
	p3 := model.Session{
		NativeID: "S1", Title: "重命名标题", Workspace: "/w/proj", Model: "gpt-5.4",
		StartedAt: t0, UpdatedAt: t2, TokensIn: 1500, TokensOut: 130,
		Messages: full.Messages[5:],
		Usage:    full.Usage[1:],
	}
	if err := stInc.Write([]FileResult{{
		SourceID: srcInc, Host: "local", Agent: "codex", Rel: "s1.jsonl", Size: 200, MtimeNs: 3,
		Sessions: []model.Session{p3}, Append: true, SessionID: a2.SessionID, PrevCP: &cp2,
		AgentState: []byte(`{"v":3}`), ParsedBytes: 200, HeadLen: 10, HeadHash: []byte("h"), TailHash: []byte("t3"),
	}}, 3); err != nil {
		t.Fatal(err)
	}

	// Compare sessions, messages, search results, facets, and stats.
	sFull, _, _ := stFull.ListSessions(Filter{}, 0, 10)
	sInc, _, _ := stInc.ListSessions(Filter{}, 0, 10)
	if len(sFull) != 1 || len(sInc) != 1 {
		t.Fatalf("sessions: full=%d inc=%d", len(sFull), len(sInc))
	}
	if sFull[0].Title != sInc[0].Title || sFull[0].MessageCount != sInc[0].MessageCount ||
		sFull[0].UserTurns != sInc[0].UserTurns || sFull[0].ToolCalls != sInc[0].ToolCalls ||
		sFull[0].TokensIn != sInc[0].TokensIn || sFull[0].TokensOut != sInc[0].TokensOut ||
		sFull[0].Model != sInc[0].Model {
		t.Errorf("session mismatch:\n inc  %+v\n full %+v", sInc[0], sFull[0])
	}
	mFull, _ := stFull.Messages(sFull[0].ID, 0, 50)
	mInc, _ := stInc.Messages(sInc[0].ID, 0, 50)
	if len(mFull) != len(mInc) {
		t.Fatalf("messages len inc=%d full=%d", len(mInc), len(mFull))
	}
	for i := range mFull {
		if mFull[i].Seq != mInc[i].Seq || mFull[i].Role != mInc[i].Role || mFull[i].Text != mInc[i].Text {
			t.Errorf("msg[%d] mismatch: inc=%+v full=%+v", i, mInc[i], mFull[i])
		}
	}
	for _, q := range []string{"排查增量索引", "追加完成", "重命名标题"} {
		r, err := stInc.Search(q, Filter{}, 10)
		if err != nil || len(r.Sessions) != 1 {
			t.Errorf("inc Search(%q): len=%d err=%v", q, len(r.Sessions), err)
		}
	}
	fFull, _ := stFull.Facets(true)
	fInc, _ := stInc.Facets(true)
	if fFull.Sessions != fInc.Sessions || fFull.Messages != fInc.Messages || len(fFull.Models) != len(fInc.Models) {
		t.Errorf("facets mismatch: inc=%+v full=%+v", fInc, fFull)
	}
	st1, _ := stFull.stats(StatsFilter{}, t2.Add(time.Minute))
	st2, _ := stInc.stats(StatsFilter{}, t2.Add(time.Minute))
	if st1.Total != st2.Total || len(st1.Models) != len(st2.Models) || st1.Models[0].Turns != st2.Models[0].Turns || len(st1.ToolCategories) != len(st2.ToolCategories) {
		t.Errorf("stats mismatch:\n inc  total=%+v models=%+v tools=%+v\n full total=%+v models=%+v tools=%+v",
			st2.Total, st2.Models, st2.ToolCategories, st1.Total, st1.Models, st1.ToolCategories)
	}
}
