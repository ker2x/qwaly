// client_test.go verifies request bodies (thinking flags, sampling fields,
// prompt-cache policy), the HTTP 400 fallback ladder and /metrics parsing.

package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
)

func sseOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
}

// TestChatRequestThinkingFlags checks the first-attempt body: chat_template_kwargs
// carries exactly {"enable_thinking": <bool>} (no 'thinking'/'thinking_mode' keys,
// which halogen rejects with HTTP 400), plus the fixed sampling fields.
func TestChatRequestThinkingFlags(t *testing.T) {
	for _, think := range []bool{true, false} {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
			sseOK(w)
		}))
		res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234, Thinking: think})
		srv.Close()
		if res.Error != "" {
			t.Fatalf("think=%v: %s", think, res.Error)
		}
		ctk, ok := got["chat_template_kwargs"].(map[string]any)
		if !ok || len(ctk) != 1 || ctk["enable_thinking"] != think {
			t.Errorf("think=%v: chat_template_kwargs=%v", think, got["chat_template_kwargs"])
		}
		if got["temperature"] != 0.0 || got["top_p"] != 1.0 || got["seed"] != 1234.0 {
			t.Errorf("sampling fields: temp=%v top_p=%v seed=%v", got["temperature"], got["top_p"], got["seed"])
		}
		if res.Attempts != 1 {
			t.Errorf("think=%v: attempts=%d", think, res.Attempts)
		}
	}
}

// TestHalogenStyleServerNoBadRequest: a server that accepts only enable_thinking
// inside chat_template_kwargs (like halogen) gets exactly one request per item.
func TestHalogenStyleServerNoBadRequest(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		if ctk, ok := body["chat_template_kwargs"].(map[string]any); ok {
			for k := range ctk {
				if k != "enable_thinking" {
					w.WriteHeader(400)
					_, _ = w.Write([]byte(`{"error":{"message":"chat_template_kwargs contains unsupported key(s)"}}`))
					return
				}
			}
		}
		sseOK(w)
	}))
	defer srv.Close()
	for _, think := range []bool{true, false} {
		res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234, Thinking: think})
		if res.Error != "" || res.Attempts != 1 {
			t.Errorf("think=%v: error=%q attempts=%d", think, res.Error, res.Attempts)
		}
	}
	if len(bodies) != 2 {
		t.Errorf("expected 2 requests total, got %d", len(bodies))
	}
}

// TestThinkingFallbackLadder: a server that rejects every thinking field (400):
// thinking on falls back to stripped (2 attempts); thinking off falls back to
// top-level enable_thinking:false, then stripped (3 attempts).
func TestThinkingFallbackLadder(t *testing.T) {
	rejectAll := func(bodies *[]map[string]any) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			*bodies = append(*bodies, body)
			_, hasCtk := body["chat_template_kwargs"]
			_, hasTop := body["enable_thinking"]
			if hasCtk || hasTop {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":{"message":"unsupported thinking field"}}`))
				return
			}
			sseOK(w)
		}))
	}

	var on []map[string]any
	srv := rejectAll(&on)
	res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234, Thinking: true})
	srv.Close()
	if res.Error != "" || res.Attempts != 2 || len(on) != 2 {
		t.Fatalf("thinking on: error=%q attempts=%d requests=%d", res.Error, res.Attempts, len(on))
	}
	if _, has := on[1]["chat_template_kwargs"]; has {
		t.Errorf("stripped retry carries chat_template_kwargs: %v", on[1])
	}

	var off []map[string]any
	srv = rejectAll(&off)
	res = New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234, Thinking: false})
	srv.Close()
	if res.Error != "" || res.Attempts != 3 || len(off) != 3 {
		t.Fatalf("thinking off: error=%q attempts=%d requests=%d", res.Error, res.Attempts, len(off))
	}
	if off[1]["enable_thinking"] != false {
		t.Errorf("second attempt should be top-level enable_thinking:false, got %v", off[1])
	}
	if _, has := off[1]["chat_template_kwargs"]; has {
		t.Errorf("second attempt should not carry chat_template_kwargs: %v", off[1])
	}
	if _, has := off[2]["enable_thinking"]; has {
		t.Errorf("third attempt should be stripped: %v", off[2])
	}
}

