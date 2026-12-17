// suite_extra.go generates the MATH-500, tokenizer, instruction-following and
// long-context categories, including the long filler-prompt builder.

package suite

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

func genMath500() ([]Item, error) {
	rows, err := loadMath500()
	if err != nil {
		return nil, err
	}
	var items []Item
	for i, r := range rows {
		prompt := r.Q + "\n\nSolve it step by step. End your reply with a line 'Answer: <final answer>' " +
			"giving only the final answer, in LaTeX where needed (a fraction as \\frac{a}{b}, a point as (x, y), " +
			"an interval as [a, b)); no units, no sentence."
		items = append(items, Item{
			ID:            fmt.Sprintf("math500-%03d", i+1),
			Category:      "math500",
			Subject:       r.Subject,
			Level:         r.Level,
			Source:        r.ID,
			Prompt:        prompt,
			ExpectedLatex: r.A,
			MaxTokens:     8192,
			Thinking:      true,
		})
	}
	return items, nil
}

// ─── Tokenizer ──────────────────────────────────────────

var countWords = []string{"mississippi", "bookkeeper", "banana", "committee", "parallel", "assessment",
	"successful", "occurrence", "tattoo", "referee", "balloon", "coffee", "letter",
	"address", "giraffe"}

func genTokenizer() []Item {
	r := rngFor("tokenizer")
	var items []Item
	tokItem := func(id, prompt string, accept []string, mode string) Item {
		if mode == "" {
			mode = qaMode(accept[0])
		}
		return Item{ID: id, Category: "tokenizer", Prompt: prompt, Accept: uniq(accept), Mode: mode,
			MaxTokens: 256, Thinking: false}
	}
	for _, n := range []int{11, 12, 25, 29} {
		f := qaFixed[n-1]
		accept := append([]string{f.a}, f.extra...)
		items = append(items, tokItem(fmt.Sprintf("tok-fixed-%d", n), f.q, accept, f.mode))
	}
	for i := 1; i <= 15; i++ {
		var b strings.Builder
		l := r.randint(6, 10)
		for j := 0; j < l; j++ {
			b.WriteByte(byte('a' + r.randint(0, 25)))
		}
		s := b.String()
		rev := []rune(s)
		for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
			rev[i], rev[j] = rev[j], rev[i]
		}
		items = append(items, tokItem(fmt.Sprintf("tok-rev-%02d", i),
			fmt.Sprintf("Reverse the string '%s'. Answer with the reversed string only.", s),
			[]string{string(rev)}, ""))
	}
	for i, w := range countWords {
		runes := []rune(w)
		ch := string(runes[r.randint(0, len(runes)-1)])
		n := strings.Count(w, ch)
		items = append(items, tokItem(fmt.Sprintf("tok-count-%02d", i+1),
			fmt.Sprintf("How many times does the letter '%s' appear in the word '%s'? Number only.", ch, w),
			[]string{strconv.Itoa(n)}, ""))
	}
	used := map[int]bool{}
	for i := 1; i <= 10; i++ {
		var n int
		for {
			n = r.randint(20, 255)
			if !used[n] {
				used[n] = true
				break
			}
		}
		items = append(items, tokItem(fmt.Sprintf("tok-bin-%02d", i),
			fmt.Sprintf("What is the binary representation of %d? Digits only.", n),
			[]string{strconv.FormatInt(int64(n), 2)}, "binary"))
	}
	return items
}

// ─── Follow (instruction following) ─────────────────────

// FollowRule is one plain-data instruction rule; scoring checks it against the reply.
type FollowRule struct {
	Kind string   `json:"kind"`
	N    int      `json:"n,omitempty"`
	W    []string `json:"w,omitempty"`
	Word string   `json:"word,omitempty"` // repeat uses one word, include/forbid use W
	E    string   `json:"e,omitempty"`
	Text string   `json:"text"`
}

var followTopics = []string{
	"the benefits of walking to work", "how a library organises its books", "why the sea is salty",
	"a day in the life of a lighthouse keeper", "how to brew a good cup of tea", "the history of the bicycle",
	"why sleep matters for students", "how bees make honey", "what makes a city park pleasant",
	"the first week at a new job", "how to repair a flat bike tyre", "why people collect stamps",
	"the life cycle of a butterfly", "how a train timetable is planned", "tips for learning a musical instrument",
	"why bread rises in the oven", "the role of a village market", "how to plan a small vegetable garden",
	"what a lighthouse lamp does at night", "how rivers shape valleys",
}
var followKeywords = []string{"river", "garden", "window", "balance", "pattern", "journey", "signal", "harbor", "lantern", "compass"}
var followForbidden = []string{"very", "really", "thing", "good", "just", "also"}
var followEndings = []string{"Is there anything else I can help with?", "That is all for now.", "Thank you for reading."}

var followTitleRule = FollowRule{Kind: "title", Text: "Include a title wrapped in double angular brackets, like <<title>>."}

