package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

var (
	SimpleContentRequest = httptest.NewRequest("GET", "/?offset=0&count=5", nil)
	OffsetContentRequest = httptest.NewRequest("GET", "/?offset=5&count=5", nil)
)

func runRequest(t *testing.T, srv http.Handler, r *http.Request) (content []*ContentItem) {
	response := httptest.NewRecorder()
	srv.ServeHTTP(response, r)

	if response.Code != 200 {
		t.Fatalf("Response code is %d, want 200", response.Code)
		return
	}

	decoder := json.NewDecoder(response.Body)
	err := decoder.Decode(&content)
	if err != nil {
		t.Fatalf("couldn't decode Response json: %v", err)
	}

	return content
}

func TestResponseCount(t *testing.T) {
	content := runRequest(t, app, SimpleContentRequest)

	if len(content) != 5 {
		t.Fatalf("Got %d items back, want 5", len(content))
	}

}

func TestResponseOrder(t *testing.T) {
	content := runRequest(t, app, SimpleContentRequest)

	if len(content) != 5 {
		t.Fatalf("Got %d items back, want 5", len(content))
	}

	for i, item := range content {
		if Provider(item.Source) != DefaultConfig[i%len(DefaultConfig)].Type {
			t.Errorf(
				"Position %d: Got Provider %v instead of Provider %v",
				i, item.Source, DefaultConfig[i].Type,
			)
		}
	}
}

func TestOffsetResponseOrder(t *testing.T) {
	content := runRequest(t, app, OffsetContentRequest)

	if len(content) != 5 {
		t.Fatalf("Got %d items back, want 5", len(content))
	}

	for j, item := range content {
		i := j + 5
		if Provider(item.Source) != DefaultConfig[i%len(DefaultConfig)].Type {
			t.Errorf(
				"Position %d: Got Provider %v instead of Provider %v",
				i, item.Source, DefaultConfig[i].Type,
			)
		}
	}
}

type mockClient struct {
	getContentFn func(string, int) ([]*ContentItem, error)
}

func (m *mockClient) GetContent(userIP string, count int) ([]*ContentItem, error) {
	return m.getContentFn(userIP, count)
}

func newSuccessfulClient(source Provider) *mockClient {
	return &mockClient{
		getContentFn: func(_ string, count int) ([]*ContentItem, error) {
			items := make([]*ContentItem, count)
			for i := range items {
				items[i] = &ContentItem{
					ID:     strconv.Itoa(rand.Int()),
					Title:  "title",
					Source: string(source),
					Expiry: time.Now(),
				}
			}
			return items, nil
		},
	}
}

func newFailingClient() *mockClient {
	return &mockClient{
		getContentFn: func(string, int) ([]*ContentItem, error) {
			return nil, fmt.Errorf("provider unavailable")
		},
	}
}

