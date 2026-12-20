package store

import (
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/stabey/carben/internal/config"
	"github.com/stabey/carben/internal/model"
	"github.com/stabey/carben/internal/pricing"
)

func TestStats(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	zone := time.FixedZone("UTC+8", 8*3600)
	at := func(m time.Month, d, h, min int) time.Time { return time.Date(2026, m, d, h, min, 0, 0, zone) }

	// Asked just before local midnight, answered just after: two days.
	a := session("A", "/w/a", at(12, 17, 23, 30), "第一问")
	a.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: "第二问", Time: at(12, 18, 0, 30)})
	a.Use(at(12, 17, 23, 31), model.Usage{Input: 10, Output: 5})
	a.Use(at(12, 18, 0, 31), model.Usage{CacheRead: 100, Output: 1})
	// A reviewer an agent started: its tokens count, its messages do not.
	b := session("B", "/w/a", at(12, 18, 10, 0), "审查这个改动")
	b.Subagent = "reviewer"
	b.Use(at(12, 18, 10, 1), model.Usage{Input: 7})
	// Long before the range.
	c := session("C", "/w/b", at(10, 1, 9, 0), "旧会话")

	src, _ := st.EnsureSource("local", "claude", "/r1", "claude")
	src2, _ := st.EnsureSource("gpu", "codex", "/r2", "codex")
	src3, _ := st.EnsureSource("local", "omp", "/r3", "omp")
	err = st.Write([]FileResult{
		{SourceID: src, Host: "local", Agent: "claude", Rel: "a", Size: 1, MtimeNs: 1, Sessions: []model.Session{a}},
		{SourceID: src2, Host: "gpu", Agent: "codex", Rel: "b", Size: 1, MtimeNs: 1, Sessions: []model.Session{b}},
		{SourceID: src3, Host: "local", Agent: "omp", Rel: "c", Size: 1, MtimeNs: 1, Sessions: []model.Session{c}},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	now := at(12, 18, 12, 0)

	s, err := st.stats(StatsFilter{Since: at(12, 1, 0, 0).UnixMilli()}, now)
	if err != nil {
		t.Fatal(err)
	}
	want := Tokens{Input: 17, CacheRead: 100, Output: 6}
	if s.Total.Turns != 2 || s.Total.Sessions != 1 || s.Total.Tokens != want {
		t.Errorf("total %+v", s.Total)
	}
	if len(s.Agents) != 2 || s.Agents[0].Key != "claude" || s.Agents[1].Key != "codex" || s.Agents[1].Tokens.Input != 7 || s.Agents[1].Turns != 0 {
		t.Errorf("agents %+v", s.Agents)
	}
	if len(s.Projects) != 2 || s.Projects[0].Key != "/w/a" || s.Projects[1].Key != "/w/a" ||
		s.Projects[0].Sessions != 1 || s.Projects[1].Sessions != 0 || s.Projects[1].Tokens.Input != 7 {
		t.Errorf("projects %+v", s.Projects)
	}
	if len(s.Days) != StatsYear+1 {
		t.Fatalf("%d days", len(s.Days))
	}
	last, prev := s.Days[len(s.Days)-1], s.Days[len(s.Days)-2]
	if last.Day != "2026-12-18" || last.Turns != 1 || last.Sessions != 1 || len(last.Agents) != 2 {
		t.Errorf("today %+v", last)
	}
	if prev.Day != "2026-12-17" || prev.Turns != 1 || prev.Agents[0].Tokens.Input != 10 {
		t.Errorf("yesterday %+v", prev)
	}
	old := 0
	for _, d := range s.Days {
		if d.Day == "2026-10-01" {
			old = d.Turns
		}
	}
	if old != 1 {
		t.Error("the days leave out activity before the range")
	}

	if s, _ = st.stats(StatsFilter{Since: at(12, 1, 0, 0).UnixMilli(), Hosts: []string{"gpu"}}, now); s.Total.Turns != 0 || s.Total.Tokens.Input != 7 || len(s.Hosts) != 1 {
		t.Errorf("one machine: %+v %+v", s.Total, s.Hosts)
	}
	if s, _ = st.stats(StatsFilter{}, now); s.Total.Turns != 3 || len(s.Projects) != 3 {
		t.Errorf("all time: %+v %+v", s.Total, s.Projects)
	}

	// Sessions active on a day: A ran across midnight, so it is found on both days.
	day := func(m time.Month, d int) Filter {
		return Filter{Since: at(m, d, 0, 0).UnixMilli(), Until: at(m, d+1, 0, 0).UnixMilli()}
	}
	for _, c := range []struct {
		f    Filter
		want int
	}{{day(12, 17), 1}, {day(12, 18), 1}, {day(12, 16), 0}, {day(10, 1), 1}} {
		if list, _, err := st.ListSessions(c.f, 0, 10); err != nil || len(list) != c.want {
			t.Errorf("sessions active %v: %d, %v", time.UnixMilli(c.f.Since).In(zone), len(list), err)
		}
	}

	// Deleting a session's file deletes its activity.
	if err := st.Write([]FileResult{{SourceID: src3, Host: "local", Agent: "omp", Rel: "c", Size: 2, MtimeNs: 2}}, 2); err != nil {
		t.Fatal(err)
	}
	if s, _ = st.stats(StatsFilter{}, now); s.Total.Turns != 2 {
		t.Errorf("after removal: %+v", s.Total)
	}
}

func TestProjectStats(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	start := now.Add(-2 * time.Hour)
	parent := session("A", "c:/work/demo/", start, "one")
	parent.Model = "old"
	parent.Use(start.Add(-time.Hour), model.Usage{Input: 999})
	parent.Model = "current"
	parent.Use(start, model.Usage{Input: 10, Output: 5})
	parent.Use(start.Add(time.Hour), model.Usage{CacheWrite: 3, CacheRead: 20})
	child := session("B", "C:/work/demo/sub", start, "two")
	other := session("C", "C:/other/demo", start, "three")
	remote := session("D", "C:/work/demo", start, "four")
	missing := session("E", "", start, "five")
	sessions := []model.Session{parent, child, other, missing}
	for i := range 12 {
		sessions = append(sessions, session(fmt.Sprint(i), fmt.Sprintf("/project/%d", i), start, "six"))
	}
	a, _ := st.EnsureSource("local", "claude", "/r1", "claude")
	b, _ := st.EnsureSource("dev", "codex", "/r2", "codex")
	if err := st.Write([]FileResult{
		{SourceID: a, Host: "local", Agent: "claude", Rel: "a", Size: 1, MtimeNs: 1, Sessions: sessions},
		{SourceID: b, Host: "dev", Agent: "codex", Rel: "b", Size: 1, MtimeNs: 1, Sessions: []model.Session{remote}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	f := StatsFilter{Since: start.UnixMilli(), Until: now.UnixMilli()}
	s, err := st.stats(f, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Projects) != 17 || s.Total.Sessions != 17 || s.Total.Tokens.total() != 38 {
		t.Fatalf("got %d projects, total %+v", len(s.Projects), s.Total)
	}
	for _, tc := range []struct {
		path  string
		exact bool
		hosts []string
		want  int
	}{
		{"c:/work/demo/", false, nil, 3},
		{"C:/work/demo", false, []string{"local"}, 2},
		{"C:/work/demo", true, []string{"local"}, 1},
		{"", true, nil, 1},
		{"/project/1", false, nil, 1}, // never /project/10 or /project/11
		{"/project/%", false, nil, 0},
	} {
		scope := f
		scope.Workspace, scope.ExactWorkspace, scope.Hosts = tc.path, tc.exact, tc.hosts
		stats, err := st.stats(scope, now)
		if err != nil || stats.Total.Sessions != tc.want || len(stats.AvailableProjects) != 16 {
			t.Fatalf("stats %+v: got %d sessions, %d choices, %v", scope, stats.Total.Sessions, len(stats.AvailableProjects), err)
		}
		summary, err := st.ProjectSummary(scope)
		if err != nil || summary.Total != stats.Total {
			t.Fatalf("summary %+v: %+v vs %+v, %v", scope, summary.Total, stats.Total, err)
		}
	}
	for _, p := range s.Projects {
		if p.Sessions != 1 || p.Turns != 1 {
			t.Errorf("merged unrelated sessions: %+v", p)
		}
		drill := Filter{Since: f.Since, Until: f.Until, Hosts: []string{p.Host}, Workspace: p.Key, ExactWorkspace: true}
		list, n, err := st.ListSessions(drill, 0, 10)
		if err != nil || n != p.Sessions || len(list) != 1 || list[0].Workspace != p.Key || list[0].Host != p.Host {
			t.Errorf("drill %+v returned %+v, %v", p, list, err)
		}
	}
	// A model used before the time range cannot qualify a session in it.
	drill := Filter{Since: f.Since, Hosts: []string{"local"}, Workspace: "c:/work/demo/", ExactWorkspace: true, Models: []string{"old"}}
	if _, n, err := st.ListSessions(drill, 0, 10); err != nil || n != 0 {
		t.Errorf("old model: %d, %v", n, err)
	}
	f.Agents, f.Hosts, f.Models = []string{"claude"}, []string{"local"}, []string{"current"}
	f.Since = start.Add(30 * time.Minute).UnixMilli()
	s, err = st.stats(f, now)
	if err != nil || len(s.Projects) != 1 || s.Projects[0].Host != "local" || s.Projects[0].Key != `C:\work\demo` ||
		s.Projects[0].Tokens.total() != 23 || s.Projects[0].Turns != 0 || s.Projects[0].Sessions != 1 {
		t.Fatalf("filtered projects %+v, %v", s.Projects, err)
	}
	drill.Models, drill.Since = f.Models, start.Add(90*time.Minute).UnixMilli()
	if _, n, err := st.ListSessions(drill, 0, 10); err != nil || n != 0 {
		t.Errorf("outside active hours: %d, %v", n, err)
	}
}

func TestStatsByModelAndFilter(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	zone := time.FixedZone("UTC+8", 8*3600)
	at := func(d, h, min int) time.Time { return time.Date(2026, 12, d, h, min, 0, 0, zone) }

	// One session switches models mid-conversation across two hours.
	s1 := session("S1", "/w/app", at(18, 10, 0), "第一轮")
	s1.Model = "model-a"
	s1.Use(at(18, 10, 1), model.Usage{Input: 100, Output: 20})
	s1.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: "第二轮", Time: at(18, 11, 0)})
	s1.Model = "model-b"
	s1.Use(at(18, 11, 1), model.Usage{Input: 400, Output: 50})

	// A subagent using model-c: tokens count, turns/sessions do not.
	s2 := session("S2", "/w/app", at(18, 11, 10), "子任务")
	s2.Subagent = "reviewer"
	s2.Model = "model-c"
	s2.Use(at(18, 11, 11), model.Usage{Input: 1000, Output: 100})

	src, _ := st.EnsureSource("local", "claude", "/r", "claude")
	if err := st.Write([]FileResult{
		{SourceID: src, Host: "local", Agent: "claude", Rel: "s1", Size: 1, MtimeNs: 1, Sessions: []model.Session{s1, s2}},
	}, 1); err != nil {
		t.Fatal(err)
	}

	got, err := st.stats(StatsFilter{Since: at(18, 0, 0).UnixMilli()}, at(18, 12, 0))
	if err != nil {
		t.Fatal(err)
	}
	// Session S1 must not be double-counted even though it used two models.
	if got.Total.Sessions != 1 || got.Total.Turns != 2 {
		t.Fatalf("total %+v", got.Total)
	}
	// Models sorted by tokens descending: model-c (1100), model-b (450), model-a (120).
	if len(got.Models) != 3 || got.Models[0].Key != "model-c" || got.Models[1].Key != "model-b" || got.Models[2].Key != "model-a" {
		t.Fatalf("models %+v", got.Models)
	}
	if got.Models[0].Turns != 0 || got.Models[0].Sessions != 0 || got.Models[0].Tokens.total() != 1100 {
		t.Errorf("model-c %+v", got.Models[0])
	}
	if got.Models[1].Turns != 1 || got.Models[1].Sessions != 1 || got.Models[1].Tokens.total() != 450 {
		t.Errorf("model-b %+v", got.Models[1])
	}
	if got.Models[2].Turns != 1 || got.Models[2].Sessions != 1 || got.Models[2].Tokens.total() != 120 {
		t.Errorf("model-a %+v", got.Models[2])
	}
	last := got.Days[len(got.Days)-1]
	if len(last.Models) != 3 {
		t.Errorf("day models %+v", last.Models)
	}

	// Filtering by either model finds S1 (even model-a, which is not S1's final model).
	for _, mdl := range []string{"model-a", "model-b"} {
		list, total, err := st.ListSessions(Filter{Models: []string{mdl}}, 0, 10)
		if err != nil || total != 1 || list[0].NativeID != "S1" {
			t.Errorf("Filter{Models: [%q]}: total=%d list=%v err=%v", mdl, total, list, err)
		}
	}
	if list, total, err := st.ListSessions(Filter{Models: []string{"model-c"}}, 0, 10); err != nil || total != 0 || len(list) != 0 {
		t.Errorf("subagent model hidden by default: total=%d err=%v", total, err)
	}
	if list, total, err := st.ListSessions(Filter{Models: []string{"model-c"}, Subagents: true}, 0, 10); err != nil || total != 1 || list[0].NativeID != "S2" {
		t.Errorf("subagent model when enabled: total=%d err=%v", total, err)
	}
	if list, total, err := st.ListSessions(Filter{Models: []string{"model-a", "model-c"}, Subagents: true}, 0, 10); err != nil || total != 2 || len(list) != 2 {
		t.Errorf("multi-model filter: total=%d len=%d err=%v", total, len(list), err)
	}
	if f, err := st.Facets(false); err != nil || len(f.Models) != 2 {
		t.Errorf("facets models (no subagents): %+v, %v", f.Models, err)
	}
	if f, err := st.Facets(true); err != nil || len(f.Models) != 3 {
		t.Errorf("facets models (with subagents): %+v, %v", f.Models, err)
	}
}

func TestStatsDeepAndMultiFilter(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	zone := time.FixedZone("UTC+8", 8*3600)
	at := func(d, h, min int) time.Time { return time.Date(2026, 12, d, h, min, 0, 0, zone) }

	// Session 1: claude, 4 turns (bucket "3–10 轮"), tools incl. MCP, active Dec 17 23:00 & Dec 18 01:00.
	s1 := session("S1", "/w/carben", at(17, 23, 10), "分析统计页")
	s1.Title = "重构统计页"
	s1.Model = "claude-opus-4-6"
	s1.Use(at(17, 23, 12), model.Usage{Input: 200, CacheRead: 1800, Output: 300})
	s1.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "read_file", Text: `{"path":"a.go"}`, Time: at(17, 23, 13)})
	s1.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "mcp__github__list_issues", Text: `{}`, Time: at(17, 23, 14)})
	for i := range 3 {
		ts := at(18, 1, 10+i)
		s1.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Text: "追问", Time: ts})
		s1.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "edit_file", Text: `{}`, Time: ts})
	}
	s1.Use(at(18, 1, 20), model.Usage{Input: 100, CacheRead: 900, Output: 200})

	// Session 2: codex on gpu, 1 turn (bucket "1–2 轮"), code-mode js wrapping tools.exec_command.
	s2 := session("S2", "/w/codex-app", at(18, 9, 5), "跑测试")
	s2.Title = "运行测试"
	s2.Model = "gpt-5.4"
	s2.Use(at(18, 9, 6), model.Usage{Input: 500, CacheRead: 500, Output: 100})
	s2.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "js", Text: `{"code":"await tools.exec_command({cmd:'go test'})"}`, Time: at(18, 9, 7)})

	// Session 3: codex subagent on gpu, uses gpt-5.4-mini.
	s3 := session("S3", "/w/codex-app", at(18, 9, 30), "自动审查")
	s3.Subagent = "reviewer"
	s3.Model = "gpt-5.4-mini"
	s3.Use(at(18, 9, 31), model.Usage{Input: 400, CacheRead: 2000, Output: 100})
	s3.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: "bash", Text: `{"cmd":"git diff"}`, Time: at(18, 9, 32)})

	src1, _ := st.EnsureSource("local", "claude", "/r1", "claude")
	src2, _ := st.EnsureSource("gpu", "codex", "/r2", "codex")
	if err := st.Write([]FileResult{
		{SourceID: src1, Host: "local", Agent: "claude", Rel: "s1", Size: 1, MtimeNs: 1, Sessions: []model.Session{s1}},
		{SourceID: src2, Host: "gpu", Agent: "codex", Rel: "s2", Size: 1, MtimeNs: 1, Sessions: []model.Session{s2, s3}},
	}, 1); err != nil {
		t.Fatal(err)
	}

	now := at(18, 12, 0)
	// Rolling 24h range: 17 13:00 .. 18 12:00 (24 hourly slots).
	since24h := at(17, 13, 0).UnixMilli()
	got, err := st.stats(StatsFilter{Since: since24h}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Hours) != 24 {
		t.Fatalf("expected 24 hourly buckets, got %d", len(got.Hours))
	}
	if got.Total.Sessions != 2 || got.Total.Turns != 5 || got.Total.ToolCalls != 7 {
		t.Errorf("total = %+v", got.Total)
	}
	if got.Subagents.Sessions != 1 || got.Subagents.ToolCalls != 1 || got.Subagents.Tokens.total() != 2500 {
		t.Errorf("subagents = %+v", got.Subagents)
	}
	project := StatsFilter{Workspace: "/w/codex-app", Since: since24h}
	p, err := st.stats(project, now)
	if err != nil || p.Total.Sessions != 1 || p.Total.Tokens.total() != 3600 || len(p.ToolCategories) != 1 ||
		p.ToolCategories[0].Key != "shell" || p.ToolCategories[0].Calls != 2 || len(p.Agents) != 1 {
		t.Fatalf("project totals %+v tools %+v, %v", p.Total, p.ToolCategories, err)
	}
	summary, err := st.ProjectSummary(project)
	if err != nil || summary.Total != p.Total || len(summary.Agents) != 1 || summary.Agents[0] != p.Agents[0] {
		t.Fatalf("project summary %+v, %v", summary, err)
	}
	// Tool categories: edit=3, shell=2 (exec_command unwrapped from js + bash), read=1, mcp=1.
	catCalls := map[string]int{}
	for _, c := range got.ToolCategories {
		catCalls[c.Key] = c.Calls
	}
	if catCalls["edit"] != 3 || catCalls["shell"] != 2 || catCalls["read"] != 1 || catCalls["mcp"] != 1 {
		t.Errorf("tool categories = %+v", got.ToolCategories)
	}
	foundMCP, foundUnwrapped := false, false
	for _, tt := range got.TopTools {
		if tt.Key == "github · list_issues" && tt.Category == "mcp" {
			foundMCP = true
		}
		if tt.Key == "exec_command" && tt.Category == "shell" {
			foundUnwrapped = true
		}
	}
	if !foundMCP || !foundUnwrapped {
		t.Errorf("top tools missing MCP or unwrapped codex tool: %+v", got.TopTools)
	}
	// Schedule should have 3 local hour cells: Thu 23:00 (wd=3,hr=23), Fri 01:00 (wd=4,hr=1), Fri 09:00 (wd=4,hr=9).
	if len(got.Schedule) != 3 {
		t.Errorf("schedule = %+v", got.Schedule)
	}
	// Depth buckets: S2 in "1–2 轮" (1 session), S1 in "3–10 轮" (1 session).
	if len(got.Depths) != 4 || got.Depths[0].Sessions != 1 || got.Depths[1].Sessions != 1 {
		t.Errorf("depths = %+v", got.Depths)
	}
	// TopSessions sorted by tokens: S1 (3500), S3 (2500), S2 (1100).
	if len(got.TopSessions) != 3 || got.TopSessions[0].Title != "重构统计页" || got.TopSessions[1].Subagent != "reviewer" {
		t.Errorf("top sessions = %+v", got.TopSessions)
	}
	// TopTurnSessions excludes subagent S3: S1 (4 turns), S2 (1 turn).
	if len(got.TopTurnSessions) != 2 || got.TopTurnSessions[0].Turns != 4 || got.TopTurnSessions[1].Turns != 1 {
		t.Errorf("top turn sessions = %+v", got.TopTurnSessions)
	}

	// Custom bounded [Since, Until) excluding Dec 17 23:00, plus multi-select Agents & Models.
	filtered, err := st.stats(StatsFilter{
		Since:  at(18, 0, 0).UnixMilli(),
		Until:  at(18, 10, 0).UnixMilli(),
		Agents: []string{"claude", "codex"},
		Models: []string{"claude-opus-4-6", "gpt-5.4"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	// S1 has 3 turns & 1200 tokens on Dec 18 01:00 (3 edit calls); S2 has 1 turn & 1100 tokens on Dec 18 09:00 (1 shell call); S3 excluded by model filter.
	if filtered.Total.Sessions != 2 || filtered.Total.Turns != 4 || filtered.Total.ToolCalls != 4 || filtered.Total.Tokens.total() != 2300 {
		t.Errorf("filtered total = %+v", filtered.Total)
	}
	if len(filtered.Hours) != 10 {
		t.Errorf("expected 10 hourly buckets for 00:00..09:59, got %d", len(filtered.Hours))
	}
	// Available catalog stays unfiltered so pickers still show all models/agents/hosts.
	if len(filtered.AvailableAgents) != 2 || len(filtered.AvailableHosts) != 2 || len(filtered.AvailableModels) != 3 {
		t.Errorf("catalog = agents:%v hosts:%v models:%v", filtered.AvailableAgents, filtered.AvailableHosts, filtered.AvailableModels)
	}

	// 30-day range leaves Hours empty.
	longRange, err := st.stats(StatsFilter{Since: at(1, 0, 0).UnixMilli()}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(longRange.Hours) != 0 {
		t.Errorf("expected empty Hours for long range, got %d", len(longRange.Hours))
	}
}

func TestStatsCostTierAndOverrides(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	zone := time.FixedZone("UTC+8", 8*3600)
	at := func(d, h, min int) time.Time { return time.Date(2026, 12, d, h, min, 0, 0, zone) }

	// Session 1: claude-opus-4-6 standard vs fast in same hour + an unpriced internal model.
	s1 := session("S1", "/w/app", at(18, 10, 0), "standard turn")
	s1.Title = "费用测试"
	s1.Model = "claude-opus-4-6"
	s1.Use(at(18, 10, 1), model.Usage{Input: 100_000, CacheRead: 1_000_000, Output: 10_000})
	s1.Tier = "fast"
	s1.Use(at(18, 10, 2), model.Usage{Input: 100_000, Output: 10_000})

	s2 := session("S2", "/w/app", at(18, 10, 10), "unpriced")
	s2.Model = "my-private-model"
	s2.Use(at(18, 10, 11), model.Usage{Input: 1_000_000, Output: 100_000})

	src, _ := st.EnsureSource("local", "claude", "/r", "claude")
	if err := st.Write([]FileResult{
		{SourceID: src, Host: "local", Agent: "claude", Rel: "s", Size: 1, MtimeNs: 1, Sessions: []model.Session{s1, s2}},
	}, 1); err != nil {
		t.Fatal(err)
	}

	got, err := st.stats(StatsFilter{Since: at(18, 0, 0).UnixMilli()}, at(18, 12, 0))
	if err != nil {
		t.Fatal(err)
	}
	if got.Total.Cost <= 0 || got.Total.CacheSaved <= 0 || got.FastCost <= 0 || got.FastTokens != 110_000 {
		t.Fatalf("expected positive cost/saved/fast: total=%+v fastCost=%.4f fastTokens=%d", got.Total, got.FastCost, got.FastTokens)
	}
	if len(got.UnpricedModels) != 1 || got.UnpricedModels[0] != "my-private-model" {
		t.Fatalf("unpriced = %v", got.UnpricedModels)
	}
	if len(got.TopCostSessions) != 1 || got.TopCostSessions[0].Title != "费用测试" {
		t.Fatalf("topCostSessions = %+v", got.TopCostSessions)
	}

	// Reader Session(id) also computes cost at read time.
	sess1, err := st.Session(got.TopCostSessions[0].ID)
	if err != nil || math.Abs(sess1.Cost-got.TopCostSessions[0].Cost) > 1e-9 {
		t.Fatalf("Session().Cost = %.6f, want %.6f (err=%v)", sess1.Cost, got.TopCostSessions[0].Cost, err)
	}

	// Installing a custom override prices my-private-model immediately without re-indexing.
	book := pricing.NewDefaultBook()
	book.SetOverrides([]config.ModelPrice{{Model: "my-private-model", Input: 2, CacheRead: 0.2, CacheWrite: 2, Output: 10}})
	st.SetPricing(book)

	after, err := st.stats(StatsFilter{Since: at(18, 0, 0).UnixMilli()}, at(18, 12, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(after.UnpricedModels) != 0 {
		t.Fatalf("expected no unpriced models after override, got %v", after.UnpricedModels)
	}
	// my-private-model: 1M * $2 + 0.1M * $10 = $3.00 added
	if math.Abs((after.Total.Cost-got.Total.Cost)-3.0) > 1e-6 {
		t.Fatalf("override delta = %.6f, want 3.0", after.Total.Cost-got.Total.Cost)
	}
}

func TestTodaySummaryAndPulse(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	zone := time.FixedZone("UTC+8", 8*3600)
	at := func(d, h, min int) time.Time { return time.Date(2026, 12, d, h, min, 0, 0, zone) }
	now := at(18, 15, 0)

	// Today human session + today subagent + yesterday session + 10 days ago session.
	sToday := session("T1", "/w/a", at(18, 10, 0), "q1", "a1", "q2")
	sToday.Use(at(18, 10, 5), model.Usage{Input: 100, CacheRead: 900, Output: 50})
	sSub := session("T2", "/w/a", at(18, 11, 0), "review")
	sSub.Subagent = "reviewer"
	sSub.Use(at(18, 11, 5), model.Usage{Input: 300, Output: 20})
	sYest := session("Y1", "/w/a", at(17, 14, 0), "yesterday")
	sYest.Use(at(17, 14, 5), model.Usage{Input: 500, Output: 10})
	sOld := session("O1", "/w/a", at(5, 9, 0), "old")
	sOld.Use(at(5, 9, 5), model.Usage{Input: 9999, Output: 1})

	src1, _ := st.EnsureSource("local", "claude", "/r1", "claude")
	src2, _ := st.EnsureSource("local", "codex", "/r2", "codex")
	if err := st.Write([]FileResult{
		{SourceID: src1, Host: "local", Agent: "claude", Rel: "t1", Size: 1, MtimeNs: 1, Sessions: []model.Session{sToday, sOld}},
		{SourceID: src2, Host: "local", Agent: "codex", Rel: "t2", Size: 1, MtimeNs: 1, Sessions: []model.Session{sSub, sYest}},
	}, 1); err != nil {
		t.Fatal(err)
	}

	turns, sessions, tokens, err := st.TodaySummary(now)
	if err != nil {
		t.Fatal(err)
	}
	wantTokens := int64(100 + 900 + 50 + 300 + 20)
	if turns != 2 || sessions != 1 || tokens != wantTokens {
		t.Fatalf("TodaySummary = (%d, %d, %d), want (2, 1, %d)", turns, sessions, tokens, wantTokens)
	}

	pulse, err := st.Pulse(now)
	if err != nil {
		t.Fatal(err)
	}
	if pulse.Today.Turns != 2 || pulse.Today.Sessions != 1 || pulse.Today.Tokens.total() != wantTokens {
		t.Fatalf("Pulse.Today = %+v", pulse.Today)
	}
	if len(pulse.Days) != 7 {
		t.Fatalf("len(Pulse.Days) = %d, want 7", len(pulse.Days))
	}
	if pulse.Days[6].Day != "2026-12-18" || pulse.Days[6].Turns != 2 || len(pulse.Days[6].Agents) != 2 {
		t.Fatalf("Pulse today day = %+v", pulse.Days[6])
	}
	if pulse.Days[5].Day != "2026-12-17" || pulse.Days[5].Turns != 1 || len(pulse.Days[5].Agents) != 1 || pulse.Days[5].Agents[0].Key != "codex" {
		t.Fatalf("Pulse yesterday day = %+v", pulse.Days[5])
	}
	// Cross-check against full Stats for today.
	full, err := st.stats(StatsFilter{Since: at(18, 0, 0).UnixMilli()}, now)
	if err != nil {
		t.Fatal(err)
	}
	if full.Total.Turns != pulse.Today.Turns || full.Total.Sessions != pulse.Today.Sessions || full.Total.Tokens != pulse.Today.Tokens {
		t.Fatalf("Pulse.Today %+v != Stats.Total %+v", pulse.Today, full.Total)
	}
}
