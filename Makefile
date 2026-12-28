BINARY := bin/voyaged
COVER_PROFILE := coverage.out
FLOOR ?= 81
GO := go
GOLANGCI_LINT := golangci-lint

.PHONY: all build test test-race cover lint fmt vet clean

all: build test test-race lint cover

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
