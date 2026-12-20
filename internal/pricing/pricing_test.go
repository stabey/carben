package pricing

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stabey/carben/internal/config"
)

func almostEq(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestGenerateBuiltin(t *testing.T) {
	if os.Getenv("CARBEN_GEN_BUILTIN") != "1" {
		t.Skip("set CARBEN_GEN_BUILTIN=1 to refresh builtin.json from upstream feeds")
	}
	cat, err := Sync(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	cat.UpdatedAt = 0
	cat.Source = "builtin"
	if err := SaveCatalog("builtin.json", cat); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote builtin.json with %d model rules", len(cat.Models))
}

func TestBuiltinCatalogOffline(t *testing.T) {
	b := NewDefaultBook()
	info := b.Info()
	if info.ModelCount < 100 {
		t.Fatalf("expected embedded builtin catalog with >=100 models, got %+v", info)
	}
	// Spot check flagship models across Anthropic, OpenAI, Google, DeepSeek.
	for _, tc := range []struct {
		model string
		tier  string
		date  time.Time
	}{
		{"claude-opus-4-6", "", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		{"claude-sonnet-4-6", "", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		{"anthropic/claude-opus-4.6", "", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", "", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		{"gpt-5.4", "", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		{"gpt-5.4", "fast", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		{"o3", "", time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC)},
		{"o3", "", time.Date(2025, 7, 1, 12, 0, 0, 0, time.UTC)},
		{"gemini-2.5-pro", "", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		{"deepseek-chat", "", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
	} {
		r, ok := b.Lookup(tc.model, tc.tier, tc.date.Unix())
		if !ok || (r.Input == 0 && r.Output == 0) {
			t.Errorf("Lookup(%q, %q) = %+v, %v", tc.model, tc.tier, r, ok)
		}
	}
	// Verify historical price drop on o3 (2025-06-10: $10 -> $2 input).
	oldO3, _ := b.Lookup("o3", "", time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC).Unix())
	newO3, _ := b.Lookup("o3", "", time.Date(2025, 7, 1, 12, 0, 0, 0, time.UTC).Unix())
	if oldO3.Input <= newO3.Input {
		t.Errorf("expected o3 historical price drop, got old=%+v new=%+v", oldO3, newO3)
	}
}

func TestCompileHistoricalTierAndOverrides(t *testing.T) {
	genaiFixture := `[
		{
			"id": "openai",
			"models": [
				{
					"id": "o3",
					"match": {"or": [{"equals": "o3"}, {"equals": "o3-2025-04-16"}]},
					"prices": [
						{"prices": {"input_mtok": 10, "cache_read_mtok": 2.5, "output_mtok": 40}},
						{"constraint": {"start_date": "2025-06-10"}, "prices": {"input_mtok": 2, "cache_read_mtok": 0.5, "output_mtok": 8}}
					],
					"price_variants": [
						{"when": {"service_tier": "fast"}, "prices": {"input_mtok": 3.5, "cache_read_mtok": 0.875, "output_mtok": 14}},
						{"when": {"service_tier": "flex"}, "prices": {"input_mtok": 1, "cache_read_mtok": 0.25, "output_mtok": 4}}
					]
				}
			]
		},
		{
			"id": "anthropic",
			"models": [
				{
					"id": "claude-opus-4-6",
					"match": {"starts_with": "claude-opus-4-6"},
					"prices": {"input_mtok": {"base": 5, "tiers": [{"start": 200000, "price": 10}]}, "cache_read_mtok": 0.5, "cache_write_mtok": 6.25, "output_mtok": 25}
				},
				{
					"id": "claude-opus-5",
					"match": {"equals": "claude-opus-5"},
					"prices": {"input_mtok": 5, "cache_read_mtok": 0.5, "cache_write_mtok": 6.25, "output_mtok": 25},
					"price_variants": [
						{"when": {"speed": "fast"}, "prices": {"input_mtok": 10, "cache_read_mtok": 1, "cache_write_mtok": 12.5, "output_mtok": 50}}
					]
				}
			]
		},
		{
			"id": "deepseek",
			"models": [
				{
					"id": "deepseek-chat",
					"match": {"equals": "deepseek-chat"},
					"prices": [
						{"prices": {"input_mtok": 0.135, "cache_read_mtok": 0.035, "output_mtok": 0.55}},
						{"constraint": {"start_time": "00:30:00Z", "end_time": "16:30:00Z"}, "prices": {"input_mtok": 0.27, "cache_read_mtok": 0.07, "output_mtok": 1.1}}
					]
				}
			]
		}
	]`
	modelsDevFixture := `{
		"custom": {
			"id": "custom",
			"models": {
				"extra-coder": {"id": "extra-coder", "cost": {"input": 1.5, "output": 6, "cache_read": 0.15}}
			}
		}
	}`

	cat, err := CompileCatalog([]byte(genaiFixture), []byte(modelsDevFixture), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b := &Book{}
	b.SetCatalog(cat)

	// 1. Historical start_date
	rBefore, ok := b.Lookup("o3", "", time.Date(2025, 6, 9, 23, 0, 0, 0, time.UTC).Unix())
	if !ok || !almostEq(rBefore.Input, 10) || !almostEq(rBefore.Output, 40) {
		t.Fatalf("o3 before drop = %+v, %v", rBefore, ok)
	}
	rAfter, ok := b.Lookup("o3", "", time.Date(2025, 6, 10, 0, 0, 0, 0, time.UTC).Unix())
	if !ok || !almostEq(rAfter.Input, 2) || !almostEq(rAfter.Output, 8) || !almostEq(rAfter.CacheWrite, 2) {
		t.Fatalf("o3 after drop = %+v, %v", rAfter, ok)
	}

	// 2. Fast and Flex variants
	rFast, _ := b.Lookup("o3", "priority", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix())
	if !almostEq(rFast.Input, 3.5) || !almostEq(rFast.Output, 14) {
		t.Fatalf("o3 priority/fast = %+v", rFast)
	}
	rFlex, _ := b.Lookup("o3", "flex", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix())
	if !almostEq(rFlex.Input, 1) || !almostEq(rFlex.Output, 4) {
		t.Fatalf("o3 flex = %+v", rFlex)
	}
	// Claude Opus 4.6 fallback fast multiplier (6x -> $30/$150) vs Opus 5 explicit variant (2x -> $10/$50)
	rOpus46Fast, _ := b.Lookup("anthropic/claude-opus-4.6", "fast", 0)
	if !almostEq(rOpus46Fast.Input, 30) || !almostEq(rOpus46Fast.Output, 150) {
		t.Fatalf("opus 4.6 fast = %+v", rOpus46Fast)
	}
	rOpus5Fast, _ := b.Lookup("claude-opus-5", "fast", 0)
	if !almostEq(rOpus5Fast.Input, 10) || !almostEq(rOpus5Fast.Output, 50) {
		t.Fatalf("opus 5 fast = %+v", rOpus5Fast)
	}

	// 3. UTC peak/off-peak time window
	rPeak, _ := b.Lookup("deepseek-chat", "", time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC).Unix())
	rOff, _ := b.Lookup("deepseek-chat", "", time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC).Unix())
	if !almostEq(rPeak.Input, 0.27) || !almostEq(rOff.Input, 0.135) {
		t.Fatalf("deepseek peak=%+v off=%+v", rPeak, rOff)
	}

	// 4. Merged models.dev fallback
	rExtra, ok := b.Lookup("extra-coder", "", 0)
	if !ok || !almostEq(rExtra.Input, 1.5) || !almostEq(rExtra.CacheWrite, 1.5) || !almostEq(rExtra.CacheRead, 0.15) {
		t.Fatalf("models.dev extra = %+v, %v", rExtra, ok)
	}

	// 5. Net cache savings calculation (accounting for 1.25x cache write surcharge)
	rOpus, _ := b.Lookup("claude-opus-4-6", "", 0)
	cost, uncached := rOpus.Cost(100_000, 1_000_000, 200_000, 50_000)
	// cost = 0.5 + 0.5 + 1.25 + 1.25 = 3.50; uncached = 6.5 + 1.25 = 7.75; saved = 4.25
	if !almostEq(cost, 3.50) || !almostEq(uncached-cost, 4.25) {
		t.Fatalf("cost=%.4f saved=%.4f", cost, uncached-cost)
	}

	// 6. Custom overrides (exact, wildcard, and tier-specific)
	b.SetOverrides([]config.ModelPrice{
		{Model: "internal-*", Input: 2, CacheRead: 0.2, CacheWrite: 2, Output: 8},
		{Model: "o3:fast", Input: 9, CacheRead: 1, CacheWrite: 9, Output: 36},
	})
	rWild, ok := b.Lookup("internal-carbon-v1", "", 0)
	if !ok || !almostEq(rWild.Input, 2) || !almostEq(rWild.Output, 8) {
		t.Fatalf("wildcard override = %+v, %v", rWild, ok)
	}
	rTierOv, ok := b.Lookup("o3", "fast", 0)
	if !ok || !almostEq(rTierOv.Input, 9) || !almostEq(rTierOv.Output, 36) {
		t.Fatalf("tier override = %+v, %v", rTierOv, ok)
	}
}

func TestSyncFromURLsAndLoadFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/genai":
			_, _ = w.Write([]byte(`[{"id":"openai","models":[{"id":"test-m","match":{"equals":"test-m"},"prices":{"input_mtok":2,"output_mtok":8}}]}]`))
		case "/modelsdev":
			_, _ = w.Write([]byte(`{"p":{"id":"p","models":{"m2":{"id":"m2","cost":{"input":1,"output":4}}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	cat, err := syncFromURLs(context.Background(), dir, srv.URL+"/genai", srv.URL+"/modelsdev")
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Models) != 2 || cat.Source != "genai-prices + models.dev" {
		t.Fatalf("synced catalog = %+v", cat)
	}
	b := &Book{}
	if err := b.LoadFile(filepath.Join(dir, "prices.json")); err != nil {
		t.Fatal(err)
	}
	if r, ok := b.Lookup("m2", "", 0); !ok || !almostEq(r.Output, 4) {
		t.Fatalf("reloaded m2 = %+v, %v", r, ok)
	}
}
