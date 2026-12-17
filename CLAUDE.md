# CLAUDE.md

Guidance for Claude Code (and other AI agents) working in this repository. Read this first, then [docs/CODE_STYLE.md](docs/CODE_STYLE.md) and [CONTRIBUTING.md](CONTRIBUTING.md), which hold the full rules.

## What Tokenhaus is

Open-source AI cost observability for small teams (5 to 100 engineers). One screen that answers: what does each customer, feature and model cost us, and are we paying for idle GPUs?

- A Go service plus a small collector. The collector reads token counts (API gateways, inference servers such as vLLM, OpenTelemetry `gen_ai` spans) and GPU metrics (NVIDIA DCGM). The service applies a price book and GPU $/hour and reports cost per request, customer, feature and model, plus idle GPU cost.
- Non-goal: replacing Datadog, Grafana or Langfuse. We read their data standards (OpenTelemetry) and focus only on cost. Do not add tracing, prompt quality, evals or general APM features.
- MVP is done when 3 of 10 interviewed teams use it weekly on real data. Prefer the simplest thing that gets there.

Design docs (claude.ai artifacts, may need sign-in):
- PRD: https://claude.ai/artifact/J9BUjssSqnqdbdA5ttuHki
- Architecture (HLD, LLD, flows): https://claude.ai/artifact/4hPPZ8sFRqYhfEivGf3squ
- Roadmap: [docs/ROADMAP.md](docs/ROADMAP.md)

## Commands

```bash
make fmt     # gofmt -w .
make lint    # golangci-lint run (config in .golangci.yml)
make test    # go test -race -cover ./...
make check   # gofmt check + lint + test; this is what CI runs
make run     # go run ./cmd/tokenhaus
go test -race -run TestName ./internal/cost/   # a single test
```

Run `make check` (or at least `gofmt -l .`, `go vet ./...` and `make test`) before every commit. CI also runs `go vet`.

## Layout

- Module: `github.com/aixart12/tokenhaus`, Go 1.24.
- `cmd/<binary>/`: `main` packages only. Keep them thin: parse config, wire dependencies, start.
- `internal/`: everything else. Nothing is exported outside the module yet.
- `internal/cost/`: cost engine. Pure functions, no I/O. Keep it that way.
- Planned packages (see the architecture doc): `model`, `ingest/otlp`, `ingest/native`, `normalize`, `pipeline`, `pricebook`, `attribution`, `query`, `alert`, `notify`, `api`, `auth`, `store`, `store/postgres`, `scrape`, `buffer`, `ship`, `config`. Each is either pure domain logic or an adapter behind an interface, so attribution maths can be tested without a database.
- Package names are short single lower-case words (`ingest`, `pricebook`, `store`). No `util` or `common`.

## Non-negotiable rules

**Money**
- Money is integer micro-USD: `int64` (the `cost.MicroUSD` type), 1 USD = 1,000,000. Never store, sum or pass money as `float64`.
- Floats are allowed only for intermediate ratios (GPU busy fraction, token share). Round to micro-USD once, at the end, with `math.Round`.
- Token counts are `int64` and never negative. Reject bad input at the edge with an error.

**Attribution model**
- GPU cost is attributed in 1-minute windows. Per window: customer cost = window cost x busy fraction x customer tokens / total tokens; idle cost = window cost x (1 - busy). Idle is always reported separately (customer `__idle__`), never spread onto customers.
- Allocated cost plus idle cost must equal the GPU bill for every window, to the micro-dollar. Use largest-remainder rounding and keep the per-window reconciliation check.
- The attribution job processes closed windows between the watermark and now minus a lateness allowance, and rewrites a whole window at once so a crash never leaves it half-written.
- API cost = input tokens x input price + output tokens x output price, with prices in micro-USD per million tokens.
- Prices are versioned by `valid_from`. Add a new row for a new price; never edit an old one.

**Storage**
- Postgres with TimescaleDB. Time-series tables (`usage_events`, `gpu_samples`, `gpu_allocations`) are hypertables on their timestamp. Money columns are `bigint` micro-USD with a `_musd` suffix.
- The dashboard and query API read continuous aggregates (rollups), never the raw tables.

**Licence and headers**
- Licence is AGPL-3.0-only. Every Go file starts with `// SPDX-License-Identifier: AGPL-3.0-only`.
- New dependencies must be AGPL-compatible, and the standard library is preferred. Call out any new dependency in the PR description.

**Privacy and security**
- Never log or store prompts, completions, API keys or raw request bodies. Customer IDs are fine; other personal data is not.
- No secrets, tokens or real customer data in code, tests, fixtures or logs.

## Go conventions (summary of docs/CODE_STYLE.md)

- Errors: return, don't panic. Wrap with context, `fmt.Errorf("load price book %q: %w", path, err)`. Use `errors.Is`/`errors.As`. Lower-case messages, no trailing punctuation.
- Anything that does I/O or may block takes `ctx context.Context` first. Every goroutine has an owner and a way to stop.
- Logging: `log/slog` with key/value fields.
- Tests: table-driven with `t.Run`, standard `testing` package only. New behaviour needs a test; a bug fix needs a test that fails before the fix.
- Naming: no stutter (`cost.Calculator`), acronyms keep one case (`GPUID`, `HTTPServer`).
- Fix lint warnings rather than silencing them. A `//nolint` must name the linter and give a reason.
- Every exported identifier has a doc comment starting with its name. Comments explain why.

## Git and pull requests

- Every commit must be signed off for the DCO: `git commit -s`. CI fails any PR with a commit missing `Signed-off-by:`.
- Commit messages and PR titles use Conventional Commits: `feat(cost): add idle GPU report`, `fix(ingest): reject negative token counts`. Imperative mood, subject 72 characters or fewer.
- Branch from `main` with a prefix: `feat/`, `fix/`, `docs/`, `refactor/`, `test/`, `chore/`.
- PRs are squash-merged only, so the PR title becomes the commit on `main`. Keep it in Conventional Commit form.
- One focused change per PR. Fill in `.github/pull_request_template.md`.
- Don't force-push during review unless asked.
