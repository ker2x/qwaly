// follow.go checks instruction-following rules against a reply: word counts,
// bullet/paragraph layout, quoting, titles, required/forbidden words,
// punctuation, endings and letter case.

package graders

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"qwaly/internal/suite"
)

// wordsOf splits on whitespace and drops markdown-only tokens: only tokens containing
// a unicode letter or digit count as words ("*", "***", "<<T>>" alone do not).
func wordsOf(t string) []string {
	var out []string
	for _, w := range strings.Fields(strings.TrimSpace(t)) {
		for _, r := range w {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, w)
				break
			}
		}
	}
	return out
}

var (
	bulletLineRe  = regexp.MustCompile(`(?m)^\s*\*\s`)
	orderedLineRe = regexp.MustCompile(`(?m)^\s*\d+[.)]\s`)
	titleRe       = regexp.MustCompile(`<<[^<>\n]+>>`)
	paraSplitRe   = regexp.MustCompile(`\r?\n\s*\*{3}\s*\r?\n`)
)

// wordFound reports whether w appears in t as a standalone word, case-insensitive.
// The boundary treats "_" and markdown markers as separators (so _garden_ counts):
// an occurrence only counts when the surrounding characters are not letters or digits
// — the JS original expresses this with lookbehind/lookahead, checked here by hand.
func wordFound(t, w string) bool {
	re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(w))
	return len(wordMatches(t, re)) > 0
}

func wordMatches(t string, re *regexp.Regexp) [][]int {
	var out [][]int
	for _, m := range re.FindAllStringIndex(t, -1) {
		if m[0] > 0 {
			r, _ := lastRuneBefore(t, m[0])
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
		}
		if m[1] < len(t) {
			r, _ := nextRune(t, m[1])
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

func lastRuneBefore(s string, i int) (rune, bool) {
	rs := []rune(s[:i])
	if len(rs) == 0 {
		return 0, false
	}
	return rs[len(rs)-1], true
}

// FollowCheck evaluates one rule against the visible reply.
func FollowCheck(rule suite.FollowRule, t string) bool {
	switch rule.Kind {
	case "min-words":
		return len(wordsOf(t)) >= rule.N
	case "max-words":
		return len(wordsOf(t)) < rule.N
	case "bullets":
		return len(bulletLineRe.FindAllString(t, -1)) == rule.N && !orderedLineRe.MatchString(t)
	case "paragraphs":
		parts := paraSplitRe.Split(t, -1)
		if len(parts) != rule.N {
			return false
		}
		for _, p := range parts {
			if strings.TrimSpace(p) == "" {
				return false
			}
		}
		return true
	case "quoted":
		s := strings.TrimSpace(t)
		return len(s) > 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`)
	case "title":
		return titleRe.MatchString(t)
	case "include":
		for _, w := range rule.W {
			if !wordFound(t, w) {
				return false
			}
		}
		return true
	case "repeat":
		re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(rule.Word))
		return len(wordMatches(t, re)) >= rule.N
	case "forbid":
		for _, w := range rule.W {
			if wordFound(t, w) {
				return false
			}
		}
		return true
	case "no-commas":
		return !strings.Contains(t, ",")
	case "ends-with":
		return strings.HasSuffix(strings.TrimSpace(t), rule.E)
	case "postscript":
		return endsWithPostscript(t)
	case "lowercase":
		return t == strings.ToLower(t)
	case "uppercase":
		return t == strings.ToUpper(t)
	}
	return false
}

// endsWithPostscript reports whether the final non-empty line starts with "P.S.".
func endsWithPostscript(t string) bool {
	t = strings.TrimRightFunc(t, unicode.IsSpace)
	if t == "" {
		return false
	}
	line := t
	if i := strings.LastIndexByte(t, '\n'); i >= 0 {
		line = t[i+1:]
	}
	line = strings.TrimLeftFunc(line, unicode.IsSpace)
	return strings.HasPrefix(line, "P.S.")
}

func followRuleName(rule suite.FollowRule) string {
	parts := []string{rule.Kind}
	if rule.N != 0 {
		parts = append(parts, strconv.Itoa(rule.N))
	}
	if len(rule.W) > 0 {
		parts = append(parts, strings.Join(rule.W, ", "))
	}
	if rule.Word != "" {
		parts = append(parts, rule.Word)
	}
	return strings.Join(parts, " ")
}

// ScoreFollow grades an instruction-following item: every rule must hold. An empty
// reply fails all rules.
func ScoreFollow(rules []suite.FollowRule, reply string) (ok bool, parsed string, detail string) {
	text := VisibleAnswer(reply)
	var failed []string
	if strings.TrimSpace(text) == "" {
		for _, rule := range rules {
			failed = append(failed, followRuleName(rule))
		}
	} else {
		for _, rule := range rules {
			if !FollowCheck(rule, text) {
				failed = append(failed, followRuleName(rule))
			}
		}
	}
	passed := len(rules) - len(failed)
	detail = strconv.Itoa(passed) + "/" + strconv.Itoa(len(rules)) + " rules"
	if len(failed) > 0 {
		detail += " · failed: " + strings.Join(failed, ", ")
	}
	return len(failed) == 0, "", detail
}
