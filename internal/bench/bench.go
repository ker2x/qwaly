// Package bench runs a suite of questions against a chat endpoint, grades each
// reply and stores the run as a JSON record.
//
// bench.go defines the row, summary and record types, runs each category with a
// continuous worker pool, grades replies and saves/loads run JSON.
package bench

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"qwaly/internal/client"
	"qwaly/internal/graders"
	"qwaly/internal/suite"
)

// Row is one item's result, as persisted.
type Row struct {
	ID                          string `json:"id"`
	Category                    string `json:"category"`
	Ok                          bool   `json:"ok"`
	Error                       string `json:"error,omitempty"`
	Excerpt                     string `json:"excerpt,omitempty"`
	Hash                        string `json:"hash,omitempty"`
	FinishReason                string `json:"finishReason,omitempty"`
	UsageSeen                   bool   `json:"usageSeen"`
	Labeled                     bool   `json:"labeled,omitempty"`
	PromptTokens                int    `json:"promptTokens"`
	CompletionTokens            int    `json:"completionTokens"`
	ReasoningTokens             int    `json:"reasoningTokens,omitempty"`
	ReasoningDespiteThinkingOff bool   `json:"reasoningDespiteThinkingOff,omitempty"`
	DurationMs                  int64  `json:"durationMs"`
	TTFTMs                      int64  `json:"ttftMs,omitempty"`
	Detail                      string `json:"detail,omitempty"`
	GradeCorrect                int    `json:"gradeCorrect,omitempty"`
	GradeTotal                  int    `json:"gradeTotal,omitempty"`
	LongCorrect                 int    `json:"longCorrect,omitempty"`
	LongTotal                   int    `json:"longTotal,omitempty"`
	LongStale                   int    `json:"longStale,omitempty"`
	Attempts                    int    `json:"attempts,omitempty"`
	Reply                       string `json:"reply,omitempty"`
	Thinking                    bool   `json:"thinking"`
}

// incompleteReason classifies rows excluded from complete-response coverage and
// detailed key statistics: "", "error", or "truncated" (the reply hit max_tokens
// before committing to an answer). Incomplete rows still count as failures in Pct.
func incompleteReason(r Row) string {
	if r.Error != "" {
		return "error"
	}
	if !r.Ok && r.FinishReason == "length" {
		return "truncated"
	}
	return ""
}

// CategorySummary is one category's share of the run. Pct is Passed/Total, so
// errors and truncations count as failed tests. Scored counts complete rows only
// and is used for CoveragePct and detailed key statistics.
type CategorySummary struct {
	Passed           int     `json:"passed"`
	Total            int     `json:"total"`
	Scored           int     `json:"scored"`
	Errors           int     `json:"errors"`
	Truncated        int     `json:"truncated"`
	Pct              float64 `json:"pct"`
	CoveragePct      float64 `json:"coveragePct"`
	BudgetLimited    bool    `json:"budgetLimited"`
	GradeCorrect     int     `json:"gradeCorrect,omitempty"`
	GradeTotal       int     `json:"gradeTotal,omitempty"`
	KeysFound        int     `json:"keysFound,omitempty"`
	KeysTotal        int     `json:"keysTotal,omitempty"`
	KeysStale        int     `json:"keysStale,omitempty"`
	DurationMs       int64   `json:"durationMs,omitempty"`
	PromptTokens     int64   `json:"promptTokens,omitempty"`
	CompletionTokens int64   `json:"completionTokens,omitempty"`
	// AvgPPTps is the mean per-request prompt rate estimated as promptTokens/TTFT
	// over rows that measured both. It is a lower bound under concurrency > 1
	// because TTFT includes queue wait. AvgTGTps and AggPPTps are aggregate token
	// counts over the category's wall-clock time.
	AvgPPTps  float64 `json:"avgPpTps,omitempty"`
	AvgTGTps  float64 `json:"avgTgTps,omitempty"`
	AggPPTps  float64 `json:"aggPpTps,omitempty"`
}

