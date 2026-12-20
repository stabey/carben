package agents_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agent/agenttest"
	"github.com/stabey/carben/internal/agents"
	"github.com/stabey/carben/internal/model"
	"github.com/stabey/carben/internal/resume"
	"github.com/stabey/carben/internal/sessions"
	"github.com/stabey/carben/internal/store"
)

func TestAdditionalAgents(t *testing.T) {
	for _, tc := range []struct {
		name, file, model, prompt, command string
		in, out                            int64
	}{
		{"codebuddy", "44444444-0000-4000-8000-000000000004", "demo-code", "排查慢查询", "codebuddy --resume ", 60, 11},
		{"workbuddy", "55555555-0000-4000-8000-000000000005", "demo-office", "整理周报", "", 0, 0},
		{"pi", "2026-12-02_66666666-0000-4000-8000-000000000006", "demo-pi", "检查布局", "pi --session ", 17, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := agents.Get(tc.name).(agent.TailParser)
			f := agent.File{Root: filepath.Join(tc.name, "testdata"), Rel: "demo/" + tc.file + ".jsonl"}
			if !a.Match(f.Rel) || a.Match("logs/"+f.Rel) || a.Match("demo/auth.jsonl") || a.Descend("demo/tool-results") {
				t.Fatal("unexpected file selection")
			}
			r, err := os.Open(f.Path())
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			ss, err := a.Parse(f, r)
			if err != nil || len(ss) != 1 {
				t.Fatalf("parse: %v", err)
			}
			s := ss[0]
			if s.FirstUserText() != tc.prompt || s.Model != tc.model || s.TokensIn != tc.in || s.TokensOut != tc.out || s.Workspace == "" || s.StartedAt.IsZero() || !strings.HasSuffix(tc.file, s.NativeID) || s.NativeID == "" {
				t.Fatalf("metadata: %+v", s)
			}
			if tc.name == "codebuddy" && (len(s.Messages) != 5 || s.Usage[0].CacheRead != 16 || s.Messages[3].Text != "SELECT name FROM notes") {
				t.Fatalf("codebuddy: %+v", s)
			}
			if tc.name == "workbuddy" && s.Messages[2].Kind != model.KindError {
				t.Fatal("tool error lost")
			}
			if tc.name == "pi" && s.Title != "页面宽度" {
				t.Fatal("missing session name")
			}
			agenttest.CheckCalls(t, s.Messages)
			agenttest.CheckUsage(t, s)
			agenttest.CheckTailEquivalence(t, a, f)
			for _, shell := range []resume.Shell{resume.POSIX, resume.PowerShell} {
				cmd, err := sessions.ResumeCommand(store.Session{NativeID: s.NativeID, Agent: a.Name(), Host: "local", Workspace: s.Workspace}, shell, nil)
				if tc.command == "" {
					if err == nil || cmd != "" {
						t.Fatal("unexpected resume command")
					}
				} else if err != nil || !strings.HasSuffix(cmd, tc.command+s.NativeID) {
					t.Errorf("resume: %q %v", cmd, err)
				}
			}
		})
	}
}
