# Code style

These rules keep Tokenhaus easy to read and review. CI enforces the ones a tool can check.

## Formatting and linting

- All Go code is formatted with `gofmt`. Run `make fmt` before committing.
- `golangci-lint` runs with the config in `.golangci.yml`. Fix warnings rather than silencing them. If a `//nolint` is truly needed, name the linter and give a reason: `//nolint:gosec // path is from trusted config`.
- Every Go file starts with the licence header:

  ```go
  // SPDX-License-Identifier: AGPL-3.0-only
  ```

## Layout

- `cmd/<binary>/` holds `main` packages only. Keep them thin: parse config, wire dependencies, start.
- `internal/` holds everything else. Nothing is exported outside the module until we commit to a public API.
- Keep pure logic (cost maths, attribution) free of I/O so it is easy to test.

## Naming

- Package names are short, lower case, single words: `cost`, `ingest`, `pricebook`. No `util` or `common`.
- Avoid stutter: `cost.Calculator`, not `cost.CostCalculator`.
- Acronyms keep one case: `GPUID`, `userID`, `HTTPServer`.
- Receivers are one or two letters and consistent across methods.

## Money and numbers

- Store money as integer micro-USD (`int64`, 1 USD = 1,000,000). Never use `float64` for stored or summed money.
- Floats are fine for intermediate ratios (GPU busy fraction, token share) but round to micro-USD once, at the end.
- Token counts are `int64` and must never be negative. Reject bad input at the edge.

## Errors

- Return errors, do not panic, except for programmer errors at start-up.
- Wrap with context: `fmt.Errorf("load price book %q: %w", path, err)`.
- Use `errors.Is` and `errors.As`, never string matching.
- Error strings are lower case and have no trailing punctuation.

## Context and concurrency

- Any function that does I/O or may block takes `ctx context.Context` as its first argument.
- Every goroutine has a clear owner and a way to stop (context cancel or closed channel).
- Protect shared state with a mutex or own it in one goroutine. Tests run with `-race`.

## Logging and privacy

- Use `log/slog` with structured key/value fields.
- Never log prompts, completions, API keys or raw request bodies. Customer IDs are fine; anything else that identifies a person is not.

## Tests

- Table-driven tests with `t.Run` and descriptive case names.
- Use the standard library `testing` package. Add a dependency for tests only with a good reason.
- New behaviour needs a test. Bug fixes need a test that fails before the fix.

## Dependencies

- Prefer the standard library. Discuss new dependencies in the issue or PR before adding them.
- Dependencies must use a licence compatible with AGPL-3.0.

## Comments and docs

- Every exported identifier has a doc comment that starts with its name.
- Comments explain why, not what.
- Write docs in plain English with short sentences.
