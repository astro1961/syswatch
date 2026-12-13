.PHONY: build build-linux build-linux-arm64 build-windows test vet clean

BINARY  := syswatch
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo v0.1.0)
LDFLAGS := -s -w -X github.com/astro1961/syswatch/internal/ui.AppVersion=$(VERSION)

build: build-linux build-windows

build-all: build-linux build-linux-arm64 build-windows

build-linux:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="$(LDFLAGS)" -o dist/$(BINARY) ./cmd/syswatch

build-linux-arm64:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="$(LDFLAGS)" -o dist/$(BINARY)-linux-arm64 ./cmd/syswatch

build-windows:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags="$(LDFLAGS)" -o dist/$(BINARY).exe ./cmd/syswatch

test:
	go test -v -race ./...

vet:
	go vet ./...
	GOOS=windows GOARCH=amd64 go vet ./...

clean:
	rm -rf dist
