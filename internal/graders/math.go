// math.go normalises LaTeX/MATH answers and scores MATH-500 replies, comparing
// plain numbers and fractions by value.

package graders

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// normalizeMathAnswer brings a MATH-style answer to one canonical form: boxed/text
// wrappers, $, \left/\right, spaces, degree and percent signs and a trailing period go;
// \dfrac/\tfrac become \frac and a simple \frac{a}{b} becomes a/b; thousands commas
// inside a number go; a leading "x =" goes.

var (
	mathWrapRe   = regexp.MustCompile(`\\(?:boxed|text|textbf|mathrm|mathbf|mbox)\s*\{`)
	mathFracRe   = regexp.MustCompile(`\\frac\{([^{}]*)\}\{([^{}]*)\}`)
	mathSimpleRe = regexp.MustCompile(`^[\w.\\]+$`)
	mathFracDSRe = regexp.MustCompile(`\\frac(\d)(\d)`)
	mathValueRe  = regexp.MustCompile(`^(-?\d+(?:\.\d+)?)\/(\d+(?:\.\d+)?)$`)
	mathNumRe    = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)
	// \left/\right are spacing delimiters only when followed by a delimiter; without
	// this the substring replace also mangles commands like \leftarrow or \rightarrow.
	mathLRRe     = regexp.MustCompile(`\\(?:left|right)\s*(\\[A-Za-z]+|\\\{|\\\}|[\(\)\[\]\|\.<>/])`)
	mathKernRe   = regexp.MustCompile(`\\[,;!: ]`)
	mathCircRe   = regexp.MustCompile(`\^\{?\\circ\}?`)
	mathSpaceRe  = regexp.MustCompile(`\s+`)
	mathLeadEqRe = regexp.MustCompile(`(?i)^[a-z]\s*=\s*`)
	mathLeadInRe = regexp.MustCompile(`(?i)^[a-z]\\in`)
	mathParenRe  = regexp.MustCompile(`^\((-?[\w./\\]+)\)$`)
	mathBraceRe  = regexp.MustCompile(`^\{(.*)\}$`)
)

func NormalizeMathAnswer(s string) string {
	// Strip markdown emphasis around the answer ("**Answer: 5**" leaves "5**").
	r := strings.Trim(s, " \t\r\n*_`$")
	for i := 0; i < 6; i++ {
		loc := mathWrapRe.FindStringIndex(r)
		if loc == nil {
			break
		}
		open := loc[1]
		depth, j := 1, open
		for j < len(r) && depth > 0 {
			if r[j] == '{' {
				depth++
			} else if r[j] == '}' {
				depth--
			}
			j++
		}
		if depth != 0 {
			break
		}
		r = r[:loc[0]] + r[open:j-1] + r[j:]
	}
	r = strings.ReplaceAll(r, "$", "")
	r = strings.ReplaceAll(r, `\dfrac`, `\frac`)
	r = strings.ReplaceAll(r, `\tfrac`, `\frac`)
	r = mathLRRe.ReplaceAllString(r, "$1")
	r = mathKernRe.ReplaceAllString(r, "")
	r = mathCircRe.ReplaceAllString(r, "")
	r = strings.ReplaceAll(r, `\%`, "")
	r = strings.ReplaceAll(r, "%", "")
	r = strings.ReplaceAll(r, `\cdot`, "*")
	r = strings.ReplaceAll(r, `\times`, "*")
	for i := 0; i < 3; i++ {
		r = mathFracRe.ReplaceAllStringFunc(r, func(m string) string {
			g := mathFracRe.FindStringSubmatch(m)
			if mathSimpleRe.MatchString(g[1]) && mathSimpleRe.MatchString(g[2]) {
				return g[1] + "/" + g[2]
			}
			return m
		})
	}
	r = mathFracDSRe.ReplaceAllString(r, "$1/$2")
	r = removeMathThousands(r)
	r = mathSpaceRe.ReplaceAllString(r, "")
	r = mathLeadEqRe.ReplaceAllString(r, "")
	r = mathLeadInRe.ReplaceAllString(r, "")
	r = strings.TrimSuffix(r, ".")
	if m := mathParenRe.FindStringSubmatch(r); m != nil {
		r = m[1]
	}
	if m := mathBraceRe.FindStringSubmatch(r); m != nil {
		r = m[1]
	}
	return r
}

// removeMathThousands drops every thousands comma: digit-comma followed by exactly
// three digits not followed by another digit. Only the digit and comma are consumed
// (like the JS lookahead /(\d),(?=\d{3}(?!\d))/g), so "1,234,567" loses both commas.
func removeMathThousands(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] >= '0' && s[i] <= '9' && i+4 < len(s) && s[i+1] == ',' &&
			isDigitByte(s[i+2]) && isDigitByte(s[i+3]) && isDigitByte(s[i+4]) &&
			(i+5 >= len(s) || !isDigitByte(s[i+5])) {
			b.WriteByte(s[i])
			i += 2
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func mathValue(s string) (float64, bool) {
	if m := mathValueRe.FindStringSubmatch(s); m != nil {
		a, err1 := strconv.ParseFloat(m[1], 64)
		b, err2 := strconv.ParseFloat(m[2], 64)
		if err1 == nil && err2 == nil && b != 0 {
			return a / b, true
		}
		return 0, false
	}
	if mathNumRe.MatchString(s) {
		v, err := strconv.ParseFloat(s, 64)
		if err == nil {
			return v, true
		}
	}
	return 0, false
}

// ScoreMath grades a MATH-500 item: the last "Answer:" line in canonical form against
// the reference; two plain numbers (or a/b fractions) compare by value.
func ScoreMath(expected, reply string) (ok bool, parsed string, labeled bool) {
	rest, labeled := lastAnswerRemainder(reply)
	if !labeled {
		return false, "", false
	}
	got := NormalizeMathAnswer(rest)
	want := NormalizeMathAnswer(expected)
	ok = got != "" && got == want
	if !ok {
		a, aok := mathValue(got)
		b, bok := mathValue(want)
		if aok && bok {
			ok = math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b))
		}
	}
	if got == "" {
		return ok, "", labeled
	}
	return ok, got, labeled
}
