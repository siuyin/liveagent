package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTavilySearchMissingAPIKey(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "")

	_, err := tavilySearch("weather in New York", nil)
	if err == nil {
		t.Fatal("expected error when TAVILY_API_KEY is unset, got nil")
	}
	if !strings.Contains(err.Error(), "TAVILY_API_KEY not set") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestTavilySearchSuccess(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "test-key-123")

	var gotBody map[string]any
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content type = %q, want application/json", ct)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("unmarshal body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"answer": "It is 21 degrees in New York.",
			"results": [
				{"title": "NYC Weather", "url": "https://example.com/nyc", "content": "Sunny intervals", "score": 0.95},
				{"title": "Weather History", "url": "https://example.com/history", "content": "Seasonal averages", "score": 0.88}
			]
		}`))
	}))
	defer mockServer.Close()

	t.Setenv("TAVILY_BASE_URL", mockServer.URL)

	result, err := tavilySearch("weather in New York", mockServer.Client())
	if err != nil {
		t.Fatalf("tavilySearch: %v", err)
	}
	if result.Answer != "It is 21 degrees in New York." {
		t.Errorf("answer = %q", result.Answer)
	}
	if len(result.Results) != 2 || result.Results[0].Title != "NYC Weather" || result.Results[0].Score != 0.95 {
		t.Errorf("results = %+v", result.Results)
	}

	if gotBody["api_key"] != "test-key-123" || gotBody["query"] != "weather in New York" {
		t.Errorf("request api_key/query = %v/%v", gotBody["api_key"], gotBody["query"])
	}
	if gotBody["include_answer"] != true || gotBody["search_depth"] != "basic" {
		t.Errorf("request include_answer/search_depth = %v/%v", gotBody["include_answer"], gotBody["search_depth"])
	}
}

func TestTavilySearchHTTPError(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "test-key-123")

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer mockServer.Close()

	t.Setenv("TAVILY_BASE_URL", mockServer.URL)

	_, err := tavilySearch("weather in New York", mockServer.Client())
	if err == nil {
		t.Fatal("expected error for non-200 status, got nil")
	}
	if !strings.Contains(err.Error(), "status 429") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestHandleTavilySearchMissingQuery(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "test-key-123")

	if _, err := handleTavilySearch(map[string]any{}); err == nil {
		t.Fatal("expected error for missing query, got nil")
	}
	if _, err := cannedTavilySearch(map[string]any{"query": "  "}); err == nil {
		t.Fatal("expected error for blank query, got nil")
	}
}
