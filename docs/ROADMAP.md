# Roadmap

Tokenhaus is pre-alpha. This roadmap is a direction, not a promise.

## Milestone 0: foundations

- [x] Repository, licence, contribution guide, CI
- [x] Cost engine: API token cost, GPU cost attribution, idle cost

## Milestone 1: ingest

- [ ] OTLP receiver for OpenTelemetry `gen_ai` spans and metrics
- [ ] Collector that scrapes vLLM and NVIDIA DCGM Prometheus endpoints
- [ ] Postgres with TimescaleDB storage

## Milestone 2: the one screen

- [ ] Price book for common providers, plus custom GPU $/hour
- [ ] Cost per customer, feature and model
- [ ] Idle GPU cost report
- [ ] Embedded web dashboard

## Milestone 3: useful every week

- [ ] Budget alerts (email, Slack)
- [ ] CSV export
- [ ] Docker Compose and Helm install

The MVP is done when 3 of 10 interviewed teams use it weekly on real data.
