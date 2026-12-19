.PHONY: fmt lint test test-e2e check run up down

fmt:
	gofmt -w .

lint:
	golangci-lint run

test:
	go test -race -cover ./...

check:
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed: run make fmt"; gofmt -l .; exit 1)
	$(MAKE) lint
	$(MAKE) test

run:
	TOKENHAUS_DATABASE_URL="$${TOKENHAUS_DATABASE_URL:-$(DEV_DB)}" go run ./cmd/tokenhaus

# Local database from docker-compose.yml.
DEV_DB ?= postgres://tokenhaus:tokenhaus@localhost:5432/tokenhaus?sslmode=disable
# End-to-end test database. The test drops and recreates its public schema,
# so never point it at real data. docker-compose.yml creates it.
TEST_DB ?= postgres://tokenhaus:tokenhaus@localhost:5432/tokenhaus_test?sslmode=disable
test-e2e:
	TOKENHAUS_TEST_DATABASE_URL="$(TEST_DB)" go test -race -count=1 ./internal/e2e/...

up:
	docker compose up --build -d

down:
	docker compose down
