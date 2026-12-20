package store

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"fmt"
	"io"
	"sync"

	"github.com/stabey/carben/internal/model"
)

// Message text is stored as TEXT, or deflated as a BLOB when that saves
// enough: message text compresses to about half, and is only inflated when
// a session is read or a search hit is shown.
const (
	compressFrom = 256 // shorter text is stored as it is
	compressGain = 0.9 // deflated must be at most this share of the text
)

var (
	writers = sync.Pool{New: func() any {
		w, _ := flate.NewWriter(nil, flate.DefaultCompression)
		return w
	}}
	readers = sync.Pool{New: func() any { return flate.NewReader(nil) }}
)

// row is a message as it is stored.
type row struct {
	text      any // string, or the deflated text as []byte
	truncated bool
	terms     string
	digest    []byte // shared injected context, hashed before compression
}

// prepare cuts, compresses and splits a message into index terms: the costly
// part of writing it, which can run in parallel ahead of Write.
func prepare(m model.Message) row {
	text, truncated := clip(m.Text, limitFor(m.Role))
	if truncated && m.Kind == model.KindToolCall {
		text, truncated = clipJSON(m.Text, MaxToolText)
	}
	r := row{text: pack(text), truncated: truncated, terms: indexTerms(m, text)}
	if m.Role == model.RoleContext && len(text) >= compressFrom {
		sum := sha256.Sum256([]byte(text))
		r.digest = sum[:]
	}
	return r
}

// pack returns text deflated when that is worth it, else text itself.
func pack(text string) any {
	if len(text) < compressFrom {
		return text
	}
	var b bytes.Buffer
	w := writers.Get().(*flate.Writer)
	defer writers.Put(w)
	w.Reset(&b)
	if _, err := io.WriteString(w, text); err != nil || w.Close() != nil {
		return text
	}
	if float64(b.Len()) > compressGain*float64(len(text)) {
		return text
	}
	return b.Bytes()
}

// unpack returns the text of a stored message, as scanned from its column.
func unpack(v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		return x, nil
	case []byte:
		r := readers.Get().(io.ReadCloser)
		defer readers.Put(r)
		if err := r.(flate.Resetter).Reset(bytes.NewReader(x), nil); err != nil {
			return "", err
		}
		var b bytes.Buffer
		b.Grow(3 * len(x))
		if _, err := b.ReadFrom(r); err != nil {
			return "", fmt.Errorf("inflate message: %w", err)
		}
		return b.String(), nil
	}
	return "", fmt.Errorf("message text of type %T", v)
}

// packBytes deflates raw when that saves enough, prefixed with a 1-byte flag
// (0 = raw, 1 = deflate) so blobs decode unambiguously.
func packBytes(raw []byte) []byte {
	if len(raw) == 0 {
		return nil
	}
	if len(raw) >= compressFrom {
		var b bytes.Buffer
		b.WriteByte(1)
		w := writers.Get().(*flate.Writer)
		defer writers.Put(w)
		w.Reset(&b)
		if _, err := w.Write(raw); err == nil && w.Close() == nil && float64(b.Len()-1) <= compressGain*float64(len(raw)) {
			return b.Bytes()
		}
	}
	out := make([]byte, 1+len(raw))
	out[0] = 0
	copy(out[1:], raw)
	return out
}

// unpackBytes reverses packBytes.
func unpackBytes(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	switch data[0] {
	case 0:
		return data[1:], nil
	case 1:
		r := readers.Get().(io.ReadCloser)
		defer readers.Put(r)
		if err := r.(flate.Resetter).Reset(bytes.NewReader(data[1:]), nil); err != nil {
			return nil, err
		}
		var b bytes.Buffer
		b.Grow(3 * len(data))
		if _, err := b.ReadFrom(r); err != nil {
			return nil, fmt.Errorf("inflate blob: %w", err)
		}
		return b.Bytes(), nil
	default:
		return nil, fmt.Errorf("unknown blob flag %d", data[0])
	}
}

// Prepare does the costly part of writing the file's sessions, so that it
// can run in parallel; Write does it for results that were not prepared.
func (r *FileResult) Prepare() {
	if r.rows != nil {
		return
	}
	r.rows = make([][]row, len(r.Sessions))
	for i, sess := range r.Sessions {
		r.rows[i] = make([]row, len(sess.Messages))
		for j, m := range sess.Messages {
			r.rows[i][j] = prepare(m)
		}
	}
	r.prepareMeta()
}
