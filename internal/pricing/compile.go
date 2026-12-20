package pricing

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// primaryProviderRank gives first-party official providers priority over cloud
// resellers and routing aggregators when matching an unprefixed model ID.
var primaryProviderRank = map[string]int{
	"anthropic":  1,
	"openai":     2,
	"google":     3,
	"deepseek":   4,
	"x-ai":       5,
	"xai":        5,
	"mistral":    6,
	"moonshot":   7,
	"moonshotai": 7,
	"z-ai":       8,
	"zai":        8,
	"alibaba":    9,
	"qwen":       9,
}

func providerRank(id string) int {
	if r, ok := primaryProviderRank[strings.ToLower(id)]; ok {
		return r
	}
	return 100
}

type genaiProvider struct {
	ID     string       `json:"id"`
	Models []genaiModel `json:"models"`
}

type genaiModel struct {
	ID            string           `json:"id"`
	Match         json.RawMessage  `json:"match"`
	Prices        json.RawMessage  `json:"prices"`
	PriceVariants []genaiVariant   `json:"price_variants"`
}

type genaiVariant struct {
	When       map[string]string `json:"when"`
	Constraint *genaiConstraint  `json:"constraint"`
	Prices     json.RawMessage   `json:"prices"`
}

type genaiConstraint struct {
	StartDate string `json:"start_date"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`
}

type genaiCondPrice struct {
	Constraint *genaiConstraint `json:"constraint"`
	Prices     json.RawMessage  `json:"prices"`
}

type genaiMatch struct {
	Equals     string       `json:"equals"`
	StartsWith string       `json:"starts_with"`
	EndsWith   string       `json:"ends_with"`
	Contains   string       `json:"contains"`
	Regex      string       `json:"regex"`
	Or         []genaiMatch `json:"or"`
	And        []genaiMatch `json:"and"`
}

func (m genaiMatch) toRule() MatchRule {
	r := MatchRule{
		Equals:     m.Equals,
		StartsWith: m.StartsWith,
		EndsWith:   m.EndsWith,
		Contains:   m.Contains,
		Regex:      m.Regex,
	}
	if len(m.Or) > 0 {
		r.Or = make([]MatchRule, len(m.Or))
		for i, c := range m.Or {
			r.Or[i] = c.toRule()
		}
	}
	if len(m.And) > 0 {
		r.And = make([]MatchRule, len(m.And))
		for i, c := range m.And {
			r.And[i] = c.toRule()
		}
	}
	return r
}

func toConstraint(c *genaiConstraint) *Constraint {
	if c == nil || (c.StartDate == "" && c.StartTime == "" && c.EndTime == "") {
		return nil
	}
	return &Constraint{StartDate: c.StartDate, StartTime: c.StartTime, EndTime: c.EndTime}
}

// parsePriceNum extracts a scalar USD/1M rate from either a JSON number or a
// tiered price object {"base": <number>, "tiers": [...]}.
func parsePriceNum(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return f, true
	}
	var tiered struct {
		Base *float64 `json:"base"`
	}
	if json.Unmarshal(raw, &tiered) == nil && tiered.Base != nil {
		return *tiered.Base, true
	}
	return 0, false
}

func parseGenAIRate(raw json.RawMessage) (Rate, bool) {
	if len(raw) == 0 {
		return Rate{}, false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || len(obj) == 0 {
		return Rate{}, false
	}
	inVal, hasIn := parsePriceNum(obj["input_mtok"])
	outVal, hasOut := parsePriceNum(obj["output_mtok"])
	if !hasIn && !hasOut {
		return Rate{}, false
	}
	crVal, hasCR := parsePriceNum(obj["cache_read_mtok"])
	if !hasCR {
		crVal = inVal
	}
	cwVal, hasCW := parsePriceNum(obj["cache_write_mtok"])
	if !hasCW {
		cwVal = inVal
	}
	return Rate{
		Input:      inVal,
		CacheRead:  crVal,
		CacheWrite: cwVal,
		Output:     outVal,
	}, true
}

func parseGenAIHistory(raw json.RawMessage) []TimedRate {
	if len(raw) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		var items []genaiCondPrice
		if json.Unmarshal(raw, &items) != nil {
			return nil
		}
		out := make([]TimedRate, 0, len(items))
		for _, it := range items {
			if r, ok := parseGenAIRate(it.Prices); ok {
				out = append(out, TimedRate{Constraint: toConstraint(it.Constraint), Rate: r})
			}
		}
		return out
	}
	if r, ok := parseGenAIRate(raw); ok {
		return []TimedRate{{Rate: r}}
	}
	return nil
}

type modelsDevProvider struct {
	ID     string `json:"id"`
	Models map[string]struct {
		ID   string `json:"id"`
		Cost *struct {
			Input      *float64 `json:"input"`
			Output     *float64 `json:"output"`
			CacheRead  *float64 `json:"cache_read"`
			CacheWrite *float64 `json:"cache_write"`
		} `json:"cost"`
	} `json:"models"`
}

