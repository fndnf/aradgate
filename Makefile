.PHONY: help test build-server build-cli build-web smoke-m1 smoke-m2 smoke-m3 check-sanitize docker-build

help:
	@echo "AradGate Development Targets:"
	@echo "  make test            - Run Go unit tests"
	@echo "  make build-server    - Build aradgate-server binary"
	@echo "  make build-cli       - Build aradgate CLI binary"
	@echo "  make build-web       - Build React Web UI and copy to server/webdist"
	@echo "  make smoke-m1        - Run M1 end-to-end smoke verification"
	@echo "  make smoke-m2        - Run M2 GM & CLI end-to-end smoke verification"
	@echo "  make smoke-m3        - Run M3 Bot & Hot-Update smoke verification"
	@echo "  make check-sanitize  - Verify no sensitive local files/secrets are tracked by git"
	@echo "  make docker-build    - Build full multi-stage AradGate Docker image"

smoke-m1: build-server
	python3 scripts/smoke_m1.py ./bin/aradgate-server

smoke-m2: build-server build-cli
	python3 scripts/smoke_m2.py ./bin/aradgate-server ./bin/aradgate

smoke-m3: build-server
	python3 scripts/smoke_m3.py ./bin/aradgate-server

test:
	cd server && go test -v ./...

build-server:
	cd server && go build -o ../bin/aradgate-server ./cmd/aradgate-server

build-cli:
	cd server && go build -o ../bin/aradgate ./cmd/aradgate

build-web:
	cd web && npm ci && npm run build
	rm -rf server/webdist/assets
	cp -R web/dist/* server/webdist/

# Local paths, RFC 1918 addresses and PEM private keys.
LEAKS := /Users/|(^|[^0-9.])(10\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[01])|192\.168)\.[0-9]{1,3}\.[0-9]{1,3}([^0-9.]|$$)|BEGIN [A-Z ]*PRIVATE KEY

check-sanitize:
	@echo "Checking git tracked/untracked files for sensitive leaks..."
	@if git ls-files docs/local-env.md | grep -q .; then echo "ERROR: docs/local-env.md is tracked!"; exit 1; fi
	@if git ls-files | grep -iE '(\.(pem|key|pvf|sqlite|sqlite3|db|exe|dll|so|dylib)|(^|/)\.env)$$' | grep -q .; then echo "ERROR: secret/binary artifact tracked!"; exit 1; fi
	@if git grep -nE '$(LEAKS)' -- ':!docs/local-env.md' ':!Makefile' 2>/dev/null; then echo "ERROR: local path, private IP or private key found in tracked files!"; exit 1; fi
	@if git grep -nE '/home/[a-zA-Z0-9._-]+/' -- ':!docs/local-env.md' ':!Makefile' 2>/dev/null | sed 's|/home/neople/||g' | grep -E '/home/[a-zA-Z0-9._-]+/'; then echo "ERROR: personal /home/<user>/ path found in tracked files!"; exit 1; fi
	@echo "Sanitize check passed."

docker-build:
	docker build -f docker/Dockerfile -t aradgate:dev .
