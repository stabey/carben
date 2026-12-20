package omp

import (
	"os"
	"strings"
	"testing"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agent/agenttest"
	"github.com/stabey/carben/internal/model"
)

func TestParse(t *testing.T) {
	rel := "--Users-ada-proj--/2026-12-01T10-00-00-000Z_0001aaaa-bbbb-cccc-dddd-eeeeffff0001.jsonl"
	var a Agent
	if !a.Match(rel) {
		t.Fatal("session file not matched")
	}
	f := agent.File{Root: "testdata", Rel: rel}
	r, err := os.Open(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ss, err := a.Parse(f, r)
	if err != nil || len(ss) != 1 {
		t.Fatalf("Parse = %d sessions, %v", len(ss), err)
	}
	s := ss[0]
	if s.NativeID != "0001aaaa-bbbb-cccc-dddd-eeeeffff0001" || s.Workspace != "/Users/ada/proj" || s.ParentID != "0000parent" {
		t.Errorf("identity = %q %q %q", s.NativeID, s.Workspace, s.ParentID)
	}
	if s.Title != "修复同步插件" {
		t.Errorf("title = %q, want the header's", s.Title)
	}
	if s.TokensIn != 160 || s.TokensOut != 25 || s.Model != "test-model" {
		t.Errorf("usage = %d/%d %q", s.TokensIn, s.TokensOut, s.Model)
	}
	agenttest.CheckUsage(t, s)
	var got []string
	agenttest.CheckCalls(t, s.Messages)
	for _, m := range s.Messages {
		got = append(got, m.Role+"/"+m.Kind+"/"+m.ToolName)
		if strings.Contains(m.Text, "SECRET") {
			t.Error("credential_pin leaked into messages")
		}
	}
	want := []string{
		"user/text/", "thinking/text/", "assistant/text/", "tool/tool_call/read",
		"tool/tool_result/read", "context/summary/", "assistant/text/",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("messages\n got %v\nwant %v", got, want)
	}
	if s.Messages[3].Text != `{"path":"sync.go"}` {
		t.Errorf("tool call text = %q", s.Messages[3].Text)
	}
	if s.StartedAt.IsZero() || !s.UpdatedAt.After(s.StartedAt) {
		t.Errorf("times %v %v", s.StartedAt, s.UpdatedAt)
	}
	_ = model.RoleUser
}

func TestMatch(t *testing.T) {
	var a Agent
	for rel, want := range map[string]bool{
		"--p--/2026_x.jsonl":          true,
		"--p--/.2026_x.jsonl.lock.os": false,
		"--p--/2026_x/Sub.jsonl":      false,
		"--p--/2026_x/changes.jsonl":  false,
		"top.jsonl":                   false,
		"--p--/2026_x/local/0.log":    false,
	} {
		if a.Match(rel) != want {
			t.Errorf("Match(%q) = %v", rel, !want)
		}
	}
	if !a.Descend("") || !a.Descend("--p--") || a.Descend("--p--/2026_x") {
		t.Error("Descend")
	}
}

func TestParseDeltaAndHeaderTitleRewrite(t *testing.T) {
	var a Agent
	rel := "--Users-ada-proj--/2026-12-01T10-00-00-000Z_0001aaaa-bbbb-cccc-dddd-eeeeffff0001.jsonl"
	f := agent.File{Root: "testdata", Rel: rel}
	agenttest.CheckTailEquivalence(t, a, f)

	raw, err := os.ReadFile(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	_, state, consumed, ok, err := a.ParseDelta(f, strings.NewReader(string(raw)), 0, nil, true)
	if err != nil || !ok || consumed != int64(len(raw)) {
		t.Fatalf("initial ParseDelta: ok=%v consumed=%d err=%v", ok, consumed, err)
	}
	title, ok := ParseHeaderTitle([]byte(`{"type":"title","title":"新标题","pad":"   "}`))
	if !ok || title != "新标题" {
		t.Fatalf("ParseHeaderTitle = %q %v", title, ok)
	}
	updatedState, ok := WithHeaderTitle(state, title)
	if !ok {
		t.Fatal("WithHeaderTitle failed")
	}
	delta, _, consumed, ok, err := a.ParseDelta(f, strings.NewReader(""), consumed, updatedState, true)
	if err != nil || !ok || consumed != 0 || delta.Title != "新标题" {
		t.Fatalf("after header rewrite: title=%q consumed=%d ok=%v err=%v", delta.Title, consumed, ok, err)
	}
}