// TestPromptCachePolicy checks that prompt_cache_policy "no_store" is sent when asked
// for (the benchmark default) and absent otherwise.
func TestPromptCachePolicy(t *testing.T) {
	for _, noStore := range []bool{true, false} {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
			sseOK(w)
		}))
		res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234, NoStorePromptCache: noStore})
		srv.Close()
		if res.Error != "" {
			t.Fatalf("noStore=%v: %s", noStore, res.Error)
		}
		v, has := got["prompt_cache_policy"]
		if noStore && v != "no_store" {
			t.Errorf("noStore=true: prompt_cache_policy=%v", v)
		}
		if !noStore && has {
			t.Errorf("noStore=false: prompt_cache_policy present: %v", v)
		}
	}
}

func TestMetricsParse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/metrics" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("# HELP x y\n# TYPE x gauge\nllamacpp:prompt_tokens_total 250727\nllamacpp:prompt_seconds_total 294.3308\nhalogen:requests_total 1866\n"))
	}))
	defer srv.Close()
	// BaseURL carries the /v1 suffix; /metrics lives at the host root.
	m, err := New(srv.URL+"/v1", "").Metrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if m["llamacpp:prompt_tokens_total"] != 250727 || m["llamacpp:prompt_seconds_total"] != 294.3308 || m["halogen:requests_total"] != 1866 {
		t.Errorf("metrics = %v", m)
	}
	if _, ok := m["x"]; ok {
		t.Error("comment lines must be skipped")
	}
}

func TestMetricsStripsLabelsAndSumsSeries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("llamacpp:tokens_predicted_total{slot=\"0\"} 10\nllamacpp:tokens_predicted_total{slot=\"1\"} 15\nother 2\nother 3\n"))
	}))
	defer srv.Close()
	m, err := New(srv.URL+"/v1", "").Metrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if m["llamacpp:tokens_predicted_total"] != 25 {
		t.Errorf("labelled series should sum under the metric name: %v", m)
	}
	if m["other"] != 5 {
		t.Errorf("duplicate series should sum: %v", m)
	}
	if _, ok := m[`llamacpp:tokens_predicted_total{slot="0"}`]; ok {
		t.Errorf("label text must not remain in the metric key: %v", m)
	}
}

func TestMetricsParsesQuotedLabelValues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`llamacpp:tokens_predicted_total{slot="a b"} 10
llamacpp:tokens_predicted_total{slot="c } d"} 15
llamacpp:tokens_predicted_total{slot="quote \" and \\ slash"} 5
broken{label="unterminated} 100
other 2
other 3
`))
	}))
	defer srv.Close()
	m, err := New(srv.URL+"/v1", "").Metrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := m["llamacpp:tokens_predicted_total"]; got != 30 {
		t.Errorf("quoted label values: got %v, want 30; metrics = %v", got, m)
	}
	if _, ok := m["broken"]; ok {
		t.Error("an unterminated label set should be skipped")
	}
	if got := m["other"]; got != 5 {
		t.Errorf("unlabelled series: got %v, want 5", got)
	}
}

func TestReasoningOnlyStreamIsNotAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"think \"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"more\"},\"finish_reason\":\"length\"}]}\n\n" +
				"data: [DONE]\n\n"))
	}))
	defer srv.Close()
	res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234})
	if res.Error != "" {
		t.Fatalf("reasoning-only stream reported error: %q", res.Error)
	}
	if res.Reasoning != "think more" || res.Answer != "" {
		t.Errorf("unexpected text: reasoning=%q answer=%q", res.Reasoning, res.Answer)
	}
	if res.FinishReason != "length" || res.UsageSeen {
		t.Errorf("finish=%q usageSeen=%v", res.FinishReason, res.UsageSeen)
	}
	if res.CompletionTokens != 2 {
		t.Errorf("fallback completion tokens = %d, want 2 (reasoning deltas counted)", res.CompletionTokens)
	}
}

