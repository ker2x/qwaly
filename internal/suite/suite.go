// Package suite holds the deterministic question generators for all ten
// benchmark categories and the embedded third-party datasets they use.
//
// suite.go defines the Item type, the category list and option sizes, and the
// generators for QA, reasoning, arithmetic chains, state tracking, GSM8K and
// MMLU-Pro.
package suite

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Item is one test question with everything the grader needs.
type Item struct {
	ID        string `json:"id"`
	Category  string `json:"category"`
	Prompt    string `json:"prompt"`
	MaxTokens int    `json:"maxTokens"`
	Thinking  bool   `json:"thinking"`
	Subject   string `json:"subject,omitempty"`

	// qa and tokenizer: accepted answers and how to match them
	// ("number", "word", "list", "date", "binary").
	Accept []string `json:"accept,omitempty"`
	Mode   string   `json:"mode,omitempty"`

	// reason: the two expected whole numbers.
	ExpectedFirst  int64 `json:"expectedFirst"`
	ExpectedSecond int64 `json:"expectedSecond"`

	// arith: final value plus every intermediate step value.
	ExpectedNum   *int64  `json:"expectedNum,omitempty"`
	ExpectedSteps []int64 `json:"expectedSteps,omitempty"`

	// gsm8k: single expected number.
	ExpectedFloat *float64 `json:"expectedFloat,omitempty"`

	// track: expected final token count per person, in People order.
	People []string `json:"people,omitempty"`
	Track  []int64  `json:"trackExpected,omitempty"`

	// mmlupro: expected option letter.
	ExpectedLetter string `json:"expectedLetter,omitempty"`

	// math500: expected answer as a LaTeX string.
	ExpectedLatex string `json:"expectedLatex,omitempty"`
	Level         int    `json:"level,omitempty"`
	Source        string `json:"source,omitempty"`

	// follow: the plain-data rules the reply must satisfy.
	Rules []FollowRule `json:"rules,omitempty"`

	// long: needle recall item.
	Size     int        `json:"size,omitempty"`
	Seed     uint32     `json:"seed,omitempty"`
	Depth    string     `json:"depth,omitempty"`
	Facts    []LongFact `json:"facts,omitempty"`
	AskOrder []string   `json:"askOrder,omitempty"`
}

// Categories in canonical run order (fidelity and divergence need engine features and are not ported).
var Categories = []string{"qa", "reason", "arith", "track", "gsm8k", "mmlupro", "math500", "follow", "long", "tokenizer"}

// ValidLongSizes are the accepted context sizes for long-context items.
var ValidLongSizes = []int{8192, 16384, 32768, 65536, 131072, 262144}

// ValidLongSize reports whether a context size is one of the accepted long sizes.
func ValidLongSize(s int) bool {
	for _, x := range ValidLongSizes {
		if x == s {
			return true
		}
	}
	return false
}

// Generate builds the full item set for the given categories, in canonical order.
// longSizes and longItems shape the long category (ignored when it is not selected).
func Generate(categories []string, longSizes []int, longItems int) ([]Item, error) {
	var items []Item
	for _, c := range Categories {
		if !contains(categories, c) {
			continue
		}
		var gen []Item
		var err error
		switch c {
		case "qa":
			gen = genQA()
		case "reason":
			gen = genReason()
		case "arith":
			gen, err = genArith()
		case "track":
			gen = genTrack()
		case "gsm8k":
			gen, err = genGsm8k()
		case "mmlupro":
			gen, err = genMmluPro()
		case "math500":
			gen, err = genMath500()
		case "follow":
			gen = genFollow()
		case "long":
			sizes := longSizes
			if len(sizes) == 0 {
				sizes = []int{32768}
			}
			gen = genLong(sizes, longItems)
		case "tokenizer":
			gen = genTokenizer()
		}
		if err != nil {
			return nil, err
		}
		items = append(items, gen...)
	}
	if err := ValidateItems(items); err != nil {
		return nil, err
	}
	return items, nil
}

