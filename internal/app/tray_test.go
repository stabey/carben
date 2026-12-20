package app

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestFormatToolTip(t *testing.T) {
	cases := []struct {
		name string
		sum  traySummary
		want string
	}{
		{
			name: "indexing with progress",
			sum:  traySummary{Indexing: true, IndexDone: 12, IndexTotal: 40},
			want: "Carben · 正在索引 12/40",
		},
		{
			name: "indexing scan",
			sum:  traySummary{Indexing: true},
			want: "Carben · 正在扫描会话…",
		},
		{
			name: "single syncing node",
			sum:  traySummary{SyncingNodes: []string{"devbox"}},
			want: "Carben · 正在同步 devbox…",
		},
		{
			name: "multiple syncing nodes",
			sum:  traySummary{SyncingNodes: []string{"devbox", "ubuntu"}},
			want: "Carben · 正在同步 2 个节点…",
		},
		{
			name: "node error",
			sum:  traySummary{ErrorNode: "gpu-a"},
			want: "Carben · gpu-a 同步出错",
		},
		{
			name: "today active",
			sum:  traySummary{TodayTurns: 42, TodaySessions: 6, TodayTokens: 1_840_000},
			want: "Carben · 今日 42 轮 · 6 会话 · 1.8M tokens",
		},
		{
			name: "idle with total",
			sum:  traySummary{TotalSessions: 1248},
			want: "Carben · 共 1248 个会话",
		},
		{
			name: "empty",
			sum:  traySummary{},
			want: "Carben",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatToolTip(tc.sum)
			if got != tc.want {
				t.Errorf("formatToolTip() = %q, want %q", got, tc.want)
			}
			if u := len(utf16.Encode([]rune(got))); u >= 120 {
				t.Errorf("tooltip UTF-16 length = %d, want < 120", u)
			}
		})
	}

	// Very long node name must still stay well below Windows's 127 UTF-16 limit.
	longTip := formatToolTip(traySummary{SyncingNodes: []string{strings.Repeat("a", 160)}})
	if u := len(utf16.Encode([]rune(longTip))); u > 100 {
		t.Errorf("long tooltip UTF-16 length = %d, want <= 100", u)
	}
}

func TestSummaryMenuLabel(t *testing.T) {
	if got := summaryMenuLabel(traySummary{TodayTurns: 8, TodaySessions: 3, TodayTokens: 950_000}); got != "今日：8 轮 · 3 会话 · 950k tokens" {
		t.Errorf("active summary = %q", got)
	}
	if got := summaryMenuLabel(traySummary{TotalSessions: 12}); got != "今日暂无新对话 · 共 12 个会话" {
		t.Errorf("idle summary = %q", got)
	}
	if got := summaryMenuLabel(traySummary{}); got != "查看统计" {
		t.Errorf("empty summary = %q", got)
	}
}

func TestFormatCompactTokens(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{0, "0"},
		{980, "980"},
		{1000, "1k"},
		{12300, "12k"},
		{4_100_000, "4.1M"},
		{66_000_000, "66M"},
		{1_500_000_000, "1.5B"},
	} {
		if got := formatCompactTokens(tc.n); got != tc.want {
			t.Errorf("formatCompactTokens(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("短标题", 10); got != "短标题" {
		t.Errorf("short = %q", got)
	}
	if got := truncateRunes("这是一个超过限制长度的会话标题", 6); got != "这是一个超…" {
		t.Errorf("long = %q", got)
	}
}

func TestRecentSubtitle(t *testing.T) {
	if got := recentSubtitle(trayRecent{Agent: "claude", Host: "local", Workspace: `/Users/ada/carben`}); got != "claude · carben" {
		t.Errorf("local = %q", got)
	}
	if got := recentSubtitle(trayRecent{Agent: "codex", Host: "devbox", Workspace: `C:\Users\dev\myproj\`}); got != "codex · devbox · myproj" {
		t.Errorf("remote = %q", got)
	}
}

func TestDesktopUIStateRoundTrip(t *testing.T) {
	lib := NewLibrary()
	d := NewDesktop(lib, nil)
	if got := d.UIState(); got != "" {
		t.Fatalf("initial UIState = %q, want empty", got)
	}
	want := `{"page":"sessions","query":"sqlite","selected":{"id":42,"seq":null}}`
	d.SaveUIState(want)
	if got := d.UIState(); got != want {
		t.Fatalf("UIState = %q, want %q", got, want)
	}
	// Oversized payload is ignored without wiping the last valid snapshot.
	d.SaveUIState(strings.Repeat("x", 70<<10))
	if got := d.UIState(); got != want {
		t.Fatalf("UIState after oversize = %q, want %q", got, want)
	}
}

func TestTrayLanguage(t *testing.T) {
	if got := formatToolTip(traySummary{English: true, Indexing: true, IndexDone: 2, IndexTotal: 5}); got != "Carben · Indexing 2/5" {
		t.Fatalf("English tooltip: %q", got)
	}
	if err := new(Desktop).SetLanguage("invalid"); err == nil {
		t.Fatal("accepted unsupported language")
	}
}
