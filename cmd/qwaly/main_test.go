// main_test.go checks that --help lists every available category.

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"strings"
	"testing"

	"qwaly/internal/bench"
	"qwaly/internal/client"
	"qwaly/internal/suite"
)

func TestUsageListsAllCategories(t *testing.T) {
	fs := flag.NewFlagSet("qwaly", flag.ContinueOnError)
	var buf bytes.Buffer
	fs.SetOutput(&buf)
	usage(fs)()
	out := buf.String()
	for _, c := range suite.Categories {
		if !strings.Contains(out, c) {
			t.Errorf("usage missing category %q:\n%s", c, out)
		}
	}
	if !strings.Contains(out, `"all"`) {
		t.Errorf("usage should mention --categories all:\n%s", out)
	}
}

func TestValidateNoPositionalArgs(t *testing.T) {
	if err := validateNoPositionalArgs(nil); err != nil {
		t.Errorf("no positional arguments should be accepted: %v", err)
	}
	if err := validateNoPositionalArgs([]string{"unexpected"}); err == nil || !strings.Contains(err.Error(), "unexpected") {
		t.Errorf("unexpected positional argument was not rejected: %v", err)
	}
	if err := validateNoPositionalArgs([]string{"one", "two"}); err == nil || !strings.Contains(err.Error(), "one two") {
		t.Errorf("multiple positional arguments were not reported: %v", err)
	}
}

func TestValidateModeFlagsRejectsDryRunWithDumpSuite(t *testing.T) {
	if err := validateModeFlags(true, "/tmp/opencode/qwaly-suite.json"); err == nil {
		t.Error("--dry-run with --dump-suite should be rejected")
	}
	for _, c := range []struct {
		dryRun    bool
		dumpSuite string
	}{
		{true, ""},
		{false, "/tmp/opencode/qwaly-suite.json"},
		{false, ""},
	} {
		if err := validateModeFlags(c.dryRun, c.dumpSuite); err != nil {
			t.Errorf("validateModeFlags(%v, %q) = %v, want nil", c.dryRun, c.dumpSuite, err)
		}
	}
}

func TestModelsProbeErrorMessages(t *testing.T) {
	base := "http://host:8731/v1"
	transport := modelsProbeErrorMessage(base, errors.New("dial tcp: connection refused"))
	if !strings.HasPrefix(transport, "cannot reach "+base+"/models: ") {
		t.Errorf("transport message = %q", transport)
	}
	httpMsg := modelsProbeErrorMessage(base, &client.ModelsHTTPError{StatusCode: 404, Body: `{"error":"Not Found"}`})
	if !strings.HasPrefix(httpMsg, "server at "+base+"/models returned HTTP 404: ") ||
		!strings.Contains(httpMsg, "ending in /v1") {
		t.Errorf("HTTP message = %q", httpMsg)
	}
	if strings.HasPrefix(httpMsg, "cannot reach") {
		t.Errorf("HTTP error must not claim the server is unreachable: %q", httpMsg)
	}
	decode := modelsProbeErrorMessage(base, &client.ModelsDecodeError{Err: errors.New("invalid character")})
	if !strings.HasPrefix(decode, "invalid response from "+base+"/models: ") {
		t.Errorf("decode message = %q", decode)
	}
}

func TestCancelledDuringDiscovery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !cancelledDuringDiscovery(ctx, context.Canceled) {
		t.Error("a cancelled parent context should be treated as cancellation")
	}
	if !cancelledDuringDiscovery(context.Background(), context.Canceled) {
		t.Error("a context.Canceled probe error should be treated as cancellation")
	}
	if cancelledDuringDiscovery(context.Background(), context.DeadlineExceeded) {
		t.Error("a probe timeout should not be treated as user cancellation")
	}
	if cancelledDuringDiscovery(context.Background(), errors.New("connection refused")) {
		t.Error("an ordinary probe error should not be treated as cancellation")
	}
}

func TestSummaryWarning(t *testing.T) {
	if got := summaryWarning(&bench.Record{}); got != "" {
		t.Errorf("summary warning without a warning = %q, want empty", got)
	}
	got := summaryWarning(&bench.Record{Warning: "thinking-off appears not to be honored"})
	if got != "warning: thinking-off appears not to be honored" {
		t.Errorf("summary warning = %q, want run-level warning", got)
	}
}

func TestParseCategoriesRejectsEmptyAndDedupes(t *testing.T) {
	for _, s := range []string{"", ", ,", " \t"} {
		if got, err := parseCategories(s); err == nil {
			t.Errorf("parseCategories(%q) = %v, want error", s, got)
		}
	}
	got, err := parseCategories("qa, qa, gsm8k")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "qa" || got[1] != "gsm8k" {
		t.Errorf("duplicates should collapse preserving order: %v", got)
	}
	all, err := parseCategories("all")
	if err != nil || len(all) != len(suite.Categories) {
		t.Errorf("all = %v err=%v", all, err)
	}
}

func TestParseLongSizesRejectsEmptyAndDuplicates(t *testing.T) {
	for _, s := range []string{"", " , ", "8192,8192", "8192, 8192"} {
		if got, err := parseLongSizes(s); err == nil {
			t.Errorf("parseLongSizes(%q) = %v, want error", s, got)
		}
	}
	got, err := parseLongSizes("8192, 32768")
	if err != nil || len(got) != 2 || got[0] != 8192 || got[1] != 32768 {
		t.Errorf("parseLongSizes = %v err=%v", got, err)
	}
}