func TestReasoningMetadataDetected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"reasoning\":\"think \"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"reasoning\":\"more\",\"reasoning_details\":[{\"type\":\"reasoning.text\",\"text\":\"more\"}]},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":22,\"completion_tokens_details\":{\"reasoning_tokens\":18}}}\n\n" +
				"data: [DONE]\n\n"))
	}))
	defer srv.Close()
	res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 64, Seed: 1234, Thinking: false})
	if res.Error != "" {
		t.Fatalf("reasoning metadata stream reported error: %q", res.Error)
	}
	if res.Reasoning != "think more" || !res.ReasoningSeen {
		t.Errorf("reasoning = %q, seen = %v; want accumulated reasoning and seen=true", res.Reasoning, res.ReasoningSeen)
	}
	if !res.ReasoningTokensSeen || res.ReasoningTokens != 18 {
		t.Errorf("reasoning tokens = %d, seen = %v; want 18 and seen=true", res.ReasoningTokens, res.ReasoningTokensSeen)
	}
	if res.CompletionTokens != 22 || !res.UsageSeen {
		t.Errorf("completion tokens = %d, usage seen = %v; want 22 and true", res.CompletionTokens, res.UsageSeen)
	}
}

func TestHasReasoningDetails(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{raw: "", want: false},
		{raw: "null", want: false},
		{raw: "[]", want: false},
		{raw: `[{"type":"reasoning.text"}]`, want: true},
		{raw: `{"type":"reasoning.text"}`, want: true},
	} {
		if got := hasReasoningDetails(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("hasReasoningDetails(%s) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

// TestStreamDrainsAfterDoneForKeepAlive: a body closed with unread bytes after
// [DONE] forces a new connection; draining should let the next request reuse it.
func TestStreamDrainsAfterDoneForKeepAlive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\ntrailing bytes\n"))
	}))
	defer srv.Close()
	cli := New(srv.URL, "")
	req := ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234}
	if res := cli.ChatStream(context.Background(), req); res.Error != "" {
		t.Fatal(res.Error)
	}
	var reused bool
	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused },
	}
	ctx := httptrace.WithClientTrace(context.Background(), trace)
	if res := cli.ChatStream(ctx, req); res.Error != "" {
		t.Fatal(res.Error)
	}
	if !reused {
		t.Error("HTTP connection was not reused after [DONE]; response body was not drained")
	}
}

