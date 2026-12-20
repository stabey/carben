package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stabey/carben/internal/model"
)

// Run with -benchtime=1s. Synthetic sessions include shared project instructions,
// distinct tool output, a common search term, and one long conversation.
func BenchmarkLibrary(b *testing.B) {
	st, err := Open(filepath.Join(b.TempDir(), "library.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	src, err := st.EnsureSource("local", "codex", "root", "codex")
	if err != nil {
		b.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var instructions strings.Builder
	for i := range 100 {
		fmt.Fprintf(&instructions, "Build package %d with config-%04d and check module %d.\n", i, i*97, i%7)
	}
	makeFile := func(id int, turns int) FileResult {
		name := fmt.Sprintf("s%d", id)
		at := day.Add(time.Duration(id) * time.Minute)
		s := session(name, fmt.Sprintf("/work/project-%d", id%50), at)
		s.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: instructions.String(), Time: at})
		for turn := range turns {
			call := fmt.Sprint(turn)
			s.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: "检查构建过程 build " + name, Time: at})
			s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "exec_command", CallID: call, Text: `{"cmd":"go test ./..."}`, Time: at})
			s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolResult, CallID: call, Text: strings.Repeat("ok  example.org/project/internal/"+name+"/"+call+"  0.12s\n", 30), Time: at})
			s.Add(model.Message{Role: model.RoleAssistant, Kind: model.KindText, Text: "已通过所有测试。", Time: at})
		}
		return FileResult{SourceID: src, Host: "local", Agent: "codex", Rel: name + ".jsonl", Sessions: []model.Session{s}}
	}
	start := time.Now()
	for i := 0; i < 5000; i += 50 {
		var batch []FileResult
		for j := range 50 {
			batch = append(batch, makeFile(i+j, 1))
		}
		if err := st.Write(batch, 1); err != nil {
			b.Fatal(err)
		}
	}
	if err := st.Write([]FileResult{makeFile(5000, 800)}, 1); err != nil {
		b.Fatal(err)
	}
	elapsed := time.Since(start)
	var size int64
	if err := st.db.QueryRow("SELECT page_count * page_size FROM pragma_page_count, pragma_page_size").Scan(&size); err != nil {
		b.Fatal(err)
	}
	b.Logf("write %v, database %d bytes", elapsed, size)
	for _, q := range []string{"build", "s1789", "测试"} {
		b.Run("Search/"+q, func(b *testing.B) {
			for b.Loop() {
				r, err := st.Search(q, Filter{}, 100)
				if err != nil || len(r.Sessions) == 0 {
					b.Fatal(err)
				}
			}
		})
	}
	list, _, err := st.ListSessions(Filter{}, 0, 1)
	if err != nil {
		b.Fatal(err)
	}
	for _, p := range []struct {
		name        string
		from, limit int
	}{{"Open", 0, 300}, {"Hit", 0, 1950}, {"Window", 1892, 24}} {
		b.Run(p.name, func(b *testing.B) {
			var size int
			for b.Loop() {
				ms, err := st.Messages(list[0].ID, p.from, p.limit)
				if err != nil || len(ms) != p.limit {
					b.Fatalf("messages %d, %v", len(ms), err)
				}
				data, err := json.Marshal(ms)
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
			}
			b.ReportMetric(float64(size), "bytes/response")
		})
	}
}

func BenchmarkAppendLargeSession(b *testing.B) {
	st, err := Open(filepath.Join(b.TempDir(), "append.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	src, err := st.EnsureSource("local", "codex", "root", "codex")
	if err != nil {
		b.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := session("big", "/work/project", day)
	s.Model = "gpt-5.4"
	for turn := range 800 {
		at := day.Add(time.Duration(turn) * time.Second)
		call := fmt.Sprint(turn)
		s.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: "检查构建过程 " + call, Time: at})
		s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "exec_command", CallID: call, Text: `{"cmd":"go test ./..."}`, Time: at})
		s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolResult, CallID: call, Text: strings.Repeat("ok  example.org/project/pkg  0.12s\n", 10), Time: at})
		s.Add(model.Message{Role: model.RoleAssistant, Kind: model.KindText, Text: "已通过测试。", Time: at})
		s.Use(at, model.Usage{Input: 100, CacheRead: 900, Output: 50})
	}
	if err := st.Write([]FileResult{{
		SourceID: src, Host: "local", Agent: "codex", Rel: "big.jsonl", Size: 100000, MtimeNs: 1,
		Sessions: []model.Session{s}, AgentState: []byte(`{"ok":true}`), ParsedBytes: 100000, HeadLen: 32, HeadHash: []byte("h"), TailHash: []byte("t"),
	}}, 1); err != nil {
		b.Fatal(err)
	}
	files, _ := st.Files(src)
	fid := files["big.jsonl"].ID
	anchors, _ := st.FileAnchors([]int64{fid})
	a := anchors[fid]
	cp, _ := DecodeCheckpoint(a.Checkpoint)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		at := day.Add(time.Duration(800+i) * time.Second)
		delta := model.Session{
			NativeID: "big", Workspace: "/work/project", Model: "gpt-5.4",
			StartedAt: day, UpdatedAt: at, TokensIn: s.TokensIn + int64(i+1)*1000, TokensOut: s.TokensOut + int64(i+1)*50,
			Messages: []model.Message{
				{Role: model.RoleUser, Kind: model.KindText, Text: "新增问题", Time: at},
				{Role: model.RoleAssistant, Kind: model.KindText, Text: "新增回答", Time: at},
			},
			Usage: []model.HourUsage{{Hour: at.UTC().Truncate(time.Hour), Model: "gpt-5.4", Usage: model.Usage{Input: 100, CacheRead: 900, Output: 50}}},
		}
		res := FileResult{
			SourceID: src, Host: "local", Agent: "codex", Rel: "big.jsonl", Size: 100000 + int64(i+1)*200, MtimeNs: int64(i + 2),
			Sessions: []model.Session{delta}, Append: true, SessionID: a.SessionID, PrevCP: &cp,
			AgentState: []byte(`{"ok":true}`), ParsedBytes: 100000 + int64(i+1)*200, HeadLen: 32, HeadHash: []byte("h"), TailHash: []byte("t"),
		}
		res.Prepare()
		if err := st.Write([]FileResult{res}, int64(i+2)); err != nil {
			b.Fatal(err)
		}
		cp, _ = DecodeCheckpoint(res.Checkpoint)
	}
}
