GO := go
GO_VERSION := go1.26.11

.PHONY: check-toolchain fmt fmt-check vet test race test-dev race-dev build build-dev audit-builds coverage integration check

check-toolchain:
	@$(GO) version
	@test "$$($(GO) env GOVERSION)" = "$(GO_VERSION)" || { echo "Go 1.26.11 is required"; exit 1; }

fmt:
	gofmt -w .

fmt-check:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }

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

check: check-toolchain fmt-check vet test race test-dev race-dev build build-dev audit-builds
