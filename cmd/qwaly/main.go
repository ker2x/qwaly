// Command qwaly runs the LLM quality benchmark against an OpenAI-compatible
// chat endpoint and saves the scored run as JSON.
//
// main.go parses flags, resolves the run configuration, prints the final summary
// table and wires the progress reporter.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"qwaly/internal/bench"
	"qwaly/internal/client"
	"qwaly/internal/suite"
	"qwaly/internal/ui"
)

func main() {
	urlFlag := flag.String("url", "http://127.0.0.1:8731/v1", "OpenAI-compatible base URL")
	modelFlag := flag.String("model", "", "model id (default: the first model the server serves)")
	apiKeyFlag := flag.String("api-key", "", "bearer token if the server requires one (default: $QWALY_API_KEY)")
	catsFlag := flag.String("categories", "all", "comma-separated categories, or \"all\"")
	longSizesFlag := flag.String("long-sizes", "32768", "comma-separated context sizes for long items (8192…262144)")
	longItemsFlag := flag.Int("long-items", 3, "items per long-context size (1-5), covering needle depths")
	concurrencyFlag := flag.Int("concurrency", 4, "parallel requests per category (min 1; long-context items always run one at a time)")
	outDir := flag.String("out", "runs", "directory for run JSON files")
	dryRun := flag.Bool("dry-run", false, "generate the suite and print a composition report, no requests")
	dumpSuite := flag.String("dump-suite", "", "write the generated suite as JSON to this file and exit")
	allowCache := flag.Bool("allow-prompt-cache", false, "let the server store prompts in its prompt cache (default: send prompt_cache_policy=no_store so every run is cold and reproducible)")
	plain := flag.Bool("plain", false, "plain one-line-per-item output instead of the live pacman progress bar (also automatic when stderr is not a terminal)")
	flag.Usage = usage(flag.CommandLine)
	flag.Parse()

	if err := validateNoPositionalArgs(flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		flag.Usage()
		os.Exit(2)
	}
	if err := validateModeFlags(*dryRun, *dumpSuite); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	setFlags := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })

	apiKey := *apiKeyFlag
	if !setFlags["api-key"] {
		apiKey = os.Getenv("QWALY_API_KEY")
	}

	url, model := *urlFlag, *modelFlag
	allowCacheVal := *allowCache

	categories, err := parseCategories(*catsFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	sizes, err := parseLongSizes(*longSizesFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	count := clampLongItems(*longItemsFlag)
	width := *concurrencyFlag
	if width < 1 {
		width = 1
	}

	items, err := suite.Generate(categories, sizes, count)
	if err != nil {
		fmt.Fprintln(os.Stderr, "suite generation failed:", err)
		os.Exit(1)
	}

	if *dumpSuite != "" {
		b, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, "encoding suite failed:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(*dumpSuite, b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("wrote %d items to %s\n", len(items), *dumpSuite)
		return
	}

	if *dryRun {
		fmt.Printf("suite: %d items\n", len(items))
		for _, c := range suite.Categories {
			n := 0
			for _, it := range items {
				if it.Category == c {
					n++
				}
			}
			if n > 0 {
				fmt.Printf("  %-8s %4d items\n", c, n)
			}
		}
		fmt.Printf("endpoint: %s\n", url)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cli := client.New(url, apiKey)
	chosen := model
	if chosen == "" {
		models, err := cli.ModelsProbe(ctx)
		if err != nil {
			if cancelledDuringDiscovery(ctx, err) {
				fmt.Fprintln(os.Stderr, "cancelled")
				os.Exit(130)
			}
			fmt.Fprintln(os.Stderr, modelsProbeErrorMessage(strings.TrimRight(url, "/"), err))
			os.Exit(1)
		}
		if len(models) == 0 {
			fmt.Fprintln(os.Stderr, "no model given and /models returned no models; use --model")
			os.Exit(1)
		}
		if id, ok := models[0]["id"].(string); ok && id != "" {
			chosen = id
		} else {
			fmt.Fprintln(os.Stderr, "could not read a model id from /models; use --model")
			os.Exit(1)
		}
		fmt.Printf("serving model: %s\n", chosen)
	}

	rep := makeReporter(*plain)
	pollCtx, stopPoll := context.WithCancel(ctx)
	if pac, ok := rep.(*ui.PacReporter); ok {
		ui.StartMetricsPoller(pollCtx, url, apiKey, pac)
	}
	rep.Message(fmt.Sprintf("qwaly bench — %d items against %s (%s)", len(items), chosen, url))

	rec := bench.Run(ctx, bench.Options{
		URL:              url,
		Model:            chosen,
		APIKey:           apiKey,
		Categories:       categories,
		Concurrency:      width,
		LongSizes:        sizes,
		LongItems:        count,
		AllowPromptCache: allowCacheVal,
	}, items, rep)
	stopPoll()

	printSummary(rec)
	path, err := bench.Save(rec, *outDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "saving run failed:", err)
		os.Exit(1)
	}
	fmt.Printf("\nrun %s (%s) saved to %s\n", rec.BenchID, rec.Status, path)
	if rec.Status == "cancelled" {
		os.Exit(130)
	}
	if rec.Status == "failed" {
		fmt.Fprintln(os.Stderr, "failure:", rec.Error)
		os.Exit(1)
	}
}

// validateNoPositionalArgs rejects arguments that the CLI does not define.
func validateNoPositionalArgs(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(args, " "))
	}
	return nil
}