func TestFallbackBehavior(t *testing.T) {
	tests := []struct {
		name            string
		clients         map[Provider]Client
		config          ContentMix
		count           int
		offset          int
		expectedCount   int
		expectedSources []Provider
	}{
		{
			name: "fallback used when primary fails",
			clients: map[Provider]Client{
				Provider1: newFailingClient(),
				Provider2: newSuccessfulClient(Provider2),
			},
			config:          ContentMix{{Type: Provider1, Fallback: &Provider2}},
			count:           1,
			expectedCount:   1,
			expectedSources: []Provider{Provider2},
		},
		{
			name: "graceful degradation when no fallback",
			clients: map[Provider]Client{
				Provider1: newSuccessfulClient(Provider1),
				Provider2: newFailingClient(),
			},
			config: ContentMix{
				{Type: Provider1, Fallback: nil},
				{Type: Provider2, Fallback: nil},
				{Type: Provider1, Fallback: nil},
			},
			count:           3,
			expectedCount:   1,
			expectedSources: []Provider{Provider1},
		},
		{
			name: "graceful degradation when both primary and fallback fail",
			clients: map[Provider]Client{
				Provider1: newSuccessfulClient(Provider1),
				Provider2: newFailingClient(),
				Provider3: newFailingClient(),
			},
			config: ContentMix{
				{Type: Provider1, Fallback: nil},
				{Type: Provider2, Fallback: &Provider3},
			},
			count:           2,
			expectedCount:   1,
			expectedSources: []Provider{Provider1},
		},
		{
			name: "empty result when first provider fails with no fallback",
			clients: map[Provider]Client{
				Provider1: newFailingClient(),
			},
			config:        ContentMix{{Type: Provider1, Fallback: nil}},
			count:         1,
			expectedCount: 0,
		},
		{
			name: "fallback chain across multiple positions",
			clients: map[Provider]Client{
				Provider1: newFailingClient(),
				Provider2: newSuccessfulClient(Provider2),
				Provider3: newSuccessfulClient(Provider3),
			},
			config: ContentMix{
				{Type: Provider1, Fallback: &Provider2},
				{Type: Provider1, Fallback: &Provider3},
			},
			count:           2,
			expectedCount:   2,
			expectedSources: []Provider{Provider2, Provider3},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testApp := App{ContentClients: tt.clients, Config: tt.config}
			url := fmt.Sprintf("/?offset=%d&count=%d", tt.offset, tt.count)
			req := httptest.NewRequest("GET", url, nil)
			response := httptest.NewRecorder()
			testApp.ServeHTTP(response, req)

			if response.Code != http.StatusOK {
				t.Fatalf("got status %d, want 200", response.Code)
			}

			var content []*ContentItem
			if err := json.NewDecoder(response.Body).Decode(&content); err != nil {
				t.Fatalf("failed to decode response: %v", err)
			}

			if len(content) != tt.expectedCount {
				t.Fatalf("got %d items, want %d", len(content), tt.expectedCount)
			}

			for i, expected := range tt.expectedSources {
				if Provider(content[i].Source) != expected {
					t.Errorf("position %d: got source %s, want %s", i, content[i].Source, expected)
				}
			}
		})
	}
}

func TestInvalidRequestParams(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{"missing count", "/?offset=0"},
		{"missing offset", "/?count=5"},
		{"missing both", "/"},
		{"negative count", "/?offset=0&count=-1"},
		{"negative offset", "/?offset=-1&count=5"},
		{"non-numeric count", "/?offset=0&count=abc"},
		{"non-numeric offset", "/?offset=abc&count=5"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tt.url, nil)
			response := httptest.NewRecorder()
			app.ServeHTTP(response, req)

			if response.Code != http.StatusBadRequest {
				t.Errorf("got status %d, want 400", response.Code)
			}
		})
	}
}

func TestCountZero(t *testing.T) {
	req := httptest.NewRequest("GET", "/?offset=0&count=0", nil)
	response := httptest.NewRecorder()
	app.ServeHTTP(response, req)

	if response.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", response.Code)
	}

	var content []*ContentItem
	if err := json.NewDecoder(response.Body).Decode(&content); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if len(content) != 0 {
		t.Fatalf("got %d items, want 0", len(content))
	}
}

func TestOffsetWrapsAroundConfig(t *testing.T) {
	req := httptest.NewRequest("GET", "/?offset=100&count=3", nil)
	content := runRequest(t, app, req)

	if len(content) != 3 {
		t.Fatalf("got %d items, want 3", len(content))
	}

	for j, item := range content {
		i := j + 100
		expected := DefaultConfig[i%len(DefaultConfig)].Type
		if Provider(item.Source) != expected {
			t.Errorf("position %d: got source %s, want %s", i, item.Source, expected)
		}
	}
}

func TestConcurrentFetch(t *testing.T) {
	slowClient := &mockClient{
		getContentFn: func(_ string, count int) ([]*ContentItem, error) {
			time.Sleep(50 * time.Millisecond)
			return []*ContentItem{{ID: "1", Source: "1", Expiry: time.Now()}}, nil
		},
	}

	testApp := App{
		ContentClients: map[Provider]Client{Provider1: slowClient},
		Config:         ContentMix{{Type: Provider1, Fallback: nil}},
	}

	req := httptest.NewRequest("GET", "/?offset=0&count=5", nil)
	start := time.Now()
	response := httptest.NewRecorder()
	testApp.ServeHTTP(response, req)
	elapsed := time.Since(start)

	if response.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", response.Code)
	}

	if elapsed > 200*time.Millisecond {
		t.Errorf("fetching took %v, expected concurrent execution under 200ms (sequential would be ~250ms)", elapsed)
	}
}
