.PHONY: fmt lint test check run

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
	go run ./cmd/tokenhaus
