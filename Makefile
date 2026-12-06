.PHONY: all test build run build-all docker clean

BIN_DIR := bin
VERSION ?= $(shell git rev-parse --short=7 HEAD 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

all: build

test:
	go vet ./...
	go test ./...

build:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/motogp-timing ./cmd/motogp-timing

run: build
	$(BIN_DIR)/motogp-timing serve --data ./data

build-all:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 GOOS=linux  GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/motogp-timing-linux-amd64 ./cmd/motogp-timing
	CGO_ENABLED=0 GOOS=linux  GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/motogp-timing-linux-arm64 ./cmd/motogp-timing
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/motogp-timing-darwin-arm64 ./cmd/motogp-timing

docker:
	docker build --build-arg APP_VERSION=$(VERSION) -t motogp-timing:local .

clean:
	rm -rf $(BIN_DIR)
