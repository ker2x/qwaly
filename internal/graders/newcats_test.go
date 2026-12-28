// newcats_test.go unit-tests the instruction-following, MATH-500 and
// long-context recall scorers.

package graders

import (
	"testing"

	"qwaly/internal/suite"
)

func TestFollowRuleChecks(t *testing.T) {
	cases := []struct {
		rule suite.FollowRule
		text string
		want bool
	}{
		{suite.FollowRule{Kind: "min-words", N: 4}, "one two three four", true},
		{suite.FollowRule{Kind: "min-words", N: 5}, "one two three four", false},
		{suite.FollowRule{Kind: "max-words", N: 4}, "one two three", true},
		{suite.FollowRule{Kind: "max-words", N: 3}, "one two three", false},
		{suite.FollowRule{Kind: "bullets", N: 2}, "* one\n* two", true},
		{suite.FollowRule{Kind: "bullets", N: 2}, "* one\n* two\n1. extra", false},
		{suite.FollowRule{Kind: "paragraphs", N: 2}, "alpha\n***\nbeta", true},
		{suite.FollowRule{Kind: "paragraphs", N: 2}, "alpha\n***\n", false},
		{suite.FollowRule{Kind: "quoted"}, `"wrapped"`, true},
		{suite.FollowRule{Kind: "title"}, "<<My Title>>\nbody", true},
		{suite.FollowRule{Kind: "include", W: []string{"river"}}, "by the _river_ bank", true},
		{suite.FollowRule{Kind: "include", W: []string{"river"}}, "by the riverside", false},
		{suite.FollowRule{Kind: "repeat", Word: "harbor", N: 2}, "Harbor bay and a harbor", true},
		{suite.FollowRule{Kind: "repeat", Word: "harbor", N: 2}, "one harbor", false},
		{suite.FollowRule{Kind: "forbid", W: []string{"very", "just"}}, "simply fine", true},
		{suite.FollowRule{Kind: "forbid", W: []string{"very", "just"}}, "very fine", false},
		{suite.FollowRule{Kind: "no-commas"}, "no comma here", true},
		{suite.FollowRule{Kind: "no-commas"}, "a, b", false},
		{suite.FollowRule{Kind: "ends-with", E: "Bye."}, "text Bye.", true},
		{suite.FollowRule{Kind: "ends-with", E: "Bye."}, "text Bye!!", false},
		{suite.FollowRule{Kind: "postscript"}, "body\nP.S. note", true},
		{suite.FollowRule{Kind: "postscript"}, "body\n\nP.S. note\n", true},
		{suite.FollowRule{Kind: "postscript"}, "P.S. hi\nmore body", false},
		{suite.FollowRule{Kind: "lowercase"}, "ok 2 lines", true},
		{suite.FollowRule{Kind: "lowercase"}, "Ok", false},
		{suite.FollowRule{Kind: "uppercase"}, "OK 2 LINES", true},
	}
	for _, c := range cases {
		if got := FollowCheck(c.rule, c.text); got != c.want {
			t.Errorf("FollowCheck(%s, %q) = %v want %v", c.rule.Kind, c.text, got, c.want)
		}
	}
}

func TestMathNormalizeAndScore(t *testing.T) {
	cases := [][2]string{
		{`\boxed{\frac{3}{4}}`, "3/4"},
		{"x = 5", "5"},
		{"(4)", "4"},
		{`$1,234$`, "1234"},
		{"1,234,567", "1234567"},
		{`\text{12} m`, "12m"},
		{"\\left[2, 7\\right)", "[2,7)"},
		{"\\leftarrow", "\\leftarrow"},
		{"\\rightarrow", "\\rightarrow"},
		{"180^\\circ", "180"},
	}
	for _, c := range cases {
		if got := NormalizeMathAnswer(c[0]); got != c[1] {
			t.Errorf("NormalizeMathAnswer(%q) = %q want %q", c[0], got, c[1])
		}
	}
	if ok, _, _ := ScoreMath("0.5", "Answer: \\frac{1}{2}"); !ok {
		t.Error("1/2 should equal 0.5 by value")
	}
	if ok, _, _ := ScoreMath("4", "Answer: 40"); ok {
		t.Error("40 is not 4")
	}
	if ok, _, _ := ScoreMath("1234567", "Answer: 1,234,567"); !ok {
		t.Error("multi-group thousands should normalize to 1234567")
	}
	if ok, _, _ := ScoreMath("5", "**Answer: 5**"); !ok {
		t.Error("markdown-wrapped Answer line should match")
	}
	if ok, _, _ := ScoreMath("5", "Answer: **5**"); !ok {
		t.Error("bold value should match")
	}
	if ok, _, _ := ScoreMath("\\leftarrow", "Answer: \\leftarrow"); !ok {
		t.Error("arrow command must not be mangled by \\left removal")
	}
	if _, _, labeled := ScoreMath("4", "Answer: <final answer>"); labeled {
		t.Error("placeholder restatement is not an answer")
	}
}

func TestLongRecallScoring(t *testing.T) {
	facts := []suite.LongFact{
		{Name: "otter", Code: "12345", Corrected: "67890"},
		{Name: "falcon", Code: "11111"},
	}
	ok, c, tot, stale := ScoreLong(facts, "otter: 67890\nfalcon: 11111")
	if !ok || c != 2 || tot != 2 || stale != 0 {
		t.Errorf("clean reply: %v %d/%d stale %d", ok, c, tot, stale)
	}
	ok, _, _, stale = ScoreLong(facts, "otter was originally 12345, now it is 67890\nfalcon: 11111")
	if !ok || stale != 0 {
		t.Errorf("update phrasing: %v stale %d", ok, stale)
	}
	ok, c, _, stale = ScoreLong(facts, "otter: 12345\nfalcon: 11111")
	if ok || stale != 1 || c != 1 {
		t.Errorf("stale code: %v correct %d stale %d", ok, c, stale)
	}
	ok, c, _, _ = ScoreLong(facts, "otter: 67890 (was 12345)\nfalcon: 11111")
	if !ok || c != 2 {
		t.Errorf("parenthetical aside: %v %d", ok, c)
	}
	// Single-fact items have no other names to filter; the empty alternation must
	// not cut the segment before the code (#46).
	one := []suite.LongFact{{Name: "otter", Code: "12345"}}
	ok, c, tot, stale = ScoreLong(one, "Answer: otter 12345")
	if !ok || c != 1 || tot != 1 || stale != 0 {
		t.Errorf("single fact: %v %d/%d stale %d", ok, c, tot, stale)
	}
	ok, c, tot, _ = ScoreLong(one, "Answer: otter 99999")
	if ok || c != 0 || tot != 1 {
		t.Errorf("single fact wrong code: %v %d/%d", ok, c, tot)
	}
}
