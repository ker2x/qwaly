// bench_test.go tests the worker pool (continuous, not batched), the default
// prompt-cache policy and summary throughput fields.

package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"qwaly/internal/client"
	"qwaly/internal/graders"
	"qwaly/internal/suite"
)

// TestWorkerPoolIsContinuous proves the worker pool does not wait for a whole
// batch before sending the next requests: item 0 is made slow (1.2 s) while the
// rest are fast (0.1 s). If the pool were batched (wave of width, wait for all,
// next wave), only the other 3 items of item 0's wave could finish before item 0.
// A continuous pool lets the other workers finish all remaining fast items while
// item 0 is still running.
func TestWorkerPoolIsContinuous(t *testing.T) {
	const width = 4
	const n = 12
	var mu sync.Mutex
	type ev struct{ start, end time.Time }
	events := make([]ev, n)
	inFlight, maxInFlight := 0, 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		var idx int
		fmt.Sscanf(body.Messages[0].Content, "q%d", &idx)

		mu.Lock()
		events[idx].start = time.Now()
		inFlight++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		mu.Unlock()

		if idx == 0 {
			time.Sleep(1200 * time.Millisecond)
		} else {
			time.Sleep(100 * time.Millisecond)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := fmt.Sprintf(`{"choices":[{"delta":{"content":"%d"},"finish_reason":"stop"}]}`, idx)
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)

		mu.Lock()
		events[idx].end = time.Now()
		inFlight--
		mu.Unlock()
	}))
	defer srv.Close()

	var items []suite.Item
	for i := 0; i < n; i++ {
		items = append(items, suite.Item{
			ID: fmt.Sprintf("qa-%02d", i), Category: "qa",
			Prompt: fmt.Sprintf("q%d", i), Accept: []string{fmt.Sprintf("%d", i)},
			Mode: "number", MaxTokens: 16,
		})
	}
	rec := Run(context.Background(), Options{URL: srv.URL + "/v1", Model: "fake", Concurrency: width},
		items, NopReporter{})
	if rec.Status != "completed" || len(rec.Rows) != n {
		t.Fatalf("run status=%s rows=%d", rec.Status, len(rec.Rows))
	}
	if maxInFlight != width {
		t.Errorf("max requests in flight = %d, want %d", maxInFlight, width)
	}
	fastDoneWhileSlow := 0
	for i := 1; i < n; i++ {
		if events[i].end.Before(events[0].end) {
			fastDoneWhileSlow++
		}
	}
	t.Logf("max in flight=%d; %d of %d fast items finished while the slow first item was still running",
		maxInFlight, fastDoneWhileSlow, n-1)
	// A batched pool would allow at most the 3 other items of the first wave (4 workers).
	if fastDoneWhileSlow < n-width {
		t.Errorf("pool appears batched: only %d fast items finished before the slow item ended", fastDoneWhileSlow)
	}
}

type recordingReporter struct {
	mu     sync.Mutex
	events []string
}

func (r *recordingReporter) RunStart(int)   {}
func (r *recordingReporter) Message(string) {}
func (r *recordingReporter) CategoryStart(cat, _ string, _, _ int) {
	r.mu.Lock()
	r.events = append(r.events, "start:"+cat)
	r.mu.Unlock()
}
func (r *recordingReporter) ItemDone(string, Row) {}
func (r *recordingReporter) CategoryEnd(cat string, _ CategorySummary) {
	r.mu.Lock()
	r.events = append(r.events, "end:"+cat)
	r.mu.Unlock()
}

func TestCancelledRunDoesNotStartRemainingCategories(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	items := []suite.Item{
		{ID: "qa-1", Category: "qa", Prompt: "q", Accept: []string{"1"}, Mode: "number", MaxTokens: 16},
		{ID: "arith-1", Category: "arith", Prompt: "a", MaxTokens: 16},
	}
	rep := &recordingReporter{}
	rec := Run(ctx, Options{URL: "http://127.0.0.1:1/v1", Model: "fake", Concurrency: 1}, items, rep)
	if rec.Status != "cancelled" {
		t.Errorf("status = %q, want cancelled", rec.Status)
	}
	if len(rec.Rows) != 0 {
		t.Errorf("rows = %d, want 0", len(rec.Rows))
	}
	if len(rep.events) != 0 {
		t.Errorf("unexpected category events after cancellation: %v", rep.events)
	}
}

