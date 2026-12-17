// mmlu.go parses and scores multiple-choice replies (MMLU-Pro): committed
// answer lines, bare final letters and option lines.

package graders

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Letter-answer scoring for multiple-choice items (MMLU style). A line commits when it
// says "Answer: B", "**Answer: (B)**", "The correct answer is (B) foo", "Answer: B.
// Paris". A bare letter must be uppercase and followed by end-of-line or punctuation
// ("Answer: A cat" is not A). A hedge after the letter ("B or C") rejects the line.

var mmluLabelRe = regexp.MustCompile(`(?i)\banswer\b[*\s]*(?::|is)`)

// The label and the letter; JS used a lookahead after the bare letter, checked by hand.
var mmluLetterRe = regexp.MustCompile(`(?i)\banswer\b[*\s]*(?::|is)[*\s"'` + "`" + `_]*(?:(?:option|choice)\s+)?(?:\(([A-Ja-j])\)|([A-Ja-j]))`)

var hedgeFirstRe = regexp.MustCompile(`(?i)^[\s,;/&]*(?:or|and|/|&)\b`)
var hedgeSecondRe = regexp.MustCompile(`(?i)^\s*[,;/&]\s*(?:\(?([A-Ja-j])\)?|but|though|however|also|maybe|perhaps)`)
var hedgeLetterFollow = regexp.MustCompile(`^[A-Za-z0-9]`)
var hedgeWordRe = regexp.MustCompile(`(?i)^\s*[,;/&]\s*(?:but|though|however|also|maybe|perhaps)`)

var bareLetterRe = regexp.MustCompile(`(?i)^[*\s(]*([A-Ja-j])[*\s).:]*$`)
var optionLineRe = regexp.MustCompile(`^[*\s]*\(?([A-J])[.)]\s+\S`)

// trimLetterTail removes what the original line pattern consumed right after the
// letter: markdown emphasis, quotes, backticks, underscores and whitespace
// ("**Answer: D**" leaves an empty remainder).
func trimLetterTail(s string) string {
	return strings.TrimLeftFunc(s, func(r rune) bool {
		if unicode.IsSpace(r) {
			return true
		}
		switch r {
		case '*', '"', '\'', '`', '_':
			return true
		}
		return false
	})
}

func commitPunctuation(rest string) bool {
	r := strings.TrimLeft(rest, " ")
	if r == "" {
		return true
	}
	c, _ := utf8.DecodeRuneInString(r)
	switch c {
	case '.', ')', ':', ',', ';', '-', '–', '—', '!':
		return true
	}
	return false
}

func mmluLetter(rawLine string) string {
	line := normalizeAnswerRemainder(rawLine, false)
	m := mmluLetterRe.FindStringSubmatchIndex(line)
	if m == nil {
		return ""
	}
	paren := m[2] >= 0
	var letter string
	if paren {
		letter = line[m[2]:m[3]]
	} else {
		letter = line[m[4]:m[5]]
		if strings.ToUpper(letter) != letter { // a bare lowercase letter is not a commitment
			return ""
		}
		// JS: ([A-J])(?![A-Za-z0-9]) — hand-rolled lookahead check.
		if r, more := nextRune(line, m[5]); more && isAlnumASCII(r) {
			return ""
		}
	}
	rest := trimLetterTail(line[m[1]:])
	if hedgeFirstRe.MatchString(rest) {
		return ""
	}
	if hm := hedgeSecondRe.FindStringSubmatchIndex(rest); hm != nil {
		if hm[2] >= 0 { // a letter listed right after a separator ("B, C") is a hedge
			if !hedgeLetterFollow.MatchString(rest[hm[3]:]) {
				return ""
			}
			// JS backtracks to the word alternatives when the letter lookahead fails.
			if hedgeWordRe.MatchString(rest) {
				return ""
			}
		} else {
			return ""
		}
	}
	if !paren && !commitPunctuation(rest) {
		return ""
	}
	return strings.ToUpper(letter)
}

// ParseMmluAnswer returns the letter of the last committing line, else a final line
// that is just a letter ("B", "**C**", "(d)", "D."), else a final line that is the
// option itself ("C. 24"), else "".
func ParseMmluAnswer(text string) string {
	lines := newlineRe.Split(VisibleAnswer(text), -1)
	last := ""
	for _, line := range lines {
		if l := mmluLetter(line); l != "" {
			last = l
		}
	}
	if last != "" {
		return last
	}
	var final string
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			final = normalizeAnswerRemainder(lines[i], false)
			break
		}
	}
	if m := bareLetterRe.FindStringSubmatch(final); m != nil {
		return strings.ToUpper(m[1])
	}
	if m := optionLineRe.FindStringSubmatch(final); m != nil {
		return m[1]
	}
	return ""
}

// ScoreMmlu grades a multiple-choice item against the expected letter.
func ScoreMmlu(expected, reply string) (ok bool, parsed string, labeled bool) {
	got := ParseMmluAnswer(reply)
	return got == expected, got, mmluLabelRe.MatchString(VisibleAnswer(reply))
}
