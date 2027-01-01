ALLOWED_LICENSES := Apache-2.0,MIT,BSD-2-Clause,BSD-3-Clause,MPL-2.0,0BSD,BSD-0-Clause,ISC,CC0-1.0,Unicode-DFS-2016,XZ

.PHONY: build build-go build-web generate test lint check

# The web UI is built first and embedded with the webui tag.
build: build-web build-go

build-go:
	go build -tags webui -o bin/ ./cmd/...

build-web:
	cd web && npm ci && npm run build

generate:
	sqlc generate

test:
	go test -race ./...

lint:
	golangci-lint run ./...
	cd web && npm run lint

check: lint
	go build -o bin/ ./cmd/...
	for b in bin/*; do govulncheck -mode binary $$b; done
	go-licenses check ./cmd/... --ignore github.com/nachrivcost/cloudminati --ignore github.com/deitch/magic --ignore github.com/spdx/tools-golang --ignore github.com/segmentio/asm --allowed_licenses=$(ALLOWED_LICENSES)
	cd web && npm audit --audit-level=high && npm run licenses
