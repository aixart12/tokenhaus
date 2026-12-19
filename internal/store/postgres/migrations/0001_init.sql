-- SPDX-License-Identifier: AGPL-3.0-only
-- First schema: raw usage and GPU samples (immutable hypertables), versioned
-- prices, and per-window GPU allocations (rewritten per window).
-- Every table carries workspace_id so a hosted multi-tenant version can use
-- the same schema; the single-tenant server uses the default workspace.

CREATE EXTENSION IF NOT EXISTS timescaledb;

CREATE TABLE usage_events (
  workspace_id  uuid        NOT NULL DEFAULT '00000000-0000-0000-0000-000000000001',
  event_id      text        NOT NULL,
  ts            timestamptz NOT NULL,
  provider      text        NOT NULL,
  model         text        NOT NULL,
  deployment    text,                    -- self-hosted only
  customer_id   text        NOT NULL DEFAULT 'unknown',
  feature       text        NOT NULL DEFAULT 'unknown',
  input_tokens  bigint      NOT NULL CHECK (input_tokens >= 0),
  output_tokens bigint      NOT NULL CHECK (output_tokens >= 0),
  cached_tokens bigint      NOT NULL DEFAULT 0 CHECK (cached_tokens >= 0),
  duration_ms   bigint,
  api_cost_musd bigint,                  -- NULL: self-hosted, or no price matched
  price_id      bigint,                  -- which token_prices row was applied
  PRIMARY KEY (workspace_id, event_id, ts)
);
SELECT create_hypertable('usage_events', 'ts', chunk_time_interval => interval '1 day');
CREATE INDEX usage_events_deployment_ts ON usage_events (deployment, ts) WHERE deployment IS NOT NULL;

CREATE TABLE gpu_samples (
  workspace_id uuid        NOT NULL DEFAULT '00000000-0000-0000-0000-000000000001',
  ts           timestamptz NOT NULL,
  node         text        NOT NULL DEFAULT '',
  gpu_uuid     text        NOT NULL,
  deployment   text,
  busy         real        NOT NULL CHECK (busy BETWEEN 0 AND 1)
);
SELECT create_hypertable('gpu_samples', 'ts', chunk_time_interval => interval '1 day');

-- A price change adds a row; rows are never edited.
CREATE TABLE token_prices (
  id              bigserial   PRIMARY KEY,
  provider        text        NOT NULL,
  model           text        NOT NULL,
  input_per_mtok  bigint      NOT NULL CHECK (input_per_mtok >= 0),  -- micro-USD per million tokens
  output_per_mtok bigint      NOT NULL CHECK (output_per_mtok >= 0),
  cached_per_mtok bigint      CHECK (cached_per_mtok >= 0),
  valid_from      timestamptz NOT NULL,
  source          text        NOT NULL,                             -- 'seed' or 'override'
  UNIQUE (provider, model, valid_from, source)
);

CREATE TABLE gpu_rates (
  id            bigserial   PRIMARY KEY,
  workspace_id  uuid        NOT NULL DEFAULT '00000000-0000-0000-0000-000000000001',
  match_gpu     text        NOT NULL,      -- GPU UUID, node name or '*'
  per_hour_musd bigint      NOT NULL CHECK (per_hour_musd >= 0),
  valid_from    timestamptz NOT NULL
);

-- One row per window x GPU x customer x feature x model.
CREATE TABLE gpu_allocations (
  workspace_id uuid        NOT NULL DEFAULT '00000000-0000-0000-0000-000000000001',
  window_start timestamptz NOT NULL,
  gpu_uuid     text        NOT NULL,
  customer_id  text        NOT NULL,       -- '__idle__' or '__unattributed__' for unowned cost
  feature      text        NOT NULL,
  model        text        NOT NULL,
  cost_musd    bigint      NOT NULL CHECK (cost_musd >= 0),
  weight       bigint      NOT NULL
);
SELECT create_hypertable('gpu_allocations', 'window_start');

CREATE TABLE attribution_state (
  workspace_id uuid        PRIMARY KEY DEFAULT '00000000-0000-0000-0000-000000000001',
  watermark    timestamptz NOT NULL        -- every window before this is final
);
