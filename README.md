# qwaly

## Before anything else

**A massive thank you to MIA's AI Lab** and the **sparkDash** project.

qwaly is a direct Go port of sparkDash's quality benchmark:

- all ten question categories
- their scoring rules and the suite v2 question set come from sparkDash, and the
  benchmark design is heavily inspired by its work
- the questions, grading rules, suite structure and methodology were created by the
  sparkDash authors at MIA's AI Lab

See [NOTICE.md](NOTICE.md). Thank you for making it available.

## What is qwaly

A quality benchmark for OpenAI-compatible LLM inference servers. It sends a fixed set
of questions, grades every answer with deterministic code (no LLM judge), and stores
each run as a JSON file. Written in Go with no third-party dependencies.

The question set reproduces the sparkDash quality suite v2 byte-for-byte. Ten
categories:

| Category | Items | What it tests |
|---|---|---|
| `qa` | 150 | short factual and arithmetic questions with fixed expected answers |
| `reason` | 200 | small logic puzzles with unique answers |
| `arith` | 200 | seeded arithmetic chains, graded step-by-step |
| `track` | 200 | state tracking over a list of token transfers |
| `gsm8k` | 188 | grade-school math word problems (GSM8K-Platinum) |
| `mmlupro` | 300 | multiple-choice exam questions (MMLU-Pro) |
| `math500` | 500 | competition maths with LaTeX answers (MATH-500) |
| `follow` | 40 | instruction following (length, layout, wording, ending rules) |
| `long` | 3 per size | needle recall in a long filler document (8k–256k tokens) |
| `tokenizer` | 44 | letter reversal, letter counting, binary conversion |

Third-party datasets, provenance and licences are listed in `NOTICE.md`. Original
qwaly source code and content original to qwaly are licensed under **MIT + NO CLAUDE
License (MITNC-1.0)** (`LICENSE`); third-party and sparkDash-derived material remains
under its existing licenses.

## Build

Requires Go 1.24 or newer.

```
go build -o qwaly ./cmd/qwaly
go test ./...
```

## Usage

```
qwaly --url http://127.0.0.1:8731/v1 [--model <model-id>] [flags]
```

If `--model` is omitted, the first model returned by `GET /models` is used. The URL
defaults to a local server on port 8731. Positional arguments are rejected; pass all
options as flags.

Flags:

- `--categories a,b` or `--categories all` — comma-separated category ids (default: all)
- `--concurrency N` — parallel requests per category (default 4; no upper cap;
  long-context items always run one at a time)
- `--long-sizes 32768` — comma-separated sizes for long items: 8192, 16384, 32768,
  65536, 131072, 262144
- `--long-items N` — items per long size, 1–5 (default 3; needles are placed at one of
  three depths — `spread`, `early`, `middle` — cycling in order, so items 4 and 5
  reuse the first two depths)
- `--out DIR` — directory for run JSON files (default `./runs`)
- `--api-key K` — bearer token if the endpoint requires one (or set `QWALY_API_KEY`;
  the flag wins)
- `--allow-prompt-cache` — let the server store prompts in its prompt cache. By default
  every request sends `prompt_cache_policy: "no_store"` so repeated runs stay cold and
  reproduce the same output
- `--plain` — one line per item instead of the live pacman progress bar (automatic when
  stderr is not a terminal)
- `--dry-run` — print the suite composition without sending anything
- `--dump-suite FILE` — write the generated questions as JSON

Example:

```
./qwaly --categories qa,gsm8k --concurrency 16
```

**Note:** a full benchmark (all categories) consumes more than 2M tokens.

## Output

While running, a live progress line is drawn on stderr: a pacman crossing the bar as
items finish, with `ok` / `fail` / `err` counts, prompt-processing (`pp/s`) and
token-generation (`tg/s`) rates, and an ETA for the current category. The rates come
from the server's `/metrics` endpoint when it is available (polled every 5 seconds,
held while the server is busy generating but processing no prompts, and dropped in
favor of the items finished so far after ~15 s of total inactivity). In the final
table, `pp/s` is the mean per-request prompt rate (prompt tokens over time to first
token), saved as `avgPpTps` alongside the wall-clock aggregate `aggPpTps`; `tg/s` is
the aggregate generation rate over the category's wall-clock time.

At the end a per-category table is printed and the full run is written to
`--out` as JSON: configuration, summary, and one row per item (pass/fail, detail,
token counts, timing, reply hash, and the reply text for failed items). Two caveats
on stored text: an errored row may carry no reply text when nothing streamed before
the failure, and a reasoning-only failure stores the placeholder
`"(no visible answer — reasoning only)"` rather than the reasoning itself. The
time-to-first-token field `ttftMs` appears on a row only when content actually
streamed. Run records
include a `warning` when reasoning was observed despite a thinking-off request;
the terminal summary prints one run-level warning. The overall percentage is the
mean of all attempted category percentages. Every attempted item counts in its
category's denominator; errors and truncations count as failed tests, including
streams that end without a `finish_reason`. The JSON `coveragePct` field separately
reports the percentage of complete, non-error responses. Suite validation rejects
track items whose `People` and `Track` lengths differ before any requests are sent.

Requests use `temperature: 0`, `top_p: 1`, `seed: 1234`, streaming with usage counts,
and a per-item timeout of 120 s plus 150 ms per allowed output token. Each item's
thinking mode is part of the question set and is sent as
`chat_template_kwargs: {"enable_thinking": <bool>}`; if a server rejects that field
with HTTP 400 the client retries with alternative payload shapes.

## Layout

- `cmd/qwaly` — CLI entry point
- `internal/client` — streaming chat client, `/models` probe, `/metrics` reader
- `internal/suite` — deterministic question generators and embedded datasets
- `internal/graders` — per-category answer checkers
- `internal/bench` — run orchestration, row assembly, summary, JSON persistence
- `internal/ui` — pacman progress bar and terminal helpers
- `internal/suite/data` — third-party dataset JSON files (see `NOTICE.md`)