func TestGradeDetailNoLeadingSeparator(t *testing.T) {
	arith := suite.Item{Category: "arith"}
	if got := gradeDetail(arith, graders.Result{Parsed: "", GradeCorrect: 0, GradeTotal: 10}); got != "0/10 steps" {
		t.Errorf("empty parsed arith detail = %q, want %q", got, "0/10 steps")
	}
	if got := gradeDetail(arith, graders.Result{Parsed: "42", GradeCorrect: 3, GradeTotal: 10}); got != "42 · 3/10 steps" {
		t.Errorf("arith detail = %q, want %q", got, "42 · 3/10 steps")
	}
	track := suite.Item{Category: "track"}
	if got := gradeDetail(track, graders.Result{Parsed: "", GradeCorrect: 0, GradeTotal: 5}); got != "0/5 people" {
		t.Errorf("empty parsed track detail = %q, want %q", got, "0/5 people")
	}
}

func TestRunStatusDropsFatalWhenCancelled(t *testing.T) {
	cases := []struct {
		fatal    string
		ctxErr   error
		wantStat string
		wantErr  string
	}{
		{"", nil, "completed", ""},
		{"stopped after 8 failed requests", nil, "failed", "stopped after 8 failed requests"},
		{"stopped after 8 failed requests", context.Canceled, "cancelled", ""},
		{"", context.Canceled, "cancelled", ""},
	}
	for _, c := range cases {
		status, errMsg := runStatus(c.fatal, c.ctxErr)
		if status != c.wantStat || errMsg != c.wantErr {
			t.Errorf("runStatus(%q, %v) = (%q, %q), want (%q, %q)", c.fatal, c.ctxErr, status, errMsg, c.wantStat, c.wantErr)
		}
	}
}

func TestSummarizeIncompleteRowsCountAsFailedButNotKeyStats(t *testing.T) {
	rows := []Row{
		{Category: "long", Ok: true, LongCorrect: 16, LongTotal: 16},
		{Category: "long", Ok: false, FinishReason: "length", LongCorrect: 8, LongTotal: 16, LongStale: 2},
		{Category: "long", Error: "HTTP 500", LongCorrect: 5, LongTotal: 16},
	}
	summary, overall := Summarize(rows)
	s := summary["long"]
	if s.Total != 3 || s.Passed != 1 || s.Scored != 1 || s.Truncated != 1 || s.Errors != 1 {
		t.Errorf("counts: total=%d passed=%d scored=%d truncated=%d errors=%d", s.Total, s.Passed, s.Scored, s.Truncated, s.Errors)
	}
	if s.Pct != 33.3 || overall != 33.3 {
		t.Errorf("pct=%v overall=%v, want 33.3 (one pass, one truncation, one error)", s.Pct, overall)
	}
	if s.CoveragePct != 33.3 {
		t.Errorf("coverage = %v, want 33.3 (one complete row out of three)", s.CoveragePct)
	}
	if s.KeysFound != 16 || s.KeysTotal != 16 || s.KeysStale != 0 {
		t.Errorf("keys = found %d / total %d / stale %d, want 16/16/0", s.KeysFound, s.KeysTotal, s.KeysStale)
	}
}

func TestSummarizeOverallIncludesZeroScoredCategories(t *testing.T) {
	rows := []Row{
		{Category: "qa", Ok: false, Error: "HTTP 500"},
		{Category: "arith", Ok: true},
	}
	summary, overall := Summarize(rows)
	if summary["qa"].Scored != 0 || summary["qa"].Pct != 0 {
		t.Errorf("zero-scored QA summary = %+v, want scored=0 and pct=0", summary["qa"])
	}
	if overall != 50.0 {
		t.Errorf("overall = %v, want 50 (zero-scored QA counts as 0 and arithmetic as 100)", overall)
	}
}

