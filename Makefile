.PHONY: build test race vet fmt-check check smoke

WEB_SOURCES := $(shell find web/src -type f) web/index.html web/tsconfig.json web/vite.config.ts web/package.json web/package-lock.json

.PHONY: frontend web-check backend
frontend: web/dist/index.html

web/node_modules/.package-lock.json: web/package-lock.json
	cd web && npm ci --no-audit --no-fund

web/dist/index.html: $(WEB_SOURCES) web/node_modules/.package-lock.json
	cd web && npm run build

build: frontend
	mkdir -p bin
	CGO_ENABLED=0 go build -tags webui -buildvcs=false -trimpath -o bin/zet ./cmd/zet

backend:
	mkdir -p bin
	go build -buildvcs=false -trimpath -o bin/zet ./cmd/zet

web-check: web/node_modules/.package-lock.json
	cd web && npm run check && npm test

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

fmt-check:
	@test -z "$$(gofmt -l cmd internal migrations web/*.go)" || (gofmt -l cmd internal migrations web/*.go; exit 1)

smoke: build
	python3 scripts/smoke-backend.py

check: fmt-check vet test web-check build

.PHONY: smoke-runner
smoke-runner: build
	python3 scripts/smoke-runner.py

.PHONY: smoke-jobs
smoke-jobs: build
	python3 scripts/smoke-jobs.py

.PHONY: smoke-release
smoke-release: build
	python3 scripts/smoke-release.py
