// util.go holds shared grader helpers: stripping think spans, extracting
// numbers, normalising answer remainders and parsing numbers.

package graders

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	thinkSpanRe   = regexp.MustCompile(`(?is)<think>.*?</think>`)
	thinkOpenRe   = regexp.MustCompile(`(?i)<think>`)
	thinkCloseRe  = regexp.MustCompile(`(?i)</think>`)
	digitsRe      = regexp.MustCompile(`\d+`)
	numTokenRe    = regexp.MustCompile(`-?(?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d+)?`)
	dateRe        = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	answerLineRe  = regexp.MustCompile(`(?i)answer[*\s]*:[*\s$€£` + "`" + `]*([^\n]*)`)
	placeholderRe = regexp.MustCompile(`^\s*<[^>]*>`)
	dollarRe      = regexp.MustCompile(`\$+`)
	digitRe       = regexp.MustCompile(`\d`)
	newlineRe     = regexp.MustCompile(`\r?\n`)
)

// VisibleAnswer strips <think>...</think> spans some servers leave in the message body
// when no reasoning parser is configured.
func VisibleAnswer(text string) string {
	s := thinkSpanRe.ReplaceAllString(text, "")
	if loc := lastIndexFold(s, "</think>"); loc >= 0 {
		s = s[loc+len("</think>"):]
	}
	if loc := firstIndexFold(s, "<think>"); loc >= 0 {
		s = s[:loc]
	}
	return strings.TrimSpace(s)
}

// firstIndexFold and lastIndexFold search for an ASCII pattern case-insensitively
// without lowering the whole string. strings.ToLower can change UTF-8 byte length
// (for example U+212A KELVIN SIGN -> "k" or U+0130 -> "i\u0307"), so an offset
// found in the lowered copy would not point at the same byte in the original.
func firstIndexFold(s, sub string) int {
	n := len(sub)
	for i := 0; i+n <= len(s); i++ {
		if equalFoldASCII(s[i:i+n], sub) {
			return i
		}
	}
	return -1
}

func lastIndexFold(s, sub string) int {
	n := len(sub)
	for i := len(s) - n; i >= 0; i-- {
		if equalFoldASCII(s[i:i+n], sub) {
			return i
		}
	}
	return -1
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// LastInteger returns the last run of digits with leading zeros dropped (only when
// another digit follows, so "0" stays "0"), or "" when there is none.
func LastInteger(text string) string {
	m := digitsRe.FindAllString(text, -1)
	if len(m) == 0 {
		return ""
	}
	s := m[len(m)-1]
	i := 0
	for i < len(s)-1 && s[i] == '0' {
		i++
	}
	return s[i:]
}

// NumbersIn lists the numbers in a reply in order. A comma group counts as thousands only
// when it is exactly three digits, a leading minus counts as a sign only when it is not
// the dash inside something like a date, and "1, 2, 3" is three numbers.
func NumbersIn(text string) []float64 {
	var out []float64
	for _, m := range numTokenRe.FindAllStringIndex(text, -1) {
		tok := text[m[0]:m[1]]
		if strings.HasPrefix(tok, "-") {
			prev := byte(0)
			if m[0] > 0 {
				prev = text[m[0]-1]
			}
			if isWordByte(prev) {
				tok = tok[1:]
			}
		}
		n, err := strconv.ParseFloat(strings.ReplaceAll(tok, ",", ""), 64)
		if err == nil {
			out = append(out, n)
		}
	}
	return out
}

func isWordByte(b byte) bool {
	return b == '_' ||
		(b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

var (
	latexWrapRe     = regexp.MustCompile(`(?s)\\(?:boxed|text|textbf|mathrm|mathbf)\s*\{([^{}]*)\}`)
	leadInRe        = regexp.MustCompile(`(?i)^[\s*_` + "`" + `]*(?:the\s+)?(?:final\s+)?(?:number|answer|result|total|value)\s+(?:is|=)\s*`)
	trailingParenRe = regexp.MustCompile(`\s*\(([^()]*)\)[\s*_` + "`" + `.]*$`)
	parenHedgeRe    = regexp.MustCompile(`(?i)\b(?:or|approx\w*|about|maybe|perhaps|roughly)\b`)
	parenMathRe     = regexp.MustCompile(`[*×x+\-/=^]`)
)

// normalizeAnswerRemainder cleans an answer-line remainder so the strict matchers can
// work without loosening: LaTeX wrappers, dollar signs, a unicode minus, a lead-in
// phrase, and a trailing parenthetical working ("540 (3*3*60)"). A parenthetical that
// could be a second answer or a hedge ("(541)", "(or 541)") is kept so it still fails.
func normalizeAnswerRemainder(rest string, dropParen bool) string {
	r := rest
	for i := 0; i < 4; i++ {
		next := latexWrapRe.ReplaceAllString(r, "$1")
		if next == r {
			break
		}
		r = next
	}
	r = strings.NewReplacer("−", "-", "–", "-").Replace(dollarRe.ReplaceAllString(r, " "))
	r = leadInRe.ReplaceAllString(r, "")
	if dropParen {
		if m := trailingParenRe.FindStringSubmatchIndex(r); m != nil {
			content := r[m[2]:m[3]]
			before := strings.TrimSpace(r[:m[0]])
			hasDigit := digitRe.MatchString(content)
			if before != "" && !parenHedgeRe.MatchString(content) &&
				(!hasDigit || parenMathRe.MatchString(content)) {
				r = r[:m[0]]
			}
		}
	}
	return r
}

// lastAnswerRemainder returns the normalized remainder of the last real "Answer:" line,
// or "" and false when there is none. A placeholder in angle brackets ("Answer: <number>")
// restates the instruction instead of answering, so it is skipped.
func lastAnswerRemainder(text string) (string, bool) {
	var last []string
	for _, m := range answerLineRe.FindAllStringSubmatch(VisibleAnswer(text), -1) {
		if placeholderRe.MatchString(m[1]) {
			continue
		}
		last = m
	}
	if last == nil {
		return "", false
	}
	return normalizeAnswerRemainder(last[1], true), true
}

// toNum parses a number token allowing commas and non-breaking spaces.
func toNum(tok string) (float64, bool) {
	t := strings.NewReplacer(",", "", "\u00a0", "", "\u202f", "").Replace(tok)
	n, err := strconv.ParseFloat(t, 64)
	if err != nil || n != n || n > 1.7976931348623157e308 || n < -1.7976931348623157e308 {
		return 0, false
	}
	return n, true
}

// nextRune decodes the rune at byte offset i; used for manual equivalents of
// regex lookahead boundaries. ok is false at end of string.
func nextRune(s string, i int) (r rune, ok bool) {
	if i >= len(s) {
		return 0, false
	}
	r, _ = utf8.DecodeRuneInString(s[i:])
	return r, true
}

func isAlnumASCII(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
