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
	pp, tg := ema.update(100, 20)
	if pp != 100 || tg != 20 {
		t.Fatalf("first sample = (%v, %v), want (100, 20)", pp, tg)
	}
	pp, tg = ema.update(200, 40)
	if pp != 150 || tg != 30 {
		t.Errorf("second sample = (%v, %v), want (150, 30)", pp, tg)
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
