// Package client is a minimal streaming client for OpenAI-compatible chat servers.
//
// client.go implements the streaming chat-completions request (with the
// thinking-control fallback ladder), SSE parsing, usage accounting and the
// /models probe.
package client

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// StreamResult is the outcome of one streamed chat completion.
type StreamResult struct {
	Answer               string
	Reasoning            string
	ReasoningSeen        bool // server returned reasoning text or reasoning details
	ReasoningTokens      int
	ReasoningTokensSeen  bool // server reported completion_tokens_details.reasoning_tokens
	FinishReason         string
	Model                string
	CompletionTokens     int
	PromptTokens         int
	UsageSeen            bool  // server reported at least one usage token field
	PromptTokensSeen     bool  // server reported prompt_tokens (including 0)
	CompletionTokensSeen bool  // server reported completion_tokens (including 0)
	HTTPStatus           int   // non-200 HTTP status of the request, 0 otherwise
	TTFTMs               int64 // time to first content token, -1 when nothing streamed
	Error                string
	Attempts             int // requests sent: 1 normally, more after a thinking-flag rejection retry
}

// ChatRequest is one chat completion ask.
type ChatRequest struct {
	Model     string
	Prompt    string
	MaxTokens int
	Seed      int
	Thinking  bool
	// NoStorePromptCache sends prompt_cache_policy "no_store": the server may read its
	// prompt cache but stores nothing, so a benchmark starting from a fresh process
	// stays cold and every run reproduces the same output.
	NoStorePromptCache bool
}

