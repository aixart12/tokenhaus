# Tokenhaus

Open-source AI cost observability. See what every customer, feature and model really costs you, across API tokens and your own GPUs.

> Status: early development (pre-alpha). The API and data model will change.

## Why

Teams shipping AI features can see their total LLM bill, but not which customer or feature is eating the margin. If you also run your own GPUs, the picture gets worse: token metrics and GPU metrics live in different tools and nobody joins them.

Tokenhaus joins them. It ingests token usage and GPU metrics, applies a price book and your GPU hourly cost, and reports cost per customer, feature and model, including idle GPU cost.

## How cost is calculated

- API cost = input_tokens / 1e6 x price_in + output_tokens / 1e6 x price_out
- Self-hosted GPU cost for a customer in a time window = gpu_cost(window) x busy(window) x customer_tokens / total_tokens
- Idle cost = gpu_cost(window) x (1 - busy(window)), reported separately

## Features (MVP target)

- OTLP ingest using the OpenTelemetry `gen_ai` conventions
- Collector agent that scrapes vLLM and NVIDIA DCGM Prometheus metrics
- Price book for common model providers, plus custom GPU $/hour
- Cost per customer, feature and model
- Idle GPU cost report and budget alerts
- Single Go binary with an embedded dashboard, backed by Postgres with TimescaleDB

See the roadmap in [docs/ROADMAP.md](docs/ROADMAP.md).

## Quick start

Requirements: Go 1.24 or newer, Docker.

```bash
git clone https://github.com/aixart12/tokenhaus.git
cd tokenhaus
make test
make run
```

## Repository layout

```text
cmd/tokenhaus/     main binary entry point
internal/cost/     cost engine (pure functions, no I/O)
docs/              design notes and style guide
.github/           CI, issue and PR templates
```

## Contributing

We welcome issues and pull requests. Please read [CONTRIBUTING.md](CONTRIBUTING.md) and [docs/CODE_STYLE.md](docs/CODE_STYLE.md) first. Good first issues are labelled `good first issue`.

## Security

Please report vulnerabilities privately. See [SECURITY.md](SECURITY.md).

## License

Tokenhaus is licensed under the GNU Affero General Public License v3.0 only (AGPL-3.0-only). See [LICENSE](LICENSE).

In short: you can use, modify and self-host Tokenhaus freely. If you run a modified version as a network service, you must offer the source of your modified version to its users.
