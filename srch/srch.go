// Package srch provides Tavily web search for question-answering agents:
// query the Tavily API and shape results for model consumption.
package srch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// tavilyResult is one web search result from the Tavily API.
type tavilyResult struct {
	Title   string  `json:"title"`
	URL     string  `json:"url"`
	Content string  `json:"content"`
	Score   float64 `json:"score"`
}

// tavilySearchResponse is the slice of the Tavily API response the
// assistant answers from.
type tavilySearchResponse struct {
	Answer  string         `json:"answer"`
	Results []tavilyResult `json:"results"`
}

// tavilySearch queries the Tavily search API (POST /search) with a basic
// search and an included answer. The API key comes from TAVILY_API_KEY;
// TAVILY_BASE_URL overrides the endpoint (used by tests against stubs).
func tavilySearch(query string, client *http.Client) (tavilySearchResponse, error) {
	apiKey := os.Getenv("TAVILY_API_KEY")
	if apiKey == "" {
		return tavilySearchResponse{}, errors.New("TAVILY_API_KEY not set")
	}

	baseURL := os.Getenv("TAVILY_BASE_URL")
	if baseURL == "" {
		baseURL = "https://api.tavily.com/search"
	}

	if client == nil {
		client = http.DefaultClient
	}

	body, err := json.Marshal(map[string]any{
		"api_key":        apiKey,
		"query":          query,
		"search_depth":   "basic",
		"include_answer": true,
		"max_results":    5,
	})
	if err != nil {
		return tavilySearchResponse{}, err
	}

	req, err := http.NewRequest(http.MethodPost, baseURL, bytes.NewReader(body))
	if err != nil {
		return tavilySearchResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return tavilySearchResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return tavilySearchResponse{}, fmt.Errorf("tavily search failed: status %d", resp.StatusCode)
	}

	var result tavilySearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return tavilySearchResponse{}, err
	}

	return result, nil
}

// HandleTavilySearch is the reg handler for the tavily_search tool: it
// runs a web search for the model's query and shapes the result for the
// model to answer from.
func HandleTavilySearch(args map[string]any) (map[string]any, error) {
	query, _ := args["query"].(string)
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("tavily_search: query is required")
	}

	result, err := tavilySearch(query, nil)
	if err != nil {
		return nil, err
	}

	return tavilyResponseMap(result), nil
}

// CannedTavilySearch is the fake-mode stand-in for HandleTavilySearch:
// a canned answer with no network or API key required.
func CannedTavilySearch(args map[string]any) (map[string]any, error) {
	query, _ := args["query"].(string)
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("tavily_search: query is required")
	}

	return map[string]any{
		"answer": fmt.Sprintf("Stub answer for: %s.", query),
		"results": []map[string]any{
			{"title": "Stub result", "url": "https://example.com/stub", "content": "Canned search result.", "score": 0.95},
		},
	}, nil
}

// tavilyResponseMap shapes a search response for the model: the included
// answer plus each result's title, URL, content, and score.
func tavilyResponseMap(result tavilySearchResponse) map[string]any {
	results := make([]map[string]any, 0, len(result.Results))
	for _, r := range result.Results {
		results = append(results, map[string]any{
			"title":   r.Title,
			"url":     r.URL,
			"content": r.Content,
			"score":   r.Score,
		})
	}

	return map[string]any{"answer": result.Answer, "results": results}
}
