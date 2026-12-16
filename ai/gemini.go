// Package ai is the AI provider behind a small interface, so it can be swapped and faked in tests. The key is
// sent in a header, never in a URL or a response.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/httpclient"
)

const (
	GeminiBaseURL  = "https://generativelanguage.googleapis.com/v1beta"
	requestTimeout = 30 * time.Second
)

// Client returns the model's JSON answer for a prompt, parsed into raw JSON.
type Client interface {
	Model() string
	GenerateJSON(ctx context.Context, prompt string, schema any) (json.RawMessage, error)
}

// Error is a failed AI request. Retryable failures (rate limit, server error, timeout, unreadable answer) are worth
// trying again.
type Error struct {
	Message     string
	IsRetryable bool
}

func (e *Error) Error() string { return e.Message }

type Gemini struct {
	apiKey  string
	model   string
	baseURL string
}

func NewGemini(apiKey, model, baseURL string) *Gemini {
	if baseURL == "" {
		baseURL = GeminiBaseURL
	}

	return &Gemini{apiKey: apiKey, model: model, baseURL: strings.TrimRight(baseURL, "/")}
}

func (g *Gemini) IsConfigured() bool { return g.apiKey != "" }

func (g *Gemini) Model() string { return g.model }

func (g *Gemini) GenerateJSON(ctx context.Context, prompt string, schema any) (json.RawMessage, error) {
	if !g.IsConfigured() {
		return nil, errors.New("ai: the Gemini API key is not set (GEMINI_API_KEY)")
	}

	endpoint := fmt.Sprintf("%s/models/%s:generateContent", g.baseURL, url.PathEscape(g.model))
	body := map[string]any{
		"contents": []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": prompt}}}},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"responseSchema":   schema,
			"temperature":      0.2,
		},
	}

	response, err := httpclient.JSON(body).
		Header("x-goog-api-key", g.apiKey).
		Timeout(requestTimeout).
		Post(ctx, endpoint)
	if err != nil {
		return nil, &Error{Message: fmt.Sprintf("Gemini request failed: %v", err), IsRetryable: true}
	}
	if !response.Successful() {
		isRetryable := response.Status == http.StatusTooManyRequests || response.Status >= http.StatusInternalServerError

		return nil, &Error{Message: fmt.Sprintf("Gemini answered HTTP %d", response.Status), IsRetryable: isRetryable}
	}

	return readAnswer(response)
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
}

func readAnswer(response *httpclient.Response) (json.RawMessage, error) {
	decoded, err := response.JSON[geminiResponse]()
	if err != nil {
		return nil, &Error{Message: "Gemini answered with a body that is not JSON", IsRetryable: true}
	}

	finishReason := "unknown"
	var text strings.Builder
	if len(decoded.Candidates) > 0 {
		candidate := decoded.Candidates[0]
		finishReason = candidate.FinishReason
		for _, part := range candidate.Content.Parts {
			text.WriteString(part.Text)
		}
	}
	if text.Len() == 0 {
		return nil, &Error{Message: fmt.Sprintf("Gemini returned no text (finish reason %s)", finishReason), IsRetryable: true}
	}
	if !json.Valid([]byte(text.String())) {
		return nil, &Error{Message: "Gemini returned text that is not valid JSON", IsRetryable: true}
	}

	return json.RawMessage(text.String()), nil
}
