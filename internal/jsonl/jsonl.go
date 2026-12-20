// Package jsonl reads JSON Lines files whose lines can be very large.
package jsonl

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"
)

// MaxLine is the longest line handed over whole. Longer lines (snapshots of
// whole contexts in some agents) are passed with only their first HeadBytes,
// enough to read the record's type.
const (
	MaxLine   = 8 << 20
	HeadBytes = 4 << 10
	bufSize   = 128 << 10
)

var readerPool = sync.Pool{
	New: func() any { return bufio.NewReaderSize(nil, bufSize) },
}

// Each calls fn for every non-empty line. oversize reports a line longer
// than MaxLine, of which line holds only the first HeadBytes.
func Each(r io.Reader, fn func(line []byte, oversize bool) error) error {
	_, err := each(r, false, true, fn)
	return err
}

// EachComplete calls fn for every complete non-empty line and returns the
// exact number of raw bytes consumed from r. A trailing line without '\n' at
// EOF is skipped (leaving consumed at the end of the previous '\n') unless
// allowValidEOF is true and the trimmed bytes are empty or valid JSON.
func EachComplete(r io.Reader, allowValidEOF bool, fn func(line []byte, oversize bool) error) (int64, error) {
	return each(r, true, allowValidEOF, fn)
}

func each(r io.Reader, requireCompleteEOF, allowValidEOF bool, fn func(line []byte, oversize bool) error) (int64, error) {
	br := readerPool.Get().(*bufio.Reader)
	br.Reset(r)
	defer func() {
		br.Reset(nil)
		readerPool.Put(br)
	}()
	var buf []byte
	var consumed int64
	for {
		buf = buf[:0]
		oversize := false
		var rawLen int64
		for {
			chunk, err := br.ReadSlice('\n')
			rawLen += int64(len(chunk))
			if !oversize {
				if len(buf)+len(chunk) > MaxLine {
					oversize = true
					if len(buf) < HeadBytes {
						buf = append(buf, chunk[:min(len(chunk), HeadBytes-len(buf))]...)
					} else if len(buf) > HeadBytes {
						buf = buf[:HeadBytes]
					}
				} else {
					buf = append(buf, chunk...)
				}
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return consumed, err
			}
			eof := errors.Is(err, io.EOF)
			if eof && rawLen == 0 {
				return consumed, nil
			}
			line := bytes.TrimSpace(buf)
			if eof && requireCompleteEOF {
				if !allowValidEOF {
					return consumed, nil
				}
				if len(line) == 0 {
					return consumed + rawLen, nil
				}
				if oversize || !json.Valid(line) {
					return consumed, nil
				}
			}
			if len(line) > 0 {
				if ferr := fn(line, oversize); ferr != nil {
					return consumed, ferr
				}
			}
			consumed += rawLen
			if eof {
				return consumed, nil
			}
			break
		}
	}
}

// Type returns the string value of the top-level "type" key, which agents put
// first, so it can be read from the head of an oversize line.
func Type(line []byte) string {
	var env struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &env) == nil {
		return env.Type
	}
	// A truncated head is not valid JSON: find "type":"..." by hand.
	i := bytes.Index(line, []byte(`"type":"`))
	if i < 0 {
		return ""
	}
	rest := line[i+len(`"type":"`):]
	j := bytes.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return string(rest[:j])
}

// Time parses an RFC 3339 timestamp, a Unix time in milliseconds or seconds,
// and returns the zero time for anything else.
func Time(raw json.RawMessage) time.Time {
	if len(raw) == 0 {
		return time.Time{}
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return time.Time{}
		}
		return t
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil && n > 0 {
		if n > 1e12 {
			return time.UnixMilli(int64(n))
		}
		return time.Unix(int64(n), 0)
	}
	return time.Time{}
}

// Str returns a JSON string's value, or "" for anything else.
func Str(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// Int returns a JSON number's integer value, or 0.
func Int(raw json.RawMessage) int64 {
	var n float64
	if json.Unmarshal(raw, &n) != nil {
		return 0
	}
	return int64(n)
}

// Object decodes a JSON object into its raw members, or nil.
func Object(raw json.RawMessage) map[string]json.RawMessage {
	var o map[string]json.RawMessage
	if json.Unmarshal(raw, &o) != nil {
		return nil
	}
	return o
}

// Array decodes a JSON array into its raw elements, or nil.
func Array(raw json.RawMessage) []json.RawMessage {
	var a []json.RawMessage
	if json.Unmarshal(raw, &a) != nil {
		return nil
	}
	return a
}

// Compact returns raw JSON as compact text, for tool arguments.
func Compact(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw)
	}
	return b.String()
}
