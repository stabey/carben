package codex

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agent/agenttest"
	"github.com/stabey/carben/internal/model"
)

func TestParse(t *testing.T) {
	var a Agent
	rel := "2026/12/01/rollout-2026-12-01T09-00-00-019b0000-0000-7000-8000-000000000001.jsonl"
	if !a.Match(rel) {
		t.Fatal("not matched")
	}
	f := agent.File{Root: filepath.Join("testdata", "home", "sessions"), Rel: rel}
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
	if s.NativeID != "019b0000-0000-7000-8000-000000000001" || s.Workspace != "/home/ada/proj" || s.Model != "gpt-test" {
		t.Errorf("identity %q %q %q", s.NativeID, s.Workspace, s.Model)
	}
	if s.Title != "排查索引慢" {
		t.Errorf("title %q", s.Title)
	}
	if s.TokensIn != 1200 || s.TokensOut != 300 {
		t.Errorf("tokens %d %d", s.TokensIn, s.TokensOut)
	}
	// Running counts, one repeated: each hour gets what was spent in it.
	agenttest.CheckUsage(t, s)
	h9 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	wantUsage := []model.HourUsage{
		{Hour: h9, Model: "gpt-test", Usage: model.Usage{Input: 200, CacheRead: 300, Output: 100}},
		{Hour: h9.Add(time.Hour), Model: "gpt-test", Usage: model.Usage{Input: 200, CacheRead: 500, Output: 200}},
	}
	if !reflect.DeepEqual(s.Usage, wantUsage) {
		t.Errorf("usage by the hour %+v", s.Usage)
	}
	var got []string
	agenttest.CheckCalls(t, s.Messages)
	for _, m := range s.Messages {
		got = append(got, m.Role+"/"+m.Kind+"/"+m.ToolName)
	}
	want := "context/text/ context/text/ user/text/ thinking/text/ tool/tool_call/exec_command tool/tool_result/ tool/tool_call/apply_patch tool/tool_result/ assistant/text/"
	if strings.Join(got, " ") != want {
		t.Errorf("messages\n got %v\nwant %v", strings.Join(got, " "), want)
	}
	if s.FirstUserText() != "索引为什么这么慢" {
		t.Errorf("first user text %q", s.FirstUserText())
	}
	if s.Messages[5].Text != "idx_a\nidx_b" {
		t.Errorf("output %q", s.Messages[5].Text)
	}
}

func TestSubagent(t *testing.T) {
	var a Agent
	f := agent.File{Root: filepath.Join("testdata", "home", "sessions"), Rel: "2026/12/01/rollout-2026-12-01T09-30-00-019b0000-0000-7000-8000-000000000002.jsonl"}
	r, err := os.Open(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ss, err := a.Parse(f, r)
	if err != nil || len(ss) != 1 {
		t.Fatalf("%d sessions, %v", len(ss), err)
	}
	if s := ss[0]; s.Subagent != "guardian_review" || s.ParentID != "019b0000-0000-7000-8000-000000000001" {
		t.Errorf("subagent %q parent %q", s.Subagent, s.ParentID)
	}
}

func TestServiceTier(t *testing.T) {
	var a Agent
	log := strings.Join([]string{
		`{"timestamp":"2026-12-01T09:00:00Z","type":"session_meta","payload":{"id":"t1","cwd":"/w"}}`,
		`{"timestamp":"2026-12-01T09:00:01Z","type":"event_msg","payload":{"type":"session_configured","model":"gpt-5.4","service_tier":"fast"}}`,
		`{"timestamp":"2026-12-01T09:00:02Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}}`,
		`{"timestamp":"2026-12-01T09:00:03Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"cached_input_tokens":400,"output_tokens":200}}}}`,
		`{"timestamp":"2026-12-01T09:05:00Z","type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"model":"gpt-5.4","service_tier":null}}}`,
		`{"timestamp":"2026-12-01T09:05:05Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1500,"cached_input_tokens":600,"output_tokens":300}}}}`,
	}, "\n")
	ss, err := a.Parse(agent.File{Rel: "rollout-t1.jsonl"}, strings.NewReader(log))
	if err != nil || len(ss) != 1 {
		t.Fatalf("parse: %d, %v", len(ss), err)
	}
	if len(ss[0].Usage) != 2 || ss[0].Usage[0].Tier != "fast" || ss[0].Usage[1].Tier != "" {
		t.Fatalf("usage tiers = %+v", ss[0].Usage)
	}
}

func TestParseDeltaEquivalence(t *testing.T) {
	var a Agent
	rel := "2026/12/01/rollout-2026-12-01T09-00-00-019b0000-0000-7000-8000-000000000001.jsonl"
	f := agent.File{Root: filepath.Join("testdata", "home", "sessions"), Rel: rel}
	agenttest.CheckTailEquivalence(t, a, f)
}
