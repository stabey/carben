// Package pricing estimates USD API costs from token counts, model names,
// timestamps (for historical price changes and time-of-day windows), and
// service tiers (standard, fast/priority, flex).
package pricing

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/stabey/carben/internal/config"
	"github.com/stabey/carben/internal/model"
)

//go:embed builtin.json
var builtinJSON []byte

// Rate is the USD price per 1 million tokens.
type Rate struct {
	Input      float64 `json:"input"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Output     float64 `json:"output"`
}

// Cost returns the estimated USD cost and the uncached baseline cost (what the
// same input and output tokens would cost without prompt caching).
func (r Rate) Cost(in, cacheRead, cacheWrite, out int64) (cost, uncached float64) {
	cost = (float64(in)*r.Input + float64(cacheRead)*r.CacheRead + float64(cacheWrite)*r.CacheWrite + float64(out)*r.Output) / 1e6
	uncached = (float64(in+cacheRead+cacheWrite)*r.Input + float64(out)*r.Output) / 1e6
	return cost, uncached
}

func (r Rate) scale(mult float64) Rate {
	return Rate{
		Input:      r.Input * mult,
		CacheRead:  r.CacheRead * mult,
		CacheWrite: r.CacheWrite * mult,
		Output:     r.Output * mult,
	}
}

// Constraint scopes a price entry to a UTC date and/or UTC time-of-day window.
type Constraint struct {
	StartDate string `json:"startDate,omitempty"` // YYYY-MM-DD (UTC)
	StartTime string `json:"startTime,omitempty"` // HH:MM:SSZ (UTC)
	EndTime   string `json:"endTime,omitempty"`   // HH:MM:SSZ (UTC)
}

func (c *Constraint) matches(dateStr, timeStr string) bool {
	if c == nil {
		return true
	}
	if c.StartDate != "" && dateStr < c.StartDate {
		return false
	}
	if c.StartTime != "" && c.EndTime != "" {
		if timeStr == "" {
			return false
		}
		if c.StartTime <= c.EndTime {
			if timeStr < c.StartTime || timeStr >= c.EndTime {
				return false
			}
		} else {
			// Window wraps past UTC midnight.
			if timeStr < c.StartTime && timeStr >= c.EndTime {
				return false
			}
		}
	}
	return true
}

// TimedRate is one entry in a model's price timeline.
type TimedRate struct {
	Constraint *Constraint `json:"constraint,omitempty"`
	Rate       Rate        `json:"rate"`
}

// VariantRate is a tier-specific price override ("fast", "ultrafast", "flex").
type VariantRate struct {
	Tier       string      `json:"tier"`
	Constraint *Constraint `json:"constraint,omitempty"`
	Rate       Rate        `json:"rate"`
}

// MatchRule matches a normalized model identifier against a pricing entry.
type MatchRule struct {
	Equals     string      `json:"equals,omitempty"`
	StartsWith string      `json:"startsWith,omitempty"`
	EndsWith   string      `json:"endsWith,omitempty"`
	Contains   string      `json:"contains,omitempty"`
	Regex      string      `json:"regex,omitempty"`
	Or         []MatchRule `json:"or,omitempty"`
	And        []MatchRule `json:"and,omitempty"`

	re *regexp.Regexp
}

func (m *MatchRule) compile() {
	m.Equals = strings.ToLower(m.Equals)
	m.StartsWith = strings.ToLower(m.StartsWith)
	m.EndsWith = strings.ToLower(m.EndsWith)
	m.Contains = strings.ToLower(m.Contains)
	if m.Regex != "" {
		if re, err := regexp.Compile("(?i)" + m.Regex); err == nil {
			m.re = re
		}
	}
	for i := range m.Or {
		m.Or[i].compile()
	}
	for i := range m.And {
		m.And[i].compile()
	}
}

func (m *MatchRule) matches(s string) bool {
	if m.Equals != "" && s != m.Equals {
		return false
	}
	if m.StartsWith != "" && !strings.HasPrefix(s, m.StartsWith) {
		return false
	}
	if m.EndsWith != "" && !strings.HasSuffix(s, m.EndsWith) {
		return false
	}
	if m.Contains != "" && !strings.Contains(s, m.Contains) {
		return false
	}
	if m.Regex != "" && (m.re == nil || !m.re.MatchString(s)) {
		return false
	}
	if len(m.Or) > 0 {
		ok := false
		for i := range m.Or {
			if m.Or[i].matches(s) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(m.And) > 0 {
		for i := range m.And {
			if !m.And[i].matches(s) {
				return false
			}
		}
	}
	return m.Equals != "" || m.StartsWith != "" || m.EndsWith != "" || m.Contains != "" || m.Regex != "" || len(m.Or) > 0 || len(m.And) > 0
}

// ModelEntry is one model's matching rule, historical timeline, and tier variants.
type ModelEntry struct {
	ID       string        `json:"id"`
	Provider string        `json:"provider,omitempty"`
	Match    MatchRule     `json:"match"`
	History  []TimedRate   `json:"history"`
	Variants []VariantRate `json:"variants,omitempty"`
}

// Catalog is a compiled set of model pricing rules.
type Catalog struct {
	UpdatedAt int64        `json:"updatedAt"` // Unix ms; 0 for embedded builtin
	Source    string       `json:"source"`    // "builtin" or upstream feed names
	Models    []ModelEntry `json:"models"`
}

// CatalogInfo summarizes the loaded pricing catalog.
type CatalogInfo struct {
	Source     string
	UpdatedAt  int64
	ModelCount int
}

// Book resolves model prices using user overrides and the loaded Catalog.
type Book struct {
	mu        sync.RWMutex
	catalog   Catalog
	exact     map[string]*ModelEntry
	overrides []config.ModelPrice
}

// NewDefaultBook returns a Book loaded with the embedded offline snapshot.
func NewDefaultBook() *Book {
	b := &Book{}
	var cat Catalog
	if len(builtinJSON) > 0 && json.Unmarshal(builtinJSON, &cat) == nil && len(cat.Models) > 0 {
		b.SetCatalog(cat)
	}
	return b
}

// LoadFile loads a saved prices.json into b. A missing file leaves the current
// catalog untouched and returns nil.
func (b *Book) LoadFile(path string) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var cat Catalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		return err
	}
	if len(cat.Models) == 0 {
		return nil
	}
	b.SetCatalog(cat)
	return nil
}

// SetCatalog installs a new catalog and builds its lookup index.
func (b *Book) SetCatalog(cat Catalog) {
	exact := make(map[string]*ModelEntry, len(cat.Models))
	for i := range cat.Models {
		cat.Models[i].Match.compile()
		id := strings.ToLower(strings.TrimSpace(cat.Models[i].ID))
		if id != "" {
			if _, exists := exact[id]; !exists {
				exact[id] = &cat.Models[i]
			}
		}
	}
	b.mu.Lock()
	b.catalog = cat
	b.exact = exact
	b.mu.Unlock()
}

// SetOverrides replaces the user's custom model price overrides.
func (b *Book) SetOverrides(overrides []config.ModelPrice) {
	cp := make([]config.ModelPrice, len(overrides))
	copy(cp, overrides)
	b.mu.Lock()
	b.overrides = cp
	b.mu.Unlock()
}

// Overrides returns a copy of the active custom overrides.
func (b *Book) Overrides() []config.ModelPrice {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]config.ModelPrice, len(b.overrides))
	copy(out, b.overrides)
	return out
}

// Info reports the active catalog metadata.
func (b *Book) Info() CatalogInfo {
	b.mu.RLock()
	defer b.mu.RUnlock()
	src := b.catalog.Source
	if src == "" {
		src = "builtin"
	}
	return CatalogInfo{
		Source:     src,
		UpdatedAt:  b.catalog.UpdatedAt,
		ModelCount: len(b.catalog.Models),
	}
}

var (
	bedrockPrefixRE  = regexp.MustCompile(`^(us|eu|ap|global)\.(anthropic|meta|amazon|deepseek|mistral|cohere)\.`)
	bedrockVersionRE = regexp.MustCompile(`-v\d+:\d+$`)
	vertexDateRE     = regexp.MustCompile(`@\d{8}$`)
	claudeDotRE      = regexp.MustCompile(`(claude-(?:opus|sonnet|haiku)-)(\d+)\.(\d+)`)
	claudeRevDotRE   = regexp.MustCompile(`(claude-)(\d+)\.(\d+)(-(?:opus|sonnet|haiku))`)
	gptHyphenRE      = regexp.MustCompile(`^(gpt-5)-(\d+)(\b|-)`)
)

// Lookup resolves the USD/1M rate for modelName, service tier, and UTC hour
// timestamp (Unix seconds; 0 means latest price).
func (b *Book) Lookup(modelName, tier string, hourUnixSec int64) (Rate, bool) {
	raw := strings.ToLower(strings.TrimSpace(modelName))
	if raw == "" {
		return Rate{}, false
	}
	tier = model.NormalizeTier(tier)

	b.mu.RLock()
	defer b.mu.RUnlock()

	if rate, ok := b.lookupOverride(raw, tier); ok {
		return rate, true
	}

	entry := b.findEntry(raw)
	if entry == nil {
		return Rate{}, false
	}

	dateStr, timeStr := "9999-12-31", ""
	if hourUnixSec > 0 {
		utc := time.Unix(hourUnixSec, 0).UTC()
		dateStr = utc.Format("2006-01-02")
		timeStr = utc.Format("15:04:05Z")
	}

	var base Rate
	matched := false
	for i := range entry.History {
		tr := &entry.History[i]
		if tr.Constraint.matches(dateStr, timeStr) {
			base = tr.Rate
			matched = true
		}
	}
	if !matched && len(entry.History) > 0 {
		base = entry.History[0].Rate
	}

	if tier == "" {
		return base, true
	}

	// Check explicit tier variants first.
	var varRate Rate
	varFound := false
	tryVariant := func(want string) bool {
		found := false
		for i := range entry.Variants {
			v := &entry.Variants[i]
			if v.Tier == want && v.Constraint.matches(dateStr, timeStr) {
				varRate = v.Rate
				found = true
			}
		}
		return found
	}
	if tryVariant(tier) {
		varFound = true
	} else if tier == "ultrafast" && tryVariant("fast") {
		varFound = true
	}
	if varFound {
		return varRate, true
	}

	// Fallback multipliers when a model log recorded fast/flex without an
	// explicit price_variant in the catalog.
	switch tier {
	case "fast", "ultrafast":
		id := strings.ToLower(entry.ID)
		if strings.HasPrefix(id, "claude-opus-4-6") || strings.HasPrefix(id, "claude-opus-4-7") {
			return base.scale(6.0), true
		}
		return base.scale(2.0), true
	case "flex":
		return base.scale(0.5), true
	default:
		return base, true
	}
}

func (b *Book) lookupOverride(rawLower, tier string) (Rate, bool) {
	if len(b.overrides) == 0 {
		return Rate{}, false
	}
	toRate := func(p config.ModelPrice) Rate {
		return Rate{Input: p.Input, CacheRead: p.CacheRead, CacheWrite: p.CacheWrite, Output: p.Output}
	}
	// Tier-specific override takes highest priority (e.g. "gpt-5.4:fast").
	if tier != "" {
		key := rawLower + ":" + tier
		for _, o := range b.overrides {
			if strings.ToLower(strings.TrimSpace(o.Model)) == key {
				return toRate(o), true
			}
		}
	}
	// Exact model override.
	for _, o := range b.overrides {
		if strings.ToLower(strings.TrimSpace(o.Model)) == rawLower {
			r := toRate(o)
			if tier == "fast" || tier == "ultrafast" {
				return r.scale(2.0), true
			}
			if tier == "flex" {
				return r.scale(0.5), true
			}
			return r, true
		}
	}
	// Prefix wildcard override (e.g. "gemini-internal-*").
	for _, o := range b.overrides {
		pat := strings.ToLower(strings.TrimSpace(o.Model))
		if strings.HasSuffix(pat, "*") && strings.HasPrefix(rawLower, strings.TrimSuffix(pat, "*")) {
			r := toRate(o)
			if tier == "fast" || tier == "ultrafast" {
				return r.scale(2.0), true
			}
			if tier == "flex" {
				return r.scale(0.5), true
			}
			return r, true
		}
	}
	return Rate{}, false
}

func (b *Book) findEntry(rawLower string) *ModelEntry {
	cands := candidates(rawLower)
	for _, c := range cands {
		if e := b.exact[c]; e != nil {
			return e
		}
	}
	for _, c := range cands {
		for i := range b.catalog.Models {
			if b.catalog.Models[i].Match.matches(c) {
				return &b.catalog.Models[i]
			}
		}
	}
	return nil
}

func candidates(raw string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 6)
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	add(raw)
	if i := strings.LastIndexByte(raw, '/'); i >= 0 && i+1 < len(raw) {
		add(raw[i+1:])
	}
	for _, base := range append([]string(nil), out...) {
		s := bedrockPrefixRE.ReplaceAllString(base, "")
		s = bedrockVersionRE.ReplaceAllString(s, "")
		s = vertexDateRE.ReplaceAllString(s, "")
		add(s)
		if strings.HasSuffix(s, "-thinking") {
			add(strings.TrimSuffix(s, "-thinking"))
		}
		if m := claudeDotRE.ReplaceAllString(s, "${1}${2}-${3}"); m != s {
			add(m)
		}
		if m := claudeRevDotRE.ReplaceAllString(s, "${1}${2}-${3}${4}"); m != s {
			add(m)
		}
		if m := gptHyphenRE.ReplaceAllString(s, "${1}.${2}${3}"); m != s {
			add(m)
		}
	}
	return out
}
