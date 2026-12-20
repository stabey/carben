package store

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/stabey/carben/internal/model"
	"github.com/stabey/carben/internal/pricing"
)

// hourRow is a session's activity in one hour with one model and service tier.
type hourRow struct {
	hour  int64  // Unix seconds at the start of the UTC hour
	model string // model used, "" when unknown
	tier  string // "", "fast", "ultrafast", "flex"
	turns int    // user messages
	calls int    // tool calls
	model.Usage
}

// toolRow is a session's calls to one tool in one hour with one model.
type toolRow struct {
	hour     int64
	model    string
	category string
	tool     string
	calls    int
}

var (
	mcpToolRe = regexp.MustCompile(`^mcp_{1,2}([^_].*?)__(.+?)(_[0-9a-f]{12})?$`)

	toolCategoryMap = func() map[string]string {
		m := map[string]string{}
		table := []struct {
			cat   string
			names string
		}{
			{"shell", "bash exec_command run_command run_shell_command shell local_shell write_stdin run_terminal_cmd terminal"},
			{"read", "read read_file view view_file open_file cat view_image"},
			{"edit", "edit edit_file multiedit apply_patch str_replace str_replace_editor replace replace_file_content multi_replace_file_content"},
			{"write", "write write_file create_file write_to_file"},
			{"search", "grep glob search find rg ls list_dir list_directory codebase_search grep_search find_by_name toolsearch"},
			{"web", "websearch web_search search_web webfetch web_fetch fetch read_url_content browse"},
			{"plan", "todowrite todo todo_write update_plan update_steps exit_plan_mode enter_plan_mode exitplanmode ask_question askuserquestion request_user_input request_user_input_async"},
			{"agent", "task agent spawn_agent invoke_subagent define_subagent manage_subagents swarm followup_task send_message wait_agent list_agents interrupt_agent manage_task taskstop taskcreate run_workflow"},
			{"script", "exec js eval python js_reset notebookedit"},
		}
		for _, row := range table {
			for _, name := range strings.Fields(row.names) {
				m[name] = row.cat
			}
		}
		return m
	}()
)

// classifyTool maps a raw tool name (and arguments for Codex code-mode unwrap)
// to a normalized action category and display name.
func classifyTool(rawName, rawArgs string) (category, shown string) {
	name := strings.TrimSpace(rawName)
	if name == "" {
		return "other", "unknown"
	}
	if m := mcpToolRe.FindStringSubmatch(name); m != nil {
		server := m[1]
		tool := strings.TrimPrefix(m[2], server+"_")
		return "mcp", server + " · " + tool
	}
	short := strings.ToLower(name)
	if (short == "js" || short == "exec") && strings.Count(rawArgs, "tools.") == 1 {
		if unwrapped := unwrapCodeModeTool(rawArgs); unwrapped != "" {
			name = unwrapped
			short = strings.ToLower(unwrapped)
		}
	}
	if cat, ok := toolCategoryMap[short]; ok {
		return cat, name
	}
	return "other", name
}

func unwrapCodeModeTool(rawArgs string) string {
	idx := strings.Index(rawArgs, "tools.")
	if idx < 0 {
		return ""
	}
	rest := rawArgs[idx+len("tools."):]
	end := 0
	for end < len(rest) {
		c := rest[end]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			end++
			continue
		}
		break
	}
	if end == 0 || end >= len(rest) || rest[end] != '(' {
		return ""
	}
	return rest[:end]
}

// ActEvent is a compact record of a user turn or classified tool call stored
// in a file checkpoint so incremental appends recompute activity identically
// to a full parse.
type ActEvent struct {
	TimeUnix int64  `json:"t,omitempty"` // Unix seconds, 0 when unknown
	IsTool   bool   `json:"k,omitempty"`
	Category string `json:"c,omitempty"`
	Tool     string `json:"n,omitempty"`
}

// ExtractActEvents builds the activity events for msgs.
func ExtractActEvents(msgs []model.Message) []ActEvent {
	var out []ActEvent
	for _, m := range msgs {
		if m.Role == model.RoleUser && m.Kind == model.KindText {
			var ts int64
			if !m.Time.IsZero() {
				ts = m.Time.Unix()
			}
			out = append(out, ActEvent{TimeUnix: ts})
		} else if m.Role == model.RoleTool && m.Kind == model.KindToolCall {
			var ts int64
			if !m.Time.IsZero() {
				ts = m.Time.Unix()
			}
			cat, tool := classifyTool(m.ToolName, m.Text)
			out = append(out, ActEvent{TimeUnix: ts, IsTool: true, Category: cat, Tool: tool})
		}
	}
	return out
}

// activity sums a session's user messages, tool calls and tokens by the hour
// and model. What has no time of its own goes to the hour the session was last
// active.
func activity(s model.Session) ([]hourRow, []toolRow) {
	return activityFromEvents(s.UpdatedAt, s.Model, s.Tier, s.Usage, ExtractActEvents(s.Messages))
}