// Record is one finished run as written to disk.
type Record struct {
	BenchID          string                     `json:"benchId"`
	Status           string                     `json:"status"`
	StartedAt        time.Time                  `json:"startedAt"`
	CompletedAt      time.Time                  `json:"completedAt"`
	DurationMs       int64                      `json:"durationMs"`
	Error            string                     `json:"error,omitempty"`
	Warning          string                     `json:"warning,omitempty"`
	URL              string                     `json:"url"`
	Model            string                     `json:"model"`
	SuiteVer         int                        `json:"suiteVersion"`
	ScoringVer       int                        `json:"scoringVersion"`
	Categories       []string                   `json:"categories"`
	Concurrency      int                        `json:"concurrency"`
	LongSizes        []int                      `json:"longSizes,omitempty"`
	LongItems        int                        `json:"longItems,omitempty"`
	AllowPromptCache bool                       `json:"allowPromptCache,omitempty"`
	OverallPct       float64                    `json:"overallPct"`
	Summary          map[string]CategorySummary `json:"summary"`
	Rows             []Row                      `json:"rows"`
}

// Options for one run.
type Options struct {
	URL              string
	Model            string
	APIKey           string
	Categories       []string
	Concurrency      int
	LongSizes        []int
	LongItems        int
	AllowPromptCache bool
}

const (
	maxConsecutiveErrors = 8
	defaultRequestSeed   = 1234
	SuiteVersion         = 1
	ScoringVersion       = 3 // v2: errors and truncations count as failed tests in Pct. v3: MMLU label letters are case-insensitive and the "Answer is" phrasing commits.
)

type runner struct {
	opts   Options
	cli    *client.Client
	rows   []Row
	rowsMu sync.Mutex
}

// Run executes the whole benchmark and returns the finished record.
func Run(ctx context.Context, opts Options, items []suite.Item, rep Reporter) *Record {
	if rep == nil {
		rep = NopReporter{}
	}
	if opts.Concurrency < 1 {
		opts.Concurrency = 1
	}
	started := time.Now()
	r := &runner{opts: opts, cli: client.New(opts.URL, opts.APIKey)}
	byCat := map[string][]suite.Item{}
	order := []string{}
	for _, it := range items {
		if _, seen := byCat[it.Category]; !seen {
			order = append(order, it.Category)
		}
		byCat[it.Category] = append(byCat[it.Category], it)
	}
	fatal := ""
	if err := suite.ValidateItems(items); err != nil {
		fatal = err.Error()
		rep.Message(fatal)
	} else {
		rep.RunStart(len(items))
	}
	catDur := map[string]int64{}
	var attemptedCategories []string
	for _, cat := range order {
		if fatal != "" || ctx.Err() != nil {
			break
		}
		catStart := time.Now()
		fatal = r.runCategory(ctx, byCat[cat], rep)
		catDur[cat] = time.Since(catStart).Milliseconds()
		catRows := r.rowsOf(cat)
		if len(catRows) > 0 {
			attemptedCategories = append(attemptedCategories, cat)
		}
		sum, _ := Summarize(catRows)
		rep.CategoryEnd(cat, sum[cat])
	}

	rows := r.rows
	warning := runWarning(rows)
	summary, overall := Summarize(rows)
	for name, s := range summary {
		s.DurationMs = catDur[name]
		if s.DurationMs > 0 {
			sec := float64(s.DurationMs) / 1000
			s.AggPPTps = round1(float64(s.PromptTokens) / sec)
			s.AvgTGTps = round1(float64(s.CompletionTokens) / sec)
		}
		// Per-request prompt rate via TTFT: the wall-clock aggregate dilutes prompt
		// processing with every second of generation, so pp/s falls as replies get
		// longer instead of measuring prompt speed (#60).
		var estSum float64
		estN := 0
		for _, r := range r.rowsOf(name) {
			if r.TTFTMs > 0 && r.PromptTokens > 0 {
				estSum += float64(r.PromptTokens) * 1000 / float64(r.TTFTMs)
				estN++
			}
		}
		if estN > 0 {
			s.AvgPPTps = round1(estSum / float64(estN))
		}
		summary[name] = s
	}
	completed := time.Now()
	status, recordError := runStatus(fatal, ctx.Err())
	rec := &Record{
		BenchID:          newID(),
		Status:           status,
		StartedAt:        started,
		CompletedAt:      completed,
		DurationMs:       completed.Sub(started).Milliseconds(),
		Error:            recordError,
		Warning:          warning,
		URL:              opts.URL,
		Model:            opts.Model,
		SuiteVer:         SuiteVersion,
		ScoringVer:       ScoringVersion,
		Categories:       attemptedCategories,
		Concurrency:      opts.Concurrency,
		LongSizes:        opts.LongSizes,
		LongItems:        opts.LongItems,
		AllowPromptCache: opts.AllowPromptCache,
		OverallPct:       overall,
		Summary:          summary,
		Rows:             rows,
	}
	return rec
}

