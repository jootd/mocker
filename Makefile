version := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# Data made while developing stays in this folder.
export MOCKER_DATA ?= ./data

.PHONY: build run dev ui test dist licenses

build: ui
	CGO_ENABLED=0 go build -ldflags "-X main.version=$(version)" -o mocker .

run: build
	./mocker

# The UI reloads on change at http://localhost:5173/_mocker/. Login is off.
dev: ui/node_modules
	trap 'kill 0' EXIT; ADDR=127.0.0.1:8090 go run . --no-login & cd ui && npm run dev

ui: ui/node_modules
	cd ui && npm run build

ui/node_modules: ui/package-lock.json
	cd ui && npm ci
	touch $@

test:
	go vet ./...
	go test -race ./...

# Release archives for every system, in ./dist.
dist: ui
	./scripts/dist.sh $(version)

# Run this after changing dependencies.
licenses: ui/node_modules
	node scripts/licenses.mjs > THIRD_PARTY_LICENSES