func TestModelsProbeErrorsAndEmptyList(t *testing.T) {
	t.Run("non-200", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("bad gateway upstream"))
		}))
		defer srv.Close()
		models, err := New(srv.URL+"/v1", "").ModelsProbe(context.Background())
		var httpErr *ModelsHTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadGateway ||
			!strings.Contains(httpErr.Body, "bad gateway upstream") {
			t.Fatalf("models=%v err=%v, want *ModelsHTTPError with status 502 and body", models, err)
		}
		if !strings.Contains(err.Error(), "HTTP 502") || !strings.Contains(err.Error(), "bad gateway upstream") {
			t.Fatalf("error text = %q", err.Error())
		}
	})
	t.Run("malformed JSON", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("not json"))
		}))
		defer srv.Close()
		_, err := New(srv.URL+"/v1", "").ModelsProbe(context.Background())
		var decodeErr *ModelsDecodeError
		if !errors.As(err, &decodeErr) {
			t.Fatalf("malformed /models JSON error = %v, want *ModelsDecodeError", err)
		}
	})
	t.Run("transport failure", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL
		srv.Close()
		if _, err := New(url+"/v1", "").ModelsProbe(context.Background()); err == nil {
			t.Fatal("closed server should return a transport error")
		}
	})
	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := New("http://127.0.0.1:1/v1", "").ModelsProbe(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled /models probe error = %v, want context.Canceled", err)
		}
	})
	t.Run("reachable with empty list", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[]}`))
		}))
		defer srv.Close()
		models, err := New(srv.URL+"/v1", "").ModelsProbe(context.Background())
		if err != nil {
			t.Fatalf("empty data should not be an error: %v", err)
		}
		if len(models) != 0 {
			t.Fatalf("models = %v, want empty", models)
		}
	})
}

func TestMetadataOnlyChunksAreAnError(t *testing.T) {
	streams := []string{
		"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\ndata: [DONE]\n\n",
		"data: {\"choices\":[]}\n\ndata: [DONE]\n\n",
		"data: {\"model\":\"m\"}\n\ndata: [DONE]\n\n",
		"data: {\"choices\":[{\"delta\":{\"content\":\"\"}}]}\n\ndata: [DONE]\n\n",
	}
	for _, body := range streams {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(body))
		}))
		res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234})
		srv.Close()
		if res.Error != "stream produced no chunks" {
			t.Errorf("stream %q: error = %q, want stream produced no chunks", body, res.Error)
		}
	}
}

func TestMultilineSSE(t *testing.T) {
	const events = "event: message\n" +
		"data: {\"choices\":[\n" +
		": keepalive\n" +
		"data:{\"delta\":{\"content\":\"café\"}}]}\n\n" +
		"data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"usage\":\n" +
		"data: {\"completion_tokens\":7}}\n\n" +
		"data: [DONE]\n\n"
	for _, eol := range []string{"\n", "\r\n"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.ReplaceAll(events, "\n", eol)))
		}))
		res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16})
		srv.Close()
		if res.Error != "" || res.Answer != "café" || res.FinishReason != "stop" ||
			!res.CompletionTokensSeen || res.CompletionTokens != 7 {
			t.Errorf("line ending %q: %+v", eol, res)
		}
	}
}

func TestInvalidEventBeforeFinish(t *testing.T) {
	const body = "data: {\"choices\":[{\"delta\":{\"content\":\"1\"}}]}\n\n" +
		"data: {\"choices\":bad}\n\n" +
		"data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16})
	if res.Answer != "1" || res.Error != "invalid SSE data in chat stream" {
		t.Fatalf("partial response: %+v", res)
	}
}

func TestSSEEventBoundaries(t *testing.T) {
	const finish = "data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n"
	for _, tc := range []struct {
		name, body, wantError string
	}{
		{"unfinished at EOF", finish, "stream produced no chunks"},
		{"blank line separates fragments", "data: {\"choices\":\n\ndata: [{\"finish_reason\":\"stop\"}]}\n\n", "invalid SSE data in chat stream"},
		{"oversized event", strings.Repeat("data: "+strings.Repeat("x", 1024)+"\n", 4096) + "\n", "SSE event exceeds 4 MiB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p"})
			if res.Error != tc.wantError {
				t.Errorf("error = %q, want %q", res.Error, tc.wantError)
			}
		})
	}
}

func TestFinishOnlyChunkIsValid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234})
	if res.Error != "" || res.FinishReason != "stop" {
		t.Errorf("finish-only stream: error=%q finish=%q", res.Error, res.FinishReason)
	}
}

func TestMissingFinishReasonIsAnError(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "clean EOF", body: "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"},
		{name: "done without finish", body: "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234})
			if res.Error != "stream ended without finish_reason" {
				t.Errorf("error = %q, want missing-finish error", res.Error)
			}
			if res.Answer != "hello" {
				t.Errorf("answer = %q, want hello", res.Answer)
			}
		})
	}
}

func TestEmptyUsageFallsBackToDeltaTokens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{}}\n\n" +
				"data: [DONE]\n\n"))
	}))
	defer srv.Close()
	res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234})
	if res.Error != "" {
		t.Fatalf("unexpected error: %q", res.Error)
	}
	if res.UsageSeen || res.CompletionTokensSeen {
		t.Errorf("empty usage object should not count as measured usage: %+v", res)
	}
	if res.CompletionTokens != 1 {
		t.Errorf("fallback completion tokens = %d, want 1", res.CompletionTokens)
	}
}

func TestExplicitZeroUsageIsKept(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":0,\"completion_tokens\":0}}\n\n" +
				"data: [DONE]\n\n"))
	}))
	defer srv.Close()
	res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234})
	if res.Error != "" {
		t.Fatalf("unexpected error: %q", res.Error)
	}
	if !res.UsageSeen || !res.PromptTokensSeen || !res.CompletionTokensSeen {
		t.Errorf("explicit zero usage should count as seen: %+v", res)
	}
	if res.CompletionTokens != 0 || res.PromptTokens != 0 {
		t.Errorf("explicit zero usage should be kept: prompt=%d completion=%d", res.PromptTokens, res.CompletionTokens)
	}
}

func TestStreamWithOnlyDoneIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()
	res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234})
	if res.Error == "" {
		t.Error("a stream with no chunks at all should still be an error")
	}
}

func TestUnrelatedThinking400NotRetried(t *testing.T) {
	var bodies int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodies++
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"message":"max_tokens 99999 exceeds the thinking budget of this deployment"}}`))
	}))
	defer srv.Close()
	for _, think := range []bool{true, false} {
		bodies = 0
		res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234, Thinking: think})
		if res.Error == "" || res.Attempts != 1 || bodies != 1 {
			t.Errorf("think=%v: error=%q attempts=%d requests=%d, want one attempt", think, res.Error, res.Attempts, bodies)
		}
	}
}

