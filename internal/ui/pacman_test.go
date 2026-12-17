// pacman_test.go unit-tests the pacman line layout, column alignment, color
// and mouth animation, and the reporter's event flow.

package ui

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"qwaly/internal/bench"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestRenderPacmanLayout(t *testing.T) {
	line := RenderPacman(PacState{
		Label: "MMLU-Pro", Done: 150, Total: 300,
		Passed: 130, Failed: 18, Errors: 2, PPTps: 850.5, TGTps: 42.3, Elapsed: 35 * time.Second, Width: 140,
	})
	plain := ansiRe.ReplaceAllString(line, "")
	if strings.Contains(line, "\x1b") {
		t.Error("color disabled but ANSI escape present")
	}
	for _, want := range []string{"150/300", "130 ok", " 18 fail", "  2 err", "851 pp/s", "42 tg/s", "00:35"} {
		if strings.Contains(plain, "%") {
			t.Errorf("percentage should not be shown: %q", plain)
		}
		if !strings.Contains(plain, want) {
			t.Errorf("stats missing %q: %q", want, plain)
		}
	}
	if utf8.RuneCountInString(plain) > 140 {
		t.Errorf("line wider than terminal: %d", utf8.RuneCountInString(plain))
	}
	// Fixed label column (21) + 2 spaces: bar starts at column 23.
	prefix := "MMLU-Pro" + strings.Repeat(" ", 15)
	if !strings.HasPrefix(plain, prefix+"[") {
		t.Fatalf("prefix wrong: %q", plain)
	}
	// Bar sits between column 23 and the "  " before the stats.
	restRunes := []rune(plain[len(prefix):])
	closeIdx := strings.Index(string(restRunes), "]")
	bar := restRunes[:closeIdx+1]
	cells := (len(bar) - 1) / 2
	if bar[0] != '[' || bar[len(bar)-1] != ']' {
		t.Fatalf("bar must be bracketed: %q", string(bar))
	}
	ci := strings.Index(string(bar), "C")
	eaten := (cells - 1) * 150 / 300
	if ci != 1+2*eaten {
		t.Errorf("pacman position = %d, want %d: %q", ci, 1+2*eaten, string(bar))
	}
	if string(bar[1:ci]) != strings.Repeat("- ", eaten) {
		t.Errorf("eaten part must be spaced dashes: %q", string(bar))
	}
	remaining := cells - 1 - eaten
	wantRest := ""
	if remaining > 0 {
		wantRest = " " + strings.Repeat("o ", remaining-1) + "o"
	}
	if rest := string(bar[ci+1 : len(bar)-1]); rest != wantRest {
		t.Errorf("remaining part = %q, want %q: %q", rest, wantRest, string(bar))
	}
}

func TestRenderPacmanAlignsColumns(t *testing.T) {
	render := func(label string) string {
		return RenderPacman(PacState{
			Label: label, Done: 10, Total: 20, Passed: 8, Failed: 2,
			Elapsed: 3 * time.Second, Width: 120,
		})
	}
	a, b := render("QA"), render("Instruction following")
	if strings.Index(a, "[") != strings.Index(b, "[") {
		t.Errorf("bar start differs: %d vs %d\n%s\n%s", strings.Index(a, "["), strings.Index(b, "["), a, b)
	}
	if len(a) != len(b) {
		t.Errorf("line lengths differ: %d vs %d\n%s\n%s", len(a), len(b), a, b)
	}
	sa := a[strings.Index(a, "]")+3:]
	sb := b[strings.Index(b, "]")+3:]
	if sa != sb {
		t.Errorf("stats column differs:\n%q\n%q", sa, sb)
	}
}

func TestRenderPacmanColorAndMouth(t *testing.T) {
	line := RenderPacman(PacState{
		Label: "QA", Done: 1, Total: 4, Passed: 1, Width: 60, Color: true, Pac: "c",
	})
	plain := ansiRe.ReplaceAllString(line, "")
	if !strings.Contains(plain, "c") || strings.Contains(plain, "C") {
		t.Errorf("closed mouth should render 'c': %q", plain)
	}
	if !strings.Contains(line, "\x1b[33m") {
		t.Errorf("pacman color missing: %q", line)
	}
	if utf8.RuneCountInString(plain) > 60 {
		t.Errorf("width overflow: %d", utf8.RuneCountInString(plain))
	}
	if strings.ContainsAny(line, "ᗧ•") {
		t.Errorf("no unicode glyphs allowed: %q", line)
	}
}

func TestRenderPacmanNarrowAndDone(t *testing.T) {
	line := RenderPacman(PacState{
		Label: "Instruction following", Done: 40, Total: 40, Passed: 30, Failed: 10,
		Elapsed: 12 * time.Second, Width: 45,
	})
	if utf8.RuneCountInString(line) > 45 {
		t.Errorf("narrow line too wide (%d): %q", utf8.RuneCountInString(line), line)
	}
	if !strings.Contains(line, "40/40") {
		t.Errorf("compact stats missing: %q", line)
	}
	bar := line[strings.Index(line, "[") : strings.Index(line, "]")+1]
	if strings.Contains(bar, "o") || !strings.HasSuffix(bar, "C]") {
		t.Errorf("finished bar should have no pellets and end with pacman at the right bracket: %q", line)
	}
}

func TestPacReporterFlow(t *testing.T) {
	var buf bytes.Buffer
	p := &PacReporter{w: &buf, width: 140}
	p.RunStart(3)
	p.Message("qwaly bench — 3 items")
	p.CategoryStart("qa", "Short-answer QA", 2, 1)
	p.ItemDone("qa", bench.Row{ID: "qa-1", Ok: true, DurationMs: 10})
	p.ItemDone("qa", bench.Row{ID: "qa-2", Ok: false, DurationMs: 20})
	p.CategoryEnd("qa", bench.CategorySummary{})
	p.CategoryStart("arith", "Arithmetic chains", 1, 1)
	p.ItemDone("arith", bench.Row{ID: "a-1", Error: "HTTP 500"})
	p.CategoryEnd("arith", bench.CategorySummary{})
	out := buf.String()
	if !strings.Contains(out, "qwaly bench — 3 items") {
		t.Errorf("message missing: %q", out)
	}
	for _, want := range []string{"  1 ok", "  1 fail", "  1 err"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing: %q", want, out)
		}
	}
	if !strings.HasSuffix(out, "\n") {
		t.Errorf("should end on a new line")
	}
}

func TestPacReporterAlternatesMouth(t *testing.T) {
	var buf bytes.Buffer
	p := &PacReporter{w: &buf, width: 80}
	p.CategoryStart("qa", "QA", 4, 1)
	for i := 0; i < 4; i++ {
		p.ItemDone("qa", bench.Row{ID: "x", Ok: true, DurationMs: 1})
	}
	out := buf.String()
	if !strings.Contains(out, "C") || !strings.Contains(out, "c") {
		t.Errorf("mouth should alternate C/c across frames: %q", out)
	}
}

func TestPacReporterServerRatesOverride(t *testing.T) {
	var buf bytes.Buffer
	p := &PacReporter{w: &buf, width: 140}
	p.CategoryStart("qa", "QA", 4, 1)
	p.ItemDone("qa", bench.Row{ID: "x", Ok: true, PromptTokens: 10, CompletionTokens: 100, DurationMs: 1})
	buf.Reset()
	p.SetServerRates(512.5, 33.3)
	out := buf.String()
	if !strings.Contains(out, "513 pp/s") || !strings.Contains(out, "33 tg/s") {
		t.Errorf("server rates not shown: %q", out)
	}
}