// CompileCatalog parses pydantic/genai-prices v2 JSON and/or models.dev JSON
// into Carben's normalized pricing Catalog.
func CompileCatalog(genaiRaw, modelsDevRaw []byte, now time.Time) (Catalog, error) {
	if len(genaiRaw) == 0 && len(modelsDevRaw) == 0 {
		return Catalog{}, errors.New("no pricing feed data")
	}
	var models []ModelEntry
	var sources []string

	if len(genaiRaw) > 0 {
		var providers []genaiProvider
		if err := json.Unmarshal(genaiRaw, &providers); err != nil {
			return Catalog{}, err
		}
		sort.SliceStable(providers, func(i, j int) bool {
			ri, rj := providerRank(providers[i].ID), providerRank(providers[j].ID)
			if ri != rj {
				return ri < rj
			}
			return providers[i].ID < providers[j].ID
		})
		for _, p := range providers {
			for _, m := range p.Models {
				hist := parseGenAIHistory(m.Prices)
				if len(hist) == 0 {
					continue
				}
				var rule MatchRule
				var gm genaiMatch
				if len(m.Match) > 0 && json.Unmarshal(m.Match, &gm) == nil {
					rule = gm.toRule()
				}
				if rule.Equals == "" && rule.StartsWith == "" && rule.EndsWith == "" && rule.Contains == "" && rule.Regex == "" && len(rule.Or) == 0 && len(rule.And) == 0 {
					rule = MatchRule{Equals: m.ID}
				}
				var variants []VariantRate
				for _, v := range m.PriceVariants {
					tier := ""
					if st := v.When["service_tier"]; st != "" {
						switch strings.ToLower(st) {
						case "fast", "priority":
							tier = "fast"
						case "ultrafast":
							tier = "ultrafast"
						case "flex":
							tier = "flex"
						}
					} else if strings.EqualFold(v.When["speed"], "fast") {
						tier = "fast"
					}
					if tier == "" {
						continue
					}
					if r, ok := parseGenAIRate(v.Prices); ok {
						variants = append(variants, VariantRate{
							Tier:       tier,
							Constraint: toConstraint(v.Constraint),
							Rate:       r,
						})
					}
				}
				models = append(models, ModelEntry{
					ID:       m.ID,
					Provider: p.ID,
					Match:    rule,
					History:  hist,
					Variants: variants,
				})
			}
		}
		sources = append(sources, "genai-prices")
	}

	if len(modelsDevRaw) > 0 {
		var providers map[string]modelsDevProvider
		if err := json.Unmarshal(modelsDevRaw, &providers); err != nil {
			return Catalog{}, err
		}
		// Build a temporary Book to skip IDs already covered by genai-prices.
		tmp := &Book{}
		tmp.SetCatalog(Catalog{Models: models})

		pIDs := make([]string, 0, len(providers))
		for pid := range providers {
			pIDs = append(pIDs, pid)
		}
		sort.Slice(pIDs, func(i, j int) bool {
			ri, rj := providerRank(pIDs[i]), providerRank(pIDs[j])
			if ri != rj {
				return ri < rj
			}
			return pIDs[i] < pIDs[j]
		})
		seen := map[string]bool{}
		for _, pid := range pIDs {
			p := providers[pid]
			mIDs := make([]string, 0, len(p.Models))
			for mid := range p.Models {
				mIDs = append(mIDs, mid)
			}
			sort.Strings(mIDs)
			for _, mid := range mIDs {
				m := p.Models[mid]
				if m.Cost == nil {
					continue
				}
				var inVal, outVal float64
				if m.Cost.Input != nil {
					inVal = *m.Cost.Input
				}
				if m.Cost.Output != nil {
					outVal = *m.Cost.Output
				}
				if inVal <= 0 && outVal <= 0 {
					continue
				}
				id := strings.TrimSpace(m.ID)
				if id == "" {
					id = mid
				}
				low := strings.ToLower(id)
				if seen[low] {
					continue
				}
				if tmp.findEntry(low) != nil {
					seen[low] = true
					continue
				}
				crVal := inVal
				if m.Cost.CacheRead != nil {
					crVal = *m.Cost.CacheRead
				}
				cwVal := inVal
				if m.Cost.CacheWrite != nil {
					cwVal = *m.Cost.CacheWrite
				}
				seen[low] = true
				models = append(models, ModelEntry{
					ID:       id,
					Provider: pid,
					Match:    MatchRule{Equals: id},
					History: []TimedRate{{
						Rate: Rate{
							Input:      inVal,
							CacheRead:  crVal,
							CacheWrite: cwVal,
							Output:     outVal,
						},
					}},
				})
			}
		}
		sources = append(sources, "models.dev")
	}

	if len(models) == 0 {
		return Catalog{}, errors.New("pricing feed contained no token-priced models")
	}
	return Catalog{
		UpdatedAt: now.UnixMilli(),
		Source:    strings.Join(sources, " + "),
		Models:    models,
	}, nil
}
