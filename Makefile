VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/BreaktroughF1/lineward/internal/cli.Version=$(VERSION)

.PHONY: build test race lint cover clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o lineward ./cmd/lineward

test:
	go test ./...

race:
	go test -race ./...

lint:
	golangci-lint run ./...



cover:
	go test -coverpkg=./internal/... -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

clean:
	rm -rf lineward dist coverage.out
