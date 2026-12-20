// Package textindex prepares text for SQLite FTS5 with the unicode61
// tokenizer so that Chinese, Japanese and Korean can be searched by words of
// one or more characters, compound code identifiers match their sub-words,
// and builds multi-clause queries and snippets to match.
//
// unicode61 treats a run of CJK characters as one token, so a search for a
// word inside a sentence would never match. Terms breaks every such run into
// overlapping pairs of characters plus its trailing character
// ("建立索引" → "建立 立索 索引 引"), and emits split sub-words for
// snake_case and camelCase identifiers.
package textindex

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxClauses bounds how many independent clauses Clauses returns for a single
// search query.
const MaxClauses = 8

// IsCJK reports whether r is written without spaces between words.
func IsCJK(r rune) bool {
	return r >= utf8.RuneSelf && unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// Terms returns text rewritten for the index: CJK runs become their pairs of
// characters plus the trailing character, separated by spaces; compound
// non-CJK identifiers (snake_case, camelCase) also append their sub-words.
func Terms(text string) string {
	var b strings.Builder
	var extra strings.Builder
	start := 0
	var prev rune
	endRun := func() {
		b.WriteByte(' ')
		b.WriteRune(prev)
		b.WriteByte(' ')
		prev = 0
	}
	for i, r := range text {
		if !IsCJK(r) {
			if prev != 0 {
				endRun()
				start = i
			}
			continue
		}
		if prev == 0 {
			if b.Len() == 0 {
				b.Grow(len(text) + len(text)/2)
			}
			span := text[start:i]
			b.WriteString(span)
			appendSubwords(&extra, span)
		} else {
			b.WriteByte(' ')
			b.WriteRune(prev)
			b.WriteRune(r)
		}
		prev = r
	}
	if prev != 0 {
		endRun()
	} else {
		span := text[start:]
		appendSubwords(&extra, span)
		if b.Len() == 0 {
			if extra.Len() == 0 {
				return text
			}
			return text + extra.String()
		}
		b.WriteString(span)
	}
	if extra.Len() > 0 {
		b.WriteString(extra.String())
	}
	return b.String()
}

// appendSubwords scans a non-CJK span for snake_case or camelCase identifiers
// and writes their constituent sub-words to dst so searching inner words
// (e.g. "engine" in SyncEngine, "tokens" in cache_read_tokens) recalls them.
func appendSubwords(dst *strings.Builder, span string) {
	i := 0
	for i < len(span) {
		r, size := utf8.DecodeRuneInString(span[i:])
		if !isIdentChar(r) {
			i += size
			continue
		}
		start := i
		hasSep := r == '_'
		upperRun := 0
		if unicode.IsUpper(r) {
			upperRun = 1
		}
		hasCamel := false
		i += size
		for i < len(span) {
			r2, sz := utf8.DecodeRuneInString(span[i:])
			if !isIdentChar(r2) {
				break
			}
			if r2 == '_' {
				hasSep = true
			}
			if unicode.IsUpper(r2) {
				if upperRun == 0 {
					hasCamel = true
				}
				upperRun++
			} else {
				if upperRun >= 2 && unicode.IsLower(r2) {
					hasCamel = true
				}
				upperRun = 0
			}
			i += sz
		}
		if !hasSep && !hasCamel {
			continue
		}
		emitIdentParts(dst, span[start:i])
	}
}

func isIdentChar(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func emitIdentParts(dst *strings.Builder, tok string) {
	var parts []string
	for _, seg := range strings.Split(tok, "_") {
		if seg == "" {
			continue
		}
		rs := []rune(seg)
		cut := 0
		for i := 1; i < len(rs); i++ {
			prevU := unicode.IsUpper(rs[i-1])
			curU := unicode.IsUpper(rs[i])
			nextL := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if (!prevU && curU) || (prevU && curU && nextL) {
				parts = append(parts, string(rs[cut:i]))
				cut = i
			}
		}
		parts = append(parts, string(rs[cut:]))
	}
	if len(parts) < 2 {
		return
	}
	for _, p := range parts {
		if len(p) > 0 {
			dst.WriteByte(' ')
			dst.WriteString(p)
		}
	}
}

// segment is one piece of a query: a CJK run or a run of other characters.
type segment struct {
	text string
	cjk  bool
}

// split breaks a query into its words, and each word into CJK and other runs.
func split(query string) []segment {
	var out []segment
	for _, word := range strings.Fields(query) {
		var cur []rune
		cjk := false
		flush := func() {
			if len(cur) > 0 {
				out = append(out, segment{text: string(cur), cjk: cjk})
				cur = cur[:0]
			}
		}
		for _, r := range word {
			c := IsCJK(r)
			if len(cur) > 0 && c != cjk {
				flush()
			}
			cjk = c
			cur = append(cur, r)
		}
		flush()
	}
	return out
}

func cjkPhrase(r []rune) string {
	if len(r) == 1 {
		return quote(string(r)) + "*"
	}
	pairs := make([]string, 0, len(r)-1)
	for j := 0; j+1 < len(r); j++ {
		pairs = append(pairs, string(r[j:j+2]))
	}
	return quote(strings.Join(pairs, " "))
}

func clauseExpr(s segment) string {
	if s.cjk {
		r := []rune(s.text)
		if len(r) <= 3 {
			return cjkPhrase(r)
		}
		// Unspaced 4+ char CJK compounds (e.g. "添加节点", "侧边栏滚动条")
		// match either contiguously or split at any 2+ char word boundary.
		var alts []string
		if len(r) <= 8 {
			for k := 2; k <= len(r)-2; k++ {
				alts = append(alts, "("+cjkPhrase(r[:k])+" AND "+cjkPhrase(r[k:])+")")
			}
		} else {
			step := max(1, (len(r)-3)/5)
			for k := 2; k <= len(r)-2; k += step {
				alts = append(alts, "("+cjkPhrase(r[:k])+" AND "+cjkPhrase(r[k:])+")")
				if len(alts) == 5 {
					break
				}
			}
		}
		if len(alts) == 1 {
			return alts[0]
		}
		return "(" + strings.Join(alts, " OR ") + ")"
	}
	if !hasWordChar(s.text) {
		return ""
	}
	return quote(s.text) + "*"
}

// Clauses turns what the user typed into independent FTS5 MATCH expressions,
// one per searchable keyword segment (up to MaxClauses).
func Clauses(query string) []string {
	var out []string
	for _, s := range split(query) {
		if expr := clauseExpr(s); expr != "" {
			out = append(out, expr)
		}
	}
	if len(out) > MaxClauses {
		out[MaxClauses-1] = strings.Join(out[MaxClauses-1:], " ")
		out = out[:MaxClauses]
	}
	return out
}

// Query turns what the user typed into a single FTS5 MATCH expression where
// every clause must appear. It returns "" when nothing searchable is left.
func Query(query string) string {
	return strings.Join(Clauses(query), " ")
}

func hasWordChar(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			return true
		}
	}
	return false
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// Needles returns the strings to look for in a message's text to build its
// snippet: the query's segments (plus 2-char bigrams of 4+ char CJK runs so
// split compound matches highlight cleanly), longest first.
func Needles(query string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		low := strings.ToLower(s)
		if low == "" || seen[low] {
			return
		}
		seen[low] = true
		out = append(out, s)
	}
	for _, s := range split(query) {
		if !s.cjk && !hasWordChar(s.text) {
			continue
		}
		add(s.text)
		if s.cjk {
			r := []rune(s.text)
			if len(r) >= 4 {
				for j := 0; j+1 < len(r); j++ {
					add(string(r[j : j+2]))
				}
			}
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && utf8.RuneCountInString(out[j]) > utf8.RuneCountInString(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Range is a highlighted part of a snippet, in UTF-16 code units so that a
// browser can slice the string with it directly.
type Range struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Snippet returns about width characters of text around the first match of
// any needle, with every match in it highlighted. Matching ignores case.
func Snippet(text string, needles []string, width int) (string, []Range) {
	// Normalize only as far as the visible snippet. A later, longer needle
	// can start before the first match we saw, so allow for that lookahead.
	if width <= 0 {
		return "", nil
	}
	var patterns [][]rune
	longest := 0
	for _, n := range needles {
		if n != "" {
			r := []rune(strings.ToLower(n))
			longest = max(longest, len(r))
			patterns = append(patterns, r)
		}
	}
	// When a hit is late, retain one window of context plus any partial
	// needle. Keep the head for FTS matches without a literal highlight.
	keep := width + longest
	var head []rune
	runes := make([]rune, 0, min(len(text), keep*2+2))
	lower := make([]rune, 0, cap(runes))
	first := -1
	space := false
	for _, r := range text {
		if unicode.IsSpace(r) {
			space = len(runes) > 0
			continue
		}
		if first < 0 && len(runes) >= keep*2 {
			if head == nil {
				head = append([]rune(nil), runes[:width]...)
			}
			runes = runes[:copy(runes, runes[len(runes)-keep:])]
			lower = lower[:copy(lower, lower[len(lower)-keep:])]
		}
		if space {
			runes = append(runes, ' ')
			lower = append(lower, ' ')
			space = false
		}
		runes = append(runes, r)
		lower = append(lower, unicode.ToLower(r))
		if first >= 0 && len(runes) > first+max(width, longest) {
			break
		}
		for _, n := range patterns {
			i := len(lower) - len(n)
			if i >= 0 && (first < 0 || i < first) && runesEqual(lower[i:], n) {
				first = i
			}
		}
	}
	if first < 0 && head != nil {
		return string(head) + "…", nil
	}
	start := 0
	if first > width/3 {
		start = first - width/3
	}
	end := min(len(runes), start+width)
	if end-start < width && end == len(runes) {
		start = max(0, end-width)
	}
	prefix, suffix := "", ""
	if start > 0 {
		prefix = "…"
	}
	if end < len(runes) {
		suffix = "…"
	}
	out := prefix + string(runes[start:end]) + suffix
	marked := make([]bool, end-start)
	for i := start; i < end; i++ {
		for _, n := range patterns {
			if i+len(n) <= end && runesEqual(lower[i:i+len(n)], n) {
				for k := i - start; k < i-start+len(n); k++ {
					marked[k] = true
				}
			}
		}
	}
	var ranges []Range
	base := utf16Len([]rune(prefix))
	for i := 0; i < len(marked); {
		if !marked[i] {
			base += utf16Len(runes[start+i : start+i+1])
			i++
			continue
		}
		j := i
		for j < len(marked) && marked[j] {
			j++
		}
		spanLen := utf16Len(runes[start+i : start+j])
		ranges = append(ranges, Range{Start: base, End: base + spanLen})
		base += spanLen
		i = j
	}
	return out, ranges
}

func runesEqual(a, b []rune) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func utf16Len(rs []rune) int {
	n := 0
	for _, r := range rs {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