// runStatus decides the saved status and error text. A cancelled run never keeps
// a fatal-streak error that raced with cancellation.
func runStatus(fatal string, ctxErr error) (status, errMsg string) {
	switch {
	case ctxErr != nil:
		return "cancelled", ""
	case fatal != "":
		return "failed", fatal
	default:
		return "completed", ""
	}
}

// runCategory runs one category with a worker pool; returns the fatal-streak message
// when 8 requests failed in a row.
func (r *runner) runCategory(ctx context.Context, items []suite.Item, rep Reporter) string {
	if len(items) == 0 {
		return ""
	}
	width := r.opts.Concurrency
	if width < 1 {
		width = 1
	}
	if items[0].Category == "long" {
		width = 1 // huge prompts: one request at a time
	}
	if width > len(items) {
		width = len(items)
	}
	cat := items[0].Category
	var next atomic.Int64
	var wg sync.WaitGroup
	var fatalOnce sync.Once
	var fatalFlag atomic.Bool
	var fatal string
	var streak int64 // consecutive request errors in this category, atomically
	rep.CategoryStart(cat, LabelFor(cat), len(items), width)
	for w := 0; w < width; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if ctx.Err() != nil || fatalFlag.Load() {
					return
				}
				i := int(next.Add(1)) - 1
				if i >= len(items) {
					return
				}
				row := r.runItem(ctx, items[i])
				r.rowsMu.Lock()
				r.rows = append(r.rows, row)
				r.rowsMu.Unlock()
				rep.ItemDone(cat, row)
				if row.Error == "" {
					atomic.StoreInt64(&streak, 0)
					continue
				}
				if ctx.Err() != nil {
					return // cancelled run: don't trip the fatal-error streak
				}
				if atomic.AddInt64(&streak, 1) >= maxConsecutiveErrors {
					fatalOnce.Do(func() {
						if ctx.Err() != nil {
							return // cancellation raced with the streak; stay cancelled
						}
						fatal = "stopped after " + strconv.Itoa(maxConsecutiveErrors) +
							" failed requests in a row: " + row.Error
						fatalFlag.Store(true)
					})
					return
				}
			}
		}()
	}
	wg.Wait()
	return fatal
}

