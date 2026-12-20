package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stabey/carben/internal/model"
)

func TestFindMessages(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, err := st.EnsureSource("local", "codex", "/demo", "codex")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a := session("A", "/demo", now, "检查 a_b% 和 A_B%", "aXb")
	for range 100 {
		a.Add(model.Message{Role: model.RoleAssistant, Kind: model.KindText, Text: "ok"})
	}
	a.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "run_command", Text: `{"cmd":"test A_B%"}`})
	a.Add(model.Message{Role: model.RoleThinking, Kind: model.KindText, Text: strings.Repeat("计算结果", 500) + "检查 A_B%"})
	a.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: strings.Repeat("检查 a_b%", 100)})
	a.Add(model.Message{Role: model.RoleContext, Kind: model.KindSummary, Text: "检查摘要"})
	b := session("B", "/demo", now, "检查 A_B%")
	if err := st.Write([]FileResult{{SourceID: src, Host: "local", Agent: "codex", Rel: "a.jsonl", Size: 1, MtimeNs: 1, Sessions: []model.Session{a, b}}}, 1); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := st.db.QueryRow("SELECT id FROM sessions WHERE native_id = 'A'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query   string
		context bool
		want    []int
	}{
		{"  a_B% ", false, []int{0, 102, 103}},
		{"查", false, []int{0, 103, 105}},
		{"检查 a_b%", true, []int{0, 103, 104}},
		{"RUN_COM", false, []int{102}},
		{"  ", true, nil},
		{"missing", true, nil},
	} {
		got, err := st.FindMessages(id, tc.query, tc.context)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("find %q: got %v, %v, want %v", tc.query, got, err, tc.want)
		}
	}
}
