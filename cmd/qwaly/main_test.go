// main_test.go checks that --help lists every available category.

package main

import (
	"bytes"
	"flag"
	"strings"
	"testing"

	"qwaly/internal/bench"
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

func TestRetestInheritsPromptCacheAndWarnsOnVersionMismatch(t *testing.T) {
	rec := &bench.Record{
		AllowPromptCache: true,
		SuiteVer:         bench.SuiteVersion,
		ScoringVer:       bench.ScoringVersion,
	}
	if !resolveAllowPromptCache(false, false, rec) {
		t.Error("retest without the flag should inherit AllowPromptCache")
	}
	if resolveAllowPromptCache(false, true, rec) {
		t.Error("explicit --allow-prompt-cache=false should win")
	}
	if retestVersionWarning(rec) != "" {
		t.Error("matching versions should not warn")
	}
	rec.SuiteVer = bench.SuiteVersion + 1
	if retestVersionWarning(rec) == "" {
		t.Error("suite version mismatch should warn")
	}
	rec.SuiteVer = bench.SuiteVersion
	rec.ScoringVer = bench.ScoringVersion + 1
	if retestVersionWarning(rec) == "" {
		t.Error("scoring version mismatch should warn")
	}
}
