package jsonl

import (
	"bytes"
	"strings"
	"testing"
)

func TestEachCompleteBytesAndPartialEOF(t *testing.T) {
	line1 := "{\"type\":\"a\"}\n"
	line2 := "   \n"
	line3 := "{\"type\":\"b\"}\n"
	partial := "{\"type\":\"c\""
	validNoNL := "{\"type\":\"c\"}"

	input := line1 + line2 + line3 + partial
	var got []string
	consumed, err := EachComplete(strings.NewReader(input), false, func(line []byte, oversize bool) error {
		if oversize {
			t.Fatal("unexpected oversize")
		}
		got = append(got, string(line))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantConsumed := int64(len(line1) + len(line2) + len(line3))
	if consumed != wantConsumed {
		t.Fatalf("consumed = %d, want %d", consumed, wantConsumed)
	}
	if len(got) != 2 || got[0] != `{"type":"a"}` || got[1] != `{"type":"b"}` {
		t.Fatalf("got = %v", got)
	}

	// Partial invalid JSON is not consumed even when allowValidEOF is true.
	got = nil
	consumed, err = EachComplete(strings.NewReader(input), true, func(line []byte, oversize bool) error {
		got = append(got, string(line))
		return nil
	})
	if err != nil || consumed != wantConsumed || len(got) != 2 {
		t.Fatalf("allowValidEOF invalid: consumed=%d want=%d got=%v err=%v", consumed, wantConsumed, got, err)
	}

	// Valid JSON at EOF without '\n' is skipped when allowValidEOF=false and consumed when allowValidEOF=true.
	fullValidNoNL := line1 + validNoNL
	got = nil
	consumed, err = EachComplete(strings.NewReader(fullValidNoNL), false, func(line []byte, oversize bool) error {
		got = append(got, string(line))
		return nil
	})
	if err != nil || consumed != int64(len(line1)) || len(got) != 1 {
		t.Fatalf("allowValidEOF=false validNoNL: consumed=%d got=%v err=%v", consumed, got, err)
	}

	got = nil
	consumed, err = EachComplete(strings.NewReader(fullValidNoNL), true, func(line []byte, oversize bool) error {
		got = append(got, string(line))
		return nil
	})
	if err != nil || consumed != int64(len(fullValidNoNL)) || len(got) != 2 || got[1] != validNoNL {
		t.Fatalf("allowValidEOF=true validNoNL: consumed=%d want=%d got=%v err=%v", consumed, len(fullValidNoNL), got, err)
	}
}

func TestEachCompleteOversize(t *testing.T) {
	prefix := `{"type":"world_state","blob":"`
	huge := prefix + strings.Repeat("x", MaxLine+5000) + "\"}\n"
	tail := "{\"type\":\"after\"}\n"
	var buf bytes.Buffer
	buf.WriteString(huge)
	buf.WriteString(tail)

	var seenOversize bool
	var types []string
	consumed, err := EachComplete(&buf, false, func(line []byte, oversize bool) error {
		if oversize {
			seenOversize = true
			if len(line) != HeadBytes {
				t.Errorf("oversize len = %d, want %d", len(line), HeadBytes)
			}
		}
		types = append(types, Type(line))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !seenOversize {
		t.Fatal("expected oversize line")
	}
	wantConsumed := int64(len(huge) + len(tail))
	if consumed != wantConsumed {
		t.Fatalf("consumed = %d, want %d", consumed, wantConsumed)
	}
	if len(types) != 2 || types[0] != "world_state" || types[1] != "after" {
		t.Fatalf("types = %v", types)
	}
}
