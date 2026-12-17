// report.go defines the Reporter interface used by the runner, a no-op reporter
// for tests, and the plain one-line-per-item reporter used for pipes and dumb
// terminals.

package bench

import (
	"fmt"
	"io"
	"sync"
)

// Reporter receives run progress events. The methods are called from worker
// goroutines, so implementations must be safe for concurrent use.
type Reporter interface {
	RunStart(total int)
	Message(text string)
	CategoryStart(category, label string, total, concurrency int)
	ItemDone(category string, row Row)
	CategoryEnd(category string, summary CategorySummary)
}

// NopReporter discards everything (for tests).
type NopReporter struct{}

func (NopReporter) RunStart(int)                           {}
func (NopReporter) Message(string)                         {}
func (NopReporter) CategoryStart(string, string, int, int) {}
func (NopReporter) ItemDone(string, Row)                   {}
func (NopReporter) CategoryEnd(string, CategorySummary)    {}

// PlainReporter writes one line per event: the log style for pipes and dumb terminals.
type PlainReporter struct {
	w     io.Writer
	mu    sync.Mutex
	total int
	done  int
}

func NewPlainReporter(w io.Writer) *PlainReporter { return &PlainReporter{w: w} }

func (p *PlainReporter) RunStart(total int) {
	p.mu.Lock()
	p.total = total
	p.mu.Unlock()
}

func (p *PlainReporter) Message(text string) {
	p.mu.Lock()
	fmt.Fprintln(p.w, text)
	p.mu.Unlock()
}

func (p *PlainReporter) CategoryStart(category, label string, total, concurrency int) {
	p.mu.Lock()
	fmt.Fprintf(p.w, "%s (%d items, concurrency %d)…\n", label, total, concurrency)
	p.mu.Unlock()
}

func (p *PlainReporter) ItemDone(category string, row Row) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done++
	if row.Error != "" {
		fmt.Fprintf(p.w, "[%d/%d] %s error: %s\n", p.done, p.total, row.ID, truncate(row.Error, 120))
		return
	}
	mark := "pass"
	if !row.Ok {
		mark = "FAIL"
	}
	fmt.Fprintf(p.w, "[%d/%d] %s %s (%.1fs)\n", p.done, p.total, row.ID, mark, float64(row.DurationMs)/1000)
}

func (p *PlainReporter) CategoryEnd(category string, summary CategorySummary) {}
