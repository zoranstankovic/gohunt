GOBIN := $(shell go env GOPATH)/bin
TEMPL := $(shell command -v templ 2>/dev/null || echo $(GOBIN)/templ)
SQLC := $(shell command -v sqlc 2>/dev/null || echo $(GOBIN)/sqlc)
GOOSE := $(shell command -v goose 2>/dev/null || echo $(GOBIN)/goose)
AIR := $(shell command -v air 2>/dev/null || echo $(GOBIN)/air)

TAILWIND_VERSION := v4.1.4
TAILWIND_BIN := $(CURDIR)/bin/tailwindcss
DATABASE_URL ?= postgres://gohunt:gohunt@localhost:5432/gohunt?sslmode=disable

UNAME_S := $(shell uname -s)
UNAME_M := $(shell uname -m)

ifeq ($(UNAME_S),Darwin)
  ifeq ($(UNAME_M),arm64)
    TAILWIND_ASSET := tailwindcss-macos-arm64
  else
    TAILWIND_ASSET := tailwindcss-macos-x64
  endif
else
  ifeq ($(UNAME_M),aarch64)
    TAILWIND_ASSET := tailwindcss-linux-arm64
  else
    TAILWIND_ASSET := tailwindcss-linux-x64
  endif
endif

.PHONY: dev build generate css migrate-up test test-integration tools

$(TAILWIND_BIN):
	@mkdir -p $(CURDIR)/bin
	curl -fsSL "https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/$(TAILWIND_ASSET)" -o $(TAILWIND_BIN)
	chmod +x $(TAILWIND_BIN)

css: $(TAILWIND_BIN)
	$(TAILWIND_BIN) -i web/static/css/input.css -o web/static/css/output.css --minify

generate:
	$(TEMPL) generate
	$(SQLC) generate

build: generate css
	@mkdir -p $(CURDIR)/bin
	go build -o $(CURDIR)/bin/gohunt ./cmd/gohunt

dev: css
	PATH="$(GOBIN):$(CURDIR)/bin:$(PATH)" DATABASE_URL="$(DATABASE_URL)" $(AIR)

migrate-up:
	$(GOOSE) -dir migrations postgres "$(DATABASE_URL)" up

test:
	go test -v ./...

test-integration:
	go test -v -tags=integration ./...

tools:
	go install github.com/a-h/templ/cmd/templ@v0.3.1118
	go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
	go install github.com/pressly/goose/v3/cmd/goose@v3.30.2
	go install github.com/air-verse/air@latest