func TestThinkingRejection422FallsBack(t *testing.T) {
	var bodies int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodies++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, hasCtk := body["chat_template_kwargs"]
		_, hasTop := body["enable_thinking"]
		if hasCtk || hasTop {
			w.WriteHeader(422)
			_, _ = w.Write([]byte(`{"detail":[{"type":"extra_forbidden","loc":["body","chat_template_kwargs"],"msg":"Extra inputs are not permitted"}]}`))
			return
		}
		sseOK(w)
	}))
	defer srv.Close()
	for _, think := range []bool{true, false} {
		bodies = 0
		res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234, Thinking: think})
		wantAttempts := 2
		if !think {
			wantAttempts = 3
		}
		if res.Error != "" || res.Attempts != wantAttempts || bodies != wantAttempts {
			t.Errorf("think=%v: error=%q attempts=%d requests=%d, want %d", think, res.Error, res.Attempts, bodies, wantAttempts)
		}
	}
}

func TestUnrelated422NotRetried(t *testing.T) {
	var bodies int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodies++
		w.WriteHeader(422)
		_, _ = w.Write([]byte(`{"detail":[{"type":"missing","loc":["body","messages"],"msg":"Field required"}]}`))
	}))
	defer srv.Close()
	res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234})
	if res.Error == "" || res.Attempts != 1 || bodies != 1 {
		t.Errorf("error=%q attempts=%d requests=%d, want one attempt", res.Error, res.Attempts, bodies)
	}
}

// TestNonThinking400NotRetried: an HTTP 400 unrelated to thinking flags (bad
// model, context too long) must fail on the first attempt, not walk the ladder.
func TestNonThinking400NotRetried(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"message":"the request exceeds the available context size"}}`))
	}))
	defer srv.Close()
	for _, think := range []bool{true, false} {
		bodies = nil
		res := New(srv.URL, "").ChatStream(context.Background(), ChatRequest{Model: "m", Prompt: "p", MaxTokens: 16, Seed: 1234, Thinking: think})
		if res.Error == "" || res.Attempts != 1 || len(bodies) != 1 {
			t.Errorf("think=%v: error=%q attempts=%d requests=%d", think, res.Error, res.Attempts, len(bodies))
		}
	}
}
