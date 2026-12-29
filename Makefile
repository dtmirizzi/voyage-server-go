BINARY := bin/voyaged
COVER_PROFILE := coverage.out
FLOOR ?= 86
GO := go
GOLANGCI_LINT := golangci-lint

.PHONY: all build test test-race cover lint fmt vet clean invariants

all: build test test-race lint cover invariants

build:
	@mkdir -p $(dir $(BINARY))
	$(GO) build -o $(BINARY) ./cmd/voyaged

test:
	$(GO) test ./...

test-race:
	$(GO) test -race -count=1 ./...

cover:
	$(GO) test -coverprofile=$(COVER_PROFILE) ./...
	$(GO) tool cover -func=$(COVER_PROFILE)

vet:
	$(GO) vet ./...

lint:
	$(GOLANGCI_LINT) run ./...

fmt:
	$(GO) fmt ./...
	$(GO) mod tidy -diff

clean:
	rm -rf bin $(COVER_PROFILE) coverage.html

cover-floor: ## fail if product coverage drops below the floor (scripts/coverfloor.sh)
	sh scripts/coverfloor.sh $(FLOOR)

invariants: ## run invariant property-based tests
	$(GO) test -v -count=1 -run 'TestMovement|TestPacket|TestExp|TestInventory|TestWZ|TestMonitor|TestStringCodec' ./internal/invariants/

bench: ## run all benchmarks with allocation stats
	$(GO) test -run=^$$ -bench=. -benchmem ./...

badge: ## regenerate the coverage badge JSON (scripts/badge.sh)
	sh scripts/badge.sh
