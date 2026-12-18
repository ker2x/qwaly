// pacman.go renders the single-line pacman progress bar and its live reporter
// (mouth animation, fixed-width columns, ETA, pp/tg rates).

package ui

import (
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"qwaly/internal/bench"
)

const (
	ansiReset  = "\x1b[0m"
	ansiYellow = "\x1b[33m"
	ansiWhite  = "\x1b[37m"
	clearLine  = "\x1b[K"
)

// PacState is everything needed to render one frame of the progress line.
type PacState struct {
	Label                  string
	Done, Total            int
	Passed, Failed, Errors int
	PPTps, TGTps           float64 // prompt-processing and generation tokens per second
	Elapsed                time.Duration
	Width                  int // terminal columns
	Color                  bool
	Pac                    string // "C" (mouth open) or "c" (mouth closed); default "C"
}

// labelWidth is the fixed category-label column: the longest label is
// "Instruction following" (21 runes), so every bar starts at the same column.
const labelWidth = 21

// RenderPacman builds one progress line: a pacman crossing the bar as items finish,
// eating the remaining pellets. The eaten trail is dashes, pacman sits at the
// boundary, everything ahead of him is pellets "o". Pure ASCII ("-/C/c/o").
// All columns are fixed-width so consecutive categories line up on the terminal.
func RenderPacman(s PacState) string {
	w := s.Width
	if w <= 0 {
		w = 80
	}
	d := s.Elapsed
	if d < 0 {
		d = 0
	}
	totalSec := int(d.Seconds())
	// ETA for the current category, from the average time per finished item.
	eta := "--:--"
	if s.Done >= s.Total && s.Total > 0 {
		eta = "00:00"
	} else if s.Done > 0 && totalSec > 0 {
		rem := int(float64(totalSec) / float64(s.Done) * float64(s.Total-s.Done))
		if rem > 99*60+59 {
			rem = 99*60 + 59
		}
		eta = fmt.Sprintf("%02d:%02d", rem/60, rem%60)
	}
	elapsed := fmt.Sprintf("eta %s", eta)
	counts := fmt.Sprintf("%-7s", fmt.Sprintf("%d/%d", s.Done, s.Total))
	ppStr, tgStr := fixedInt(s.PPTps, 6), fixedInt(s.TGTps, 5)
	statsFull := fmt.Sprintf("%s | %3d ok, %3d fail, %3d err | %s pp/s, %s tg/s | %s",
		counts, s.Passed, s.Failed, s.Errors, ppStr, tgStr, elapsed)
	statsMid := fmt.Sprintf("%s | %s pp/s, %s tg/s | %s", counts, ppStr, tgStr, elapsed)
	statsCompact := counts

	labelW := labelWidth
	// Very narrow terminals: shrink the label column instead of overflowing.
	if min := labelW + 2 + 8 + 2 + utf8.RuneCountInString(statsCompact); w < min {
		labelW = w - 2 - 8 - 2 - utf8.RuneCountInString(statsCompact)
		if labelW < 4 {
			labelW = 4
		}
	}
	label := s.Label
	if lr := []rune(label); len(lr) > labelW {
		label = string(lr[:labelW])
	}
	prefix := label + strings.Repeat(" ", labelW-utf8.RuneCountInString(label)) + "  "

	stats := statsFull
	barW := w - utf8.RuneCountInString(prefix) - 2 - utf8.RuneCountInString(stats)
	if barW < 8 {
		stats = statsMid
		barW = w - utf8.RuneCountInString(prefix) - 2 - utf8.RuneCountInString(stats)
	}
	if barW < 8 {
		stats = statsCompact
		barW = w - utf8.RuneCountInString(prefix) - 2 - utf8.RuneCountInString(stats)
	}
	if barW < 8 {
		barW = 8
	}
	if barW > 44 {
		barW = 44
	}
	pac, pellet := s.Pac, "o"
	if pac == "" {
		pac = "C"
	}
	// Each column of the track is two characters wide: "--" eaten, "C " pacman,
	// "o " a pellet (the last pellet has no trailing space). The track inside
	// the brackets is 2*cells - 1 characters wide.
	cells := (barW - 1) / 2
	if cells < 3 {
		cells = 3
	}
	eaten := 0
	if s.Total > 0 {
		eaten = s.Done * (cells - 1) / s.Total
	}
	if eaten > cells-1 {
		eaten = cells - 1
	}
	if eaten < 0 {
		eaten = 0
	}
	remaining := cells - 1 - eaten
	pacStr := pac
	pelletStr := ""
	if remaining > 0 {
		pelletStr = " " + strings.Repeat(pellet+" ", remaining-1) + pellet
	}
	if s.Color {
		pacStr = ansiYellow + pac + ansiReset
		if pelletStr != "" {
			pelletStr = ansiWhite + pelletStr + ansiReset
		}
	}
	bar := "[" + strings.Repeat("- ", eaten) + pacStr + pelletStr + "]"
	return prefix + bar + "  " + stats
}