func TestReasoningDespiteThinkingOffDetector(t *testing.T) {
	for _, tc := range []struct {
		name     string
		thinking bool
		res      client.StreamResult
		want     bool
	}{
		{name: "reasoning text", res: client.StreamResult{ReasoningSeen: true}, want: true},
		{name: "reasoning tokens", res: client.StreamResult{ReasoningTokensSeen: true, ReasoningTokens: 18}, want: true},
		{name: "zero reasoning tokens", res: client.StreamResult{ReasoningTokensSeen: true}, want: false},
		{name: "no evidence", res: client.StreamResult{}, want: false},
		{name: "thinking on", thinking: true, res: client.StreamResult{ReasoningSeen: true, ReasoningTokensSeen: true, ReasoningTokens: 18}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reasoningDespiteThinkingOff(tc.thinking, tc.res); got != tc.want {
				t.Errorf("reasoningDespiteThinkingOff() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRunWarning(t *testing.T) {
	if got := runWarning(nil); got != "" {
		t.Errorf("runWarning(nil) = %q, want empty", got)
	}
	if got := runWarning([]Row{{ReasoningDespiteThinkingOff: false}}); got != "" {
		t.Errorf("runWarning without detected reasoning = %q, want empty", got)
	}
	if got := runWarning([]Row{{ReasoningDespiteThinkingOff: true}}); got != reasoningWarningText {
		t.Errorf("runWarning with detected reasoning = %q, want %q", got, reasoningWarningText)
	}
}

func TestReasoningDespiteThinkingOffWarning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"reasoning\":\"think\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"1\"},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":22,\"completion_tokens_details\":{\"reasoning_tokens\":18}}}\n\n" +
				"data: [DONE]\n\n"))
	}))
	defer srv.Close()
	items := []suite.Item{
		{ID: "qa-off", Category: "qa", Prompt: "off", Accept: []string{"1"}, Mode: "number", MaxTokens: 64, Thinking: false},
		{ID: "qa-on", Category: "qa", Prompt: "on", Accept: []string{"1"}, Mode: "number", MaxTokens: 64, Thinking: true},
	}
	rec := Run(context.Background(), Options{URL: srv.URL, Model: "fake", Concurrency: 1}, items, NopReporter{})
	if len(rec.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rec.Rows))
	}
	var offDetected, onDetected bool
	for _, row := range rec.Rows {
		if row.ReasoningTokens != 18 {
			t.Errorf("%s reasoning tokens = %d, want 18", row.ID, row.ReasoningTokens)
		}
		switch row.ID {
		case "qa-off":
			offDetected = row.ReasoningDespiteThinkingOff
		case "qa-on":
			onDetected = row.ReasoningDespiteThinkingOff
		}
	}
	if !offDetected {
		t.Error("thinking-off row with reasoning was not flagged")
	}
	if onDetected {
		t.Error("thinking-on row was incorrectly flagged")
	}
	if rec.Warning != reasoningWarningText {
		t.Errorf("run warning = %q, want %q", rec.Warning, reasoningWarningText)
	}
}

func TestRunStopsOnTrackLengthMismatch(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer srv.Close()
	items := []suite.Item{{
		ID: "track-bad", Category: "track", Prompt: "track", MaxTokens: 16,
		People: []string{"Ana", "Bo"}, Track: []int64{1},
	}}
	rec := Run(context.Background(), Options{URL: srv.URL, Model: "fake", Concurrency: 1}, items, NopReporter{})
	if rec.Status != "failed" {
		t.Errorf("status = %q, want failed", rec.Status)
	}
	if !strings.Contains(rec.Error, `invalid track item "track-bad": People length 2 does not match Track length 1`) {
		t.Errorf("error = %q, want track length mismatch", rec.Error)
	}
	if len(rec.Rows) != 0 {
		t.Errorf("rows = %d, want 0", len(rec.Rows))
	}
	mu.Lock()
	gotRequests := requests
	mu.Unlock()
	if gotRequests != 0 {
		t.Errorf("requests = %d, want 0", gotRequests)
	}
}

func TestRunMissingFinishReasonCountsAsFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if len(body.Messages) == 1 && body.Messages[0].Content == "missing" {
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"1\"}}]}\n\ndata: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"1\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	items := []suite.Item{
		{ID: "qa-missing", Category: "qa", Prompt: "missing", Accept: []string{"1"}, Mode: "number", MaxTokens: 16},
		{ID: "qa-pass", Category: "qa", Prompt: "pass", Accept: []string{"1"}, Mode: "number", MaxTokens: 16},
	}
	rec := Run(context.Background(), Options{URL: srv.URL, Model: "fake", Concurrency: 1}, items, NopReporter{})
	if len(rec.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rec.Rows))
	}
	rows := make(map[string]Row, len(rec.Rows))
	for _, row := range rec.Rows {
		rows[row.ID] = row
	}
	if rows["qa-missing"].Error != "stream ended without finish_reason" || rows["qa-missing"].Ok {
		t.Errorf("missing-finish row = %+v, want an error and no pass", rows["qa-missing"])
	}
	if !rows["qa-pass"].Ok || rows["qa-pass"].Error != "" {
		t.Errorf("valid row = %+v, want a clean pass", rows["qa-pass"])
	}
	got := rec.Summary["qa"]
	if got.Total != 2 || got.Passed != 1 || got.Scored != 1 || got.Errors != 1 || got.Truncated != 0 {
		t.Errorf("QA summary = %+v, want one pass and one error out of two total rows", got)
	}
	if got.Pct != 50 || got.CoveragePct != 50 || rec.OverallPct != 50 {
		t.Errorf("pct=%v coverage=%v overall=%v, want all 50", got.Pct, got.CoveragePct, rec.OverallPct)
	}
	if rec.ScoringVer != ScoringVersion || rec.ScoringVer < 2 {
		t.Errorf("scoring version = %d, want current version %d (at least 2)", rec.ScoringVer, ScoringVersion)
	}
}

