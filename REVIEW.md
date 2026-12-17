# Code review — qwaly (second pass)

**Date:** 2026-12-17  
**Subject:** `/home/ker/AI/qwaly` (Go benchmark)

## Scope and method

Three independent read-only bug hunts were run with the same brief:

- DeepSeek V4.1 Flash (`deepseek/deepseek-flash`)
- Inkling 2 Mini (`halogen/inkling-2-mini`)
- Qwen4 35B A3B (`halogen/halogen-qwen4-35b-a3b`)

They read the Go source, tests and documentation under `cmd/qwaly`, `internal/bench`, `internal/client`, `internal/graders`, `internal/suite` and `internal/ui`, plus `README.md` and `NOTICE.md`. The repository was not modified by the reviewers; probes and fake servers were kept under `/tmp/opencode`.

All three verified that the previous review fixes still hold and that the pinned suite digest is unchanged:

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- `go test -count=1 -race ./...` passes.
- Live CLI runs against fake OpenAI-compatible servers verified run saving, retest inheritance, fatal-streak handling, category/size validation and the API-key help fix.
- Grader and client edge cases were probed with temporary tests; the key MATH, MMLU and long-context claims below were also spot-checked directly against the source and embedded datasets.

Inkling reported **no critical or high** issues. DeepSeek reported 5 high, 6 medium and 6 low findings. Qwen4 reported 6 medium/low findings. The findings are consolidated and deduplicated below.

---

## High / medium findings

### 1. MATH grading rejects several expected answer forms

**Files:** `internal/graders/math.go`, `internal/graders/util.go`, `internal/suite/suite_extra.go`

1. **Escaped dollar signs can never match.**
   - `NormalizeMathAnswer` strips `$` with `strings.ReplaceAll(r, "$", "")` (`math.go:60`), leaving a backslash in expected values such as `\$36`, `\$32,\!348` and `\$18.90`.
   - The reply path first turns `$` into a space in `normalizeAnswerRemainder` (`util.go:148`), so the same answer normalizes differently.
   - Verified: `math500-079`, `math500-086` and `math500-371` fail even when the reply repeats the dataset answer verbatim. Replies such as `36`, `$36$` or `\boxed{\$36}` also fail.
   - Suggested fix: strip `\$` consistently before ordinary `$` removal, without introducing a separating space.

2. **Trailing-parenthesis cleanup deletes real answer structure.**
   - `lastAnswerRemainder` calls `normalizeAnswerRemainder(..., dropParen=true)` for every answer-line category, including MATH (`util.go:130-159`, `util.go:167-179`).
   - The trailing-parenthesis rule strips any final parenthetical containing a digit and a math operator, assuming scratch work.
   - Verified:
     - `ScoreMath("(a+5)(b+2)", "Answer: (a+5)(b+2)")` parses `(a+5)` and fails (`math500-276`).
     - `ScoreMath("\left( \frac{3}{2}, -13 \right)", "Answer: \left( \frac{3}{2}, -13 \right)")` leaves `\left` and fails (`math500-477`).
   - Suggested fix: only drop a trailing working when separated from the answer by whitespace and never consume a `\left(...\right)` group.

3. **Fraction normalization misses mixed-brace and spaced forms.**
   - `mathFracRe` only matches `\frac{...}{...}` with simple braced operands; `mathFracDSRe` only matches `\fracXY` with two single digits; whitespace removal happens after both passes (`math.go:20-22`, `math.go:63-81`).
   - Verified failures:
     - `math500-061` expects `\frac9{19}`; replies `9/19` and `\frac{9}{19}` fail.
     - `math500-097` expects `\frac 34`; replies `3/4` and `\frac{3}{4}` fail.
     - `math500-363` expects `\frac{270}7\text{ degrees}`; replies `270/7` and `\frac{270}{7}` fail.
     - `math500-390` expects `\frac 59`; replies `5/9` and `\frac{5}{9}` fail.
   - Suggested fix: support optional whitespace and optional braces around both fraction operands, or remove spaces before fraction normalization and handle mixed forms.