func activityFromEvents(updatedAt time.Time, sessModel, sessTier string, usage []model.HourUsage, events []ActEvent) ([]hourRow, []toolRow) {
	type hmk struct {
		hour  int64
		model string
		tier  string
	}
	type hmt struct {
		hour  int64
		model string
		tool  string
	}
	byKey := map[hmk]*hourRow{}
	toolsByKey := map[hmt]*toolRow{}
	hourOf := func(t time.Time) (int64, bool) {
		if t.IsZero() {
			t = updatedAt
		}
		if t.IsZero() {
			return 0, false
		}
		return t.UTC().Truncate(time.Hour).Unix(), true
	}
	hourOfUnix := func(ts int64) (int64, bool) {
		if ts == 0 {
			if updatedAt.IsZero() {
				return 0, false
			}
			return updatedAt.UTC().Truncate(time.Hour).Unix(), true
		}
		return time.Unix(ts, 0).UTC().Truncate(time.Hour).Unix(), true
	}
	at := func(h int64, mdl, tier string) *hourRow {
		k := hmk{h, mdl, tier}
		r := byKey[k]
		if r == nil {
			r = &hourRow{hour: h, model: mdl, tier: tier}
			byKey[k] = r
		}
		return r
	}
	hourModel := map[int64]string{}
	hourTier := map[int64]string{}
	for _, u := range usage {
		h, ok := hourOf(u.Hour)
		if !ok {
			continue
		}
		mdl := u.Model
		if mdl == "" {
			mdl = sessModel
		}
		tier := model.NormalizeTier(u.Tier)
		if hourModel[h] == "" && mdl != "" {
			hourModel[h] = mdl
		}
		if hourTier[h] == "" && tier != "" {
			hourTier[h] = tier
		}
		at(h, mdl, tier).Add(u.Usage)
	}
	normSessTier := model.NormalizeTier(sessTier)
	for _, ev := range events {
		h, ok := hourOfUnix(ev.TimeUnix)
		if !ok {
			continue
		}
		mdl := hourModel[h]
		if mdl == "" {
			mdl = sessModel
		}
		tier := hourTier[h]
		if tier == "" {
			tier = normSessTier
		}
		if !ev.IsTool {
			at(h, mdl, tier).turns++
		} else {
			at(h, mdl, tier).calls++
			tk := hmt{h, mdl, ev.Tool}
			tr := toolsByKey[tk]
			if tr == nil {
				tr = &toolRow{hour: h, model: mdl, category: ev.Category, tool: ev.Tool}
				toolsByKey[tk] = tr
			}
			tr.calls++
		}
	}
	out := make([]hourRow, 0, len(byKey))
	for _, r := range byKey {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].hour != out[j].hour {
			return out[i].hour < out[j].hour
		}
		if out[i].model != out[j].model {
			return out[i].model < out[j].model
		}
		return out[i].tier < out[j].tier
	})
	toolsOut := make([]toolRow, 0, len(toolsByKey))
	for _, tr := range toolsByKey {
		toolsOut = append(toolsOut, *tr)
	}
	sort.Slice(toolsOut, func(i, j int) bool {
		if toolsOut[i].hour != toolsOut[j].hour {
			return toolsOut[i].hour < toolsOut[j].hour
		}
		if toolsOut[i].model != toolsOut[j].model {
			return toolsOut[i].model < toolsOut[j].model
		}
		return toolsOut[i].tool < toolsOut[j].tool
	})
	return out, toolsOut
}

// StatsFilter narrows the stats. Empty slices and zero bounds do not filter.
type StatsFilter struct {
	Workspace      string   `json:"workspace,omitempty"` // includes nested folders unless exact
	ExactWorkspace bool     `json:"exactWorkspace,omitempty"`
	Since          int64    `json:"since"`  // Unix ms: totals leave out activity before it; 0 for all time
	Until          int64    `json:"until"`  // Unix ms: totals leave out activity at or after it; 0 for up to now
	Agents         []string `json:"agents"` // only these agents; empty for all
	Models         []string `json:"models"` // only these models; empty for all
	Hosts          []string `json:"hosts"`  // only these machines; empty for all
}

