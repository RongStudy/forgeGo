GO := go
AIR := github.com/air-verse/air@v1.67.4
COMPILEDAEMON := github.com/githubnemo/CompileDaemon@v1.4.0

.PHONY: dev dev-air run build test test-dev

dev:
	mkdir -p tmp
	FORGE_ENV=development GIN_MODE=debug $(GO) run $(COMPILEDAEMON) \
		-build='go build -tags=dev -o ./tmp/server ./cmd/server' -command=./tmp/server \
		-command-stop=false -graceful-kill -graceful-timeout=16 -pattern='.+\.go$$' \
		-exclude='*_test.go' -exclude-dir=.git -exclude-dir=tmp -exclude-dir=bin \
		-exclude-dir=vendor -exclude-dir=logs -exclude-dir=coverage -exclude-dir=node_modules

dev-air:
	FORGE_ENV=development GIN_MODE=debug $(GO) run $(AIR) -c .air.toml

run:
	FORGE_ENV=production GIN_MODE=release $(GO) run -tags= ./cmd/server

build:
	$(GO) build -tags= -trimpath -o ./bin/server ./cmd/server

test:
	$(GO) test -tags= ./...

test-dev:
	$(GO) test -tags=dev ./...
