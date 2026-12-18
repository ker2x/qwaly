// poll.go polls the server's /metrics every 5 seconds and feeds aggregate
// prompt and generation tokens-per-second into the pacman reporter.

package ui

import (
	"context"
	"math"
	"time"

	"qwaly/internal/client"
)

const (
	metricPPPrompt = "llamacpp:prompt_tokens_total"
	metricTGPred   = "llamacpp:tokens_predicted_total"
)

// rateEMA smooths the server's pp/tg rates. The first sample seeds the average
// directly instead of blending it with zero.
type rateEMA struct {
	pp, tg float64
	seeded bool
}

func (e *rateEMA) update(ppRate, tgRate float64) (float64, float64) {
	if !e.seeded {
		e.pp, e.tg = ppRate, tgRate
		e.seeded = true
	} else {
		e.pp = 0.5*e.pp + 0.5*ppRate
		e.tg = 0.5*e.tg + 0.5*tgRate
	}
	return e.pp, e.tg
}

// StartMetricsPoller polls the server's /metrics every 5 seconds and feeds live
// throughput into the pacman line: pp = prompt tokens processed per wall second,
// tg = tokens generated per wall second — the aggregate the whole server is doing
// across all active slots over the interval. If the endpoint is missing (or does
// not expose the expected counters) the reporter keeps its own local estimate.
func StartMetricsPoller(ctx context.Context, baseURL, apiKey string, rep *PacReporter) {
	startMetricsPoller(ctx, baseURL, apiKey, rep, 5*time.Second)
}

func startMetricsPoller(ctx context.Context, baseURL, apiKey string, rep *PacReporter, interval time.Duration) <-chan struct{} {
	cli := client.New(baseURL, apiKey)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var prev map[string]float64
		var prevAt time.Time
		var ema rateEMA
		clearRates := func() {
			prev = nil
			rep.ClearServerRates()
		}
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				m, err := cli.Metrics(ctx)
				if err != nil {
					clearRates()
					continue
				}
				if prev == nil {
					prev, prevAt = m, now
					continue
				}
				dt := now.Sub(prevAt).Seconds()
				prevAt = now
				if dt <= 0 {
					continue
				}
				ppNow, ppNowOK := m[metricPPPrompt]
				tgNow, tgNowOK := m[metricTGPred]
				ppPrev, ppPrevOK := prev[metricPPPrompt]
				tgPrev, tgPrevOK := prev[metricTGPred]
				if !ppNowOK || !ppPrevOK || !tgNowOK || !tgPrevOK {
					clearRates()
					continue
				}
				prev = m
				if math.IsNaN(ppNow) || math.IsInf(ppNow, 0) ||
					math.IsNaN(tgNow) || math.IsInf(tgNow, 0) ||
					math.IsNaN(ppPrev) || math.IsInf(ppPrev, 0) ||
					math.IsNaN(tgPrev) || math.IsInf(tgPrev, 0) {
					clearRates()
					continue
				}
				dPP := ppNow - ppPrev
				dTG := tgNow - tgPrev
				if dPP < 0 || dTG < 0 {
					clearRates()
					continue
				}
				ppAvg, tgAvg := ema.update(dPP/dt, dTG/dt)
				rep.SetServerRates(ppAvg, tgAvg)
			}
		}
	}()
	return done
}
