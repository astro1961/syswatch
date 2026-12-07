.PHONY: build build-linux build-windows test vet clean

BINARY := syswatch

build: build-linux build-windows

build-linux:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o dist/$(BINARY) ./cmd/syswatch

build-windows:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o dist/$(BINARY).exe ./cmd/syswatch

test:
	go test -v -race ./...

vet:
	go vet ./...
	GOOS=windows GOARCH=amd64 go vet ./...

clean:
	rm -rf dist