type chatBody struct {
	Model         string          `json:"model"`
	Messages      []chatMessage   `json:"messages"`
	MaxTokens     int             `json:"max_tokens"`
	Temperature   float64         `json:"temperature"`
	TopP          float64         `json:"top_p"`
	Seed          int             `json:"seed"`
	Stream        bool            `json:"stream"`
	StreamOptions map[string]bool `json:"stream_options"`
	// ChatTemplateKwargs carries the thinking control — the portable
	// "enable_thinking" key most chat templates honour.
	ChatTemplateKwargs map[string]any `json:"chat_template_kwargs,omitempty"`
	// EnableThinking is the top-level fallback used with servers that reject
	// chat_template_kwargs.
	EnableThinking *bool `json:"enable_thinking,omitempty"`
	// PromptCachePolicy "no_store" keeps repeat benchmark runs cold.
	PromptCachePolicy string `json:"prompt_cache_policy,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chunk struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content          *string         `json:"content"`
			ReasoningContent *string         `json:"reasoning_content"`
			Reasoning        *string         `json:"reasoning"`
			ReasoningDetails json.RawMessage `json:"reasoning_details"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens            *int `json:"prompt_tokens"`
		CompletionTokens        *int `json:"completion_tokens"`
		ReasoningTokens         *int `json:"reasoning_tokens"`
		CompletionTokensDetails *struct {
			ReasoningTokens *int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Client talks to one OpenAI-compatible server.
type Client struct {
	BaseURL string // e.g. http://127.0.0.1:8731/v1
	APIKey  string
	HTTP    *http.Client
}

func New(baseURL, apiKey string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		HTTP: &http.Client{
			Transport: &http.Transport{
				// Bench runs can have dozens of workers per host; keep their
				// connections alive instead of re-dialing on every request.
				MaxIdleConnsPerHost: 256,
				TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
			},
			// No client-wide timeout: each request carries its own context deadline.
		},
	}
}

type thinkVariant int

const (
	thinkMinimal  thinkVariant = iota // chat_template_kwargs: {enable_thinking: bool}
	thinkTopLevel                     // top-level enable_thinking: false only (thinking-off servers)
	thinkStripped                     // no thinking fields at all
)

// isThinkingFlagRejection reports whether a failed request is an HTTP 400/422
// rejection of the thinking control fields. Only that is worth retrying with
// another payload shape; unrelated errors (bad model, context too long, thinking
// budget exceeded) fail immediately.
func isThinkingFlagRejection(res StreamResult) bool {
	if res.HTTPStatus != 400 && res.HTTPStatus != 422 {
		return false
	}
	low := strings.ToLower(res.Error)
	hasField := strings.Contains(low, "chat_template_kwargs") ||
		strings.Contains(low, "enable_thinking") ||
		strings.Contains(low, "thinking_mode") ||
		strings.Contains(low, "thinking")
	if !hasField {
		return false
	}
	for _, word := range []string{"unsupported", "unknown", "unrecognized", "unexpected", "not permitted", "not allowed", "extra"} {
		if strings.Contains(low, word) {
			return true
		}
	}
	return false
}

// ChatStream sends one streaming chat completion and assembles the reply.
// Token counts come from the final usage chunk when the server sends
// stream_options.include_usage; otherwise they fall back to chunk counting.
//
// Thinking control starts from the portable form: chat_template_kwargs:
// {enable_thinking: <bool>}. If the server rejects the thinking fields with
// HTTP 400 the request retries:
//   - thinking on: once with the flags stripped (no thinking fields);
//   - thinking off: once with top-level enable_thinking: false, then stripped.
func (c *Client) ChatStream(ctx context.Context, req ChatRequest) StreamResult {
	res := c.chatStreamOnce(ctx, req, thinkMinimal)
	res.Attempts = 1
	if !isThinkingFlagRejection(res) {
		return res
	}
	if req.Thinking {
		retry := c.chatStreamOnce(ctx, req, thinkStripped)
		retry.Attempts = 2
		return retry
	}
	retry := c.chatStreamOnce(ctx, req, thinkTopLevel)
	retry.Attempts = 2
	if !isThinkingFlagRejection(retry) {
		return retry
	}
	stripped := c.chatStreamOnce(ctx, req, thinkStripped)
	stripped.Attempts = 3
	return stripped
}

func (c *Client) chatStreamOnce(ctx context.Context, req ChatRequest, variant thinkVariant) StreamResult {
	res := StreamResult{TTFTMs: -1}
	body := chatBody{
		Model:         req.Model,
		Messages:      []chatMessage{{Role: "user", Content: req.Prompt}},
		MaxTokens:     req.MaxTokens,
		Temperature:   0,
		TopP:          1,
		Seed:          req.Seed,
		Stream:        true,
		StreamOptions: map[string]bool{"include_usage": true},
	}
	if req.NoStorePromptCache {
		body.PromptCachePolicy = "no_store"
	}
	switch variant {
	case thinkMinimal:
		body.ChatTemplateKwargs = map[string]any{"enable_thinking": req.Thinking}
	case thinkTopLevel:
		f := false
		body.EnableThinking = &f
	case thinkStripped:
		// no thinking fields at all
	}
	payload, err := json.Marshal(body)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		res.Error = err.Error()
		return res
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if c.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	t0 := time.Now()
	httpRes, err := c.HTTP.Do(httpReq)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer httpRes.Body.Close()
	if httpRes.StatusCode != 200 {
		res.HTTPStatus = httpRes.StatusCode
		b, _ := io.ReadAll(io.LimitReader(httpRes.Body, 2000))
		res.Error = fmt.Sprintf("HTTP %d: %s", httpRes.StatusCode, strings.TrimSpace(string(b)))
		return res
	}

	const maxEventSize = 4 * 1024 * 1024
	sc := bufio.NewScanner(httpRes.Body)
	sc.Buffer(make([]byte, 0, 64*1024), maxEventSize)
	var event []byte
	sawChunk := false
	deltaChunks := 0
	sawDone := false
	for sc.Scan() {
		// SSE joins data fields with LF and dispatches only on a blank line.
		if line := sc.Bytes(); len(line) != 0 {
			field, value, _ := bytes.Cut(line, []byte(":"))
			if string(field) != "data" {
				continue
			}
			value = bytes.TrimPrefix(value, []byte(" "))
			if len(event)+len(value) > maxEventSize {
				if res.Error == "" {
					res.Error = "SSE event exceeds 4 MiB"
				}
				break
			}
			event = append(event, value...)
			event = append(event, '\n')
			continue
		}
		data := bytes.TrimSpace(event)
		event = event[:0]
		if len(data) == 0 {
			continue
		}
		if string(data) == "[DONE]" {
			sawDone = true
			break
		}
		var ch chunk
		if err := json.Unmarshal(data, &ch); err != nil {
			if res.Error == "" {
				res.Error = "invalid SSE data in chat stream"
			}
			break
		}
		hasPayload := false
		if ch.Model != "" {
			res.Model = ch.Model
		}
		if ch.Usage != nil {
			if ch.Usage.PromptTokens != nil {
				res.PromptTokens = *ch.Usage.PromptTokens
				res.PromptTokensSeen = true
				res.UsageSeen = true
				hasPayload = true
			}
			if ch.Usage.CompletionTokens != nil {
				res.CompletionTokens = *ch.Usage.CompletionTokens
				res.CompletionTokensSeen = true
				res.UsageSeen = true
				hasPayload = true
			}
			if ch.Usage.ReasoningTokens != nil {
				res.ReasoningTokens = *ch.Usage.ReasoningTokens
				res.ReasoningTokensSeen = true
				res.UsageSeen = true
				hasPayload = true
			}
			if ch.Usage.CompletionTokensDetails != nil && ch.Usage.CompletionTokensDetails.ReasoningTokens != nil {
				res.ReasoningTokens = *ch.Usage.CompletionTokensDetails.ReasoningTokens
				res.ReasoningTokensSeen = true
				res.UsageSeen = true
				hasPayload = true
			}
		}
		if ch.Error != nil && ch.Error.Message != "" && res.Error == "" {
			res.Error = "stream error: " + ch.Error.Message
		}
		for _, choice := range ch.Choices {
			if choice.Delta.Content != nil && *choice.Delta.Content != "" {
				if res.Answer == "" {
					res.TTFTMs = time.Since(t0).Milliseconds()
				}
				res.Answer += *choice.Delta.Content
				deltaChunks++
				hasPayload = true
			}
			reasoningDelta := false
			if choice.Delta.ReasoningContent != nil && *choice.Delta.ReasoningContent != "" {
				res.Reasoning += *choice.Delta.ReasoningContent
				reasoningDelta = true
			} else if choice.Delta.Reasoning != nil && *choice.Delta.Reasoning != "" {
				res.Reasoning += *choice.Delta.Reasoning
				reasoningDelta = true
			}
			if hasReasoningDetails(choice.Delta.ReasoningDetails) {
				reasoningDelta = true
			}
			if reasoningDelta {
				res.ReasoningSeen = true
				deltaChunks++
				hasPayload = true
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				res.FinishReason = *choice.FinishReason
				hasPayload = true
			}
		}
		if hasPayload {
			sawChunk = true
		}
	}
	if sawDone {
		// Drain the rest of the response body so the HTTP transport can reuse the
		// connection for the next request (closing an unread body forces a new dial).
		_, _ = io.Copy(io.Discard, io.LimitReader(httpRes.Body, 64<<10))
	}
	if err := sc.Err(); err != nil && res.Error == "" {
		res.Error = err.Error()
	}
	if res.Error == "" && !sawChunk {
		res.Error = "stream produced no chunks"
	}
	if res.Error == "" && res.FinishReason == "" {
		res.Error = "stream ended without finish_reason"
	}
	if !res.CompletionTokensSeen {
		res.CompletionTokens = deltaChunks
	}
	return res
}

func hasReasoningDetails(raw json.RawMessage) bool {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return false
	}
	var values []json.RawMessage
	if err := json.Unmarshal(raw, &values); err == nil {
		return len(values) > 0
	}
	return true
}

// ModelsHTTPError is returned when /models responds with a non-200 HTTP status.
type ModelsHTTPError struct {
	StatusCode int
	Body       string
}

func (e *ModelsHTTPError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Body)
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}

// ModelsDecodeError is returned when /models answers with an unreadable body.
type ModelsDecodeError struct {
	Err error
}

func (e *ModelsDecodeError) Error() string { return "decoding /models response: " + e.Err.Error() }
func (e *ModelsDecodeError) Unwrap() error { return e.Err }

// ModelsProbe lists served models. A transport, status or decoding failure is
// returned so callers can distinguish an unreachable endpoint from a reachable
// one that simply served no models.
func (c *Client) ModelsProbe(ctx context.Context) ([]map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			return nil, uerr.Err
		}
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		return nil, &ModelsHTTPError{
			StatusCode: res.StatusCode,
			Body:       strings.TrimSpace(string(b)),
		}
	}
	var doc struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&doc); err != nil {
		return nil, &ModelsDecodeError{Err: err}
	}
	return doc.Data, nil
}
