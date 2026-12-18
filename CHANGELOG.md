# Changelog

All notable changes to qwaly are documented here.

## Unreleased

### Fixed

- **CLI:** treat SIGINT during `/models` discovery as cancellation (exit 130) instead of reporting an unreachable-endpoint error ([#50](https://github.com/ker2x/qwaly/issues/50)).
- **Client:** parse Prometheus samples with quoted label values containing spaces or escaped characters ([#52](https://github.com/ker2x/qwaly/issues/52)).
- **Bench:** save the effective concurrency after clamping non-positive values, so run metadata matches execution ([#56](https://github.com/ker2x/qwaly/issues/56)).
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
