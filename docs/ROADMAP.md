# Roadmap

Tokenhaus is pre-alpha. This roadmap is a direction, not a promise.

## Milestone 0: foundations

- [x] Repository, licence, contribution guide, CI
- [x] Cost engine: API token cost, GPU cost attribution, idle cost

## Milestone 1: ingest

- [x] OTLP/HTTP JSON receiver for `gen_ai` spans, plus a native JSON endpoint
- [ ] OTLP protobuf and gRPC, and OTLP metrics
- [ ] Collector that scrapes vLLM and NVIDIA DCGM Prometheus endpoints
- [x] Postgres with TimescaleDB storage

## Milestone 2: the one screen

- [x] Price book (starter seed) plus custom GPU $/hour
- [x] 1-minute GPU attribution with idle cost
- [x] Cost per customer, feature and model (API)
- [ ] Idle GPU cost report
- [ ] Embedded web dashboard

## Milestone 3: useful every week

- [ ] Budget alerts (email, Slack)
- [ ] CSV export
- [x] Docker Compose
- [ ] Helm install

The MVP is done when 3 of 10 interviewed teams use it weekly on real data.