func (r *runner) runItem(ctx context.Context, item suite.Item) Row {
	// Per-item budget: 120 s plus 150 ms per output token, like sparkDash.
	timeout := time.Duration(120_000+item.MaxTokens*150) * time.Millisecond
	itemCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	t0 := time.Now()
	res := r.cli.ChatStream(itemCtx, client.ChatRequest{
		Model:              r.opts.Model,
		Prompt:             item.Prompt,
		MaxTokens:          item.MaxTokens,
		Seed:               defaultRequestSeed,
		Thinking:           item.Thinking,
		NoStorePromptCache: !r.opts.AllowPromptCache,
	})
	row := Row{
		ID:                          item.ID,
		Category:                    item.Category,
		FinishReason:                res.FinishReason,
		PromptTokens:                res.PromptTokens,
		UsageSeen:                   res.UsageSeen,
		CompletionTokens:            res.CompletionTokens,
		ReasoningTokens:             res.ReasoningTokens,
		ReasoningDespiteThinkingOff: reasoningDespiteThinkingOff(item.Thinking, res),
		DurationMs:                  time.Since(t0).Milliseconds(),
		Thinking:                    item.Thinking,
	}
	if res.TTFTMs >= 0 {
		// The client uses -1 for "nothing streamed"; storing 0 lets `omitempty`
		// drop the field instead of serializing a meaningless -1 (#26).
		row.TTFTMs = res.TTFTMs
	}
	if res.Attempts > 1 {
		row.Attempts = res.Attempts
	}
	if row.PromptTokens == 0 && !res.PromptTokensSeen {
		row.PromptTokens = len(item.Prompt) / 4 // estimate; server reported nothing
	}
	sum := []rune(visibleOrReasoning(res))
	row.Hash = hash16(res.Answer)
	row.Excerpt = excerptOf(string(sum), item.Thinking)
	if res.Error != "" {
		if itemCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			row.Error = fmt.Sprintf("timed out after %ds", int(timeout.Seconds()))
		} else {
			row.Error = res.Error
		}
		return row
	}
	g := graders.Score(item, res.Answer)
	row.Ok = g.Ok
	row.Labeled = g.Labeled
	row.Detail = gradeDetail(item, g)
	if g.Detail != "" {
		row.Detail = g.Detail
	}
	row.GradeCorrect = g.GradeCorrect
	row.GradeTotal = g.GradeTotal
	row.LongCorrect = g.LongCorrect
	row.LongTotal = g.LongTotal
	row.LongStale = g.LongStale
	if !g.Ok {
		row.Reply = keepReply(res.Answer, item.Thinking)
		if res.Answer == "" && res.Reasoning != "" {
			row.Reply = "(no visible answer — reasoning only)"
		}
	}
	return row
}

const reasoningWarningText = "thinking-off appears not to be honored; reasoning was observed despite thinking-off requests"

func reasoningDespiteThinkingOff(thinking bool, res client.StreamResult) bool {
	return !thinking && (res.ReasoningSeen || (res.ReasoningTokensSeen && res.ReasoningTokens > 0))
}

// runWarning returns one run-level warning. If reasoning appears despite a
// thinking-off request once, treat thinking-off as unhonored for the whole run.
func runWarning(rows []Row) string {
	for _, row := range rows {
		if row.ReasoningDespiteThinkingOff {
			return reasoningWarningText
		}
	}
	return ""
}

func visibleOrReasoning(res client.StreamResult) string {
	if res.Answer != "" {
		return res.Answer
	}
	return res.Reasoning
}

func gradeDetail(item suite.Item, g graders.Result) string {
	switch item.Category {
	case "arith":
		if g.GradeTotal > 0 {
			return joinDetail(g.Parsed, fmt.Sprintf("%d/%d steps", g.GradeCorrect, g.GradeTotal))
		}
	case "track":
		if g.GradeTotal > 0 {
			return joinDetail(g.Parsed, fmt.Sprintf("%d/%d people", g.GradeCorrect, g.GradeTotal))
		}
	}
	return g.Parsed
}

func joinDetail(parsed, extra string) string {
	if parsed == "" {
		return extra
	}
	return parsed + " · " + extra
}

var wsRe = regexp.MustCompile(`\s+`)

func excerptOf(answer string, thinking bool) string {
	s := strings.TrimSpace(wsRe.ReplaceAllString(answer, " "))
	if s == "" {
		return "(empty reply)"
	}
	r := []rune(s)
	if len(r) <= 160 {
		return s
	}
	if thinking {
		return "…" + string(r[len(r)-160:])
	}
	return string(r[:160]) + "…"
}

func keepReply(answer string, thinking bool) string {
	r := []rune(answer)
	if len(r) <= 4000 {
		return answer
	}
	if thinking {
		return "…" + string(r[len(r)-4000:])
	}
	return string(r[:4000]) + "…"
}

