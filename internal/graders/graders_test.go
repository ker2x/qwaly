// graders_test.go unit-tests the shared answer parsing and the QA, reasoning,
// arithmetic, state-tracking and multiple-choice scorers.

package graders

import (
	"testing"
	"unicode/utf8"

	"qwaly/internal/suite"
)

func TestVisibleAnswer(t *testing.T) {
	open := "<" + "think>"
	closeTag := "<" + "/think>"
	cases := []struct{ in, want string }{
		{"a" + open + "hidden\nstuff" + closeTag + "visible", "avisible"},
		{"<THINK>upper" + closeTag + "body", "body"},
		{"no tags at all", "no tags at all"},
		{"trailing open" + open + "never closed", "trailing open"},
		{closeTag + "after close only", "after close only"},
		// Non-ASCII text whose lowercase form has a different UTF-8 byte length must
		// not shift the offset of a following stray tag.
		{"\u212a" + closeTag + "ok", "ok"},
		{"\u212a" + open + "x", "\u212a"},
		{"\u0130" + closeTag + "yes", "yes"},
	}
	for _, c := range cases {
		if g := VisibleAnswer(c.in); g != c.want {
			t.Errorf("VisibleAnswer(%q)=%q want %q", c.in, g, c.want)
		}
		if !utf8.ValidString(VisibleAnswer(c.in)) {
			t.Errorf("VisibleAnswer(%q) returned invalid UTF-8", c.in)
		}
	}
}

func TestEmptyAcceptDoesNotPanic(t *testing.T) {
	for _, mode := range []string{"number", "date", "list", "binary", "word", "substring", ""} {
		if ScoreQa(nil, mode, "Answer: 1") {
			t.Errorf("empty accept in mode %q should fail", mode)
		}
	}
	if r := Score(suite.Item{Category: "qa", Mode: "date"}, "2024-01-01"); r.Ok {
		t.Error("empty accept item should not pass")
	}
	if r := Score(suite.Item{Category: "arith"}, "Answer: 1"); r.Ok {
		t.Error("nil ExpectedNum should not panic or pass")
	}
	if r := Score(suite.Item{Category: "gsm8k"}, "Answer: 1"); r.Ok {
		t.Error("nil ExpectedFloat should not panic or pass")
	}
}

func TestNumbersIn(t *testing.T) {
	n := NumbersIn("the list 1, 2, 3 and 1,234 then 1,2,4")
	want := []float64{1, 2, 3, 1234, 1, 2, 4}
	if len(n) != len(want) {
		t.Fatalf("got %v", n)
	}
	for i := range want {
		if n[i] != want[i] {
			t.Fatalf("got %v want %v", n, want)
		}
	}
	if got := NumbersIn("date 2024-01-01 end"); len(got) != 3 || got[0] != 2024 || got[1] != 1 || got[2] != 1 {
		t.Errorf("date minus must not sign: %v", got)
	}
	if got := NumbersIn("value -5 now"); len(got) != 1 || got[0] != -5 {
		t.Errorf("signed after space: %v", got)
	}
}

func TestScoreSingleAnswerLine(t *testing.T) {
	ok, _, labeled := ScoreSingle(540, "work work\nAnswer: 540")
	if !ok || !labeled {
		t.Errorf("plain: ok=%v labeled=%v", ok, labeled)
	}
	if ok, _, _ := ScoreSingle(540, "Answer: 1200 or 1201"); ok {
		t.Error("hedge pair must fail")
	}
	if ok, _, _ := ScoreSingle(540, "Answer: 32, 33"); ok {
		t.Error("pair on one line must fail")
	}
	if ok, _, _ := ScoreSingle(25, "Answer: 25%"); !ok {
		t.Error("percent suffix")
	}
	if ok, _, _ := ScoreSingle(5, "Answer: 5 is wrong"); ok {
		t.Error("stopword suffix must fail")
	}
	if ok, _, _ := ScoreSingle(540, `Answer: \boxed{540}`); !ok {
		t.Error("latex boxed")
	}
	if ok, _, _ := ScoreSingle(540, "Answer: 540 (3*3*60)"); !ok {
		t.Error("working in parens")
	}
	if ok, _, _ := ScoreSingle(540, "Answer: 540 (or 541)"); ok {
		t.Error("paren hedge must fail")
	}
	if ok, _, _ := ScoreSingle(540, "Answer: 1,200.9"); ok {
		t.Error("1200.9 is not 1200")
	}
	if ok, _, _ := ScoreSingle(1200, "Answer: $1,200$"); !ok {
		t.Error("dollars and commas")
	}
	if _, _, labeled := ScoreSingle(5, "Answer: <final number>"); labeled {
		t.Error("instruction restatement is not an answer")
	}
}