4. **MATH prompt contradicts four expected answers.**
   - The generated prompt says “no units, no sentence” (`suite_extra.go:20-22`), but these expected values retain units/text: `864 \mbox{ inches}^2`, `\frac{270}7\text{ degrees}`, `5.4 \text{ cents}`, `15\mbox{ cm}^2` (`math500-181`, `math500-363`, `math500-364`, `math500-367`).
   - A prompt-compliant reply such as `864` or `5.4` fails.
   - Suggested fix: remove the “no units” sentence or normalize trailing unit annotations consistently; add tests so non-unit text answers are not stripped.

### 2. MMLU answer parsing has holes

**File:** `internal/graders/mmlu.go`, `internal/graders/util.go`

1. **“The answer is B” fails when an explanation follows.**
   - `mmluLetter` first calls `normalizeAnswerRemainder` (`mmlu.go:60-61`); its `leadInRe` strips `The answer is ` (and similar lead-ins) before `mmluLetterRe` looks for the word `answer`.
   - Verified:
     - `ParseMmluAnswer("The answer is B.")` → `"B"` (fallback only).
     - `ParseMmluAnswer("The answer is B.\nExplanation: because it is.")` → `""`.
     - The same happens for `The final answer is B.\n\nSome explanation`, `The answer is (B).\nMore text` and `**The answer is B.**\nMore text`.
   - Suggested fix: match the answer label before stripping lead-ins, or do not apply `leadInRe` before the MMLU matcher.

2. **Parenthesized answers bypass hedge and negation checks.**
   - For parenthesized letters, `mmluLetter` skips `commitPunctuation` (`mmlu.go:81-99`), so prose after `(B)` is accepted even when it contradicts or hedges the choice.
   - Verified: `Answer: (B) but C`, `Answer: (B) maybe C`, `Answer: (B) is wrong` and `Answer: (B) definitely C` all return `B`.
   - Suggested fix: apply word-based hedge/negation checks after parenthesized letters too while still allowing ordinary explanatory prose.

3. **Dash-separated second option reads as a commitment.**
   - `hedgeSecondRe` separators are `[,;/&]` (`mmlu.go:24`), but `commitPunctuation` accepts `-`, so `Answer: B - C` returns `B`.
   - Suggested fix: treat `-`/`–`/`—` followed by another option as a hedge separator.

### 3. Reasoning travel items reject the unit suffix their prompt suggests

**Files:** `internal/graders/answerline.go`, `internal/suite/suite.go`

- The travel prompt ends with `End your reply with a line 'Answer: <Carmen minutes>, <Jamal minutes>'` (`suite.go:383-385`).
- `pairFullRe` (`answerline.go:31-32`) allows only markdown/dollar/whitespace around each number and no alphabetic suffix.
- Verified: `ScoreReason(30, 81, "Answer: 30 minutes, 81 minutes")` → `ok=false`, `parsed=""`.
- Affects 40 travel items out of 200 reasoning items.
- Suggested fix: accept optional short unit suffixes after each pair number, or change the prompt so it does not imply units inside the answer line.

### 4. Word-mode QA accepts hedged lists and rejects committed replies

**File:** `internal/graders/qa.go`

Verified with target `canberra`:

- False positives:
  - `Canberra, Sydney` → `true`.
  - `The capital is Canberra and Sydney` → `true`.
  - The short-reply branch (`qa.go:148-150`) only needs a clean mention in ≤15 tokens and a small hedge list.
- False negatives:
  - `Actually, the capital is Canberra` → `false`.
  - `The capital is Canberra, however it is not the largest city.` → `false`.
  - `Canberra\n\nExplanation: Sydney is larger and older than Canberra ...` → `false`.
  - `retractRe` is applied to the whole reply, not only text after the answer; `leadRe` does not treat a newline as committing punctuation.
