.PHONY: build build-go build-web install link uninstall test clean

BINARY      := bin/disklens
INSTALL_DIR ?= $(HOME)/.local/bin
VERSION     ?= $(shell git describe --tags --match "v*" 2>/dev/null || echo dev)
COMMIT      ?= $(shell rev=$$(git rev-parse --short HEAD 2>/dev/null); if [ -n "$$rev" ]; then git diff --quiet HEAD 2>/dev/null || rev="$$rev-dirty"; echo "$$rev"; else echo none; fi)
BUILD_DATE  ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
LDFLAGS     := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(BUILD_DATE)

build-go:
	@mkdir -p bin
	CGO_ENABLED=1 go build -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/disklens

build-web:
	cd web && pnpm install --frozen-lockfile && pnpm run build
	rm -rf internal/server/dist/*
	cp -R web/dist/* internal/server/dist/

build: build-web build-go

install: build
	@mkdir -p "$(INSTALL_DIR)"
	install -m 0755 $(BINARY) "$(INSTALL_DIR)/disklens"

link: build
	@mkdir -p "$(INSTALL_DIR)"
	ln -sf "$(CURDIR)/$(BINARY)" "$(INSTALL_DIR)/disklens"

uninstall:
	rm -f "$(INSTALL_DIR)/disklens"

test:
	CGO_ENABLED=1 go test -v ./...

clean:
	rm -rf bin/ dist/
