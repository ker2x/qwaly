// answerline.go parses committed "Answer:" lines and scores the categories
// that use them: single numbers (GSM8K), pairs (reasoning), arithmetic steps
// and state-tracking results.

package graders

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	wrapClass = `[*\s$€£_` + "`" + `]*`
	numToken  = `-?(?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d+)?`
	nbsp      = "\u00a0"
	narrowSp  = "\u202f"
	singleNum = `-?(?:\d{1,3}(?:[,` + nbsp + narrowSp + `]\d{3})+|\d+)(?:\.\d+)?`
)

// suffixWords may not be hedge words ("1200 or 1201" and "5 is wrong" must fail).
// JS expresses this with a regex lookahead; Go RE2 has none, so the words match
// freely here and each captured suffix is rejected afterwards when a word equals a stop word.
var suffixStop = setOf("or", "and", "to", "vs", "but", "then", "maybe", "perhaps", "is", "are", "was", "not", "no", "wrong", "incorrect")

var suffixWordRe = regexp.MustCompile(`[A-Za-z]+`)

var singleFullRe = regexp.MustCompile(`(?i)^(` + wrapClass + `)(` + singleNum + `)` + wrapClass +
	`(?:(%)|((?:\s*[A-Za-z]+(?:[ /-][A-Za-z]+){0,2})?))` + wrapClass + `\.?` + wrapClass + `$`)

var pairFullRe = regexp.MustCompile(`^(` + wrapClass + `)(` + numToken + `)` + wrapClass +
	`,(` + wrapClass + `)(` + numToken + `)` + wrapClass + `\.?` + wrapClass + `$`)

var stepLineRe = regexp.MustCompile(`(?i)(?:^|\n)[\s*_` + "`" + `#>-]*step\s*(\d+)\s*[:=.)-]+[\s*_` + "`" + `$]*(-?[\d,]+)`)

// suffixWordsOK validates the unit suffix of a single-number answer: no hedge word may
// appear inside it (this is the lookahead the Go regex engine cannot express).
func suffixWordsOK(suffix string) bool {
	for _, w := range suffixWordRe.FindAllString(suffix, -1) {
		if suffixStop[strings.ToLower(w)] {
			return false
		}
	}
	return true
}

// parseSingleRemainder parses the normalized Answer-line remainder as one committed
// number (markdown, $, thousands commas and a short unit suffix tolerated).
func parseSingleRemainder(rest string) (float64, bool) {
	if rest == "" {
		return 0, false
	}
	m := singleFullRe.FindStringSubmatch(rest)
	if m == nil {
		return 0, false
	}
	if m[4] != "" && !suffixWordsOK(m[4]) {
		return 0, false
	}
	n, ok := toNum(m[2])
	if !ok {
		return 0, false
	}
	return n, true
}

// ScoreSingle grades a "Answer: <number>" item against one expected value.
func ScoreSingle(expected float64, reply string) (ok bool, parsed string, labeled bool) {
	rest, labeled := lastAnswerRemainder(reply)
	got, have := parseSingleRemainder(rest)
	if !have {
		return false, "", labeled
	}
	return got == expected, strconv.FormatFloat(got, 'f', -1, 64), labeled
}

// ScoreReason grades the two-number answer line of a reasoning item.
func ScoreReason(first, second int64, reply string) (ok bool, parsed string, labeled bool) {
	rest, labeled := lastAnswerRemainder(reply)
	if m := pairFullRe.FindStringSubmatch(rest); m != nil {
		a, ok1 := toNum(m[2])
		b, ok2 := toNum(m[4])
		if ok1 && ok2 {
			parsed = trimFloat(a) + ", " + trimFloat(b)
			return a == float64(first) && b == float64(second), parsed, labeled
		}
	}
	return false, "", labeled
}

// ScoreArith grades an arithmetic chain: the final number like ScoreSingle, plus the
// share of "Step n: value" lines that match the expected intermediate values
// (the last line for each step number counts).
func ScoreArith(expected int64, expectedSteps []int64, reply string) (ok bool, parsed string, labeled bool, gradeCorrect, gradeTotal int) {
	ok, parsed, labeled = ScoreSingle(float64(expected), reply)
	seen := map[int]float64{}
	for _, m := range stepLineRe.FindAllStringSubmatch(VisibleAnswer(reply), -1) {
		n, _ := strconv.Atoi(m[1])
		if v, ok := toNum(m[2]); ok {
			seen[n] = v
		}
	}
	for i, v := range expectedSteps {
		if got, have := seen[i+1]; have && got == float64(v) {
			gradeCorrect++
		}
	}
	gradeTotal = len(expectedSteps)
	return ok, parsed, labeled, gradeCorrect, gradeTotal
}

// ScoreTrack grades the final "Answer: Ana=<n>, Bo=<n>, ..." line; passes when every
// person's count is right, graded by how many are.
func ScoreTrack(people []string, expected []int64, reply string) (ok bool, parsed string, labeled bool, gradeCorrect, gradeTotal int) {
	rest, labeled := lastAnswerRemainder(reply)
	if len(people) != len(expected) {
		return false, "People/Track length mismatch", labeled, 0, len(people)
	}
	correct := map[int]bool{}
	var shown []string
	for i, name := range people {
		if rest == "" {
			break
		}
		re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(name) + `\s*[=:]\s*(-?[\d,]+)`)
		m := re.FindStringSubmatch(rest)
		if m == nil {
			shown = append(shown, name+"=?")
			continue
		}
		v, okv := toNum(m[1])
		if okv && v == float64(expected[i]) {
			correct[i] = true
		}
		shown = append(shown, name+"="+trimFloat(v))
	}
	for range correct {
		gradeCorrect++
	}
	gradeTotal = len(people)
	return len(correct) == len(people), strings.Join(shown, ", "), labeled, gradeCorrect, gradeTotal
}

func trimFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
