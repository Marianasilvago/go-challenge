package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"sync"
)

type App struct {
	ContentClients map[Provider]Client
	Config         ContentMix
}

type fetchResult struct {
	item *ContentItem
	err  error
}

func (a App) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	log.Printf("%s %s", req.Method, req.URL.String())

	count, offset, err := parseRequestParams(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	sequence := resolveProviderSequence(a.Config, offset, count)
	items := a.fetchContentWithFallback(sequence, req.RemoteAddr)
	writeJSONResponse(w, items)
}

func parseRequestParams(req *http.Request) (int, int, error) {
	countStr := req.URL.Query().Get("count")
	offsetStr := req.URL.Query().Get("offset")

	if countStr == "" || offsetStr == "" {
		return 0, 0, fmt.Errorf("count and offset are required")
	}

	count, err := strconv.Atoi(countStr)
	if err != nil || count < 0 {
		return 0, 0, fmt.Errorf("invalid count parameter")
	}

	offset, err := strconv.Atoi(offsetStr)
	if err != nil || offset < 0 {
		return 0, 0, fmt.Errorf("invalid offset parameter")
	}

	return count, offset, nil
}

func resolveProviderSequence(config ContentMix, offset, count int) []ContentConfig {
	if len(config) == 0 || count == 0 {
		return nil
	}
	sequence := make([]ContentConfig, count)
	for i := 0; i < count; i++ {
		sequence[i] = config[(offset+i)%len(config)]
	}
	return sequence
}

func (a App) fetchContentWithFallback(sequence []ContentConfig, userIP string) []*ContentItem {
	if len(sequence) == 0 {
		return []*ContentItem{}
	}

	results := make([]fetchResult, len(sequence))
	var wg sync.WaitGroup

	for i, cfg := range sequence {
		wg.Add(1)
		go func(index int, cfg ContentConfig) {
			defer wg.Done()
			item, err := a.fetchFromProvider(cfg.Type, userIP)
			if err != nil && cfg.Fallback != nil {
				item, err = a.fetchFromProvider(*cfg.Fallback, userIP)
			}
			results[index] = fetchResult{item: item, err: err}
		}(i, cfg)
	}

	wg.Wait()

	items := make([]*ContentItem, 0, len(sequence))
	for _, r := range results {
		if r.err != nil {
			break
		}
		items = append(items, r.item)
	}

	return items
}

func (a App) fetchFromProvider(provider Provider, userIP string) (*ContentItem, error) {
	client, ok := a.ContentClients[provider]
	if !ok {
		return nil, fmt.Errorf("no client for provider %s", provider)
	}

	content, err := client.GetContent(userIP, 1)
	if err != nil {
		return nil, fmt.Errorf("provider %s fetch failed: %w", provider, err)
	}

	if len(content) == 0 {
		return nil, fmt.Errorf("provider %s returned no content", provider)
	}

	return content[0], nil
}

func writeJSONResponse(w http.ResponseWriter, items []*ContentItem) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(items)
}