- Suggested fix: require the target to be the committed answer or a lead line, allow newline after a lead answer, and scope retraction checks to text after the answer.

### 5. Arithmetic step grading misreads inline working

**File:** `internal/graders/answerline.go`

- `stepLineRe` (`answerline.go:34`) captures the first number after `Step <n>:`.
- Verified:
  - `Step 1: 1500\nStep 2: 1503\nAnswer: 1503` → steps 2/2.
  - `Step 1: 500 * 3 = 1500\nStep 2: 1500 + 3 = 1503\nAnswer: 1503` → steps 0/2, even though the final answer passes.
- Suggested fix: after the step number, take the value after the last `=` when present (or the last number on the line) instead of the first number. This diverges from the upstream regex if upstream has the same behaviour, so it should be a deliberate scoring change.

### 6. Long-context grader rejects valid update phrasing and can lose a correct code

**File:** `internal/graders/long.go`

Verified with `otter` having original code `12345` and corrected code `67890`:

- `otter changed from 12345 to 67890\nfalcon: 11111` → `ok=false`, 1/2, stale 0. `longOldRe` matches “changed from” and `longUpdatedRe` has “changed to” but not “changed from ... to”, so the segment is skipped.
- `otter (code 67890)\nfalcon: 11111` → `ok=false`, 1/2. `parenAsideRe` removes all parenthetical text before code extraction, deleting the only code.
- `otter (was 12345, now 67890)\nfalcon: 11111` → `ok=false`, 1/2 for the same reason.
- `otter: 67890\nfalcon: 11111\notter: 67890, old code 12345` → `ok=false`, 1/2, stale 1: the later `12345` overwrites the correct code and the old-code word appears before the animal name, outside the `before := seg[:first[0]]` check.

Suggested fix: keep parentheticals that contain a current/updated code, recognise `from ... to` update phrasing, prefer explicitly labelled `name: code` answers or the last current code, and check stale/current markers around the whole segment.

### 7. Client SSE edge cases and retry matching

**File:** `internal/client/client.go`

1. **Metadata-only / empty chunks are treated as valid empty replies.**
   - The reasoning-only fix sets `sawChunk = true` for every successfully unmarshalled JSON chunk (`client.go:218-235`, `239-243`, `272-277`).
   - Verified: streams containing only `{"choices":[{"delta":{"role":"assistant"}}]}`, `{"choices":[]}`, `{"model":"m"}`, or `{"choices":[{"delta":{"content":""}}]}` followed by `[DONE]` return no error, empty answer, no finish reason and no usage; benchmark rows are graded as wrong answers rather than errors.
   - Related: `if ch.Usage != nil` sets `UsageSeen = true` even for `"usage": {}`. If content arrived earlier and the final chunk has an empty usage object, token fallback is suppressed and `CompletionTokens` stays 0.
   - Suggested fix: only count a chunk as received when it has non-empty content/reasoning, a finish reason, or a usage object with actual token fields; require at least one token field for `UsageSeen`.

2. **HTTP 400 retry matching is too broad, and 422 is not handled.**
   - `isThinkingFlagRejection` (`client.go:124-132`) matches any HTTP 400 whose body contains the substring `thinking`.
   - Verified: a 400 saying `max_tokens 99999 exceeds the thinking budget of this deployment` walks the full retry ladder (`attempts=3`), wasting two requests and returning the last attempt's error.
   - A server that rejects the thinking fields with HTTP 422 (FastAPI validation style) never triggers the fallback, so every item fails.
   - Suggested fix: require field names plus rejection wording (unsupported/unknown/unexpected) and consider accepting 422 alongside 400.

### 8. Metrics poller keeps stale server rates after `/metrics` fails

**Files:** `internal/ui/poll.go`, `internal/ui/pacman.go`

