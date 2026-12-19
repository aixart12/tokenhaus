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

Requirements: Docker. For development, also Go 1.24 or newer.

```bash
git clone https://github.com/aixart12/tokenhaus.git
cd tokenhaus
docker compose up --build -d   # Tokenhaus on :8080, Postgres + TimescaleDB on :5432
scripts/demo.sh                # sends sample usage, prints cost per customer and feature
```

The compose file sets the API key to `dev-key`. Send it as `Authorization: Bearer dev-key`. Change it before you expose the server.

## Sending usage

**OpenTelemetry.** Point an OTLP/HTTP exporter at `http://localhost:8080` with protocol `http/json` (protobuf and gRPC are planned). Tokenhaus reads `gen_ai` spans: `gen_ai.provider.name`, `gen_ai.response.model` (or `gen_ai.request.model`), `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens` and `gen_ai.usage.cache_read.input_tokens`. Add two attributes of your own to say who and what the call was for:

- `tokenhaus.customer_id`, for example your tenant ID
- `tokenhaus.feature`, for example `search` or `chat`

Set `tokenhaus.deployment` on spans served by your own GPUs. Spans without token counts are ignored, and prompt and completion text is never stored.

**Plain JSON.** `POST /api/v1/usage` with up to 5,000 events:

```json
{"events": [{"event_id": "req-123", "time": "2026-12-19T10:00:00Z", "provider": "openai",
  "model": "gpt-4o", "customer_id": "acme", "feature": "search",
  "input_tokens": 1200, "output_tokens": 300, "cached_tokens": 0}]}
```

`event_id` makes retries safe: the same event is stored once. A missing customer or feature is stored as `unknown`.

**Self-hosted GPUs.** Set a GPU hourly rate, then send GPU busy samples (the collector will do this for you later):

```bash
curl -X POST localhost:8080/api/v1/gpu-rates -H 'Authorization: Bearer dev-key' -H 'Content-Type: application/json' \
  -d '{"match_gpu": "*", "per_hour_musd": 2000000, "valid_from": "2026-01-01T00:00:00Z"}'
curl -X POST localhost:8080/api/v1/gpu-samples -H 'Authorization: Bearer dev-key' -H 'Content-Type: application/json' \
  -d '{"samples": [{"time": "2026-12-19T10:00:15Z", "gpu_uuid": "GPU-1", "node": "gpu-a", "deployment": "llama-70b", "busy": 0.62}]}'
```

`match_gpu` is a GPU UUID, a node name, or `*`. Once a minute, a job splits each GPU-minute into busy cost, shared out by the tokens each customer, feature and model used on that deployment, and idle cost, reported as customer `__idle__`. Busy time with no matching requests is reported as `__unattributed__`.

## Reading costs

```bash
curl 'localhost:8080/api/v1/costs?from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z&group_by=customer,feature' \
  -H 'Authorization: Bearer dev-key'
```

`group_by` takes any of `customer`, `feature`, `model` and `provider`. Each row has `api_cost_musd`, `gpu_cost_musd`, `total_cost_musd`, token counts, `requests`, and `unknown_cost_requests`: requests for a model with no price. Those show as unknown, never as zero. Add the price with `POST /api/v1/prices` and new requests are priced from then on.

All money is integer micro-USD: 1,000,000 = $1.

## Configuration

| Variable | Default | Meaning |
| --- | --- | --- |
| `TOKENHAUS_DATABASE_URL` | required | Postgres URL. The database needs the TimescaleDB extension. |
| `TOKENHAUS_LISTEN` | `:8080` | HTTP listen address |
| `TOKENHAUS_API_KEY` | none | If set, every API call needs `Authorization: Bearer <key>` |
| `TOKENHAUS_ATTRIBUTION_INTERVAL` | `1m` | How often the GPU attribution job runs |
| `TOKENHAUS_ATTRIBUTION_LATENESS` | `3m` | How long to wait after a minute ends before attributing it |

## Development

```bash
make check      # gofmt, lint, unit tests
make up         # docker compose up
make test-e2e   # end-to-end test against the compose database (tokenhaus_test)
make run        # run the server from source against the compose database
```

## Repository layout

```text
cmd/tokenhaus/           server entry point
internal/model/          domain types
internal/cost/           cost maths (pure functions, no I/O)
internal/normalize/      validation and attribute allowlist
internal/pricebook/      versioned token prices and GPU rates, plus the seed price file
internal/ingest/         OTLP/JSON and native JSON decoding, pricing at ingest
internal/attribution/    1-minute GPU cost attribution
internal/query/          cost query validation
internal/store/postgres/ Postgres + TimescaleDB storage and migrations
internal/api/            HTTP API
internal/e2e/            end-to-end test against a real database
docs/                    design notes and style guide
```

## Contributing

We welcome issues and pull requests. Please read [CONTRIBUTING.md](CONTRIBUTING.md) and [docs/CODE_STYLE.md](docs/CODE_STYLE.md) first. Good first issues are labelled `good first issue`.

## Security

Please report vulnerabilities privately. See [SECURITY.md](SECURITY.md).

## License

Tokenhaus is licensed under the GNU Affero General Public License v3.0 only (AGPL-3.0-only). See [LICENSE](LICENSE).

In short: you can use, modify and self-host Tokenhaus freely. If you run a modified version as a network service, you must offer the source of your modified version to its users.
