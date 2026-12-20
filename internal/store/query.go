package store

import (
	"database/sql"
	"errors"
	"math/bits"
	"sort"
	"strings"

	"github.com/stabey/carben/internal/textindex"
)

// Session is a session as lists show it.
type Session struct {
	ID           int64   `json:"id"`
	UID          string  `json:"uid"`
	Host         string  `json:"host"`
	Agent        string  `json:"agent"`
	NativeID     string  `json:"nativeId"`
	Title        string  `json:"title"`
	Workspace    string  `json:"workspace"`
	StartedAt    int64   `json:"startedAt"` // Unix milliseconds, 0 when unknown
	UpdatedAt    int64   `json:"updatedAt"`
	MessageCount int     `json:"messageCount"`
	UserTurns    int     `json:"userTurns"`
	ToolCalls    int     `json:"toolCalls"`
	Model        string  `json:"model"`
	TokensIn     int64   `json:"tokensIn"`
	TokensOut    int64   `json:"tokensOut"`
	Cost         float64 `json:"cost"`
	ParentID     string  `json:"parentId"`
	Subagent     string  `json:"subagent"` // the role of a session an agent started itself
}

const sessionCols = `s.id, s.uid, s.host, s.agent, s.native_id, s.title, s.workspace, s.started_at, s.updated_at,
	s.message_count, s.user_turns, s.tool_calls, s.model, s.tokens_in, s.tokens_out, s.parent_id, s.subagent`

func scanSession(sc interface{ Scan(...any) error }, extra ...any) (Session, error) {
	var x Session
	cols := []any{&x.ID, &x.UID, &x.Host, &x.Agent, &x.NativeID, &x.Title, &x.Workspace, &x.StartedAt, &x.UpdatedAt,
		&x.MessageCount, &x.UserTurns, &x.ToolCalls, &x.Model, &x.TokensIn, &x.TokensOut, &x.ParentID, &x.Subagent}
	err := sc.Scan(append(cols, extra...)...)
	return x, err
}

// Filter narrows lists and searches. Empty fields do not filter.
type Filter struct {
	Agents         []string `json:"agents"`
	Hosts          []string `json:"hosts"`
	Models         []string `json:"models"`                   // sessions that used any of these models
	Workspace      string   `json:"workspace"`                // the directory or any directory under it
	ExactWorkspace bool     `json:"exactWorkspace,omitempty"` // project stats: match this directory only, including the empty one
	Since          int64    `json:"since"`                    // Unix milliseconds: active at or after it
	Until          int64    `json:"until"`                    // active before it
	Subagents      bool     `json:"subagents"`                // include sessions agents started themselves
}

func (f Filter) where() (string, []any) {
	var conds []string
	var args []any
	in := func(col string, vals []string) {
		if len(vals) == 0 {
			return
		}
		conds = append(conds, col+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(vals)), ",")+")")
		for _, v := range vals {
			args = append(args, v)
		}
	}
	in("s.agent", f.Agents)
	in("s.host", f.Hosts)
	project := f.ExactWorkspace || f.Workspace != ""
	if len(f.Models) > 0 && !project {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(f.Models)), ",")
		conds = append(conds, `(s.model IN (`+ph+`) OR EXISTS (SELECT 1 FROM activity a WHERE a.session_id = s.id AND a.model IN (`+ph+`)))`)
		for _, m := range f.Models {
			args = append(args, m)
		}
		for _, m := range f.Models {
			args = append(args, m)
		}
	}
	if project {
		clause, values := workspaceClause(f.Workspace, f.ExactWorkspace)
		conds = append(conds, clause)
		args = append(args, values...)
		// Match the model and time on the same activity row as project stats.
		cond := "EXISTS (SELECT 1 FROM activity a WHERE a.session_id = s.id"
		appendInClause(&cond, &args, "a.model", f.Models)
		appendStatsRange(&cond, &args, "a.hour", f.Since, f.Until)
		conds = append(conds, cond+")")
	}
	// Active in the window, by the hour: a session that ran for three days
	// is found on each of them.
	if !project && (f.Since > 0 || f.Until > 0) {
		cond := "EXISTS (SELECT 1 FROM activity a WHERE a.session_id = s.id"
		if f.Since > 0 {
			cond += " AND a.hour > ?"
			args = append(args, f.Since/1000-3600)
		}
		if f.Until > 0 {
			cond += " AND a.hour < ?"
			args = append(args, f.Until/1000)
		}
		conds = append(conds, cond+")")
	}
	if !f.Subagents {
		conds = append(conds, "s.subagent = ''")
	}
	if len(conds) == 0 {
		return "1", nil
	}
	return strings.Join(conds, " AND "), args
}

