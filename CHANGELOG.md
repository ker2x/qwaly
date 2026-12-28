# Changelog

All notable changes to qwaly are documented here.

## Unreleased

### Fixed

- **Graders:** long-context scoring with a single fact no longer fails every item; the other-names segment filter is skipped when there are no other names instead of compiling to an empty alternation that matched everywhere ([#46](https://github.com/ker2x/qwaly/issues/46)).

- **Bench:** a row no longer serializes `ttftMs: -1` when nothing streamed; the field is omitted instead ([#26](https://github.com/ker2x/qwaly/issues/26)).
- **Docs:** corrected the `--long-items` depth wording (three depths cycle, items 4–5 reuse them), documented that errored rows may carry no reply text, that reasoning-only failures store a placeholder, and that `ttftMs` appears only for streamed content; the NOTICE now states scores are broadly — not exactly — comparable with sparkDash, since qwaly's graders diverge on purpose ([#26](https://github.com/ker2x/qwaly/issues/26)).
- **UI:** the live `pp/s` and `tg/s` rates no longer decay to `0` while the server is only generating: idle `/metrics` intervals hold the last rate for ~15 s and then fall back to the local estimate instead of blending zero into the average ([#60](https://github.com/ker2x/qwaly/issues/60)).
- **Bench:** the summary `pp/s` (`avgPpTps`) is now the mean per-request prompt rate estimated from `promptTokens / TTFT` (a lower bound under concurrency > 1) instead of prompt tokens over category wall-clock time, which fell as replies got longer; the old aggregate is preserved as `aggPpTps` ([#60](https://github.com/ker2x/qwaly/issues/60)).

- **CLI:** treat SIGINT during `/models` discovery as cancellation (exit 130) instead of reporting an unreachable-endpoint error ([#50](https://github.com/ker2x/qwaly/issues/50)).
- **Client:** parse Prometheus samples with quoted label values containing spaces or escaped characters ([#52](https://github.com/ker2x/qwaly/issues/52)).
- **Bench:** save the effective concurrency after clamping non-positive values, so run metadata matches execution ([#56](https://github.com/ker2x/qwaly/issues/56)).
- **Bench:** include zero-scored categories as `0%` in the overall mean ([#48](https://github.com/ker2x/qwaly/issues/48)).
- **Bench:** count errors and truncations as failed tests in category and overall percentages, and bump the scoring version to 2 ([#42](https://github.com/ker2x/qwaly/issues/42), [#57](https://github.com/ker2x/qwaly/issues/57)).
- **Client:** flag streams ending without `finish_reason` instead of grading incomplete replies ([#42](https://github.com/ker2x/qwaly/issues/42)).
- **CLI:** reject unexpected positional arguments instead of ignoring them and later flags ([#33](https://github.com/ker2x/qwaly/issues/33)).
- **Client/Bench:** detect reasoning despite thinking-off requests and add a run-level warning to run summaries ([#57](https://github.com/ker2x/qwaly/issues/57)).
- **Suite/Bench:** reject mismatched `People`/`Track` lengths with a clear error before requests; `ScoreTrack` no longer panics ([#55](https://github.com/ker2x/qwaly/issues/55)).
- **Graders:** MMLU label letters accept any case (`Answer: b` commits to B) and the "Answer is" phrasing commits on the label path, removing the earlier asymmetry where `Answer: b` was rejected while `answer is b` passed via the fallback; bump the scoring version to 3 ([#39](https://github.com/ker2x/qwaly/issues/39)).
- **Graders:** compare QA list integers without int64 overflow aliasing ([#54](https://github.com/ker2x/qwaly/issues/54)).
- **Bench:** stop the category loop on cancellation ([#16](https://github.com/ker2x/qwaly/issues/16), [`4080967`](https://github.com/ker2x/qwaly/commit/4080967)).
- **Bench:** avoid a leading separator in empty grade details ([#28](https://github.com/ker2x/qwaly/issues/28), [`373ba43`](https://github.com/ker2x/qwaly/commit/373ba43)).
- **UI:** clear stale server rates when `/metrics` fails ([#14](https://github.com/ker2x/qwaly/issues/14), [`b0a61c2`](https://github.com/ker2x/qwaly/commit/b0a61c2)).
- **UI:** seed the metrics rate EMA from the first sample ([#27](https://github.com/ker2x/qwaly/issues/27), [`9b46aea`](https://github.com/ker2x/qwaly/commit/9b46aea)).
- **Graders:** guard empty accepted-answer lists and nil expected values ([#24](https://github.com/ker2x/qwaly/issues/24), [`abc6c3f`](https://github.com/ker2x/qwaly/commit/abc6c3f)).
- **Bench:** drop fatal-streak errors when a run is cancelled ([#29](https://github.com/ker2x/qwaly/issues/29), [`5280e3f`](https://github.com/ker2x/qwaly/commit/5280e3f)).
- **Client:** tighten thinking-flag rejection detection and handle HTTP 422 ([#13](https://github.com/ker2x/qwaly/issues/13), [`9663554`](https://github.com/ker2x/qwaly/commit/9663554)).
- **Client:** ignore metadata-only SSE chunks and empty usage objects ([#12](https://github.com/ker2x/qwaly/issues/12), [`51dd4de`](https://github.com/ker2x/qwaly/commit/51dd4de)).
- **Bench:** clamp non-positive `Concurrency` to 1 inside `bench.Run`/`runCategory`, matching the CLI clamp ([#15](https://github.com/ker2x/qwaly/issues/15), [`5ccbe8f`](https://github.com/ker2x/qwaly/commit/5ccbe8f)).
- **Client/CLI:** report real `/models` probe failures instead of swallowing them, distinguishing unreachable hosts, HTTP errors, and invalid response bodies ([#30](https://github.com/ker2x/qwaly/issues/30), [`8c45178`](https://github.com/ker2x/qwaly/commit/8c45178)).
- **CLI:** reject combining `--dry-run` and `--dump-suite` with exit code 2 instead of silently ignoring `--dry-run` ([#20](https://github.com/ker2x/qwaly/issues/20), [`8edfc15`](https://github.com/ker2x/qwaly/commit/8edfc15)).
- **Bench:** remove the unused `meanCompletionTokens` summary field and its calculation ([#18](https://github.com/ker2x/qwaly/issues/18), [`cf46896`](https://github.com/ker2x/qwaly/commit/cf46896)).
- **Bench:** record only categories that actually ran in saved run metadata, and document that `--retest` only retries failed/errored rows ([#19](https://github.com/ker2x/qwaly/issues/19), [`5a9f7e2`](https://github.com/ker2x/qwaly/commit/5a9f7e2)).
- **Bench:** count long-context key statistics (`keysFound`, `keysTotal`, `keysStale`) from scored rows only, excluding truncated and errored rows ([#17](https://github.com/ker2x/qwaly/issues/17), [`63ab0e8`](https://github.com/ker2x/qwaly/commit/63ab0e8)).

### Added

- `test.sh` to run `go test ./...`, `go test -race ./...`, and `go vet ./...` ([`660b818`](https://github.com/ker2x/qwaly/commit/660b818)).

### Removed

- Removed the `--retest` workflow, including saved-run filtering and retest-specific configuration inheritance.
- Dead `"exact"` QA grader mode and the unused `LastInteger` helper ([#25](https://github.com/ker2x/qwaly/issues/25), [`ebcbdb9`](https://github.com/ker2x/qwaly/commit/ebcbdb9)).