func TestRunRecordsOnlyAttemptedCategories(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	var items []suite.Item
	for i := 0; i < 10; i++ {
		items = append(items, suite.Item{ID: fmt.Sprintf("qa-%02d", i), Category: "qa", Prompt: "q", Accept: []string{"1"}, Mode: "number", MaxTokens: 16})
	}
	items = append(items, suite.Item{ID: "gsm8k-0001", Category: "gsm8k", Prompt: "g", ExpectedFloat: testFloat(1), MaxTokens: 16})
	rec := Run(context.Background(), Options{
		URL: srv.URL + "/v1", Model: "fake", Concurrency: 1,
		Categories: []string{"qa", "gsm8k"},
	}, items, NopReporter{})
	if rec.Status != "failed" {
		t.Fatalf("status = %q, want failed (error=%q)", rec.Status, rec.Error)
	}
	if len(rec.Categories) != 1 || rec.Categories[0] != "qa" {
		t.Errorf("categories = %v, want only attempted [qa]", rec.Categories)
	}
	for _, row := range rec.Rows {
		if row.Category == "gsm8k" {
			t.Errorf("gsm8k row should not exist in an aborted qa run: %+v", row)
		}
	}
}

func testFloat(v float64) *float64 { return &v }

func TestRunClampsConcurrencyAndRecordsEffectiveValue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"1\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	items := []suite.Item{
		{ID: "qa-01", Category: "qa", Prompt: "q1", Accept: []string{"1"}, Mode: "number", MaxTokens: 16},
		{ID: "qa-02", Category: "qa", Prompt: "q2", Accept: []string{"1"}, Mode: "number", MaxTokens: 16},
	}
	for _, tc := range []struct {
		width int
		want  int
	}{
		{width: 0, want: 1},
		{width: -4, want: 1},
		{width: 3, want: 3},
	} {
		rec := Run(context.Background(), Options{URL: srv.URL + "/v1", Model: "fake", Concurrency: tc.width}, items, NopReporter{})
		if rec.Status != "completed" || len(rec.Rows) != len(items) {
			t.Errorf("concurrency=%d: status=%s rows=%d, want completed and %d rows", tc.width, rec.Status, len(rec.Rows), len(items))
		}
		if rec.Concurrency != tc.want {
			t.Errorf("concurrency=%d: saved concurrency=%d, want %d", tc.width, rec.Concurrency, tc.want)
		}
	}
}

// TestRunSendsNoStorePolicyByDefault checks the benchmark's request body carries
// prompt_cache_policy "no_store" unless AllowPromptCache is set.
func TestRunSendsNoStorePolicyByDefault(t *testing.T) {
	for _, allow := range []bool{false, true} {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/chat/completions") {
				_ = json.NewDecoder(r.Body).Decode(&got)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"1\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
				return
			}
			http.NotFound(w, r)
		}))
		items := []suite.Item{{ID: "qa-01", Category: "qa", Prompt: "q", Accept: []string{"1"}, Mode: "number", MaxTokens: 16}}
		Run(context.Background(), Options{URL: srv.URL + "/v1", Model: "fake", Concurrency: 1, AllowPromptCache: allow}, items, NopReporter{})
		srv.Close()
		v, has := got["prompt_cache_policy"]
		if !allow && v != "no_store" {
			t.Errorf("default run: prompt_cache_policy=%v", v)
		}
		if allow && has {
			t.Errorf("AllowPromptCache: prompt_cache_policy should be absent, got %v", v)
		}
	}
}

