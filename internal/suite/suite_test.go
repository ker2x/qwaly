// suite_test.go checks generated item counts, unique ids, long-context sizes
// and depths, determinism, and a pinned digest of the full question set.

package suite

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"testing"
)

func TestValidateItemsTrackLengthMismatch(t *testing.T) {
	valid := []Item{{ID: "ok", Category: "track", People: []string{"Ana"}, Track: []int64{1}}}
	if err := ValidateItems(valid); err != nil {
		t.Fatalf("valid items rejected: %v", err)
	}
	for _, tc := range []struct {
		name   string
		people []string
		track  []int64
		want   string
	}{
		{name: "shorter track", people: []string{"Ana", "Bo"}, track: []int64{1}, want: `invalid track item "bad": People length 2 does not match Track length 1`},
		{name: "longer track", people: []string{"Ana"}, track: []int64{1, 2}, want: `invalid track item "bad": People length 1 does not match Track length 2`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := []Item{{ID: "bad", Category: "track", People: tc.people, Track: tc.track}}
			err := ValidateItems(items)
			if err == nil || err.Error() != tc.want {
				t.Errorf("ValidateItems error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestGenerateCounts(t *testing.T) {
	items, err := Generate(Categories, []int{32768}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1825 {
		t.Errorf("total items = %d, want 1825", len(items))
	}
	want := map[string]int{
		"qa": 150, "reason": 200, "arith": 200, "track": 200, "gsm8k": 188,
		"mmlupro": 300, "math500": 500, "follow": 40, "long": 3, "tokenizer": 44,
	}
	got := map[string]int{}
	seen := map[string]bool{}
	for _, it := range items {
		got[it.Category]++
		if seen[it.ID] {
			t.Errorf("duplicate item id %q", it.ID)
		}
		seen[it.ID] = true
		if it.Prompt == "" || it.MaxTokens <= 0 || it.ID == "" {
			t.Errorf("incomplete item %+v", it.ID)
		}
	}
	for cat, n := range want {
		if got[cat] != n {
			t.Errorf("%s items = %d, want %d", cat, got[cat], n)
		}
	}
}

func TestGenerateLongSizes(t *testing.T) {
	items, err := Generate([]string{"long"}, []int{8192, 262144}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 4 {
		t.Fatalf("items = %d, want 4", len(items))
	}
	ids := []string{items[0].ID, items[1].ID, items[2].ID, items[3].ID}
	want := []string{"long-8k-1", "long-8k-2", "long-256k-1", "long-256k-2"}
	for i := range want {
		if ids[i] != want[i] {
			t.Errorf("id[%d] = %q, want %q", i, ids[i], want[i])
		}
	}
	if items[0].Depth != "spread" || items[1].Depth != "early" {
		t.Errorf("depths = %q, %q", items[0].Depth, items[1].Depth)
	}
}

func TestGenerateDeterministic(t *testing.T) {
	a, err := Generate(Categories, []int{32768}, 3)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(Categories, []int{32768}, 3)
	if err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Fatal("two Generate calls produced different items")
	}
}

func TestCommafyHandlesMinInt64(t *testing.T) {
	if got := commafy(math.MinInt64); got != "-9,223,372,036,854,775,808" {
		t.Errorf("commafy(MinInt64) = %q", got)
	}
	if got := commafy(1234567); got != "1,234,567" {
		t.Errorf("commafy(1234567) = %q", got)
	}
}

// TestGenerateDigest pins the exact question set (ids, prompts, expected answers,
// long-context prompts) so an accidental change to a generator or the PRNG fails
// the build. Update only for a deliberate suite change.
func TestGenerateDigest(t *testing.T) {
	items, err := Generate(Categories, []int{32768}, 3)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(items)
	sum := sha256.Sum256(b)
	const want = "36ed319af355f6d27377f058f88f156262876855c94e351f022982c7bcef6089"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("suite digest = %s, want %s", got, want)
	}
}
