package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/stabey/carben/internal/paths"
	"github.com/stabey/carben/internal/uitext"
)

const (
	GenAIPricesURL = "https://raw.githubusercontent.com/pydantic/genai-prices/main/prices/new_data/v2/data_slim.json"
	ModelsDevURL   = "https://models.dev/api.json"
	maxFeedBytes   = 16 << 20
)

// Sync downloads fresh model pricing data from genai-prices and models.dev,
// compiles them into Carben's normalized catalog, and saves data/prices.json.
func Sync(ctx context.Context, dataDir string) (Catalog, error) {
	return syncFromURLs(ctx, dataDir, GenAIPricesURL, ModelsDevURL)
}

func syncFromURLs(ctx context.Context, dataDir, genaiURL, modelsDevURL string) (Catalog, error) {
	client := &http.Client{Timeout: 20 * time.Second}
	var (
		genaiRaw, modelsDevRaw []byte
		genaiErr, modelsDevErr error
		wg                     sync.WaitGroup
	)
	fetch := func(url string, dst *[]byte, dstErr *error) {
		defer wg.Done()
		if url == "" {
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			*dstErr = err
			return
		}
		req.Header.Set("User-Agent", "Carben/1.0")
		resp, err := client.Do(req)
		if err != nil {
			*dstErr = err
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			*dstErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			return
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes))
		if err != nil {
			*dstErr = err
			return
		}
		*dst = body
	}

	wg.Add(2)
	go fetch(genaiURL, &genaiRaw, &genaiErr)
	go fetch(modelsDevURL, &modelsDevRaw, &modelsDevErr)
	wg.Wait()

	if len(genaiRaw) == 0 && len(modelsDevRaw) == 0 {
		return Catalog{}, fmt.Errorf(uitext.Pick("更新价格表失败（genai-prices: %v；models.dev: %v）", "Could not update prices (genai-prices: %v, models.dev: %v)"), genaiErr, modelsDevErr)
	}
	cat, err := CompileCatalog(genaiRaw, modelsDevRaw, time.Now())
	if err != nil {
		return Catalog{}, fmt.Errorf(uitext.Pick("解析价格表失败：%w", "Could not parse prices: %w"), err)
	}
	if dataDir != "" {
		if err := SaveCatalog(paths.Pricing(dataDir), cat); err != nil {
			return Catalog{}, err
		}
	}
	return cat, nil
}

// SaveCatalog writes cat atomically to path.
func SaveCatalog(path string, cat Catalog) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(cat)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "prices.json.*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}