// TestSummaryHasCategoryRates checks the per-category duration and average
// pp/tg tokens-per-second land in the run summary.
func TestSummaryHasCategoryRates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			// Short prefill, long generation: TTFT (~5ms) and wall-clock (~310ms)
			// must disagree, so the estimate and the aggregate are distinguishable.
			time.Sleep(5 * time.Millisecond)
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"1\"}}]}\n\n"))
			if fl != nil {
				fl.Flush()
			}
			time.Sleep(300 * time.Millisecond)
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":50}}\n\ndata: [DONE]\n\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	var items []suite.Item
	for i := 0; i < 2; i++ {
		items = append(items, suite.Item{ID: fmt.Sprintf("qa-%d", i), Category: "qa", Prompt: "q", Accept: []string{"1"}, Mode: "number", MaxTokens: 16})
	}
	rec := Run(context.Background(), Options{URL: srv.URL + "/v1", Model: "fake", Concurrency: 1}, items, nil)
	s := rec.Summary["qa"]
	if s.DurationMs <= 0 || s.PromptTokens != 200 || s.CompletionTokens != 100 {
		t.Fatalf("summary totals: %+v", s)
	}
	if s.AvgPPTps <= 0 || s.AvgTGTps <= 0 {
		t.Errorf("expected positive avg rates: %+v", s)
	}
	// AvgPPTps is the TTFT-based estimate (#60): ~100 tokens per ~5ms first token
	// dwarfs the wall-clock aggregate over ~620ms of category time.
	if s.AggPPTps <= 0 || s.AvgPPTps <= 10*s.AggPPTps {
		t.Errorf("expected TTFT estimate well above aggregate: est=%v agg=%v", s.AvgPPTps, s.AggPPTps)
	}
}

// TestTTFTOmittedWhenNothingStreamed pins #26: an item whose stream carried no
// content must omit ttftMs in the run JSON instead of serializing the client's
// internal -1 sentinel.
func TestTTFTOmittedWhenNothingStreamed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":0}}\n\ndata: [DONE]\n\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	items := []suite.Item{{ID: "qa-empty", Category: "qa", Prompt: "q", Accept: []string{"1"}, Mode: "number", MaxTokens: 8}}
	rec := Run(context.Background(), Options{URL: srv.URL + "/v1", Model: "fake", Concurrency: 1}, items, nil)
	if len(rec.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rec.Rows))
	}
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "ttftMs") {
		t.Errorf("ttftMs must be omitted when nothing streamed: %s", b)
	}
}

// TestZeroPromptUsageNotEstimated: when the server reports usage with zero prompt
// tokens, the measured value must not be replaced by a byte-length estimate.
func TestZeroPromptUsageNotEstimated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"1\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":0,\"completion_tokens\":0}}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	items := []suite.Item{{ID: "qa-01", Category: "qa", Prompt: strings.Repeat("x", 400), Accept: []string{"1"}, Mode: "number", MaxTokens: 16}}
	rec := Run(context.Background(), Options{URL: srv.URL + "/v1", Model: "fake", Concurrency: 1}, items, NopReporter{})
	if len(rec.Rows) != 1 {
		t.Fatalf("rows = %d", len(rec.Rows))
	}
	r := rec.Rows[0]
	if !r.UsageSeen || r.PromptTokens != 0 {
		t.Errorf("measured zero prompt tokens should be kept: usageSeen=%v promptTokens=%d", r.UsageSeen, r.PromptTokens)
	}
}

// TestCancellationWithConcurrencyDoesNotTripStreak: cancelling a run with many
// workers in flight must not record a fatal "8 failed requests in a row" error.
func TestCancellationWithConcurrencyDoesNotTripStreak(t *testing.T) {
	const width = 8
	started := make(chan struct{}, width)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}))
	defer srv.Close()
	defer close(release)

	var items []suite.Item
	for i := 0; i < 32; i++ {
		items = append(items, suite.Item{
			ID: fmt.Sprintf("qa-%02d", i), Category: "qa", Prompt: "q",
			Accept: []string{"1"}, Mode: "number", MaxTokens: 16,
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *Record, 1)
	go func() {
		done <- Run(ctx, Options{URL: srv.URL + "/v1", Model: "fake", Concurrency: width}, items, NopReporter{})
	}()
	for i := 0; i < width; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for requests to start")
		}
	}
	cancel()
	var rec *Record
	select {
	case rec = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after cancellation")
	}
	if rec.Status != "cancelled" {
		t.Errorf("status = %q, want cancelled", rec.Status)
	}
	if rec.Error != "" {
		t.Errorf("cancelled run recorded fatal error: %q", rec.Error)
	}
}

func TestSaveUniqueFilenamesAndAtomicTemp(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	rec1 := &Record{BenchID: "aaaa-1111", StartedAt: at, Model: "model-x"}
	rec2 := &Record{BenchID: "bbbb-2222", StartedAt: at, Model: "model-x"}
	p1, err := Save(rec1, dir)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := Save(rec2, dir)
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 {
		t.Fatalf("same-second runs overwrote each other: %s", p1)
	}
	for _, p := range []string{p1, p2} {
		if _, err := LoadRecord(p); err != nil {
			t.Errorf("cannot load %s: %v", p, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("expected exactly 2 files in out dir, got %d", len(entries))
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("leftover temp file: %s", e.Name())
		}
	}
}