// Tokens counts the tokens of model calls. Input is the part not read from
// the cache.
type Tokens struct {
	Input      int64 `json:"input"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
	Output     int64 `json:"output"`
}

func (t *Tokens) add(o Tokens) {
	t.Input += o.Input
	t.CacheRead += o.CacheRead
	t.CacheWrite += o.CacheWrite
	t.Output += o.Output
}

func (t Tokens) total() int64 { return t.Input + t.CacheRead + t.CacheWrite + t.Output }

// Group is the activity of the sessions that share an agent, a machine, a
// model or a workspace. Sessions agents started for themselves count only in
// ToolCalls and Tokens: their user messages are written by an agent, not by the
// user.
type Group struct {
	Key        string  `json:"key"`
	Host       string  `json:"host,omitempty"` // project groups only, Key is the workspace
	Sessions   int     `json:"sessions"`       // sessions active in the range
	Turns      int     `json:"turns"`          // user messages
	ToolCalls  int     `json:"toolCalls"`      // tool calls executed
	Tokens     Tokens  `json:"tokens"`
	Cost       float64 `json:"cost"`       // estimated USD API cost
	CacheSaved float64 `json:"cacheSaved"` // net USD saved by prompt caching
}

// Day is the activity of one local day.
type Day struct {
	Day       string  `json:"day"` // YYYY-MM-DD
	Sessions  int     `json:"sessions"`
	Turns     int     `json:"turns"`
	ToolCalls int     `json:"toolCalls"`
	Agents    []Group `json:"agents"` // only the agents active that day
	Models    []Group `json:"models"` // only the models active that day
}

// Hour is the activity of one hour, populated for short ranges (up to 3 days).
type Hour struct {
	Hour      int64   `json:"hour"` // Unix ms at the start of the hour
	Sessions  int     `json:"sessions"`
	Turns     int     `json:"turns"`
	ToolCalls int     `json:"toolCalls"`
	Agents    []Group `json:"agents"`
	Models    []Group `json:"models"`
}

// HourCell is the activity in one local weekday (0=Mon..6=Sun) and local hour
// (0..23) within the selected range.
type HourCell struct {
	Weekday   int     `json:"weekday"` // 0 = Monday .. 6 = Sunday
	Hour      int     `json:"hour"`    // 0 .. 23 in local time
	Turns     int     `json:"turns"`
	ToolCalls int     `json:"toolCalls"`
	Tokens    int64   `json:"tokens"`
	Cost      float64 `json:"cost"`
}

// ToolStat counts calls to a tool category or an individual tool.
type ToolStat struct {
	Key      string   `json:"key"`
	Category string   `json:"category"`
	Calls    int      `json:"calls"`
	Tools    []string `json:"tools"`
}

// DepthBucket groups active user sessions by conversation length (user turns).
type DepthBucket struct {
	Label    string  `json:"label"`
	Sessions int     `json:"sessions"`
	Turns    int     `json:"turns"`
	Tokens   int64   `json:"tokens"`
	Cost     float64 `json:"cost"`
}

// TopSession is a heavy session within the selected filter window.
type TopSession struct {
	ID        int64   `json:"id"`
	Title     string  `json:"title"`
	Agent     string  `json:"agent"`
	Host      string  `json:"host"`
	Workspace string  `json:"workspace"`
	Model     string  `json:"model"`
	Subagent  string  `json:"subagent"`
	UpdatedAt int64   `json:"updatedAt"`
	Turns     int     `json:"turns"`
	ToolCalls int     `json:"toolCalls"`
	Tokens    int64   `json:"tokens"`
	Cost      float64 `json:"cost"`
}

// Stats sums the activity of the sessions.
type Stats struct {
	Total     Group   `json:"total"`
	Subagents Group   `json:"subagents"`
	Agents    []Group `json:"agents"`
	Models    []Group `json:"models"`
	Hosts     []Group `json:"hosts"`
	Projects  []Group `json:"projects"` // all active workspaces by host
	// Days runs to today from a year ago, or from the first day of the range
	// when that is earlier; days without activity are there too.
	Days              []Day         `json:"days"`
	Hours             []Hour        `json:"hours"`             // hourly series for ranges up to 3 days
	Schedule          []HourCell    `json:"schedule"`          // 7x24 local weekday x hour cells
	ToolCategories    []ToolStat    `json:"toolCategories"`    // calls grouped by action category
	TopTools          []ToolStat    `json:"topTools"`          // top individual tools
	Depths            []DepthBucket `json:"depths"`            // session length distribution
	TopCostSessions   []TopSession  `json:"topCostSessions"`   // top sessions in range by USD cost
	TopSessions       []TopSession  `json:"topSessions"`       // top sessions in range by tokens
	TopTurnSessions   []TopSession  `json:"topTurnSessions"`   // top human sessions in range by turns
	FastTokens        int64         `json:"fastTokens"`        // tokens recorded under fast/priority tier
	FastCost          float64       `json:"fastCost"`          // USD cost recorded under fast/priority tier
	UnpricedModels    []string      `json:"unpricedModels"`    // non-empty models in range without a known rate
	AvailableAgents   []string      `json:"availableAgents"`   // all agents in the index
	AvailableModels   []Group       `json:"availableModels"`   // all models in the index, sorted by tokens
	AvailableProjects []string      `json:"availableProjects"` // all workspace paths independent of filters
	AvailableHosts    []string      `json:"availableHosts"`    // all machines in the index
}

// StatsYear is how many days back Stats.Days reaches at least: 53 weeks.
const StatsYear = 371

const (
	topSessions = 10
	topToolsCap = 12
)

// Stats sums the activity of the sessions, by local day in this machine's
// time zone.
func (s *Store) Stats(f StatsFilter) (Stats, error) {
	return s.stats(f, time.Now())
}

type tally struct {
	g    Group
	seen map[int64]bool
}

func (t *tally) add(sid int64, sub bool, turns, calls int, tok Tokens, cost, saved float64) {
	if t.seen == nil {
		t.seen = map[int64]bool{}
	}
	if !sub {
		t.g.Turns += turns
		if !t.seen[sid] {
			t.seen[sid] = true
			t.g.Sessions++
		}
	}
	t.g.ToolCalls += calls
	t.g.Tokens.add(tok)
	t.g.Cost += cost
	t.g.CacheSaved += saved
}

func clampGroup(g Group) Group {
	if g.CacheSaved < 0 {
		g.CacheSaved = 0
	}
	return g
}

type tallies map[string]*tally

func (ts tallies) at(key string) *tally {
	t := ts[key]
	if t == nil {
		t = &tally{g: Group{Key: key}}
		ts[key] = t
	}
	return t
}

// sorted returns the groups, the most active first.
func (ts tallies) sorted() []Group {
	return sortedGroups(ts)
}

func sortedGroups[K comparable](ts map[K]*tally) []Group {
	out := make([]Group, 0, len(ts))
	for _, t := range ts {
		out = append(out, clampGroup(t.g))
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Turns != b.Turns {
			return a.Turns > b.Turns
		}
		if ta, tb := a.Tokens.total(), b.Tokens.total(); ta != tb {
			return ta > tb
		}
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		return a.Key < b.Key
	})
	return out
}

// sortedByTokens returns the groups with the most tokens first, then turns.
func (ts tallies) sortedByTokens() []Group {
	out := make([]Group, 0, len(ts))
	for _, t := range ts {
		out = append(out, clampGroup(t.g))
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ta, tb := a.Tokens.total(), b.Tokens.total(); ta != tb {
			return ta > tb
		}
		if a.Turns != b.Turns {
			return a.Turns > b.Turns
		}
		return a.Key < b.Key
	})
	return out
}

func appendInClause(query *string, args *[]any, col string, vals []string) {
	if len(vals) == 0 {
		return
	}
	*query += ` AND ` + col + ` IN (` + strings.TrimSuffix(strings.Repeat("?,", len(vals)), ",") + `)`
	for _, v := range vals {
		*args = append(*args, v)
	}
}

func (f StatsFilter) appendScope(query *string, args *[]any, modelColumn string) {
	appendInClause(query, args, "s.agent", f.Agents)
	appendInClause(query, args, modelColumn, f.Models)
	appendInClause(query, args, "s.host", f.Hosts)
	if f.ExactWorkspace || f.Workspace != "" {
		clause, values := workspaceClause(f.Workspace, f.ExactWorkspace)
		*query += " AND " + clause
		*args = append(*args, values...)
	}
}

// Use the same historical rate and cache adjustment in both project views.
// Each request holds one pricing snapshot and its own hourly rate cache.
func (s *Store) activityPricer() func(string, string, int64, Tokens) (float64, float64, bool) {
	book := s.pricingBook()
	type rateKey struct {
		mdl  string
		tier string
		hour int64
	}
	type rateHit struct {
		rate pricing.Rate
		ok   bool
	}
	rateCache := map[rateKey]rateHit{}
	lookupRate := func(mdl, tier string, hour int64) (pricing.Rate, bool) {
		k := rateKey{mdl, tier, hour}
		if h, ok := rateCache[k]; ok {
			return h.rate, h.ok
		}
		r, ok := book.Lookup(mdl, tier, hour)
		rateCache[k] = rateHit{r, ok}
		return r, ok
	}
	return func(mdl, tier string, hour int64, tok Tokens) (float64, float64, bool) {
		if tok.total() == 0 {
			return 0, 0, false
		}
		r, ok := lookupRate(mdl, tier, hour)
		if !ok {
			return 0, 0, false
		}
		cost, uncached := r.Cost(tok.Input, tok.CacheRead, tok.CacheWrite, tok.Output)
		return cost, uncached - cost, true
	}
}

// ProjectSummary is the portion of Stats needed above the session list.
type ProjectSummary struct {
	Total  Group   `json:"total"`
	Agents []Group `json:"agents"`
}

// ProjectSummary skips the yearly history, rankings and model catalog.
func (s *Store) ProjectSummary(f StatsFilter) (ProjectSummary, error) {
	query := `SELECT a.session_id, a.hour, a.model, a.tier, a.turns, a.calls,
		a.input, a.cache_read, a.cache_write, a.output, s.agent, s.subagent
		FROM activity a JOIN sessions s ON s.id = a.session_id WHERE 1`
	var args []any
	appendStatsRange(&query, &args, "a.hour", f.Since, f.Until)
	f.appendScope(&query, &args, "a.model")
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return ProjectSummary{}, err
	}
	defer rows.Close()
	price := s.activityPricer()
	var total tally
	agents := tallies{}
	for rows.Next() {
		var sid, hour int64
		var mdl, tier, agent, sub string
		var turns, calls int
		var tok Tokens
		if err := rows.Scan(&sid, &hour, &mdl, &tier, &turns, &calls,
			&tok.Input, &tok.CacheRead, &tok.CacheWrite, &tok.Output, &agent, &sub); err != nil {
			return ProjectSummary{}, err
		}
		cost, saved, _ := price(mdl, tier, hour, tok)
		total.add(sid, sub != "", turns, calls, tok, cost, saved)
		agents.at(agent).add(sid, sub != "", turns, calls, tok, cost, saved)
	}
	return ProjectSummary{Total: clampGroup(total.g), Agents: agents.sorted()}, rows.Err()
}

func (s *Store) statsCatalog() ([]string, []Group, []string, []string, error) {
	distinct := func(q string) ([]string, error) {
		rows, err := s.db.Query(q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []string{}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	}
	availAgents, err := distinct(`SELECT DISTINCT agent FROM sessions ORDER BY agent`)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	availHosts, err := distinct(`SELECT DISTINCT host FROM sessions ORDER BY host`)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	availProjects, err := distinct(`SELECT workspace FROM sessions GROUP BY workspace ORDER BY MAX(updated_at) DESC, workspace`)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	mRows, err := s.db.Query(`SELECT model, SUM(turns), SUM(calls), SUM(input), SUM(cache_read), SUM(cache_write), SUM(output) FROM activity GROUP BY model`)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer mRows.Close()
	book := s.pricingBook()
	availModels := []Group{}
	for mRows.Next() {
		var g Group
		if err := mRows.Scan(&g.Key, &g.Turns, &g.ToolCalls, &g.Tokens.Input, &g.Tokens.CacheRead, &g.Tokens.CacheWrite, &g.Tokens.Output); err != nil {
			return nil, nil, nil, nil, err
		}
		if r, ok := book.Lookup(g.Key, "", 0); ok {
			c, uncached := r.Cost(g.Tokens.Input, g.Tokens.CacheRead, g.Tokens.CacheWrite, g.Tokens.Output)
			g.Cost = c
			if uncached > c {
				g.CacheSaved = uncached - c
			}
		}
		availModels = append(availModels, g)
	}
	if err := mRows.Err(); err != nil {
		return nil, nil, nil, nil, err
	}
	sort.Slice(availModels, func(i, j int) bool {
		a, b := availModels[i], availModels[j]
		if ta, tb := a.Tokens.total(), b.Tokens.total(); ta != tb {
			return ta > tb
		}
		if a.Turns != b.Turns {
			return a.Turns > b.Turns
		}
		return a.Key < b.Key
	})
	return availAgents, availModels, availHosts, availProjects, nil
}

func (s *Store) stats(f StatsFilter, now time.Time) (Stats, error) {
	availAgents, availModels, availHosts, availProjects, err := s.statsCatalog()
	if err != nil {
		return Stats{}, err
	}

	loc := now.Location()
	dayOf := func(t time.Time) time.Time {
		y, m, d := t.In(loc).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, loc)
	}
	today := dayOf(now)
	from := today.AddDate(0, 0, -StatsYear)
	since := time.UnixMilli(f.Since)
	until := time.UnixMilli(f.Until)
	if f.Since > 0 && dayOf(since).Before(from) {
		from = dayOf(since)
	}

	end := now
	if f.Until > 0 {
		end = until
	}
	wantHours := f.Since > 0 && end.After(since) && end.Sub(since) <= 72*time.Hour

	query := `SELECT a.session_id, a.hour, a.model, a.tier, a.turns, a.calls, a.input, a.cache_read, a.cache_write, a.output,
		s.agent, s.host, s.workspace, s.title, s.model, s.updated_at, s.user_turns, s.subagent
		FROM activity a JOIN sessions s ON s.id = a.session_id WHERE a.hour >= ?`
	args := []any{from.Unix()}
	if f.Since == 0 {
		args[0] = 0 // all time: the days reach back to the first activity
	}
	f.appendScope(&query, &args, "a.model")

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return Stats{}, err
	}
	defer rows.Close()

	price := s.activityPricer()

	var total tally
	subTotal := Group{Key: "subagents"}
	subSeen := map[int64]bool{}
	agents, models, hosts := tallies{}, tallies{}, tallies{}
	type projectKey struct{ host, workspace string }
	projects := map[projectKey]*tally{}
	type bucketTally struct {
		tally
		agents tallies
		models tallies
	}
	days := map[time.Time]*bucketTally{}
	hours := map[int64]*bucketTally{}
	var schedule [7][24]HourCell
	var fastTokens int64
	var fastCost float64
	unpricedSet := map[string]bool{}

	type sessAgg struct {
		top          TopSession
		userTurnsAll int
		modelTokens  map[string]int64
	}
	bySession := map[int64]*sessAgg{}

	for rows.Next() {
		var (
			sid, hour, updatedAt                               int64
			turns, calls, sessUserTurns                        int
			tok                                                Tokens
			mdl, tier, agent, host, ws, title, sessMdl, subStr string
		)
		if err := rows.Scan(&sid, &hour, &mdl, &tier, &turns, &calls, &tok.Input, &tok.CacheRead, &tok.CacheWrite, &tok.Output,
			&agent, &host, &ws, &title, &sessMdl, &updatedAt, &sessUserTurns, &subStr); err != nil {
			return Stats{}, err
		}
		sub := subStr != ""
		t := time.Unix(hour, 0)
		d := dayOf(t)
		if d.Before(from) {
			from = d
		}
		rowCost, rowSaved, priced := price(mdl, tier, hour, tok)

		dt := days[d]
		if dt == nil {
			dt = &bucketTally{agents: tallies{}, models: tallies{}}
			days[d] = dt
		}
		dt.add(sid, sub, turns, calls, tok, rowCost, rowSaved)
		dt.agents.at(agent).add(sid, sub, turns, calls, tok, rowCost, rowSaved)
		dt.models.at(mdl).add(sid, sub, turns, calls, tok, rowCost, rowSaved)

		if (f.Since > 0 && t.Before(since)) || (f.Until > 0 && !t.Before(until)) {
			continue
		}

		if mdl != "" && tok.total() > 0 && !priced {
			unpricedSet[mdl] = true
		}
		if tier == "fast" || tier == "ultrafast" {
			fastTokens += tok.total()
			fastCost += rowCost
		}

		total.add(sid, sub, turns, calls, tok, rowCost, rowSaved)
		if sub {
			if !subSeen[sid] {
				subSeen[sid] = true
				subTotal.Sessions++
			}
			subTotal.Turns += turns
			subTotal.ToolCalls += calls
			subTotal.Tokens.add(tok)
			subTotal.Cost += rowCost
			subTotal.CacheSaved += rowSaved
		}
		agents.at(agent).add(sid, sub, turns, calls, tok, rowCost, rowSaved)
		models.at(mdl).add(sid, sub, turns, calls, tok, rowCost, rowSaved)
		hosts.at(host).add(sid, sub, turns, calls, tok, rowCost, rowSaved)
		// Include an unassigned group on each machine so totals reconcile.
		key := projectKey{host, ws}
		project := projects[key]
		if project == nil {
			project = &tally{g: Group{Host: host, Key: ws}}
			projects[key] = project
		}
		project.add(sid, sub, turns, calls, tok, rowCost, rowSaved)

		if wantHours {
			ht := hours[hour]
			if ht == nil {
				ht = &bucketTally{agents: tallies{}, models: tallies{}}
				hours[hour] = ht
			}
			ht.add(sid, sub, turns, calls, tok, rowCost, rowSaved)
			ht.agents.at(agent).add(sid, sub, turns, calls, tok, rowCost, rowSaved)
			ht.models.at(mdl).add(sid, sub, turns, calls, tok, rowCost, rowSaved)
		}

		lt := t.In(loc)
		wd := (int(lt.Weekday()) + 6) % 7
		hr := lt.Hour()
		if !sub {
			schedule[wd][hr].Turns += turns
		}
		schedule[wd][hr].ToolCalls += calls
		schedule[wd][hr].Tokens += tok.total()
		schedule[wd][hr].Cost += rowCost

		sa := bySession[sid]
		if sa == nil {
			sa = &sessAgg{
				top: TopSession{
					ID:        sid,
					Title:     title,
					Agent:     agent,
					Host:      host,
					Workspace: ws,
					Model:     sessMdl,
					Subagent:  subStr,
					UpdatedAt: updatedAt,
				},
				userTurnsAll: sessUserTurns,
				modelTokens:  map[string]int64{},
			}
			bySession[sid] = sa
		}
		if !sub {
			sa.top.Turns += turns
		}
		sa.top.ToolCalls += calls
		tokSum := tok.total()
		sa.top.Tokens += tokSum
		sa.top.Cost += rowCost
		if mdl != "" {
			sa.modelTokens[mdl] += tokSum + int64(turns)
		}
	}
	if err := rows.Err(); err != nil {
		return Stats{}, err
	}

	toolCats, topTools, err := s.toolStats(f)
	if err != nil {
		return Stats{}, err
	}

	// Build session depth distribution and top sessions.
	depths := []DepthBucket{
		{Label: "1–2 轮"},
		{Label: "3–10 轮"},
		{Label: "11–30 轮"},
		{Label: "31+ 轮"},
	}
	allSess := make([]TopSession, 0, len(bySession))
	costSess := make([]TopSession, 0, len(bySession))
	humanSess := make([]TopSession, 0, len(bySession))
	for _, sa := range bySession {
		if len(sa.modelTokens) > 0 {
			bestMdl, bestScore := "", int64(-1)
			for m, sc := range sa.modelTokens {
				if sc > bestScore || (sc == bestScore && m < bestMdl) {
					bestMdl, bestScore = m, sc
				}
			}
			sa.top.Model = bestMdl
		}
		if sa.top.Subagent == "" {
			n := sa.userTurnsAll
			if n < 1 {
				n = sa.top.Turns
			}
			idx := 3
			switch {
			case n <= 2:
				idx = 0
			case n <= 10:
				idx = 1
			case n <= 30:
				idx = 2
			}
			depths[idx].Sessions++
			depths[idx].Turns += sa.top.Turns
			depths[idx].Tokens += sa.top.Tokens
			depths[idx].Cost += sa.top.Cost
			if sa.top.Turns > 0 {
				humanSess = append(humanSess, sa.top)
			}
		}
		if sa.top.Tokens > 0 || sa.top.Turns > 0 {
			allSess = append(allSess, sa.top)
		}
		if sa.top.Cost > 0 {
			costSess = append(costSess, sa.top)
		}
	}
	sort.Slice(costSess, func(i, j int) bool {
		a, b := costSess[i], costSess[j]
		if a.Cost != b.Cost {
			return a.Cost > b.Cost
		}
		if a.Tokens != b.Tokens {
			return a.Tokens > b.Tokens
		}
		return a.ID > b.ID
	})
	if len(costSess) > topSessions {
		costSess = costSess[:topSessions]
	}
	sort.Slice(allSess, func(i, j int) bool {
		a, b := allSess[i], allSess[j]
		if a.Tokens != b.Tokens {
			return a.Tokens > b.Tokens
		}
		if a.Turns != b.Turns {
			return a.Turns > b.Turns
		}
		return a.ID > b.ID
	})
	if len(allSess) > topSessions {
		allSess = allSess[:topSessions]
	}
	sort.Slice(humanSess, func(i, j int) bool {
		a, b := humanSess[i], humanSess[j]
		if a.Turns != b.Turns {
			return a.Turns > b.Turns
		}
		if a.Tokens != b.Tokens {
			return a.Tokens > b.Tokens
		}
		return a.ID > b.ID
	})
	if len(humanSess) > topSessions {
		humanSess = humanSess[:topSessions]
	}

	unpriced := make([]string, 0, len(unpricedSet))
	for m := range unpricedSet {
		unpriced = append(unpriced, m)
	}
	sort.Strings(unpriced)

	schedOut := []HourCell{}
	for wd := range 7 {
		for hr := range 24 {
			c := schedule[wd][hr]
			if c.Turns > 0 || c.ToolCalls > 0 || c.Tokens > 0 {
				c.Weekday = wd
				c.Hour = hr
				schedOut = append(schedOut, c)
			}
		}
	}

	st := Stats{
		Total:             clampGroup(total.g),
		Subagents:         clampGroup(subTotal),
		Agents:            agents.sorted(),
		Models:            models.sortedByTokens(),
		Hosts:             hosts.sorted(),
		Projects:          sortedGroups(projects),
		Days:              []Day{},
		Hours:             []Hour{},
		Schedule:          schedOut,
		ToolCategories:    toolCats,
		TopTools:          topTools,
		Depths:            depths,
		TopCostSessions:   costSess,
		TopSessions:       allSess,
		TopTurnSessions:   humanSess,
		FastTokens:        fastTokens,
		FastCost:          fastCost,
		UnpricedModels:    unpriced,
		AvailableAgents:   availAgents,
		AvailableModels:   availModels,
		AvailableHosts:    availHosts,
		AvailableProjects: availProjects,
	}

	y, m, dd := from.Date()
	for i := 0; ; i++ {
		d := time.Date(y, m, dd+i, 0, 0, 0, 0, loc)
		if d.After(today) {
			break
		}
		day := Day{Day: d.Format("2006-01-02"), Agents: []Group{}, Models: []Group{}}
		if dt := days[d]; dt != nil {
			day.Sessions, day.Turns, day.ToolCalls = dt.g.Sessions, dt.g.Turns, dt.g.ToolCalls
			day.Agents, day.Models = dt.agents.sorted(), dt.models.sortedByTokens()
		}
		st.Days = append(st.Days, day)
	}

	if wantHours {
		startH := since.UTC().Truncate(time.Hour)
		lastMoment := end
		if f.Until > 0 {
			lastMoment = end.Add(-time.Millisecond)
		}
		endH := lastMoment.UTC().Truncate(time.Hour)
		for h := startH; !h.After(endH); h = h.Add(time.Hour) {
			sec := h.Unix()
			hr := Hour{Hour: h.UnixMilli(), Agents: []Group{}, Models: []Group{}}
			if ht := hours[sec]; ht != nil {
				hr.Sessions, hr.Turns, hr.ToolCalls = ht.g.Sessions, ht.g.Turns, ht.g.ToolCalls
				hr.Agents, hr.Models = ht.agents.sorted(), ht.models.sortedByTokens()
			}
			st.Hours = append(st.Hours, hr)
		}
	}

	return st, nil
}

// Stats count hour buckets whose start is in the half-open time range.
func appendStatsRange(query *string, args *[]any, col string, since, until int64) {
	if since > 0 {
		*query += " AND " + col + " >= ?"
		*args = append(*args, (since+999)/1000)
	}
	if until > 0 {
		*query += " AND " + col + " <= ?"
		*args = append(*args, (until-1)/1000)
	}
}

func (s *Store) toolStats(f StatsFilter) ([]ToolStat, []ToolStat, error) {
	query := `SELECT ta.category, ta.tool, SUM(ta.calls)
		FROM tool_activity ta JOIN sessions s ON s.id = ta.session_id WHERE 1`
	var args []any
	appendStatsRange(&query, &args, "ta.hour", f.Since, f.Until)
	f.appendScope(&query, &args, "ta.model")
	query += ` GROUP BY ta.category, ta.tool ORDER BY SUM(ta.calls) DESC, ta.tool`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	type catAgg struct {
		stat ToolStat
	}
	cats := map[string]*catAgg{}
	topTools := []ToolStat{}
	for rows.Next() {
		var cat, tool string
		var calls int
		if err := rows.Scan(&cat, &tool, &calls); err != nil {
			return nil, nil, err
		}
		ca := cats[cat]
		if ca == nil {
			ca = &catAgg{stat: ToolStat{Key: cat, Category: cat, Tools: []string{}}}
			cats[cat] = ca
		}
		ca.stat.Calls += calls
		if len(ca.stat.Tools) < 4 {
			ca.stat.Tools = append(ca.stat.Tools, fmt.Sprintf("%s (%d)", tool, calls))
		}
		if len(topTools) < topToolsCap {
			topTools = append(topTools, ToolStat{Key: tool, Category: cat, Calls: calls, Tools: []string{}})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	catOut := make([]ToolStat, 0, len(cats))
	for _, ca := range cats {
		catOut = append(catOut, ca.stat)
	}
	sort.Slice(catOut, func(i, j int) bool {
		if catOut[i].Calls != catOut[j].Calls {
			return catOut[i].Calls > catOut[j].Calls
		}
		return catOut[i].Key < catOut[j].Key
	})
	return catOut, topTools, nil
}

// TodaySummary returns today's human user turns, active human sessions, and
// total tokens (including subagents) using a single indexed query over today's
// UTC hour buckets, without loading pricing catalogs or 371-day history.
func (s *Store) TodaySummary(now time.Time) (turns, sessions int, tokens int64, err error) {
	loc := now.Location()
	y, m, d := now.In(loc).Date()
	startOfToday := time.Date(y, m, d, 0, 0, 0, 0, loc)
	err = s.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN s.subagent = '' THEN a.turns ELSE 0 END), 0),
		COUNT(DISTINCT CASE WHEN s.subagent = '' THEN a.session_id END),
		COALESCE(SUM(a.input + a.cache_read + a.cache_write + a.output), 0)
		FROM activity a JOIN sessions s ON s.id = a.session_id
		WHERE a.hour >= ?`, startOfToday.Unix()).Scan(&turns, &sessions, &tokens)
	return turns, sessions, tokens, err
}

