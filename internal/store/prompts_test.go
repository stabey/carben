package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stabey/carben/internal/model"
)

func TestPromptsAcrossReaderWindows(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "prompts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, err := st.EnsureSource("local", "omp", "/demo", "omp")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := session("test", "/demo", at, "  第一问\n", "answer")
	s.Add(model.Message{Role: model.RoleUser, Kind: model.KindImage, Text: "[图片]"})
	s.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: " \n "})
	s.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: "instructions"})
	for range 70 {
		s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolResult, Text: "ok"})
	}
	long := "A" + strings.Repeat("测试", 1000)
	s.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: long})
	other := session("other", "/other", at, "other session")
	if err := st.Write([]FileResult{{SourceID: src, Host: "local", Agent: "omp", Rel: "demo.jsonl", Sessions: []model.Session{s, other}}}, 1); err != nil {
		t.Fatal(err)
	}
	list, _, err := st.ListSessions(Filter{Workspace: "/demo"}, 0, 1)
	if err != nil || len(list) != 1 {
		t.Fatalf("list sessions: %v, %v", list, err)
	}
	got, err := st.Prompts(list[0].ID)
	if err != nil || len(got) != 2 || got[0] != (Prompt{Seq: 0, Preview: "第一问"}) || got[1].Seq != 75 {
		t.Fatalf("prompts: %v, %v", got, err)
	}
	p := got[1].Preview
	if !utf8.ValidString(p) || !strings.HasPrefix(p, "A测试") || !strings.HasSuffix(p, "…") || len(p) > 384+len("…") {
		t.Fatalf("invalid preview of a compressed message: %q", p)
	}
}