// validateModeFlags rejects mutually exclusive output modes.
func validateModeFlags(dryRun bool, dumpSuite string) error {
	if dryRun && dumpSuite != "" {
		return fmt.Errorf("cannot combine --dry-run with --dump-suite")
	}
	return nil
}

// modelsProbeErrorMessage formats a /models probe failure, distinguishing an
// unreachable endpoint from an HTTP error or an unreadable response.
func modelsProbeErrorMessage(baseURL string, err error) string {
	var httpErr *client.ModelsHTTPError
	var decodeErr *client.ModelsDecodeError
	switch {
	case errors.As(err, &httpErr):
		msg := fmt.Sprintf("server at %s/models returned HTTP %d", baseURL, httpErr.StatusCode)
		if httpErr.Body != "" {
			msg += ": " + httpErr.Body
		}
		return msg + "\nhint: check that --url is the OpenAI-compatible base URL (usually ending in /v1)"
	case errors.As(err, &decodeErr):
		return fmt.Sprintf("invalid response from %s/models: %v", baseURL, decodeErr.Err)
	default:
		return fmt.Sprintf("cannot reach %s/models: %v", baseURL, err)
	}
}

// cancelledDuringDiscovery reports whether the parent run context was cancelled
// while probing /models. A probe timeout is not a user cancellation.
func cancelledDuringDiscovery(ctx context.Context, err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
}

// usage prints the flag help plus every category available to --categories.
func usage(fs *flag.FlagSet) func() {
	return func() {
		out := fs.Output()
		fmt.Fprintf(out, "Usage: qwaly [flags]\n\nCategories for --categories (comma-separated, or \"all\"):\n")
		for _, c := range suite.Categories {
			fmt.Fprintf(out, "  %-10s %s\n", c, bench.LabelFor(c))
		}
		fmt.Fprintf(out, "\nDefault: all categories\n\nFlags:\n")
		fs.PrintDefaults()
	}
}

func makeReporter(plain bool) bench.Reporter {
	if plain || !ui.IsTerminal(os.Stderr) || ui.TermDumb() {
		return bench.NewPlainReporter(os.Stderr)
	}
	return ui.NewPacReporter(os.Stderr)
}

func parseCategories(s string) ([]string, error) {
	categories := splitTrim(s)
	if len(categories) == 1 && categories[0] == "all" {
		return append([]string{}, suite.Categories...), nil
	}
	var out []string
	seen := map[string]bool{}
	for _, c := range categories {
		if !containsStr(suite.Categories, c) {
			return nil, fmt.Errorf("unknown category %q (known: %s)", c, strings.Join(suite.Categories, ", "))
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	if err := validateCategories(out); err != nil {
		return nil, err
	}
	return out, nil
}

func validateCategories(categories []string) error {
	if len(categories) == 0 {
		return fmt.Errorf("no categories selected (known: %s)", strings.Join(suite.Categories, ", "))
	}
	for _, c := range categories {
		if !containsStr(suite.Categories, c) {
			return fmt.Errorf("unknown category %q (known: %s)", c, strings.Join(suite.Categories, ", "))
		}
	}
	return nil
}

func parseLongSizes(s string) ([]int, error) {
	parts := splitTrim(s)
	if len(parts) == 0 {
		return nil, fmt.Errorf("no long sizes selected (valid: 8192, 16384, 32768, 65536, 131072, 262144)")
	}
	sizes := make([]int, 0, len(parts))
	seen := map[int]bool{}
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || !suite.ValidLongSize(n) {
			return nil, fmt.Errorf("invalid long size %q (valid: 8192, 16384, 32768, 65536, 131072, 262144)", p)
		}
		if seen[n] {
			return nil, fmt.Errorf("duplicate long size %d", n)
		}
		seen[n] = true
		sizes = append(sizes, n)
	}
	return sizes, nil
}

func clampLongItems(n int) int {
	if n < 1 {
		return 1
	}
	if n > 5 {
		return 5
	}
	return n
}

func printSummary(rec *bench.Record) {
	fmt.Println()
	fmt.Printf("%-28s %7s %9s %8s %10s %8s %8s\n", "category", "pct", "passed", "errors", "truncated", "pp/s", "tg/s")
	names := make([]string, 0, len(rec.Summary))
	for name := range rec.Summary {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return indexOf(suite.Categories, names[i]) < indexOf(suite.Categories, names[j]) })
	for _, name := range names {
		s := rec.Summary[name]
		fmt.Printf("%-28s %6.1f%% %5d/%-3d %8d %10d %8.0f %8.0f\n", bench.LabelFor(name), s.Pct, s.Passed, s.Total, s.Errors, s.Truncated, s.AvgPPTps, s.AvgTGTps)
	}
	fmt.Printf("%-28s %6.1f%%\n", "overall", rec.OverallPct)
	if warning := summaryWarning(rec); warning != "" {
		fmt.Println(warning)
	}
}

func summaryWarning(rec *bench.Record) string {
	if rec.Warning == "" {
		return ""
	}
	return "warning: " + rec.Warning
}

func splitTrim(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return len(list)
}
