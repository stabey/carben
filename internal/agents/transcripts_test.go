package agents_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agent/agenttest"
	"github.com/stabey/carben/internal/agents"
	"github.com/stabey/carben/internal/model"
	"github.com/stabey/carben/internal/resume"
	"github.com/stabey/carben/internal/sessions"
	"github.com/stabey/carben/internal/store"
)

func TestProjectTranscripts(t *testing.T) {
	const cursorID = "77777777-0000-4000-8000-000000000007"
	const qwenID = "88888888-0000-4000-8000-000000000008"
	for _, tc := range []struct {
		agent, rel, id, user, result, command, model string
		in, out                                      int64
	}{
		{"cursor", "demo/agent-transcripts/" + cursorID + "/" + cursorID + ".jsonl", cursorID, "检查索引条件", "SELECT * FROM note", "", "", 0, 0},
		{"qwen", "demo/chats/" + qwenID + ".jsonl", qwenID, "分析测试失败", "missing fixture", "qwen --resume ", "demo-qwen", 23, 9},
		{"opencode", "ses_demo1.json", "ses_demo1", "检查分页游标", "SELECT id FROM note", "opencode --session ", "demo-one", 20, 9},
		{"opencode", "ses_demo2.json", "ses_demo2", "排查导出故障", "missing parent directory", "opencode --session ", "demo-two", 20, 9},
	} {
		t.Run(tc.agent+"/"+tc.id, func(t *testing.T) {
			a := agents.Get(tc.agent)
			f := agent.File{Root: filepath.Join(tc.agent, "testdata"), Rel: tc.rel}
			if !a.Match(f.Rel) {
				t.Fatal("fixture would be skipped")
			}
			file, err := os.Open(f.Path())
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			ss, err := a.Parse(f, file)
			if err != nil || len(ss) != 1 {
				t.Fatalf("parse: %v", err)
			}
			s := ss[0]
			if s.NativeID != tc.id || s.Model != tc.model || s.TokensIn != tc.in || s.TokensOut != tc.out || s.FirstUserText() != tc.user || s.StartedAt.UnixMilli() != 1796202000000 {
				t.Fatalf("metadata: %+v", s)
			}
			if tc.agent == "cursor" && s.Workspace != "" {
				t.Error("invented workspace")
			}
			if tc.agent != "cursor" && s.Workspace == "" {
				t.Error("missing workspace")
			}
			if tc.agent == "qwen" && (s.Title != "修复测试" || len(s.Messages) != 5 || len(s.Usage) != 1 || s.Messages[3].Kind != model.KindError || s.Usage[0].CacheRead != 9) {
				t.Error("missing Qwen metadata")
			}
			found := false
			for _, m := range s.Messages {
				if strings.Contains(m.Text, "skip-") {
					t.Error("indexed a skipped field")
				}
				if m.Role == model.RoleTool && m.Text == tc.result {
					found = true
				}
			}
			if !found {
				t.Error("missing result")
			}
			agenttest.CheckCalls(t, s.Messages)
			agenttest.CheckUsage(t, s)
			if tp, ok := a.(agent.TailParser); ok {
				agenttest.CheckTailEquivalence(t, tp, f)
			}
			for _, shell := range []resume.Shell{resume.POSIX, resume.PowerShell} {
				cmd, err := sessions.ResumeCommand(store.Session{Agent: a.Name(), NativeID: s.NativeID, Host: "local", Workspace: s.Workspace}, shell, nil)
				if tc.command == "" {
					if cmd != "" || err == nil {
						t.Error("generated a command for an editor session")
					}
				} else if err != nil || !strings.HasSuffix(cmd, tc.command+tc.id) {
					t.Errorf("resume: %q %v", cmd, err)
				}
			}
		})
	}
}

func TestCursorFlatTranscript(t *testing.T) {
	f := agent.File{Rel: "demo/agent-transcripts/77777777-0000-4000-8000-000000000007.jsonl", Modified: time.Unix(1796202000, 0)}
	a := agents.Get("cursor")
	if !a.Match(f.Rel) {
		t.Fatal("flat transcript not found")
	}
	ss, err := a.Parse(f, strings.NewReader(`{"role":"user","message":{"content":"read a file"}}`))
	if err != nil || len(ss) != 1 || !ss[0].UpdatedAt.Equal(f.Modified) || ss[0].FirstUserText() != "read a file" {
		t.Fatal("missing fallback time or text")
	}
}

func TestInvalidExport(t *testing.T) {
	for _, data := range []string{`{"info":{"id":"ses_other"},"messages":[]}`, `{"info":{"id":"ses_demo1"},"messages":[`, `{"info":{"id":"ses_demo1"},"messages":[]}{}`} {
		if _, err := agents.Get("opencode").Parse(agent.File{Rel: "ses_demo1.json"}, strings.NewReader(data)); err == nil {
			t.Fatal("accepted a mismatched or incomplete export")
		}
	}
}
