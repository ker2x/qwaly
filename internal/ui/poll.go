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
	// idleClearIntervals is how many consecutive no-activity intervals are
	// tolerated before the server rates are dropped in favor of the reporter's
	// local estimate (3 intervals = 15s at the default 5s poll).
	idleClearIntervals = 3
)

// rateEMA smooths the server's pp/tg rates per channel. The first active sample
// of a channel seeds the average directly instead of blending it with zero, and
// an interval without activity on a channel holds its previous value: a zero
// token delta means the server was idle on that channel, not that it processed
// tokens at rate 0 (issue #60).
type rateEMA struct {
	pp, tg   float64
	ppSeeded bool
	tgSeeded bool
}

func (e *rateEMA) update(ppActive bool, ppRate float64, tgActive bool, tgRate float64) (float64, float64) {
	if ppActive {
		if !e.ppSeeded {
			e.pp, e.ppSeeded = ppRate, true
		} else {
			e.pp = 0.5*e.pp + 0.5*ppRate
		}
	}
	if tgActive {
		if !e.tgSeeded {
			e.tg, e.tgSeeded = tgRate, true
		} else {
			e.tg = 0.5*e.tg + 0.5*tgRate
		}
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
		idle := 0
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
				ppActive, tgActive := dPP > 0, dTG > 0
				if !ppActive && !tgActive {
					// Nothing moved on either channel: an idle server, not a zero
					// rate. Hold the displayed rates, and after the grace period fall
					// back to the local estimate instead of decaying them to 0 (#60).
					idle++
					if idle >= idleClearIntervals {
						ema = rateEMA{}
						idle = 0
						rep.ClearServerRates()
					}
					continue
				}
				idle = 0
				ppAvg, tgAvg := ema.update(ppActive, dPP/dt, tgActive, dTG/dt)
				rep.SetServerRates(ppAvg, tgAvg)
			}
		}
	}()
	return done
}