// Pulse is the lightweight 7-day activity summary shown in the system tray panel.
type Pulse struct {
	Today  Group   `json:"today"`
	Agents []Group `json:"agents"` // today's active agents
	Days   []Day   `json:"days"`   // last 7 local days ending today (Agents populated)
}

// Pulse returns today's totals and the last 7 local days' agent activity,
// reading only the past week from the activity_hour index.
func (s *Store) Pulse(now time.Time) (Pulse, error) {
	loc := now.Location()
	dayOf := func(t time.Time) time.Time {
		y, m, d := t.In(loc).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, loc)
	}
	today := dayOf(now)
	from := today.AddDate(0, 0, -6)

	rows, err := s.db.Query(`SELECT a.session_id, a.hour, a.turns, a.calls, a.input, a.cache_read, a.cache_write, a.output,
		s.agent, s.subagent
		FROM activity a JOIN sessions s ON s.id = a.session_id
		WHERE a.hour >= ?`, from.Unix())
	if err != nil {
		return Pulse{}, err
	}
	defer rows.Close()

	type dayBucket struct {
		tally
		agents tallies
	}
	var todayTotal tally
	todayAgents := tallies{}
	days := map[time.Time]*dayBucket{}

	for rows.Next() {
		var (
			sid, hour    int64
			turns, calls int
			tok          Tokens
			ag, subStr   string
		)
		if err := rows.Scan(&sid, &hour, &turns, &calls, &tok.Input, &tok.CacheRead, &tok.CacheWrite, &tok.Output, &ag, &subStr); err != nil {
			return Pulse{}, err
		}
		sub := subStr != ""
		t := time.Unix(hour, 0)
		d := dayOf(t)
		if d.Before(from) || d.After(today) {
			continue
		}
		dbk := days[d]
		if dbk == nil {
			dbk = &dayBucket{agents: tallies{}}
			days[d] = dbk
		}
		dbk.add(sid, sub, turns, calls, tok, 0, 0)
		dbk.agents.at(ag).add(sid, sub, turns, calls, tok, 0, 0)
		if !t.Before(today) {
			todayTotal.add(sid, sub, turns, calls, tok, 0, 0)
			todayAgents.at(ag).add(sid, sub, turns, calls, tok, 0, 0)
		}
	}
	if err := rows.Err(); err != nil {
		return Pulse{}, err
	}

	out := Pulse{
		Today:  clampGroup(todayTotal.g),
		Agents: todayAgents.sorted(),
		Days:   make([]Day, 0, 7),
	}
	y, m, dd := from.Date()
	for i := range 7 {
		d := time.Date(y, m, dd+i, 0, 0, 0, 0, loc)
		day := Day{Day: d.Format("2006-01-02"), Agents: []Group{}, Models: []Group{}}
		if dbk := days[d]; dbk != nil {
			day.Sessions, day.Turns, day.ToolCalls = dbk.g.Sessions, dbk.g.Turns, dbk.g.ToolCalls
			day.Agents = dbk.agents.sorted()
		}
		out.Days = append(out.Days, day)
	}
	return out, nil
}
