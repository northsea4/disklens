.PHONY: build build-go build-web test clean

BINARY := bin/disklens

build-go:
	@mkdir -p bin
	CGO_ENABLED=1 go build -ldflags="-s -w" -o $(BINARY) ./cmd/disklens

build-web:
	cd web && pnpm install --frozen-lockfile && pnpm run build
	rm -rf internal/server/dist/*
	cp -R web/dist/* internal/server/dist/

build: build-web build-go

test:
	CGO_ENABLED=1 go test -v ./...

clean:
	rm -rf bin/