var followGroups = map[string][]func(*rng) FollowRule{
	"length": {
		func(r *rng) FollowRule {
			n := pick(r, []int{60, 80, 100})
			return FollowRule{Kind: "min-words", N: n, Text: fmt.Sprintf("Use at least %d words.", n)}
		},
		func(r *rng) FollowRule {
			n := pick(r, []int{30, 40, 50})
			return FollowRule{Kind: "max-words", N: n, Text: fmt.Sprintf("Use fewer than %d words.", n)}
		},
	},
	"layout": {
		func(r *rng) FollowRule {
			n := pick(r, []int{3, 4, 5})
			return FollowRule{Kind: "bullets", N: n, Text: fmt.Sprintf(`Use exactly %d bullet points, each starting with "* ", and no other lists.`, n)}
		},
		func(r *rng) FollowRule {
			n := pick(r, []int{2, 3, 4})
			return FollowRule{Kind: "paragraphs", N: n, Text: fmt.Sprintf("Write exactly %d paragraphs separated by a line containing only ***.", n)}
		},
		func(r *rng) FollowRule {
			return FollowRule{Kind: "quoted", Text: "Wrap your entire reply in double quotation marks."}
		},
		func(r *rng) FollowRule { return followTitleRule },
	},
	"words": {
		func(r *rng) FollowRule {
			w := shuffled(r, followKeywords)[:2]
			return FollowRule{Kind: "include", W: w, Text: fmt.Sprintf(`Include the words "%s" and "%s" at least once each.`, w[0], w[1])}
		},
		func(r *rng) FollowRule {
			w := pick(r, followKeywords)
			n := pick(r, []int{2, 3})
			return FollowRule{Kind: "repeat", Word: w, N: n, Text: fmt.Sprintf(`Use the word "%s" at least %d times.`, w, n)}
		},
		func(r *rng) FollowRule {
			w := shuffled(r, followForbidden)[:2]
			return FollowRule{Kind: "forbid", W: w, Text: fmt.Sprintf(`Do not use the words "%s" or "%s" anywhere.`, w[0], w[1])}
		},
		func(r *rng) FollowRule { return FollowRule{Kind: "no-commas", Text: "Do not use any commas."} },
	},
	"ending": {
		func(r *rng) FollowRule {
			e := pick(r, followEndings)
			return FollowRule{Kind: "ends-with", E: e, Text: "Finish with this exact phrase and nothing after it: " + e}
		},
		func(r *rng) FollowRule {
			return FollowRule{Kind: "postscript", Text: `End with a postscript that starts with "P.S."`}
		},
	},
}

var followGroupOrder = []string{"length", "layout", "words", "ending"}

var followCase = []FollowRule{
	{Kind: "lowercase", Text: "Write the whole reply in lowercase letters only, with no capital letters at all."},
	{Kind: "uppercase", Text: "Write the whole reply in CAPITAL LETTERS only, with no lowercase letters at all."},
}

func genFollow() []Item {
	r := rngFor("follow")
	var items []Item
	for i := 1; i <= 40; i++ {
		topic := pick(r, followTopics)
		nGroups := 2
		if i%3 == 0 {
			nGroups = 3
		}
		chosen := shuffled(r, followGroupOrder)[:nGroups]
		var rules []FollowRule
		for _, g := range chosen {
			rules = append(rules, pick(r, followGroups[g])(r))
		}
		// quoted + ends-with cannot both hold (the closing quote would follow the ending);
		// quoted is swapped for the fixed title rule without drawing on the stream.
		if ruleKindsInclude(rules, "quoted") && ruleKindsInclude(rules, "ends-with") {
			for k := range rules {
				if rules[k].Kind == "quoted" {
					rules[k] = followTitleRule
				}
			}
		}
		// A casing rule goes on its own: never beside a fixed ending, a keyword need or a title.
		if i%4 == 0 && !contains(chosen, "ending") &&
			!ruleKindsInclude(rules, "include", "repeat", "title") {
			rules = append(rules, pick(r, followCase))
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Write a short piece about %s. Follow every rule below exactly.\n", topic)
		for k, rule := range rules {
			if k > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "%d. %s", k+1, rule.Text)
		}
		items = append(items, Item{ID: fmt.Sprintf("follow-%02d", i), Category: "follow",
			Prompt: b.String(), Rules: rules, MaxTokens: 1024, Thinking: false})
	}
	return items
}

func ruleKindsInclude(rules []FollowRule, kinds ...string) bool {
	for _, rule := range rules {
		for _, k := range kinds {
			if rule.Kind == k {
				return true
			}
		}
	}
	return false
}

// ─── Long-context needle recall ─────────────────────────

var longFillerWords = []string{"amber", "basil", "cedar", "delta", "ember", "fable", "garnet",
	"harbor", "indigo", "jasper", "kettle", "lantern", "meadow", "nectar", "orbit", "pepper",
	"quartz", "raven", "saffron", "timber", "umber", "velvet", "willow", "xenon", "yarrow", "zephyr"}