// fixedInt formats v rounded to an integer in exactly width characters, clamping
// huge values so the column widths never grow when a rate spikes.
func fixedInt(v float64, width int) string {
	if v < 0 || v != v {
		v = 0
	}
	limit := 1.0
	for i := 0; i < width; i++ {
		limit *= 10
	}
	if v > limit-1 {
		v = limit - 1
	}
	return fmt.Sprintf("%*d", width, int64(math.Round(v)))
}

// PacReporter draws a single-line pacman progress bar on a terminal.
type PacReporter struct {
	w     io.Writer
	color bool
	width int

	mu         sync.Mutex
	frame      int
	category   string
	label      string
	total      int
	done       int
	passed     int
	failed     int
	errors     int
	ppTokens   int64
	tgTokens   int64
	serverPP   float64
	serverTG   float64
	serverSet  bool
	catStart   time.Time
	lastDraw   time.Time
	lineActive bool
}

// NewPacReporter creates the animated reporter for a terminal.
func NewPacReporter(f *os.File) *PacReporter {
	return &PacReporter{
		w:     f,
		color: !TermDumb() && os.Getenv("NO_COLOR") == "",
		width: TermWidth(f),
	}
}

func (p *PacReporter) RunStart(total int) {}

func (p *PacReporter) Message(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lineActive {
		fmt.Fprintf(p.w, "\r%s%s\n", clearLine, text)
		p.lineActive = false
	} else {
		fmt.Fprintln(p.w, text)
	}
}

func (p *PacReporter) CategoryStart(category, label string, total, concurrency int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.category, p.label, p.total = category, label, total
	p.done, p.passed, p.failed, p.errors = 0, 0, 0, 0
	p.ppTokens, p.tgTokens = 0, 0
	p.serverPP, p.serverTG, p.serverSet = 0, 0, false
	p.catStart = time.Now()
	p.draw(true)
}

func (p *PacReporter) ItemDone(category string, row bench.Row) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if category != p.category {
		return
	}
	p.done++
	p.ppTokens += int64(row.PromptTokens)
	p.tgTokens += int64(row.CompletionTokens)
	switch {
	case row.Error != "":
		p.errors++
	case row.Ok:
		p.passed++
	default:
		p.failed++
	}
	p.draw(p.done >= p.total)
}

func (p *PacReporter) CategoryEnd(category string, summary bench.CategorySummary) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if category == p.category {
		p.draw(true)
	}
	fmt.Fprint(p.w, "\n")
	p.lineActive = false
}

// SetServerRates feeds the live pp/tg throughput read from the server's /metrics
// and redraws immediately, so the pacman keeps moving while no item completes.
func (p *PacReporter) SetServerRates(ppTps, tgTps float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.serverPP, p.serverTG, p.serverSet = ppTps, tgTps, true
	if p.lineActive {
		p.draw(true)
	}
}

// ClearServerRates drops the server-rate override so the local estimate from
// finished items is displayed again.
func (p *PacReporter) ClearServerRates() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.serverSet {
		return
	}
	p.serverPP, p.serverTG, p.serverSet = 0, 0, false
	if p.lineActive {
		p.draw(true)
	}
}

func (p *PacReporter) draw(force bool) {
	now := time.Now()
	if !force && now.Sub(p.lastDraw) < 100*time.Millisecond {
		return
	}
	p.lastDraw = now
	elapsed := now.Sub(p.catStart)
	ppTps, tgTps := 0.0, 0.0
	if sec := elapsed.Seconds(); sec > 0 {
		ppTps = float64(p.ppTokens) / sec
		tgTps = float64(p.tgTokens) / sec
	}
	if p.serverSet {
		ppTps, tgTps = p.serverPP, p.serverTG
	}
	// The mouth opens and closes every frame: C, c, C, c...
	pac := "C"
	if p.frame%2 == 1 {
		pac = "c"
	}
	p.frame++
	line := RenderPacman(PacState{
		Label: p.label, Done: p.done, Total: p.total,
		Passed: p.passed, Failed: p.failed, Errors: p.errors,
		PPTps: ppTps, TGTps: tgTps, Elapsed: elapsed, Width: p.width,
		Color: p.color, Pac: pac,
	})
	fmt.Fprintf(p.w, "\r%s%s", line, clearLine)
	p.lineActive = true
}