// ValidateItems checks invariants that would otherwise make grading unsafe.
func ValidateItems(items []Item) error {
	for _, item := range items {
		if item.Category == "track" && len(item.People) != len(item.Track) {
			return fmt.Errorf("invalid track item %q: People length %d does not match Track length %d", item.ID, len(item.People), len(item.Track))
		}
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ─── QA ───────────────────────────────────────────────────

var numberModeRe = regexp.MustCompile(`^-?[\d,]*\.?\d+$`)
var listModeRe = regexp.MustCompile(`^\d+\s*,\s*\d+(\s*,\s*\d+)*$`)

// qaMode mirrors sparkDash's auto-derivation from the first accepted answer.
func qaMode(accept string) string {
	switch {
	case numberModeRe.MatchString(accept):
		return "number"
	case listModeRe.MatchString(accept):
		return "list"
	default:
		return "word"
	}
}

// uniq de-duplicates strings preserving order.
func uniq(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func qaItem(id, prompt string, accept []string, mode string) Item {
	if mode == "" {
		mode = qaMode(accept[0])
	}
	return Item{ID: id, Category: "qa", Prompt: prompt, Accept: uniq(accept), Mode: mode,
		MaxTokens: 256, Thinking: false}
}

type fixedQA struct {
	q, a  string
	extra []string
	mode  string
}

// qaFixed is the fixed table of 30 questions; positions 11, 12, 25, 29 belong to the
// tokenizer category in sparkDash suite v2 and are not generated here.
var qaFixed = []fixedQA{
	{"What is 17 * 23? Answer with the number only.", "391", nil, ""},
	{"What is 1234 + 8766? Answer with the number only.", "10000", nil, ""},
	{"What is 2 to the power of 20? Answer with the number only.", "1048576", []string{"1,048,576"}, ""},
	{"A train travels 180 km in 2.5 hours. What is its average speed in km/h? Number only.", "72", nil, ""},
	{"If x + 2x + 3x = 48, what is x? Number only.", "8", nil, ""},
	{"What is the remainder when 1000 is divided by 7? Number only.", "6", nil, ""},
	{"How many minutes are in 3.5 hours? Number only.", "210", nil, ""},
	{"What is the square root of 1764? Number only.", "42", nil, ""},
	{"What is 15% of 240? Number only.", "36", nil, ""},
	{"A rectangle is 12 by 7. What is its area? Number only.", "84", nil, ""},
	{`Reverse the string 'tensorfold'. Answer with the reversed string only.`, "dlofrosnet", nil, ""}, // tokenizer
	{`How many letters 'r' are in the word 'strawberry'? Number only.`, "3", nil, ""},                 // tokenizer
	{"Sort these numbers ascending: 9, 2, 7, 4, 1. Answer as a comma-separated list.", "1, 2, 4, 7, 9", []string{"1,2,4,7,9"}, ""},
	{"What comes next: 2, 6, 12, 20, 30, ? Number only.", "42", nil, ""},
	{"All bloops are razzies and all razzies are lazzies. Are all bloops lazzies? Answer yes or no.", "yes", nil, ""},
	{"If today is Wednesday, what day is it 10 days from now? One word.", "saturday", nil, ""},
	{"What is the capital of Australia? One word.", "canberra", nil, ""},
	{"What is the chemical symbol for gold? Symbol only.", "au", nil, ""},
	{`Who wrote 'Pride and Prejudice'? Name only.`, "austen", nil, ""},
	{"What is the boiling point of water at sea level in degrees Celsius? Number only.", "100", nil, ""},
	{"How many sides does a hexagon have? Number only.", "6", nil, ""},
	{"What is the largest planet in our solar system? One word.", "jupiter", nil, ""},
	{"In Python, what does len([1, [2, 3], 4]) return? Number only.", "3", nil, ""},
	{"In Python, what is the value of 7 // 2? Number only.", "3", nil, ""},
	{"What is the binary representation of 13? Digits only.", "1101", nil, "binary"}, // tokenizer
	{"What is 0.1 + 0.2 rounded to one decimal place? Number only.", "0.3", nil, ""},
	{"Convert 5 kilometers to meters. Number only.", "5000", []string{"5,000"}, ""},
	{"What is the greatest common divisor of 84 and 36? Number only.", "12", nil, ""},
	{"Spell the word 'necessary' backwards. Letters only.", "yrassecen", nil, ""},
	{"What is 999 * 999? Number only.", "998001", []string{"998,001"}, ""},
}

var qaFixedTokenizer = map[int]bool{11: true, 12: true, 25: true, 29: true}

func genQA() []Item {
	r := rngFor("qa")
	var items []Item
	for i, f := range qaFixed {
		n := i + 1
		if qaFixedTokenizer[n] {
			continue
		}
		accept := append([]string{f.a}, f.extra...)
		items = append(items, qaItem(fmt.Sprintf("qa-fixed-%02d", n), f.q, accept, f.mode))
	}
	for i := 1; i <= 29; i++ { // multiplications
		a := int64(r.randint(100, 999))
		b := int64(r.randint(10, 99))
		p := a * b
		items = append(items, qaItem(fmt.Sprintf("qa-mul-%02d", i),
			fmt.Sprintf("What is %d * %d? Answer with the number only.", a, b),
			[]string{strconv.FormatInt(p, 10), commafy(p)}, ""))
	}
	for i := 1; i <= 25; i++ { // add/subtract
		a := int64(r.randint(1000, 9999))
		b := int64(r.randint(1000, 9999))
		c := int64(r.randint(1000, 9999))
		v := a + b - c
		items = append(items, qaItem(fmt.Sprintf("qa-addsub-%02d", i),
			fmt.Sprintf("What is %d + %d - %d? Answer with the number only.", a, b, c),
			[]string{strconv.FormatInt(v, 10), commafy(v)}, ""))
	}
	for i := 1; i <= 20; i++ { // sort seven unique values
		var nums []int
		for len(nums) < 7 {
			n := r.randint(1, 99)
			if !containsInt(nums, n) {
				nums = append(nums, n)
			}
		}
		sorted := append([]int{}, nums...)
		sortInts(sorted)
		items = append(items, qaItem(fmt.Sprintf("qa-sort-%02d", i),
			fmt.Sprintf("Sort these numbers ascending: %s. Answer as a comma-separated list.", joinInts(nums, ", ")),
			[]string{joinInts(sorted, ", "), joinInts(sorted, ",")}, ""))
	}
	base := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= 25; i++ { // date + k days
		d0 := base.AddDate(0, 0, r.randint(0, 4017))
		k := r.randint(3, 60)
		d1 := d0.AddDate(0, 0, k)
		items = append(items, qaItem(fmt.Sprintf("qa-date-%02d", i),
			fmt.Sprintf("What date is %d days after %s? Answer in YYYY-MM-DD format only.", k, iso(d0)),
			[]string{iso(d1)}, "date"))
	}
	for i := 1; i <= 25; i++ { // least common multiple
		a := r.randint(2, 30)
		b := r.randint(2, 30)
		l := a / gcd(a, b) * b
		items = append(items, qaItem(fmt.Sprintf("qa-lcm-%02d", i),
			fmt.Sprintf("What is the least common multiple of %d and %d? Number only.", a, b),
			[]string{strconv.Itoa(l)}, ""))
	}
	return items
}

func iso(t time.Time) string { return t.Format("2006-01-02") }

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func sortInts(s []int) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1] > s[j]; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}

func joinInts(nums []int, sep string) string {
	parts := make([]string, len(nums))
	for i, n := range nums {
		parts[i] = strconv.Itoa(n)
	}
	return joinStrs(parts, sep)
}

func joinStrs(parts []string, sep string) string {
	return strings.Join(parts, sep)
}

// ─── Reason ───────────────────────────────────────────────

var reasonNames = []string{"Alice", "Bruno", "Carmen", "Dmitri", "Elena", "Farid", "Grace", "Hiro",
	"Ines", "Jamal", "Keiko", "Liam", "Maya", "Noah", "Olga", "Pedro"}
var reasonThings = []string{"apples", "marbles", "stickers", "coins", "pencils", "cards", "shells", "stamps", "beads", "buttons"}

type shopEntry struct {
	name   string
	lo, hi int
}

var reasonShop = []shopEntry{
	{"notebook", 3, 9}, {"pen", 1, 4}, {"mug", 5, 12},
	{"candle", 2, 8}, {"poster", 4, 11}, {"puzzle", 6, 15},
}

func genReason() []Item {
	r := rngFor("reason")
	var items []Item
	i := 0
	emit := func(shape, prompt string, first, second int64) {
		i++
		items = append(items, Item{
			ID: fmt.Sprintf("reason-%03d", i), Category: "reason", Subject: shape,
			Prompt: prompt, ExpectedFirst: first, ExpectedSecond: second,
			MaxTokens: 8192, Thinking: true,
		})
	}
	for _, shape := range []string{"boxes", "shop", "travel", "ages", "shares"} {
		for n := 0; n < 40; n++ {
			switch shape {
			case "boxes":
				abc := shuffled(r, reasonNames)[:3]
				A, B, C := abc[0], abc[1], abc[2]
				things := pick(r, reasonThings)
				x := r.randint(20, 90)
				k := r.randint(2, 5)
				g := r.randint(3, 15)
				c := r.randint(5, 40)
				h := r.randint(2, x/2)
				p := pick(r, []int{2, 3, 4})
				total := int64(x-h) + int64(k*x-g) + 2*int64(c+g)
				prompt := fmt.Sprintf("%s has %d %s. %s has %d times as many %s as %s. %s has %d %s. %s gives %d %s to %s. "+
					"Then %s loses %d %s, and %s doubles the number of %s they have. Then all three put their %s together and split them as evenly as possible into %d boxes, "+
					"putting any leftover %s in a jar. How many %s are in the jar, and how many are in each box? End your reply with a line 'Answer: <jar>, <per box>'.",
					A, x, things, B, k, things, A, C, c, things, B, g, things, C,
					A, h, things, C, things, things, p, things, things)
				emit(shape, prompt, total%int64(p), total/int64(p))
			case "shop":
				A := pick(r, reasonNames)
				sh := shuffled(r, reasonShop)[:2]
				s1, s2 := sh[0], sh[1]
				p1 := r.randint(s1.lo, s1.hi)
				p2 := r.randint(s2.lo, s2.hi)
				n1 := r.randint(2, 9)
				n2 := r.randint(2, 9)
				off := pick(r, []int{2, 3, 4, 5})
				gross := n1*p1 + n2*p2
				spent := gross - off
				if spent < 1 {
					spent = 1
				}
				paid := ((spent+19)/20)*20 + 20
				prompt := fmt.Sprintf("A %s costs %d dollars and a %s costs %d dollars. %s buys %d %ss and %d %ss and gets %d dollars off the total. "+
					"%s pays with %d dollars in cash. How much did %s spend, and how much change did %s get? End your reply with a line 'Answer: <spent>, <change>'.",
					s1.name, p1, s2.name, p2, A, n1, s1.name, n2, s2.name, off, A, paid, A, A)
				emit(shape, prompt, int64(spent), int64(paid-spent))
			case "travel":
				ab := shuffled(r, reasonNames)[:2]
				A, B := ab[0], ab[1]
				v1 := pick(r, []int{40, 60, 80, 90, 120})
				v2 := pick(r, []int{30, 45, 60, 75, 90})
				m1 := pick(r, []int{30, 45, 60, 90, 120, 150})
				m2 := pick(r, []int{20, 40, 60, 80, 100, 140})
				stop := r.randint(5, 25)
				d1 := float64(v1*m1) / 60.0
				d2 := float64(v2*m2) / 60.0
				prompt := fmt.Sprintf("%s drives %s km at a steady %d km/h. %s cycles %s km at a steady %d km/h and stops once for %d minutes. "+
					"How many minutes does %s's trip take, and how many minutes does %s's trip take including the stop? End your reply with a line 'Answer: <"+A+" minutes>, <"+B+" minutes>'.",
					A, jsNum(d1), v1, B, jsNum(d2), v2, stop, A, B)
				emit(shape, prompt, int64(m1), int64(m2+stop))
			case "ages":
				abc := shuffled(r, reasonNames)[:3]
				A, B, C := abc[0], abc[1], abc[2]
				a := r.randint(6, 15)
				k := r.randint(2, 4)
				d := r.randint(1, 9)
				n := r.randint(3, 12)
				b := k * a
				c := b + d
				prompt := fmt.Sprintf("%s is %d years old. %s is %d times as old as %s. %s is %d years older than %s. "+
					"In %d years, what will the three ages add up to, and how much older than %s will %s be then? End your reply with a line 'Answer: <sum of ages>, <difference>'.",
					A, a, B, k, A, C, d, B, n, A, C)
				emit(shape, prompt, int64(a+b+c+3*n), int64(c-a))
			case "shares":
				abc := shuffled(r, reasonNames)[:3]
				A, B, C := abc[0], abc[1], abc[2]
				things := pick(r, reasonThings)
				k := pick(r, []int{2, 3, 4, 5})
				unit := r.randint(8, 30)
				total := k * unit
				first := unit
				m := r.randint(2, max(2, (total-first)/2))
				rest := total - first - m
				word := "fifth"
				switch k {
				case 2:
					word = "half"
				case 3:
					word = "third"
				case 4:
					word = "quarter"
				}
				prompt := fmt.Sprintf("A crate holds %d %s. %s takes one %s of them. %s then takes %d of what is left, and %s gets the remainder. "+
					"How many %s does %s get, and how many do %s and %s have together? End your reply with a line 'Answer: <%s's %s>, <%s and %s together>'.",
					total, things, A, word, B, m, C, things, C, B, C, C, things, B, C)
				emit(shape, prompt, int64(rest), int64(m+rest))
			}
		}
	}
	return items
}

// ─── Arith ────────────────────────────────────────────────

const safeIntLimit int64 = 9007199254740991 // 2^53-1, JS Number.MAX_SAFE_INTEGER

var arithOps = []string{"mul", "add", "sub", "mod", "div"}

func genArithItem(r *rng, id string, stepsCount int) (Item, error) {
	v0 := int64(r.randint(100, 999))
	v := v0
	var steps []string
	var values []int64
	for s := 1; s <= stepsCount; s++ {
		op := pick(r, arithOps)
		var text string
		switch op {
		case "mul":
			k := int64(r.randint(3, 19))
			v *= k
			text = fmt.Sprintf("multiply it by %d", k)
		case "add":
			k := int64(r.randint(100, 9999))
			v += k
			text = fmt.Sprintf("add %d", k)
		case "sub":
			hi := int64(11)
			if f := floorDiv(v, 2); f > hi {
				hi = f
			}
			k := int64(r.randint(10, int(hi)))
			v -= k
			text = fmt.Sprintf("subtract %d", k)
		case "mod":
			k := int64(r.randint(1000, 9999))
			v = v%k + 1000
			text = fmt.Sprintf("replace it by its remainder when divided by %d, then add 1000", k)
		case "div":
			k := int64(r.randint(2, 9))
			v = floorDiv(v, k)
			text = fmt.Sprintf("divide it by %d, rounding down", k)
		}
		if v < -safeIntLimit || v > safeIntLimit {
			return Item{}, fmt.Errorf("%s: value left the safe-integer range", id)
		}
		steps = append(steps, fmt.Sprintf("(%d) %s", s, text))
		values = append(values, v)
	}
	prompt := fmt.Sprintf("Start with %d. Then, in order: %s. After each step write a line 'Step <n>: <value>' with the value at that point, "+
		"then end your reply with a line 'Answer: <final number>'.", v0, joinStrs(steps, "; "))
	final := v
	return Item{ID: id, Category: "arith", Prompt: prompt,
		ExpectedNum: &final, ExpectedSteps: values, MaxTokens: 12288, Thinking: true}, nil
}

func genArith() ([]Item, error) {
	r := rngFor("arith")
	var items []Item
	i := 0
	shapes := []struct{ steps, count int }{{10, 100}, {20, 100}}
	for _, shape := range shapes {
		for n := 0; n < shape.count; n++ {
			i++
			id := fmt.Sprintf("arith-%03d", i)
			item, err := genArithItem(r, id, shape.steps)
			if err != nil {
				// Reject and regenerate this one item on its own derived stream instead
				// of aborting the whole suite.
				for attempt := 1; attempt <= 32; attempt++ {
					retryRNG := newRNG(hashString(domainTag + id + ":retry:" + strconv.Itoa(attempt)))
					item, err = genArithItem(retryRNG, id, shape.steps)
					if err == nil {
						break
					}
				}
				if err != nil {
					return nil, fmt.Errorf("%s: value left the safe-integer range after retries", id)
				}
			}
			items = append(items, item)
		}
	}
	return items, nil
}

// ─── Track ────────────────────────────────────────────────

var trackPeople = []string{"Ana", "Bo", "Cy", "Di", "Ed"}

func genTrack() []Item {
	r := rngFor("track")
	var items []Item
	i := 0
	shapes := []struct{ events, count int }{{25, 100}, {50, 100}}
	for _, shape := range shapes {
		for n := 0; n < shape.count; n++ {
			i++
			have := make([]int64, 5)
			var sentences []string
			for p := range trackPeople {
				have[p] = int64(r.randint(20, 60))
				sentences = append(sentences, fmt.Sprintf("%s starts with %d tokens.", trackPeople[p], have[p]))
			}
			for e := 0; e < shape.events; e++ {
				a := pick(r, trackPeople)
				b := pick(r, trackPeople)
				for b == a {
					b = pick(r, trackPeople)
				}
				ai := indexOf(trackPeople, a)
				bi := indexOf(trackPeople, b)
				rv := r.next()
				switch {
				case rv < 0.6 && have[ai] > 0:
					k := int64(r.randint(1, max(1, int(have[ai]/2))))
					have[ai] -= k
					have[bi] += k
					sentences = append(sentences, fmt.Sprintf("%s gives %d to %s.", a, k, b))
				case rv < 0.8:
					k := int64(r.randint(1, 9))
					have[ai] += k
					sentences = append(sentences, fmt.Sprintf("%s finds %d.", a, k))
				default:
					g := have[ai] / 2
					have[ai] -= g
					have[bi] += g
					sentences = append(sentences, fmt.Sprintf("%s gives half of their tokens (rounded down) to %s.", a, b))
				}
			}
			prompt := "Track the tokens carefully. " + joinStrs(sentences, " ") +
				" How many tokens does each person have at the end? End your reply with a line " +
				"'Answer: Ana=<number>, Bo=<number>, Cy=<number>, Di=<number>, Ed=<number>'."
			items = append(items, Item{ID: fmt.Sprintf("track-%03d", i), Category: "track", Prompt: prompt,
				People: trackPeople, Track: have, MaxTokens: 12288, Thinking: true})
		}
	}
	return items
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

// ─── Dataset categories ─────────────────────────────────

func genGsm8k() ([]Item, error) {
	rows, err := loadGsm8k()
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, r := range rows {
		prompt := r.Q + "\n\nSolve it step by step. End your reply with a line 'Answer: <number>' containing only the final number."
		f := float64(r.A)
		items = append(items, Item{
			ID: fmt.Sprintf("gsm8k-%04d", r.N), Category: "gsm8k", Prompt: prompt,
			ExpectedFloat: &f, MaxTokens: 8192, Thinking: true,
		})
	}
	return items, nil
}

const optionLetters = "ABCDEFGHIJ"

func genMmluPro() ([]Item, error) {
	rows, err := loadMmluPro()
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, r := range rows {
		opts := make([]string, len(r.O))
		for i, c := range r.O {
			opts[i] = fmt.Sprintf("%c. %s", optionLetters[i], c)
		}
		prompt := "The following is a multiple choice question about " + r.Cat + ".\n\n" + r.Q + "\n" +
			joinStrs(opts, "\n") + "\n\nThink it through, then end your reply with a line 'Answer: <letter>'."
		items = append(items, Item{
			ID: fmt.Sprintf("mmlupro-%05d", r.N), Category: "mmlupro", Subject: r.Cat, Prompt: prompt,
			ExpectedLetter: r.A, MaxTokens: 6144, Thinking: true,
		})
	}
	return items, nil
}
