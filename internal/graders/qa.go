// qa.go scores short-answer QA and tokenizer items in number, date, list,
// word, binary and substring modes.

package graders

import (
	"regexp"
	"strings"
)

var (
	hedgeRe = regexp.MustCompile(`(?i)\b(?:or|maybe|perhaps|either)\b|\d\s*/\s*\d`)
	// A later retraction turns a committed lead ("Yes. … actually, no") into a non-answer.
	retractRe   = regexp.MustCompile(`(?i)\b(?:actually|wait|correction|mistake|i was wrong|instead|sorry|on second thought|however)\b`)
	wordTokenRe = regexp.MustCompile(`[a-z0-9]+(?:'[a-z0-9]+)*`)
	boldRe      = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	binaryRunRe = regexp.MustCompile(`[01]+`)
)

var negBefore = setOf("not", "no", "never", "neither", "nor", "without", "except", "unlike", "than",
	"isn't", "wasn't", "aren't", "don't", "doesn't", "didn't", "can't", "cannot", "won't",
	"wouldn't", "shouldn't", "hardly")
var negAfter1 = setOf("isn't", "wasn't", "aren't", "wrong", "incorrect", "false", "untrue")

func setOf(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// negatedAt reports whether a negation sits right next to tokens[i]: before it
// ("not canberra") or after it ("canberra is wrong"). "Canberra, not Sydney" is fine.
func negatedAt(tokens []string, i int, wants []string) bool {
	for k := i - 2; k < i; k++ {
		if k >= 0 && negBefore[tokens[k]] && !containsStr(wants, tokens[k]) {
			return true
		}
	}
	if i+1 < len(tokens) {
		t1 := tokens[i+1]
		if negAfter1[t1] {
			return true
		}
		if (t1 == "is" || t1 == "was" || t1 == "are") && i+2 < len(tokens) {
			t2 := tokens[i+2]
			if t2 == "not" || negAfter1[t2] {
				return true
			}
		}
	}
	return false
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ScoreQa grades a short-answer item. The reply must commit to the answer, not merely
// mention it: number mode takes the last number, date mode the last YYYY-MM-DD, list
// mode the last N integers in order, word mode needs a whole-word hit in a short,
// un-hedged reply (or a committed lead, or ending on the answer).
func ScoreQa(accept []string, mode, reply string) bool {
	if len(accept) == 0 {
		return false
	}
	text := VisibleAnswer(reply)
	switch mode {
	case "number":
		{
			nums := NumbersIn(text)
			for _, w := range accept {
				want, ok := toNum(w)
				if !ok {
					continue
				}
				if len(nums) > 0 && nums[len(nums)-1] == want {
					return true
				}
			}
			return false
		}
	case "date":
		all := dateRe.FindAllString(text, -1)
		return len(all) > 0 && all[len(all)-1] == accept[0]
	case "list":
		{
			want := digitList(accept[0])
			got := digitList(text)
			if len(want) == 0 || len(got) < len(want) {
				return false
			}
			tail := got[len(got)-len(want):]
			for i := range want {
				if tail[i] != want[i] {
					return false
				}
			}
			return true
		}
	case "binary":
		// The last standalone run of 4+ zero/one digits is the answer; a run glued to
		// another digit ("…64" in "1001011 64") never qualifies.
		last := ""
		for _, m := range binaryRunRe.FindAllStringIndex(text, -1) {
			if m[1]-m[0] < 4 {
				continue
			}
			if m[0] > 0 && isDigitByte(text[m[0]-1]) {
				continue
			}
			if m[1] < len(text) && isDigitByte(text[m[1]]) {
				continue
			}
			last = text[m[0]:m[1]]
		}
		return last != "" && containsStr(accept, last)
	case "word":
		{
			tokens := wordTokenRe.FindAllString(strings.ToLower(text), -1)
			if len(tokens) == 0 {
				return false
			}
			wants := make([]string, len(accept))
			for i, w := range accept {
				wants[i] = strings.ToLower(w)
			}
			clean := func(i int) bool {
				return containsStr(wants, tokens[i]) && !negatedAt(tokens, i, wants)
			}
			allClean := true
			hit := false
			for i, t := range tokens {
				if containsStr(wants, t) {
					hit = true
					if !clean(i) {
						allClean = false
					}
				}
			}
			named := hit && allClean
			hedged := hedgeRe.MatchString(text)
			retracted := retractRe.MatchString(text)
			if len(tokens) <= 15 && !hedged && !retracted && named {
				return true
			}
			leadRe := regexp.MustCompile(`(?i)^[\s"'*_` + "`" + `]*(?:` + joinEscaped(wants, "|") + `)[*_'` + "`" + `]*(?:[.!,:;]|\s[–—-]\s)`)
			if leadRe.MatchString(text) && named && !hedged && !retracted {
				return true
			}
			boldAll := boldRe.FindAllStringSubmatch(text, -1)
			var boldTokens []string
			if len(boldAll) > 0 {
				boldTokens = wordTokenRe.FindAllString(strings.ToLower(boldAll[len(boldAll)-1][1]), -1)
			}
			endsOn := clean(len(tokens)-1) ||
				(len(boldTokens) == 1 && containsStr(wants, boldTokens[0]) && !negatedAt(boldTokens, 0, wants))
			if hedged || retracted {
				return false
			}
			return endsOn
		}
	default: // substring
		lower := strings.ToLower(text)
		for _, a := range accept {
			if strings.Contains(lower, strings.ToLower(a)) {
				return true
			}
		}
		return false
	}
}

// digitList returns normalized decimal integers without a fixed-width limit.
// Comparing the strings avoids int64 overflow aliasing and preserves leading-zero
// normalization from the previous parser.
func digitList(s string) []string {
	var out []string
	for _, m := range digitsRe.FindAllString(s, -1) {
		normalized := strings.TrimLeft(m, "0")
		if normalized == "" {
			normalized = "0"
		}
		out = append(out, normalized)
	}
	return out
}

func isDigitByte(b byte) bool { return b >= '0' && b <= '9' }

func joinEscaped(words []string, sep string) string {
	parts := make([]string, len(words))
	for i, w := range words {
		parts[i] = regexp.QuoteMeta(w)
	}
	return strings.Join(parts, sep)
}
