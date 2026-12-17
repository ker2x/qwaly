// prng.go reproduces sparkDash's random stream (mulberry32, FNV-1a over
// UTF-16) and its small JS formatting helpers so generated items match byte for
// byte.

package suite

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

// The suite reproduces the question generator of sparkDash quality suite v2 exactly,
// so every item asks the same question in the same order as in old sparkDash runs.
// That requires the same PRNG (mulberry32), the same string hash (FNV-1a over UTF-16
// code units) and the same order of random draws.
//
// The domain tag string is kept as in sparkDash on purpose; do not "fix" it.
const domainTag = "sparkdash-quality-v2:"

type rng struct{ a uint32 }

func newRNG(seed uint32) *rng { return &rng{a: seed} }

// rngFor returns a stream for one category, seeded from hashString(domainTag+key).
func rngFor(key string) *rng { return newRNG(hashString(domainTag + key)) }

// next draws one uniform float in [0,1). Exact bit-for-bit port of mulberry32.
func (r *rng) next() float64 {
	r.a += 0x6d2b79f5
	t := r.a
	t = mul32(t^(t>>15), t|1)
	t ^= t + mul32(t^(t>>7), t|61)
	return float64(t^(t>>14)) / 4294967296
}

// mul32 returns the low 32 bits of the product, like JS Math.imul.
func mul32(x, y uint32) uint32 { return x * y }

// hashString is FNV-1a 32-bit over UTF-16 code units, like JS charCodeAt iteration.
func hashString(s string) uint32 {
	h := uint32(0x811c9dc5)
	for _, u := range utf16.Encode([]rune(s)) {
		h ^= uint32(u)
		h = mul32(h, 0x01000193)
	}
	return h
}

// randint returns a random integer in [lo, hi], draws exactly like JS lo + floor(rng()*(hi-lo+1)).
func (r *rng) randint(lo, hi int) int {
	return lo + int(math.Floor(r.next()*float64(hi-lo+1)))
}

func pick[T any](r *rng, list []T) T {
	return list[int(math.Floor(r.next()*float64(len(list))))]
}

// shuffled returns a Fisher-Yates shuffle (from the end), consuming the same draws as JS.
func shuffled[T any](r *rng, list []T) []T {
	out := make([]T, len(list))
	copy(out, list)
	for i := len(out) - 1; i > 0; i-- {
		j := int(math.Floor(r.next() * float64(i+1)))
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// commafy formats an integer with en-US thousands grouping, like JS toLocaleString("en-US").
func commafy(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	digits := s
	if neg {
		digits = s[1:]
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	pre := len(digits) % 3
	if pre == 0 {
		pre = 3
	}
	b.WriteString(digits[:pre])
	for i := pre; i < len(digits); i += 3 {
		b.WriteByte(',')
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// jsNum formats a float the way JS String(number) does for the small integers and
// halves this suite produces (no trailing ".0").
func jsNum(v float64) string {
	if v == math.Trunc(v) && abs64(int64(v)) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// floorDiv is floor division (JS Math.floor(a/b) semantics for negative a).
func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}
