// poll_test.go checks that the metrics poller keeps the local rate estimate
// when /metrics lacks the expected llama.cpp counters and uses them when present.

package ui

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func waitFor(t *testing.T, deadline time.Duration, cond func() bool) bool {
	t.Helper()
	end := time.Now().Add(deadline)
	for time.Now().Before(end) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

func TestRateEMASeedsFromFirstSample(t *testing.T) {
	var ema rateEMA
	pp, tg := ema.update(true, 100, true, 20)
	if pp != 100 || tg != 20 {
		t.Fatalf("first sample = (%v, %v), want (100, 20)", pp, tg)
	}
	pp, tg = ema.update(true, 200, true, 40)
	if pp != 150 || tg != 30 {
		t.Errorf("second sample = (%v, %v), want (150, 30)", pp, tg)
	}
}

// TestRateEMAHoldsInactiveChannel pins the #60 fix: a zero-delta interval holds
// the channel's value instead of blending in a zero rate, per channel.
func TestRateEMAHoldsInactiveChannel(t *testing.T) {
	var ema rateEMA
	ema.update(true, 100, true, 20)
	pp, tg := ema.update(false, 0, true, 40)
	if pp != 100 {
		t.Errorf("pp = %v, want held at 100 while idle", pp)
	}
	if tg != 30 {
		t.Errorf("tg = %v, want 30 (blend of 20 and 40)", tg)
	}
	// seeding: first active sample on tg only, pp stays unset-but-held at 0
	var fresh rateEMA
	pp, tg = fresh.update(false, 0, true, 50)
	if pp != 0 || tg != 50 {
		t.Errorf("fresh EMA = (%v, %v), want (0, 50)", pp, tg)
	}
}

func TestMetricsPollerMissingKeysKeepsLocalRates(t *testing.T) {
	var scrapes atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scrapes.Add(1)
		_, _ = w.Write([]byte("other_server_metric_total 123\n"))
	}))
	defer srv.Close()
	var buf bytes.Buffer
	rep := &PacReporter{w: &buf, width: 100}
	rep.CategoryStart("qa", "QA", 4, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := startMetricsPoller(ctx, srv.URL+"/v1", "", rep, 5*time.Millisecond)
	if !waitFor(t, 2*time.Second, func() bool { return scrapes.Load() >= 3 }) {
		cancel()
		<-done
		t.Fatal("poller did not scrape /metrics")
	}
	cancel()
	<-done
	rep.mu.Lock()
	serverSet := rep.serverSet
	rep.mu.Unlock()
	if serverSet {
		t.Error("missing metric keys must not override the local rate estimate")
	}
}

func TestMetricsPollerClearsStaleRatesOnFailureAndMissingKeys(t *testing.T) {
	var mode atomic.Int32 // 0 = valid, 1 = HTTP 500, 2 = missing keys
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 1:
			http.Error(w, "boom", http.StatusInternalServerError)
		case 2:
			_, _ = w.Write([]byte("other_metric 1\n"))
		default:
			v := n.Add(100)
			fmt.Fprintf(w, "llamacpp:prompt_tokens_total %d\nllamacpp:tokens_predicted_total %d\n", 1000+v, v)
		}
	}))
	defer srv.Close()
	var buf bytes.Buffer
	rep := &PacReporter{w: &buf, width: 100}
	rep.CategoryStart("qa", "QA", 4, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := startMetricsPoller(ctx, srv.URL+"/v1", "", rep, 5*time.Millisecond)
	serverSet := func() bool {
		rep.mu.Lock()
		defer rep.mu.Unlock()
		return rep.serverSet
	}
	if !waitFor(t, 2*time.Second, serverSet) {
		cancel()
		<-done
		t.Fatal("poller never set server rates")
	}
	for _, m := range []int32{1, 2} {
		mode.Store(m)
		if !waitFor(t, 2*time.Second, func() bool { return !serverSet() }) {
			cancel()
			<-done
			t.Fatalf("mode %d: stale server rates were not cleared", m)
		}
		mode.Store(0)
		if !waitFor(t, 2*time.Second, serverSet) {
			cancel()
			<-done
			t.Fatalf("mode %d: poller did not recover after failure", m)
		}
	}
	cancel()
	<-done
}

// TestMetricsPollerHoldsRatesThroughIdle pins #60: when the server's counters go
// quiet (pure decode or a gap between items), the displayed rates are held for
// idleClearIntervals, then cleared so the local estimate takes over — they must
// not decay toward zero. Recovery after resumed activity must re-seed.
func TestMetricsPollerHoldsRatesThroughIdle(t *testing.T) {
	var grow atomic.Bool
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := int64(0)
		if grow.Load() {
			v = n.Add(100)
		}
		fmt.Fprintf(w, "llamacpp:prompt_tokens_total %d\nllamacpp:tokens_predicted_total %d\n", 1000+v, v)
	}))
	defer srv.Close()
	var buf bytes.Buffer
	rep := &PacReporter{w: &buf, width: 100}
	rep.CategoryStart("qa", "QA", 4, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := startMetricsPoller(ctx, srv.URL+"/v1", "", rep, 5*time.Millisecond)
	rates := func() (bool, float64) {
		rep.mu.Lock()
		defer rep.mu.Unlock()
		return rep.serverSet, rep.serverPP
	}
	grow.Store(true)
	if !waitFor(t, 2*time.Second, func() bool { set, pp := rates(); return set && pp > 0 }) {
		cancel()
		<-done
		t.Fatal("poller never set positive server rates")
	}
	grow.Store(false) // counters freeze: pure-decode/idle intervals
	if !waitFor(t, 2*time.Second, func() bool { set, _ := rates(); return !set }) {
		cancel()
		<-done
		t.Fatal("rates were not cleared after the idle grace period")
	}
	// a single idle interval right after activity must not have zeroed pp on the
	// way through: re-grow and confirm the EMA re-seeds to a positive rate.
	grow.Store(true)
	if !waitFor(t, 2*time.Second, func() bool { set, pp := rates(); return set && pp > 0 }) {
		cancel()
		<-done
		t.Fatal("poller did not recover with positive rates after activity resumed")
	}
	cancel()
	<-done
}

func TestMetricsPollerUsesCountersIncludingLabelledSeries(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := n.Add(100)
		fmt.Fprintf(w, "llamacpp:prompt_tokens_total %d\n"+
			"llamacpp:tokens_predicted_total{slot=\"0\"} %d\n"+
			"llamacpp:tokens_predicted_total{slot=\"1\"} %d\n", 1000+v, v, v)
	}))
	defer srv.Close()
	var buf bytes.Buffer
	rep := &PacReporter{w: &buf, width: 100}
	rep.CategoryStart("qa", "QA", 4, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := startMetricsPoller(ctx, srv.URL+"/v1", "", rep, 5*time.Millisecond)
	ok := waitFor(t, 2*time.Second, func() bool {
		rep.mu.Lock()
		defer rep.mu.Unlock()
		return rep.serverSet && rep.serverPP > 0 && rep.serverTG > 0
	})
	cancel()
	<-done
	rep.mu.Lock()
	if !ok {
		rep.mu.Unlock()
		t.Fatalf("poller did not set server rates: set=%v pp=%v tg=%v", rep.serverSet, rep.serverPP, rep.serverTG)
	}
	rep.mu.Unlock()
	if out := buf.String(); !strings.Contains(out, "pp/s") {
		t.Errorf("expected a rendered progress line, got %q", out)
	}
}
