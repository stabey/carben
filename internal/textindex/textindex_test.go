package textindex

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestTerms(t *testing.T) {
	cases := map[string]string{
		"建立索引":              " 建立 立索 索引 引 ",
		"run 测试 now":        "run  测试 试  now",
		"a中b":               "a 中 b",
		"plain_text.go":     "plain_text.go plain text",
		"SyncEngine":        "SyncEngine Sync Engine",
		"HideWindowButtons": "HideWindowButtons Hide Window Buttons",
		"HTMLParser":        "HTMLParser HTML Parser",
		"simple log line":   "simple log line",
	}
	for in, want := range cases {
		if got := Terms(in); got != want {
			t.Errorf("Terms(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestQuery(t *testing.T) {
	cases := map[string]string{
		"索引":            `"索引"`,
		"侧边栏":           `"侧边 边栏"`,
		"建立索引":          `("建立" AND "索引")`,
		"中":             `"中"*`,
		"sync":          `"sync"*`,
		"omp 恢复":        `"omp"* "恢复"`,
		`say "hi"`:      `"say"* """hi"""*`,
		"--- ...":       ``,
		"error 索引 auth": `"error"* "索引" "auth"*`,
	}
	for in, want := range cases {
		if got := Query(in); got != want {
			t.Errorf("Query(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClauses(t *testing.T) {
	got := Clauses("windows无边框 滚动条")
	want := []string{`"windows"*`, `"无边 边框"`, `"滚动 动条"`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Clauses = %#v, want %#v", got, want)
	}
	// 6-char unspaced Chinese compound produces all 2+ char word splits.
	c := Clauses("侧边栏滚动条")
	if len(c) != 1 || !strings.Contains(c[0], `("侧边 边栏" AND "滚动 动条")`) {
		t.Fatalf("compound clause = %#v", c)
	}
}

func TestSnippet(t *testing.T) {
	text := "前面有很多很多的文字，然后这里提到了同步插件 TideSync 的设计，后面还有内容"
	s, r := Snippet(text, Needles("tidesync 同步"), 20)
	if len(r) == 0 {
		t.Fatalf("no ranges in %q", s)
	}
	for _, x := range r {
		got := string([]rune(s)[x.Start:x.End]) // all BMP here, so UTF-16 == runes
		if got != "同步" && got != "TideSync" {
			t.Errorf("range %v covers %q", x, got)
		}
	}
}

func TestSnippetCompoundCJK(t *testing.T) {
	text := "侧边栏都有很多滚动条需要去掉"
	s, rs := Snippet(text, Needles("侧边栏滚动条"), 140)
	if len(rs) != 2 {
		t.Fatalf("%q: got ranges %v", s, rs)
	}
	if got := string([]rune(s)[rs[0].Start:rs[0].End]); got != "侧边栏" {
		t.Errorf("first highlight = %q, want 侧边栏", got)
	}
	if got := string([]rune(s)[rs[1].Start:rs[1].End]); got != "滚动条" {
		t.Errorf("second highlight = %q, want 滚动条", got)
	}
}

func BenchmarkSnippet(b *testing.B) {
	for _, size := range []int{30, 6400} {
		text := strings.Repeat("构建任务 build succeeded in 0.43s.\n", size)
		needles := Needles("构建")
		b.Run(fmt.Sprint(len(text)), func(b *testing.B) {
			for b.Loop() {
				Snippet(text, needles, 140)
			}
		})
	}
}

func TestSnippetOverlaps(t *testing.T) {
	s, rs := Snippet("🙂  同步插件\n 同步", Needles("同步插件 同步"), 140)
	if s != "🙂 同步插件 同步" || len(rs) != 2 || rs[0] != (Range{3, 7}) || rs[1] != (Range{8, 10}) {
		t.Fatalf("%q: %v", s, rs)
	}
}

func TestSnippetLong(t *testing.T) {
	for _, tt := range []struct{ text, want string }{
		{"match " + strings.Repeat(" x", 20000), "match x x…"},
		{strings.Repeat("x ", 20000) + " match", "…x x match"},
		{"abcdefg " + strings.Repeat("x", 20000), "abcdefg x…"},
		{strings.Repeat("x ", 20000), "x x x x x…"},
	} {
		got, _ := Snippet(tt.text, Needles("match abcdefg ef"), 9)
		if got != tt.want {
			t.Errorf("%q, want %q", got, tt.want)
		}
	}
}

func BenchmarkTerms(b *testing.B) {
	for kind, s := range map[string]string{"ASCII": "[info] building ./src/lib/worker.go\n", "Mixed": "优化数据库检索性能，update store\n"} {
		text := strings.Repeat(s, 100)
		b.Run(kind, func(b *testing.B) {
			for b.Loop() {
				Terms(text)
			}
		})
	}
}