var longAnimals = []string{"otter", "falcon", "badger", "lynx", "heron", "walrus", "gecko",
	"bison", "marmot", "ibis", "jackal", "koala", "lemur", "moose", "newt", "ocelot", "puffin",
	"quokka", "raccoon", "salmon", "tapir", "urchin", "vole", "wombat"}

type longDepth struct {
	name     string
	from, to float64
}

var longDepths = []longDepth{{"spread", 0, 0.7}, {"early", 0, 0.3}, {"middle", 0.3, 0.6}}

// LongFact is one needle: a 5-digit code for an animal, plus a later correction when it has one.
type LongFact struct {
	Name      string `json:"name"`
	Code      string `json:"code"`
	Corrected string `json:"corrected"`
}

func longSizeLabel(tokens int) string {
	if tokens >= 1024 && tokens%1024 == 0 {
		return fmt.Sprintf("%dk", tokens/1024)
	}
	return strconv.Itoa(tokens)
}

func genLong(sizes []int, count int) []Item {
	var items []Item
	for _, size := range sizes {
		for index := 1; index <= count; index++ {
			id := fmt.Sprintf("long-%s-%d", longSizeLabel(size), index)
			seed := hashString(domainTag + id)
			r := newRNG(seed)
			depth := longDepths[(index-1)%3]
			names := shuffled(r, longAnimals)[:16]
			used := map[string]bool{}
			code := func() string {
				for {
					c := strconv.Itoa(r.randint(10000, 99999))
					if !used[c] {
						used[c] = true
						return c
					}
				}
			}
			facts := make([]LongFact, 16)
			for i, name := range names {
				facts[i] = LongFact{Name: name, Code: code()}
			}
			idxs := make([]int, 16)
			for i := range idxs {
				idxs[i] = i
			}
			for _, fi := range shuffled(r, idxs)[:4] {
				facts[fi].Corrected = code()
			}
			askOrder := shuffled(r, names)
			items = append(items, Item{
				ID: id, Category: "long", Size: size, Seed: seed, Depth: depth.name,
				Facts: facts, AskOrder: askOrder,
				Prompt:    BuildLongPrompt(seed, size, depth.name, facts, askOrder),
				MaxTokens: 512, Thinking: false,
			})
		}
	}
	return items
}

// BuildLongPrompt reconstructs a long-context prompt from the item's stored seed,
// following the exact draw order of the original generator: a filler body of 12-word
// sentences with the needle sentences inserted at their depth, corrections always in
// the last 30 %, a blank line every 10 sentences, then the ask-order list.
func BuildLongPrompt(seed uint32, size int, depthName string, facts []LongFact, askOrder []string) string {
	var corrected []LongFact
	for _, f := range facts { // insert order follows the facts, not the draw order
		if f.Corrected != "" {
			corrected = append(corrected, f)
		}
	}
	r := newRNG(seed ^ 0x9e3779b9)
	fillerWords := math.Max(240, math.Round(float64(size)*0.72)-300)
	nSentences := int(math.Ceil(fillerWords / 12))
	depth := longDepths[0]
	for _, d := range longDepths {
		if d.name == depthName {
			depth = d
		}
	}
	type insert struct {
		idx int
		txt string
	}
	var inserts []insert
	factsFrom := depth.from * float64(nSentences)
	factsSpan := (depth.to - depth.from) * float64(nSentences)
	for i, f := range facts {
		slot := factsSpan / float64(len(facts))
		idx := int(math.Floor(factsFrom + float64(i)*slot + r.next()*slot))
		inserts = append(inserts, insert{idx: idx,
			txt: fmt.Sprintf("Remember this: the code for %s is %s.", f.Name, f.Code)})
	}
	early := 0.7 * float64(nSentences)
	for j, f := range corrected {
		slot := (float64(nSentences) - early) / float64(len(corrected))
		idx := int(math.Min(float64(nSentences-1), math.Floor(early+float64(j)*slot+r.next()*slot)))
		inserts = append(inserts, insert{idx: idx,
			txt: fmt.Sprintf("Correction: the code for %s has changed, it is now %s.", f.Name, f.Corrected)})
	}
	byIdx := map[int][]string{}
	for _, ins := range inserts {
		byIdx[ins.idx] = append(byIdx[ins.idx], ins.txt)
	}
	var parts []string
	for s := 0; s < nSentences; s++ {
		words := make([]string, 12)
		for w := range words {
			words[w] = longFillerWords[int(math.Floor(r.next()*float64(len(longFillerWords))))]
		}
		words[0] = strings.ToUpper(words[0][:1]) + words[0][1:]
		parts = append(parts, strings.Join(words, " ")+".")
		parts = append(parts, byIdx[s]...)
		if s%10 == 9 {
			parts = append(parts, "\n")
		}
	}
	body := strings.ReplaceAll(strings.Join(parts, " "), " \n ", "\n")
	return body + "\n\nSome codes were corrected later in the text; use the latest value for each. " +
		"List the current code for each of these, one per line as 'name: code':\n" +
		strings.Join(askOrder, "\n")
}
