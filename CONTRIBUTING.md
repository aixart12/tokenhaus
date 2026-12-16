# Contributing to Tokenhaus

Thanks for helping. This guide covers setup, code style, and how to raise a pull request.

## Ground rules

- Be kind. All participation is covered by our [Code of Conduct](CODE_OF_CONDUCT.md).
- For anything bigger than a small fix, open an issue first so we can agree on the approach before you write code.
- Keep each pull request focused on one change.

## Development setup

1. Install Go 1.24 or newer, Docker, `make`, and [golangci-lint](https://golangci-lint.run/).
2. Fork the repo on GitHub, then clone your fork:

   ```bash
   git clone https://github.com/<your-username>/tokenhaus.git
   cd tokenhaus
   git remote add upstream https://github.com/aixart12/tokenhaus.git
   ```

3. Check that everything works:

   ```bash
   make check
   ```

## Make targets

| Command | What it does |
| --- | --- |
| `make fmt` | Format code with gofmt |
| `make lint` | Run golangci-lint |
| `make test` | Run tests with the race detector |
| `make check` | fmt check, lint and test (what CI runs) |
| `make run` | Run the binary locally |

## How to raise a pull request

1. Sync with upstream and create a branch from `main`:

   ```bash
   git fetch upstream
   git switch -c feat/short-description upstream/main
   ```

   Branch prefixes: `feat/`, `fix/`, `docs/`, `refactor/`, `test/`, `chore/`.

2. Make your change. Add or update tests. Update docs if behaviour changes.
3. Run `make check` and make sure it passes.
4. Commit using [Conventional Commits](https://www.conventionalcommits.org/):

   ```text
   feat(cost): add idle GPU cost calculation
   fix(ingest): reject negative token counts
   docs: clarify price book format
   ```

   Rules: imperative mood, subject line 72 characters or fewer, explain the why in the body when it is not obvious.

5. Sign off every commit (Developer Certificate of Origin): `git commit -s`. This adds a `Signed-off-by` line saying you have the right to submit the work under the project license, AGPL-3.0-only.
6. Push to your fork and open a pull request against `main`:

   ```bash
   git push -u origin feat/short-description
   ```

7. Fill in the pull request template. Link the issue with `Closes #123`.
8. CI must be green. A maintainer will review, usually within a few days. Respond to comments by pushing new commits to the same branch (do not force-push during review unless asked).
9. Once approved, a maintainer squash-merges. The pull request title becomes the commit message, so keep it in Conventional Commit format.

## Pull request checklist

- [ ] Tests added or updated
- [ ] `make check` passes locally
- [ ] Docs updated if needed
- [ ] Commits are signed off
- [ ] No secrets, tokens or customer data in code, tests or logs

## Reporting bugs and requesting features

Use the issue templates. For security problems, do not open a public issue. See [SECURITY.md](SECURITY.md).

## Code style

See [docs/CODE_STYLE.md](docs/CODE_STYLE.md).