func hash16(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// LabelFor returns the category display name, matching sparkDash's names.
func LabelFor(cat string) string {
	switch cat {
	case "qa":
		return "QA"
	case "reason":
		return "Reasoning"
	case "arith":
		return "Arithmetic chain"
	case "track":
		return "State tracking"
	case "gsm8k":
		return "GSM8K (Platinum)"
	case "mmlupro":
		return "MMLU-Pro"
	case "math500":
		return "MATH-500"
	case "follow":
		return "Instruction following"
	case "long":
		return "Long-context recall"
	case "tokenizer":
		return "Tokenizer"
	}
	return cat
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b[:4]) + "-" + hex.EncodeToString(b[4:8]) + "-" + hex.EncodeToString(b[8:12]) + "-" + hex.EncodeToString(b[12:])
}

// Summarize aggregates rows into per-category summaries and the overall percentage
// (mean of all attempted category percentages, one decimal). Every attempted item
// is in its category's denominator; errors and truncations contribute zero passes.
func Summarize(rows []Row) (map[string]CategorySummary, float64) {
	cats := map[string]*CategorySummary{}
	var order []string
	for _, r := range rows {
		c, seen := cats[r.Category]
		if !seen {
			c = &CategorySummary{}
			cats[r.Category] = c
			order = append(order, r.Category)
		}
		c.Total++
		switch incompleteReason(r) {
		case "error":
			c.Errors++
		case "truncated":
			c.Truncated++
			c.BudgetLimited = true
		default:
			c.Scored++
			if r.Ok {
				c.Passed++
			}
			c.GradeCorrect += r.GradeCorrect
			c.GradeTotal += r.GradeTotal
			c.KeysFound += r.LongCorrect
			c.KeysTotal += r.LongTotal
			c.KeysStale += r.LongStale
		}
		c.PromptTokens += int64(r.PromptTokens)
		c.CompletionTokens += int64(r.CompletionTokens)
	}
	out := map[string]CategorySummary{}
	var pctSum float64
	var pctCount int
	for _, name := range order {
		c := cats[name]
		if c.Total > 0 {
			c.Pct = round1(100 * float64(c.Passed) / float64(c.Total))
			c.CoveragePct = round1(100 * float64(c.Scored) / float64(c.Total))
			pctSum += c.Pct
			pctCount++
		}
		out[name] = *c
	}
	overall := 0.0
	if pctCount > 0 {
		overall = round1(pctSum / float64(pctCount))
	}
	return out, overall
}

func round1(v float64) float64 {
	return float64(int64(v*10+0.5)) / 10
}

// Save writes the run record into outDir and returns the file path. The filename
// includes the run's unique BenchID so two runs started in the same second do not
// overwrite each other, and the temporary file is created uniquely in outDir.
func Save(rec *Record, outDir string) (string, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	suffix := rec.BenchID
	if suffix == "" {
		suffix = strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	name := rec.StartedAt.UTC().Format("2006-01-02T150405") + "-" + sanitize(rec.Model) + "-" + sanitize(suffix) + ".json"
	path := filepath.Join(outDir, name)
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(outDir, ".qwaly-*.tmp")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if _, err := f.Write(b); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

var unsanitize = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func sanitize(s string) string {
	s = strings.Trim(unsanitize.ReplaceAllString(s, "-"), "-")
	if s == "" {
		return "model"
	}
	r := []rune(s)
	if len(r) > 48 {
		s = string(r[:48])
	}
	return s
}

// LoadRecord reads a saved run file.
func LoadRecord(path string) (*Record, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rec Record
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// rowsOf snapshots the rows collected so far for one category.
func (r *runner) rowsOf(category string) []Row {
	r.rowsMu.Lock()
	defer r.rowsMu.Unlock()
	var out []Row
	for _, row := range r.rows {
		if row.Category == category {
			out = append(out, row)
		}
	}
	return out
}
