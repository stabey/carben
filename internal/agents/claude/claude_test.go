package claude

import (
	"os"
	"strings"
	"testing"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agent/agenttest"
)

func TestParse(t *testing.T) {
	var a Agent
	rel := "-Users-ada-proj/22222222-0000-4000-8000-000000000002.jsonl"
	if !a.Match(rel) || a.Match("-Users-ada-proj/x/subagents/a.jsonl") {
		t.Fatal("Match")
	}
	f := agent.File{Root: "testdata", Rel: rel}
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
	if s.NativeID != "22222222-0000-4000-8000-000000000002" || s.ParentID != "11111111-0000-4000-8000-000000000001" {
		t.Errorf("ids %q parent %q", s.NativeID, s.ParentID)
	}
	if s.Title != "登录修复" || s.Workspace != "/Users/ada/proj" || s.Model != "claude-test" {
		t.Errorf("meta %q %q %q", s.Title, s.Workspace, s.Model)
	}
	if s.TokensIn != 105 || s.TokensOut != 10 {
		t.Errorf("tokens %d %d (usage must count once per message id)", s.TokensIn, s.TokensOut)
	}
	agenttest.CheckUsage(t, s)
	var got []string
	agenttest.CheckCalls(t, s.Messages)
	for _, m := range s.Messages {
		got = append(got, m.Role+"/"+m.Kind)
		if strings.Contains(m.Text, "sub-agent") {
			t.Error("sidechain record included")
		}
	}
	want := "user/text context/text context/text user/text thinking/text tool/tool_call tool/tool_result assistant/text"
	if strings.Join(got, " ") != want {
		t.Errorf("messages\n got %s\nwant %s", strings.Join(got, " "), want)
	}
}

func TestFastSpeedTier(t *testing.T) {
	var a Agent
	log := strings.Join([]string{
		`{"type":"user","sessionId":"s1","cwd":"/w","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"go"}}`,
		`{"type":"assistant","sessionId":"s1","cwd":"/w","timestamp":"2026-12-01T10:00:05Z","message":{"id":"m1","role":"assistant","model":"claude-opus-4-6","usage":{"input_tokens":100,"cache_read_input_tokens":900,"output_tokens":50,"speed":"fast"},"content":[{"type":"text","text":"done"}]}}`,
		`{"type":"assistant","sessionId":"s1","cwd":"/w","timestamp":"2026-12-01T10:01:00Z","message":{"id":"m2","role":"assistant","model":"claude-opus-4-6","usage":{"input_tokens":50,"output_tokens":20,"speed":"standard"},"content":[{"type":"text","text":"ok"}]}}`,
	}, "\n")
	ss, err := a.Parse(agent.File{Rel: "p/s1.jsonl"}, strings.NewReader(log))
	if err != nil || len(ss) != 1 {
		t.Fatalf("parse: %d, %v", len(ss), err)
	}
	if len(ss[0].Usage) != 2 || ss[0].Usage[0].Tier != "fast" || ss[0].Usage[1].Tier != "" {
		t.Fatalf("usage tiers = %+v", ss[0].Usage)
	}
}

func TestParseDeltaEquivalence(t *testing.T) {
	var a Agent
	f := agent.File{Root: "testdata", Rel: "-Users-ada-proj/22222222-0000-4000-8000-000000000002.jsonl"}
	agenttest.CheckTailEquivalence(t, a, f)
}