- Once `SetServerRates` has been called, `serverSet` stays true until the next category.
- On a later HTTP error, missing expected counters or non-finite values, the poller simply `continue`s and never clears `serverSet` or resets the rates (`poll.go:44-77`).
- Verified by probe: after successful scrapes, switching `/metrics` to HTTP 500 for many intervals left `serverSet=true` and the old rates displayed.
- Suggested fix: clear the server-rate override on failure/missing counters so the local estimate resumes.

### 9. Benchmark API and bookkeeping issues

**Files:** `internal/bench/bench.go`, `cmd/qwaly/main.go`

1. **`bench.Run` silently completes with zero rows when `Concurrency <= 0`.**
   - `runCategory` uses `width := r.opts.Concurrency` with no lower-bound clamp (`bench.go:213-231`).
   - Verified: `Run(ctx, {Concurrency: 0}, [one item], nil)` returns `status=completed`, zero rows, `overallPct=0`. The CLI clamps to ≥1, but the exported library call does not.
   - Fix: clamp `width` to at least 1 in `Run`/`runCategory`.

2. **Cancellation still emits progress events for remaining categories.**
   - The category loop breaks only on `fatal != ""`, not on `ctx.Err() != nil` (`bench.go:157-167`).
   - Verified with a cancelled context and two categories: events were `start`, `catstart:qa`, `catend:qa`, `catstart:arith`, `catend:arith` with zero rows.
   - Fix: stop the category loop when the context is cancelled instead of starting empty categories.

3. **`Summarize` long-context key stats include truncated/errored rows.**
   - `KeysFound/KeysTotal/KeysStale` are accumulated for every row (`bench.go:447-452`) while `Pct` uses scored rows only. Truncated long rows do carry graded key counts, so the summary counts them.
   - Fix: accumulate key stats only in the scored branch.

4. **`MeanCompletionTokens` divides by all rows, including errors.**
   - `bench.go:460`, `477-479`: error rows contribute 0 completion tokens but count in `Total`, deflating the mean.
   - Fix: divide by scored (and truncated) rows, or rename the field.

5. **Failed/cancelled records claim categories that never ran.**
   - A run aborted by the fatal streak saves `categories: ["qa","gsm8k"]` with only `qa` rows/summary if it stopped during `qa` (verified live).
   - `FailedIDs` works from rows, so a retest silently skips the unexecuted category.
   - Fix: record only attempted categories, or add a resume-incomplete mode.

6. **`--dump-suite` silently takes precedence over `--dry-run`** (`main.go`); minor, document or reject the combination.

### 10. Other grader edge cases

1. **Follow rules (`internal/graders/follow.go`):**
   - `bullets` accepts `-` and `+` lists and counts a line containing only `*` as a bullet because `\s` matches newline (`follow.go:32-33`, `82-83`); verified:
     - `* one\n* two\n- extra` with N=2 → `true`.
     - `* one\n* two\n+ extra` with N=2 → `true`.
     - `* one\n* two\n*\n` with N=3 → `true`.
   - `paragraphs`: `paraSplitRe` `\r?\n\s*\*{3}\s*\r?\n` lets `\s*` consume newlines, so adjacent `***` separator lines count as one separator; verified `a\n***\n***\nb` with N=2 → `true`.
   - `quoted` accepts `"foo" bar "`; `title` accepts `<<<x>>>` by matching the inner `<<x>>`.
   - Fix: require `"* "` with a literal space/tab, reject `-`/`+` bullet lines, split paragraphs line-by-line on trimmed `***` lines, and tighten quoted/title checks.

