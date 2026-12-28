// long.go scores long-context needle recall by finding the current code given
// for each animal and counting stale pre-correction codes.

package graders

import (
	"regexp"
	"strings"

	"qwaly/internal/suite"
)

var longOldRe = regexp.MustCompile(`(?i)\b(was|were|originally|previously|formerly|initially|earlier|old|original|replaced|changed from|instead of)\b`)
var longUpdatedRe = regexp.MustCompile(`(?i)->|→|=>|now|updated|corrected|changed to`)
var longCodeRe = regexp.MustCompile(`\b\d{5}\b`)
var parenAsideRe = regexp.MustCompile(`\([^)]*\)`)

// longCodeFor finds the code a reply gives for one animal. Per line, text after the
// name runs to the next animal's name; parenthetical asides are dropped, and a clause
// that only says what the code used to be ("otter was originally 48213") is ignored
// unless the same segment also signals an update.
func longCodeFor(lines []string, name string, allNames []string) string {
	nameRe := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(name) + `\b`)
	var others []string
	for _, n := range allNames {
		if n != name {
			others = append(others, regexp.QuoteMeta(n))
		}
	}
	// With no other names the alternation would be empty and match everywhere,
	// cutting the segment before the code — build the filter only when needed (#46).
	var othersRe *regexp.Regexp
	if len(others) > 0 {
		othersRe = regexp.MustCompile(`(?i)\b(?:` + strings.Join(others, "|") + `)\b`)
	}
	got := ""
	for _, line := range lines {
		for _, m := range nameRe.FindAllStringIndex(line, -1) {
			seg := line[m[1]:]
			if othersRe != nil {
				if next := othersRe.FindStringIndex(seg); next != nil {
					seg = seg[:next[0]]
				}
			}
			seg = parenAsideRe.ReplaceAllString(seg, " ")
			codes := longCodeRe.FindAllString(seg, -1)
			if len(codes) == 0 {
				continue
			}
			first := longCodeRe.FindStringIndex(seg)
			before := seg[:first[0]]
			if longOldRe.MatchString(before) && !longUpdatedRe.MatchString(seg) {
				continue
			}
			got = codes[len(codes)-1]
		}
	}
	return got
}

// ScoreLong grades long-context needle recall: every asked animal's current code must
// be given (a corrected code counts, quoting the pre-correction code is "stale").
func ScoreLong(facts []suite.LongFact, reply string) (ok bool, correct, total, stale int) {
	lines := newlineRe.Split(VisibleAnswer(reply), -1)
	names := make([]string, len(facts))
	for i, f := range facts {
		names[i] = f.Name
	}
	for _, f := range facts {
		got := longCodeFor(lines, f.Name, names)
		latest := f.Code
		if f.Corrected != "" {
			latest = f.Corrected
		}
		switch {
		case got == latest:
			correct++
		case f.Corrected != "" && got == f.Code:
			stale++
		}
	}
	total = len(facts)
	return correct == total, correct, total, stale
}
