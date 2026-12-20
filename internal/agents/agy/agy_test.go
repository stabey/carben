package agy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agent/agenttest"
)

func TestParse(t *testing.T) {
	var a Agent
	rel := "brain/33333333-0000-4000-8000-000000000003/.system_generated/logs/transcript_full.jsonl"
	if !a.Match(rel) || a.Match("brain/x/.system_generated/logs/transcript.jsonl") {
		t.Fatal("Match")
	}
	for dir, want := range map[string]bool{"": true, "brain": true, "brain/x": true, "brain/x/.system_generated": true,
		"brain/x/.system_generated/logs": true, "brain/x/.system_generated/steps": false, "conversations": false, "brain/x/scratch": false} {
		if a.Descend(dir) != want {
			t.Errorf("Descend(%q) = %v", dir, !want)
		}
	}
	f := agent.File{Root: filepath.Join("testdata", "root"), Rel: rel}
	r, err := os.Open(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ss, err := a.Parse(f, r)
	if err != nil || len(ss) != 1 {
		t.Fatalf("%d sessions, %v", len(ss), err)
	}
	s := ss[0]
	if s.NativeID != "33333333-0000-4000-8000-000000000003" || s.Workspace != "/home/ada/web" || s.Model != "gemini-test" {
		t.Errorf("meta %q %q %q", s.NativeID, s.Workspace, s.Model)
	}
	if s.TokensIn != 125 || s.TokensOut != 15 {
		t.Errorf("tokens %d %d", s.TokensIn, s.TokensOut)
	}
	agenttest.CheckUsage(t, s)
	var got []string
	agenttest.CheckCalls(t, s.Messages)
	for _, m := range s.Messages {
		got = append(got, m.Role+"/"+m.Kind+"/"+m.ToolName)
	}
	want := "context/text/ user/text/ context/text/ thinking/text/ tool/tool_call/run_command tool/tool_call/view_file tool/tool_result/run_command tool/tool_result/view_file assistant/text/ context/error/"
	if strings.Join(got, " ") != want {
		t.Errorf("messages\n got %s\nwant %s", strings.Join(got, " "), want)
	}
	if s.Messages[1].Text != "页面白屏了，<div> 不显示" || !strings.Contains(s.Messages[2].Text, "ADDITIONAL_METADATA") {
		t.Errorf("request not split: %q / %q", s.Messages[1].Text, s.Messages[2].Text)
	}
	if !strings.Contains(s.Messages[6].Text, "[exit 1]") {
		t.Errorf("exit code missing: %q", s.Messages[6].Text)
	}
	agenttest.CheckTailEquivalence(t, a, f)
}
