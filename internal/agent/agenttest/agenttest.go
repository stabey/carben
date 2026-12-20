// Package agenttest holds checks shared by the parsers' tests.
package agenttest

import (
	"bytes"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/model"
)

// CheckCalls fails t unless every tool call has an id and every tool result
// names a call that came before it.
func CheckCalls(t testing.TB, ms []model.Message) {
	t.Helper()
	calls := map[string]bool{}
	results := 0
	for _, m := range ms {
		if m.Role != model.RoleTool {
			continue
		}
		switch m.Kind {
		case model.KindToolCall:
			if m.CallID == "" {
				t.Errorf("tool call %s has no id", m.ToolName)
			}
			calls[m.CallID] = true
		default:
			results++
			if !calls[m.CallID] {
				t.Errorf("tool result %q follows no call with that id", m.CallID)
			}
		}
	}
	if results == 0 {
		t.Error("no tool results to check")
	}
}

// CheckUsage fails t unless the session's tokens by the hour add up to its
// totals, each hour starting on the hour.
func CheckUsage(t testing.TB, s model.Session) {
	t.Helper()
	var sum model.Usage
	for _, h := range s.Usage {
		if !h.Hour.Equal(h.Hour.Truncate(time.Hour)) || h.Hour.Location() != time.UTC {
			t.Errorf("usage hour %v", h.Hour)
		}
		sum.Add(h.Usage)
	}
	if in := sum.Input + sum.CacheRead + sum.CacheWrite; in != s.TokensIn || sum.Output != s.TokensOut {
		t.Errorf("usage by the hour adds up to %d/%d, totals are %d/%d", in, sum.Output, s.TokensIn, s.TokensOut)
	}
}

// CheckTailEquivalence verifies that feeding f's file byte-by-byte / line-by-line
// through tp.ParseDelta produces the exact same session metadata, messages, and
// hourly usage totals as a single full Parse.
func CheckTailEquivalence(t testing.TB, tp agent.TailParser, f agent.File) {
	t.Helper()
	raw, err := os.ReadFile(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	fullList, err := tp.Parse(f, bytes.NewReader(raw))
	if err != nil || len(fullList) != 1 {
		t.Fatalf("full Parse: %d sessions, %v", len(fullList), err)
	}
	full := fullList[0]

	// Collect split points: mid-line + every '\n' + EOF.
	var splits []int
	for i, b := range raw {
		if b == '\n' {
			if i > 10 && (len(splits) == 0 || i-5 > splits[len(splits)-1]) {
				splits = append(splits, i-5) // mid-line partial write
			}
			splits = append(splits, i+1)
		}
	}
	if len(splits) == 0 || splits[len(splits)-1] != len(raw) {
		splits = append(splits, len(raw))
	}

	var (
		offset int64
		state  []byte
		latest model.Session
		msgs   []model.Message
		usage  []model.HourUsage
	)
	mergeUsage := func(dst *[]model.HourUsage, add []model.HourUsage) {
		for _, u := range add {
			if n := len(*dst); n > 0 && (*dst)[n-1].Hour.Equal(u.Hour) && (*dst)[n-1].Model == u.Model && (*dst)[n-1].Tier == u.Tier {
				(*dst)[n-1].Add(u.Usage)
			} else {
				*dst = append(*dst, u)
			}
		}
	}

	for idx, end := range splits {
		allowEOF := idx == len(splits)-1
		chunk := raw[offset:end]
		delta, nextState, consumed, ok, err := tp.ParseDelta(f, bytes.NewReader(chunk), offset, state, allowEOF)
		if err != nil {
			t.Fatalf("ParseDelta at offset %d..%d: %v", offset, end, err)
		}
		if !ok {
			// Fallback to full parse up to end, as the indexer does.
			delta, nextState, consumed, ok, err = tp.ParseDelta(f, bytes.NewReader(raw[:end]), 0, nil, allowEOF)
			if err != nil || !ok {
				t.Fatalf("fallback ParseDelta 0..%d: ok=%v err=%v", end, ok, err)
			}
			offset = consumed
			state = nextState
			latest = delta
			msgs = append([]model.Message(nil), delta.Messages...)
			usage = append([]model.HourUsage(nil), delta.Usage...)
			continue
		}
		if consumed == 0 && offset > 0 {
			continue
		}
		offset += consumed
		state = nextState
		latest = delta
		msgs = append(msgs, delta.Messages...)
		mergeUsage(&usage, delta.Usage)
	}

	if offset != int64(len(raw)) {
		t.Fatalf("final offset = %d, want %d", offset, len(raw))
	}
	if latest.NativeID != full.NativeID || latest.Title != full.Title || latest.Workspace != full.Workspace ||
		latest.Model != full.Model || latest.Tier != full.Tier ||
		latest.TokensIn != full.TokensIn || latest.TokensOut != full.TokensOut ||
		latest.ParentID != full.ParentID || latest.Subagent != full.Subagent {
		t.Errorf("metadata mismatch:\n got %+v\nwant %+v", latest, full)
	}
	if latest.StartedAt.UnixMilli() != full.StartedAt.UnixMilli() || latest.UpdatedAt.UnixMilli() != full.UpdatedAt.UnixMilli() {
		t.Errorf("times mismatch: got %v..%v, want %v..%v", latest.StartedAt, latest.UpdatedAt, full.StartedAt, full.UpdatedAt)
	}
	if !reflect.DeepEqual(msgs, full.Messages) {
		t.Errorf("messages mismatch: got %d, want %d", len(msgs), len(full.Messages))
	}
	// Compare aggregated hourly usage per (hour, model, tier).
	type ukey struct {
		h int64
		m string
		t string
	}
	sumMap := func(us []model.HourUsage) map[ukey]model.Usage {
		m := map[ukey]model.Usage{}
		for _, u := range us {
			k := ukey{u.Hour.Unix(), u.Model, u.Tier}
			cur := m[k]
			cur.Add(u.Usage)
			m[k] = cur
		}
		return m
	}
	if !reflect.DeepEqual(sumMap(usage), sumMap(full.Usage)) {
		t.Errorf("usage mismatch:\n got %+v\nwant %+v", sumMap(usage), sumMap(full.Usage))
	}
}