2. **Unicode minus and number parsing (`internal/graders/util.go`, `qa.go`, `answerline.go`):**
   - `NumbersIn` and `stepLineRe` only recognise ASCII `-`.
   - Verified: `ScoreQa(["-5123", "-5,123"], "number", "−5123")` → `false` (ASCII `-5123` → `true`). The QA suite contains a negative add/subtract item.
   - `ScoreQa(["0.3"], "number", ".3")` → `false` because `numTokenRe` requires a leading digit.
   - For `arith-155` (step value `-2`), changing `Step` line `-2` to `−2` gives step grade 19/20 instead of 20/20.
   - Fix: normalize Unicode minus signs in both parsers and allow leading-dot decimals.

3. **`ScoreTrack` parses a two-valued slot as one number (`internal/graders/answerline.go`):**
   - `(-?[\d,]+)` is greedy over commas, so `Answer: Ana=5,6, Bo=20` reads `Ana=56`; verified `ok=true` when expected is `56`.
   - Fix: use a single-integer or valid thousands-group pattern instead of arbitrary comma runs.

4. **Empty `accept` could panic in QA/MATH graders (`internal/graders/qa.go`, `score.go`):**
   - `accept[0]` is dereferenced for `date`/`exact` modes and similar paths. Suite items always have at least one accepted answer, so unreachable from the CLI; a `len(accept) == 0` guard is cheap.

5. **Dead `"exact"` QA mode (`internal/graders/qa.go:167-174`, `internal/suite/suite.go:27`):**
   - The branch and its documentation exist, but no generator emits `"exact"`. Delete it or add a test/item for it.

---

## Low / documentation notes

- **README/NOTICE mismatches:**
  - `--long-items` says items 1–5 each use a different depth, but only three depths exist (`spread`, `early`, `middle`) and item 4/5 repeat them (`suite_extra.go:252`, `275`).
  - `--retest` excludes truncated rows, which is not documented.
  - Saved rows do not include reply text for errored rows (`runItem` returns before setting `Reply`), and reasoning-only failures save a placeholder instead of the reasoning text.
  - `ttftMs` is `-1` when nothing streamed and still serialises because `omitempty` does not omit `-1`.
  - `NOTICE.md` says scores are comparable with sparkDash runs, but the deliberate word-mode QA hedge/retraction fix diverges from sparkDash scoring.
- **Metrics poller EMA** starts at 0, so the first server-derived rate reads at half the true value for one interval (cosmetic).
- **`ScoreArith` with an unparseable final answer** produces a detail string with a leading separator, e.g. `" · 0/10 steps"` (cosmetic).
- **Narrow Concurrency/fatal race:** eight errors landing exactly as Ctrl-C arrives could still write a fatal message into a cancelled record (cosmetic; cancellation now avoids counting cancelled requests).

---

## Areas checked clean

- **Suite generation and determinism:** all 1,825 items, counts, unique IDs, dataset sizes (188/300/500), pinned digest, PRNG helpers, `commafy(MinInt64)` and the arith overflow-retry path.
- **Save/load:** unique `BenchID` filenames, unique temp files, atomic rename, round-trip load.
- **CLI/retest:** category/size validation, retest inheritance (including `AllowPromptCache` verified end-to-end), version warning, disjoint-category retest, missing-file handling, API-key help fix, fatal-streak behaviour and exit codes.
- **Client:** CRLF-safe SSE, missing `[DONE]` tolerance, usage-chunk-first ordering, reasoning-only streams, keep-alive drain after `[DONE]`, 400 fallback ladder (apart from the matching issues above).
- **Metrics parser/poller:** label stripping and series summing, NaN/Inf filtering, missing-key fallback (apart from the stale-rate persistence above).
- **UI:** pacman layout, alignment, narrow-width behaviour, colour, mouth alternation and concurrency safety.
- **Templates checked in fake-server runs:** `temperature: 0`, `seed: 1234`, `chat_template_kwargs: {"enable_thinking": <bool>}`, and `prompt_cache_policy: "no_store"` by default.

## Environment note

A stray fake Python server from another session was listening on `127.0.0.1:18731` under `/tmp/opencode/qwaly-bughunt/`; it was left untouched.