func TestScoreReasonPair(t *testing.T) {
	ok, parsed, _ := ScoreReason(3, 7, "reasoning\nAnswer: 3, 7")
	if !ok || parsed != "3, 7" {
		t.Errorf("pair: %v %q", ok, parsed)
	}
	if ok, _, _ := ScoreReason(3, 7, "Answer: 3, 7 or 8"); ok {
		t.Error("hedged pair must fail")
	}
	if ok, _, _ := ScoreReason(3, 7, "Answer: **3**, **7**"); !ok {
		t.Error("markdown wrapped pair")
	}
	if ok, _, _ := ScoreReason(3, 7, "Answer: 3.9, 7.9"); ok {
		t.Error("non-integer pair must not be truncated to an integer match")
	}
	if ok, _, _ := ScoreReason(3, 7, "Answer: 3.999, 7"); ok {
		t.Error("non-integer first value must fail")
	}
}

func TestScoreArithSteps(t *testing.T) {
	steps := []int64{10, 20, 30}
	ok, _, _, gc, gt := ScoreArith(30, steps, "Step 1: 10\nStep 2: 15\nStep 2: 20\nStep 3: 30\nAnswer: 30")
	if !ok || gc != 3 || gt != 3 {
		t.Errorf("last line per step should count: ok=%v %d/%d", ok, gc, gt)
	}
}

func TestScoreTrack(t *testing.T) {
	people := []string{"Ana", "Bo", "Cy", "Di", "Ed"}
	exp := []int64{10, 20, 30, 40, 50}
	ok, _, _, gc, gt := ScoreTrack(people, exp, "Answer: Ana=10, Bo=20, Cy=30, Di=40, Ed=50")
	if !ok || gc != 5 || gt != 5 {
		t.Errorf("all right: %v %d/%d", ok, gc, gt)
	}
	ok, _, _, gc, _ = ScoreTrack(people, exp, "Answer: Ana=10, Bo=21, Cy=30, Di=40")
	if ok || gc != 3 {
		t.Errorf("graded partial: %v %d", ok, gc)
	}
	// "Banana" must not satisfy "Ana" through an unanchored substring match.
	ok, _, _, gc, _ = ScoreTrack([]string{"Ana", "Bo"}, []int64{5, 20}, "Answer: Banana=5, Bo=20")
	if ok || gc != 1 {
		t.Errorf("name must match on a word boundary: ok=%v correct=%d", ok, gc)
	}
}

func TestScoreTrackLengthMismatch(t *testing.T) {
	for _, tc := range []struct {
		people   []string
		expected []int64
	}{
		{people: []string{"Ana", "Bo"}, expected: []int64{1}},
		{people: []string{"Ana"}, expected: []int64{1, 2}},
	} {
		ok, parsed, _, correct, total := ScoreTrack(tc.people, tc.expected, "Answer: Ana=1")
		if ok || parsed != "People/Track length mismatch" || correct != 0 || total != len(tc.people) {
			t.Errorf("ScoreTrack mismatch: ok=%v parsed=%q correct=%d total=%d", ok, parsed, correct, total)
		}
	}
}

