#!/usr/bin/env sh
# SPDX-License-Identifier: AGPL-3.0-only
# Sends sample usage to a local Tokenhaus and prints cost per customer.
# Usage: scripts/demo.sh [base-url] [api-key]
set -eu
URL=${1:-http://localhost:8080}
KEY=${2:-dev-key}
NOW=$(date -u +%Y-%m-%dT%H:%M:%SZ)
FROM=$(date -u -d '-1 hour' +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -v-1H +%Y-%m-%dT%H:%M:%SZ)
TO=$(date -u -d '+1 hour' +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -v+1H +%Y-%m-%dT%H:%M:%SZ)
END_NS=$(date +%s)000000000

post() {
  curl -fsS -X POST "$URL$1" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' -d "$2"
  echo
}

echo "== native JSON usage"
post /api/v1/usage "{\"events\":[
  {\"event_id\":\"demo-1-$END_NS\",\"time\":\"$NOW\",\"provider\":\"openai\",\"model\":\"gpt-4o\",\"customer_id\":\"acme\",\"feature\":\"search\",\"input_tokens\":12000,\"output_tokens\":800},
  {\"event_id\":\"demo-2-$END_NS\",\"time\":\"$NOW\",\"provider\":\"anthropic\",\"model\":\"claude-sonnet-4-20250514\",\"customer_id\":\"globex\",\"feature\":\"chat\",\"input_tokens\":3000,\"output_tokens\":1500}]}"

echo "== OpenTelemetry gen_ai span (OTLP/HTTP JSON)"
post /v1/traces "{\"resourceSpans\":[{\"resource\":{\"attributes\":[{\"key\":\"tokenhaus.feature\",\"value\":{\"stringValue\":\"summarize\"}}]},
  \"scopeSpans\":[{\"spans\":[{\"traceId\":\"demo\",\"spanId\":\"$END_NS\",\"endTimeUnixNano\":\"$END_NS\",\"attributes\":[
    {\"key\":\"gen_ai.provider.name\",\"value\":{\"stringValue\":\"openai\"}},
    {\"key\":\"gen_ai.response.model\",\"value\":{\"stringValue\":\"gpt-4o-mini\"}},
    {\"key\":\"gen_ai.usage.input_tokens\",\"value\":{\"intValue\":\"50000\"}},
    {\"key\":\"gen_ai.usage.output_tokens\",\"value\":{\"intValue\":\"2000\"}},
    {\"key\":\"tokenhaus.customer_id\",\"value\":{\"stringValue\":\"acme\"}}]}]}]}]}"

echo "== cost per customer and feature (micro-USD)"
curl -fsS "$URL/api/v1/costs?from=$FROM&to=$TO&group_by=customer,feature" -H "Authorization: Bearer $KEY"
echo
