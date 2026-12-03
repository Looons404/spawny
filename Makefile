VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/looons404/spawny/internal/cli.Version=$(VERSION)

.PHONY: build test integration cross clean

build:
	go build -ldflags "$(LDFLAGS)" -o spawny ./cmd/spawny

test:
	go vet ./...
	go test ./...

# Needs a working Podman: builds the base image and one harness.
integration:
	go test -tags integration -run Integration -v ./internal/app

cross:
	GOOS=linux   GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o dist/spawny-linux-amd64 ./cmd/spawny
	GOOS=linux   GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/spawny-linux-arm64 ./cmd/spawny
	GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o dist/spawny-windows-amd64.exe ./cmd/spawny
	GOOS=windows GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/spawny-windows-arm64.exe ./cmd/spawny

clean:
	rm -rf dist spawny spawny.exe
