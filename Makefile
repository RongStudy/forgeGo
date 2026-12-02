GO := go
GO_VERSION := go1.26.11
MIN_GO_VERSION := go1.26.0

.PHONY: check-toolchain check-min-go install-hooks fmt fmt-check lint vet test race test-dev race-dev build build-dev audit-builds coverage integration check

check-toolchain:
	@$(GO) version
	@test "$$($(GO) env GOVERSION)" = "$(GO_VERSION)" || { echo "Go 1.26.11 is required"; exit 1; }

check-min-go: export GOTOOLCHAIN := local
check-min-go:
	@$(GO) version
	@test "$$($(GO) env GOVERSION)" = "$(MIN_GO_VERSION)" || { echo "$(MIN_GO_VERSION) is required on PATH"; exit 1; }
	$(MAKE) vet test test-dev build build-dev

install-hooks:
	git config --local core.hooksPath .githooks

fmt:
	sh scripts/golangci.sh fmt

fmt-check:
	sh scripts/golangci.sh fmt --diff

lint:
	sh scripts/golangci.sh run --build-tags= ./...
	sh scripts/golangci.sh run --build-tags=dev ./...

vet:
	$(GO) vet -tags= ./...
	$(GO) vet -tags=dev ./...

test:
	$(GO) test -tags= ./...

race:
	$(GO) test -race -tags= ./...

test-dev:
	$(GO) test -tags=dev ./...

race-dev:
	$(GO) test -race -tags=dev ./...

build:
	$(GO) build -tags= ./...

build-dev:
	$(GO) build -tags=dev ./...

audit-builds:
	sh scripts/check-builds.sh

coverage:
	sh scripts/check-coverage.sh

integration:
	sh scripts/integration.sh

check: check-toolchain fmt-check lint vet test race test-dev race-dev build build-dev audit-builds