// Project filters in the session list, summary and charts share path semantics.
func workspaceClause(path string, exact bool) (string, []any) {
	ws := cleanWorkspace(path)
	if exact {
		return "s.workspace = ?", []any{ws}
	}
	if ws == "/" {
		return `s.workspace LIKE '/%'`, nil
	}
	base := escapeLike(strings.TrimRight(ws, `/\`))
	return `(s.workspace = ? OR s.workspace LIKE ? ESCAPE '\' OR s.workspace LIKE ? ESCAPE '\')`, []any{ws, base + "/%", base + `\\%`}
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ListSessions returns sessions, most recently active first, and how many
// match the filter in all.
func (s *Store) ListSessions(f Filter, offset, limit int) ([]Session, int, error) {
	where, args := f.where()
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions s WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT `+sessionCols+` FROM sessions s WHERE `+where+
		` ORDER BY s.updated_at DESC, s.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		x, err := scanSession(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, x)
	}
	return out, total, rows.Err()
}

// Session returns one session, including its estimated USD API cost.
func (s *Store) Session(id int64) (Session, error) {
	x, err := scanSession(s.db.QueryRow(`SELECT `+sessionCols+` FROM sessions s WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	if err != nil {
		return x, err
	}
	book := s.pricingBook()
	rows, err := s.db.Query(`SELECT hour, model, tier, input, cache_read, cache_write, output FROM activity WHERE session_id = ?`, id)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var hour, in, cr, cw, out int64
			var mdl, tier string
			if rows.Scan(&hour, &mdl, &tier, &in, &cr, &cw, &out) == nil {
				if r, ok := book.Lookup(mdl, tier, hour); ok {
					c, _ := r.Cost(in, cr, cw, out)
					x.Cost += c
				}
			}
		}
	}
	return x, nil
}

// DistinctModels returns every distinct non-empty model name recorded in activity.
func (s *Store) DistinctModels() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT model FROM activity WHERE model != '' ORDER BY model`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Message is one block of a session as the reader shows it.
type Message struct {
	ID        int64  `json:"id"`
	Seq       int    `json:"seq"`
	Role      string `json:"role"`
	Kind      string `json:"kind"`
	ToolName  string `json:"toolName"`
	CallID    string `json:"callId"`
	Text      string `json:"text"`
	Time      int64  `json:"time"`
	Truncated bool   `json:"truncated"`
}

// Messages returns a session's messages from seq from on, at most limit.
func (s *Store) Messages(sessionID int64, from, limit int) ([]Message, error) {
	rows, err := s.db.Query(`SELECT id, seq, role, kind, tool_name, call_id,
		CASE WHEN context_id IS NULL THEN text ELSE (SELECT body FROM contexts WHERE id = messages.context_id) END, ts, truncated FROM messages
		WHERE session_id = ? AND seq >= ? ORDER BY seq LIMIT ?`, sessionID, from, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var text any
		if err := rows.Scan(&m.ID, &m.Seq, &m.Role, &m.Kind, &m.ToolName, &m.CallID, &text, &m.Time, &m.Truncated); err != nil {
			return nil, err
		}
		if m.Text, err = unpack(text); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// FindMessages returns matching message positions in reading order. Scan just
// this session so punctuation, partial words and single characters work even
// in compressed messages. The reader fetches bodies only around the chosen hit.
func (s *Store) FindMessages(sessionID int64, query string, includeContext bool) ([]int, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	hits := []int{}
	if query == "" {
		return hits, nil
	}
	rows, err := s.db.Query(`SELECT m.seq, m.tool_name, COALESCE(c.body, m.text)
		FROM messages m LEFT JOIN contexts c ON c.id = m.context_id
		WHERE m.session_id = ? AND m.kind != 'image'
		AND (? OR m.role != 'context' OR m.kind IN ('summary', 'error'))
		ORDER BY m.seq`, sessionID, includeContext)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var tool string
		var raw any
		if err := rows.Scan(&seq, &tool, &raw); err != nil {
			return nil, err
		}
		text, err := unpack(raw)
		if err != nil {
			return nil, err
		}
		if strings.Contains(strings.ToLower(text), query) || strings.Contains(strings.ToLower(tool), query) {
			hits = append(hits, seq)
		}
	}
	return hits, rows.Err()
}

// Hit is a message that matches a search.
type Hit struct {
	MessageID int64             `json:"messageId"`
	Seq       int               `json:"seq"`
	Role      string            `json:"role"`
	Kind      string            `json:"kind"`
	ToolName  string            `json:"toolName"`
	Time      int64             `json:"time"`
	Snippet   string            `json:"snippet"`
	Ranges    []textindex.Range `json:"ranges"`
}

// SessionHits is a session with its best matching messages.
type SessionHits struct {
	Session Session `json:"session"`
	Count   int     `json:"count"` // matching messages in the session
	Hits    []Hit   `json:"hits"`
}

// SearchResult is the answer to a search.
type SearchResult struct {
	Sessions []SessionHits `json:"sessions"`
	Messages int           `json:"messages"` // matching messages in all, up to MaxMatches
	Capped   bool          `json:"capped"`   // more messages match than were counted
}

// Search limits.
const (
	MaxMatches     = 5000
	HitsPerSession = 3
	SnippetWidth   = 140
)

// Search finds the sessions matching the query across session metadata
// (title, workspace, agent, host, model) and messages, most recently active
// first, with up to HitsPerSession snippets each. Multiple keywords match at
// the session level; when 3 or more keywords have no full match, sessions
// matching all but one keyword are returned instead.
func (s *Store) Search(query string, f Filter, limit int) (SearchResult, error) {
	var res SearchResult
	clauses := textindex.Clauses(query)
	if len(clauses) == 0 || limit <= 0 {
		return res, nil
	}
	where, filterArgs := f.where()
	// Hold one WAL snapshot from candidate selection through snippet reads.
	tx, err := s.db.Begin()
	if err != nil {
		return res, err
	}
	defer tx.Rollback()

	type candMsg struct {
		id       int64
		seq      int
		roleRank int
		mask     uint64
	}
	type candSess struct {
		id        int64
		updatedAt int64
		mask      uint64
		msgCount  int
		top       []candMsg
		msgs      map[int64]*candMsg
	}

	singleClause := len(clauses) == 1
	sessions := map[int64]*candSess{}
	getSess := func(sid, updatedAt int64) *candSess {
		cs := sessions[sid]
		if cs == nil {
			cs = &candSess{id: sid, updatedAt: updatedAt}
			if !singleClause {
				cs.msgs = map[int64]*candMsg{}
			}
			sessions[sid] = cs
		}
		return cs
	}

	singleCapped := false
	singleMsgCount := 0

	for c, expr := range clauses {
		bit := uint64(1) << c

		// 1. Session metadata hits (title, workspace, agent, host, model).
		mArgs := append([]any{expr}, filterArgs...)
		srows, err := tx.Query(`SELECT s.id, s.updated_at FROM sessions_fts
			JOIN sessions s ON s.id = sessions_fts.rowid
			WHERE sessions_fts MATCH ? AND `+where, mArgs...)
		if err != nil {
			return res, err
		}
		for srows.Next() {
			var sid, updatedAt int64
			if err := srows.Scan(&sid, &updatedAt); err != nil {
				srows.Close()
				return res, err
			}
			getSess(sid, updatedAt).mask |= bit
		}
		srows.Close()
		if err := srows.Err(); err != nil {
			return res, err
		}

		// 2. Message hits.
		q := `SELECT m.session_id, s.updated_at, m.id,
				CASE m.role WHEN 'user' THEN 0 WHEN 'assistant' THEN 1 WHEN 'thinking' THEN 2 ELSE 3 END,
				m.seq
			FROM messages_fts
			JOIN messages m ON m.id = messages_fts.rowid
			JOIN sessions s ON s.id = m.session_id
			WHERE messages_fts MATCH ? AND ` + where
		qArgs := append([]any{expr}, filterArgs...)
		if singleClause {
			q += ` ORDER BY s.updated_at DESC, s.id DESC,
				CASE m.role WHEN 'user' THEN 0 WHEN 'assistant' THEN 1 WHEN 'thinking' THEN 2 ELSE 3 END,
				m.seq LIMIT ?`
			qArgs = append(qArgs, MaxMatches+1)
		}
		rows, err := tx.Query(q, qArgs...)
		if err != nil {
			return res, err
		}
		for rows.Next() {
			if singleClause && singleMsgCount == MaxMatches {
				singleCapped = true
				break
			}
			var sid, updatedAt, mid int64
			var roleRank, seq int
			if err := rows.Scan(&sid, &updatedAt, &mid, &roleRank, &seq); err != nil {
				rows.Close()
				return res, err
			}
			if singleClause {
				singleMsgCount++
				cs := getSess(sid, updatedAt)
				cs.mask |= bit
				cs.msgCount++
				// Rows for a single clause already arrive sorted by roleRank, seq.
				if len(cs.top) < HitsPerSession {
					cs.top = append(cs.top, candMsg{id: mid, seq: seq, roleRank: roleRank, mask: bit})
				}
				continue
			}
			cs := getSess(sid, updatedAt)
			cs.mask |= bit
			cm := cs.msgs[mid]
			if cm == nil {
				cm = &candMsg{id: mid, seq: seq, roleRank: roleRank}
				cs.msgs[mid] = cm
				cs.msgCount++
			}
			cm.mask |= bit
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return res, err
		}
	}

	need := len(clauses)
	var matched []*candSess
	collect := func(minClauses int) []*candSess {
		out := make([]*candSess, 0, len(sessions))
		for _, cs := range sessions {
			if bits.OnesCount64(cs.mask) >= minClauses {
				out = append(out, cs)
			}
		}
		return out
	}
	matched = collect(need)
	if len(matched) == 0 && len(clauses) >= 3 {
		matched = collect(len(clauses) - 1)
	}
	if len(matched) == 0 {
		return res, nil
	}

	if singleClause {
		res.Messages = singleMsgCount
		res.Capped = singleCapped
	} else {
		for _, cs := range matched {
			res.Messages += cs.msgCount
			if res.Messages > MaxMatches {
				res.Messages = MaxMatches
				res.Capped = true
				break
			}
		}
	}

	sort.Slice(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if ca, cb := bits.OnesCount64(a.mask), bits.OnesCount64(b.mask); ca != cb {
			return ca > cb
		}
		if a.updatedAt != b.updatedAt {
			return a.updatedAt > b.updatedAt
		}
		return a.id > b.id
	})
	visible := matched[:min(len(matched), limit)]

	// Pick up to HitsPerSession snippets per visible session, covering distinct
	// matched clauses first and prioritizing messages that match more clauses.
	var pickedIDs []any
	pickedBySess := make(map[int64][]int64, len(visible))
	sessIDs := make([]any, len(visible))
	for i, cs := range visible {
		sessIDs[i] = cs.id
		if singleClause {
			if len(cs.top) == 0 {
				continue
			}
			sort.Slice(cs.top, func(a, b int) bool { return cs.top[a].seq < cs.top[b].seq })
			ids := make([]int64, len(cs.top))
			for j, m := range cs.top {
				ids[j] = m.id
				pickedIDs = append(pickedIDs, m.id)
			}
			pickedBySess[cs.id] = ids
			continue
		}
		if len(cs.msgs) == 0 {
			continue
		}
		ms := make([]*candMsg, 0, len(cs.msgs))
		for _, m := range cs.msgs {
			ms = append(ms, m)
		}
		sort.Slice(ms, func(a, b int) bool {
			if ca, cb := bits.OnesCount64(ms[a].mask), bits.OnesCount64(ms[b].mask); ca != cb {
				return ca > cb
			}
			if ms[a].roleRank != ms[b].roleRank {
				return ms[a].roleRank < ms[b].roleRank
			}
			return ms[a].seq < ms[b].seq
		})
		chosen := make([]*candMsg, 0, min(HitsPerSession, len(ms)))
		used := make([]bool, len(ms))
		var covered uint64
		for idx, m := range ms {
			if len(chosen) >= HitsPerSession {
				break
			}
			if (m.mask &^ covered) != 0 {
				chosen = append(chosen, m)
				used[idx] = true
				covered |= m.mask
			}
		}
		for idx, m := range ms {
			if len(chosen) >= HitsPerSession {
				break
			}
			if !used[idx] {
				chosen = append(chosen, m)
			}
		}
		sort.Slice(chosen, func(a, b int) bool { return chosen[a].seq < chosen[b].seq })
		ids := make([]int64, len(chosen))
		for j, m := range chosen {
			ids[j] = m.id
			pickedIDs = append(pickedIDs, m.id)
		}
		pickedBySess[cs.id] = ids
	}

	// Fetch visible session records.
	sessPH := strings.TrimSuffix(strings.Repeat("?,", len(sessIDs)), ",")
	sRows, err := tx.Query(`SELECT `+sessionCols+` FROM sessions s WHERE s.id IN (`+sessPH+`)`, sessIDs...)
	if err != nil {
		return res, err
	}
	sessMap := make(map[int64]Session, len(visible))
	for sRows.Next() {
		x, err := scanSession(sRows)
		if err != nil {
			sRows.Close()
			return res, err
		}
		sessMap[x.ID] = x
	}
	sRows.Close()
	if err := sRows.Err(); err != nil {
		return res, err
	}

	// Fetch picked messages and compute snippets.
	hitMap := make(map[int64]Hit, len(pickedIDs))
	if len(pickedIDs) > 0 {
		msgPH := strings.TrimSuffix(strings.Repeat("?,", len(pickedIDs)), ",")
		mRows, err := tx.Query(`SELECT m.id, m.seq, m.role, m.kind, m.tool_name, m.ts, m.text
			FROM messages m WHERE m.id IN (`+msgPH+`)`, pickedIDs...)
		if err != nil {
			return res, err
		}
		needles := textindex.Needles(query)
		for mRows.Next() {
			var h Hit
			var stored any
			if err := mRows.Scan(&h.MessageID, &h.Seq, &h.Role, &h.Kind, &h.ToolName, &h.Time, &stored); err != nil {
				mRows.Close()
				return res, err
			}
			text, err := unpack(stored)
			if err != nil {
				mRows.Close()
				return res, err
			}
			h.Snippet, h.Ranges = textindex.Snippet(text, needles, SnippetWidth)
			hitMap[h.MessageID] = h
		}
		mRows.Close()
		if err := mRows.Err(); err != nil {
			return res, err
		}
	}

	res.Sessions = make([]SessionHits, 0, len(visible))
	for _, cs := range visible {
		x, ok := sessMap[cs.id]
		if !ok {
			continue
		}
		hits := make([]Hit, 0, len(pickedBySess[cs.id]))
		for _, mid := range pickedBySess[cs.id] {
			if h, ok := hitMap[mid]; ok {
				hits = append(hits, h)
			}
		}
		res.Sessions = append(res.Sessions, SessionHits{
			Session: x,
			Count:   cs.msgCount,
			Hits:    hits,
		})
	}
	return res, nil
}

// Count is a value and how many sessions have it.
type Count struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Facets are the values to filter by.
type Facets struct {
	Agents     []Count `json:"agents"`
	Hosts      []Count `json:"hosts"`
	Models     []Count `json:"models"`
	Workspaces []Count `json:"workspaces"`
	Sessions   int     `json:"sessions"`
	Messages   int     `json:"messages"`
}

// Facets counts sessions by agent, host, model and workspace; sessions agents
// started themselves only when subagents is set.
func (s *Store) Facets(subagents bool) (Facets, error) {
	var f Facets
	var err error
	where := "subagent = ''"
	sWhere := "s.subagent = ''"
	if subagents {
		where = "1"
		sWhere = "1"
	}
	if f.Agents, err = s.counts(`SELECT agent, COUNT(*) FROM sessions WHERE ` + where + ` GROUP BY agent ORDER BY COUNT(*) DESC`); err != nil {
		return f, err
	}
	if f.Hosts, err = s.counts(`SELECT host, COUNT(*) FROM sessions WHERE ` + where + ` GROUP BY host ORDER BY COUNT(*) DESC`); err != nil {
		return f, err
	}
	if f.Models, err = s.counts(`SELECT mdl, COUNT(*) FROM (
		SELECT s.id AS sid, s.model AS mdl FROM sessions s WHERE s.model != '' AND ` + sWhere + `
		UNION
		SELECT a.session_id AS sid, a.model AS mdl FROM activity a JOIN sessions s ON s.id = a.session_id WHERE a.model != '' AND ` + sWhere + `
	) GROUP BY mdl ORDER BY COUNT(*) DESC, mdl`); err != nil {
		return f, err
	}
	if f.Workspaces, err = s.counts(`SELECT workspace, COUNT(*) FROM sessions WHERE workspace != '' AND ` + where + `
		GROUP BY workspace ORDER BY MAX(updated_at) DESC LIMIT 200`); err != nil {
		return f, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE ` + where).Scan(&f.Sessions); err != nil {
		return f, err
	}
	err = s.db.QueryRow(`SELECT COALESCE(SUM(message_count), 0) FROM sessions`).Scan(&f.Messages)
	return f, err
}

func (s *Store) counts(q string) ([]Count, error) {
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Count{}
	for rows.Next() {
		var c Count
		if err := rows.Scan(&c.Value, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SeqOf returns the position of a message in its session.
func (s *Store) SeqOf(messageID int64) (int, error) {
	var seq int
	err := s.db.QueryRow(`SELECT seq FROM messages WHERE id = ?`, messageID).Scan(&seq)
	return seq, err
}