func TestScoreQaModes(t *testing.T) {
	if ScoreQa([]string{"391"}, "number", "391. Correction: I made an error, it is 5") {
		t.Error("last number commits; this answer retracts")
	}
	if !ScoreQa([]string{"391"}, "number", "not 5 — it is 391") {
		t.Error("last number should commit")
	}
	if ScoreQa([]string{"canberra"}, "word", "Not canberra") {
		t.Error("negated word must fail")
	}
	if !ScoreQa([]string{"canberra"}, "word", "Canberra, not Sydney") {
		t.Error("negation aimed at another word must pass")
	}
	if !ScoreQa([]string{"canberra"}, "word", "The capital of Australia is **Canberra**") {
		t.Error("bold ending")
	}
	if ScoreQa([]string{"canberra"}, "word", "Canberra is wrong") {
		t.Error("trailing negation")
	}
	for _, reply := range []string{
		"Maybe the capital is Canberra",
		"It is either Sydney or Canberra",
		"Canberra. Wait, actually Sydney",
		"Wait, actually Canberra",
	} {
		if ScoreQa([]string{"canberra"}, "word", reply) {
			t.Errorf("hedged or retracted word answer must fail: %q", reply)
		}
	}
	if !ScoreQa([]string{"1\u00a0000"}, "number", "1000") {
		t.Error("number accept with non-breaking space should match")
	}
	if !ScoreQa([]string{"1101"}, "binary", "1101 64 + 8 + 2 + 1 = 75") {
		t.Error("binary with decimal check")
	}
	if ScoreQa([]string{"1101"}, "binary", "11012") {
		t.Error("digit-glued run must not count")
	}
	if !ScoreQa([]string{"1, 2, 4, 7, 9", "1,2,4,7,9"}, "list", "Sorted: 1, 2, 4, 7, 9") {
		t.Error("list tail")
	}
	if !ScoreQa([]string{"2024-05-10"}, "date", "That date is 2024-05-10.") {
		t.Error("date")
	}
}

func TestScoreQaListLargeIntegers(t *testing.T) {
	const maxPlusOne = "9223372036854775808"
	const maxPlusTwo = "9223372036854775809"
	if !ScoreQa([]string{maxPlusOne}, "list", maxPlusOne) {
		t.Error("identical integers beyond int64 should match")
	}
	if ScoreQa([]string{maxPlusOne}, "list", maxPlusTwo) {
		t.Error("different integers beyond int64 must not alias")
	}
	if ScoreQa([]string{"9223372036854775807"}, "list", maxPlusOne) {
		t.Error("an overflowing integer must not alias MaxInt64")
	}
	if !ScoreQa([]string{"0001, 0002"}, "list", "1, 2") {
		t.Error("leading zeros should still normalize")
	}
	if ScoreQa([]string{""}, "list", "1") {
		t.Error("an empty expected list must not pass")
	}
}

func TestMmluLetters(t *testing.T) {
	cases := []struct {
		reply string
		want  string
	}{
		{"reasoning\nAnswer: B", "B"},
		{"ANSWER: (b)", "B"},
		{"The correct answer is (B) foo", "B"},
		{"Answer: B. Paris", "B"},
		{"Answer: B or C", ""},
		{"Answer: B, C", ""},
		{"Answer: a cat", ""},
		{"Answer: A cat", ""},
		{"D.", "D"},
		{"**C**", "C"},
		{"C. 24", "C"},
		{"**Answer: D**", "D"},
		{"Answer: **B**", "B"},
		{"**Answer: (C)**", "C"},
		{"**Answer: D** extra", ""},
		{"**Answer: B** or C", ""},
		// label letters are case-insensitive on both "Answer:" and "Answer is" forms (issue #39)
		{"Answer: b", "B"},
		{"Answer is B", "B"},
		{"answer is b", "B"},
		{"the answer is d.", "D"},
		{"Answer: b cat", ""},
		{"Answer: b or c", ""},
	}
	for _, c := range cases {
		if got := ParseMmluAnswer(c.reply); got != c.want {
			t.Errorf("ParseMmluAnswer(%q)=%q want %q", c.reply, got, c.want)
		}
	}
}
