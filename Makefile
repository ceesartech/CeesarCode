# CeesarCode: clone and run.
#
#   make start     build the sandbox image and start the stack (the only command you need)
#   make stop      stop the stack
#   make logs      follow application logs
#   make test      run the backend and executor test suites
#
# Only Docker is required. Nothing else needs to be installed on the host.

SHELL := /bin/bash
COMPOSE := docker compose
SANDBOX_IMAGE := ceesarcode/sandbox:latest
SANDBOX_ML_IMAGE := ceesarcode/sandbox-ml:latest

.DEFAULT_GOAL := help

.PHONY: help start run stop logs ps sandbox sandbox-ml verify-sandbox verify-ml test test-backend test-executor verify fmt clean

help:
	@echo "CeesarCode:"
	@echo "  make start          build the sandbox image and start the stack"
	@echo "  make stop           stop the stack"
	@echo "  make logs           follow application logs"
	@echo "  make ps             show stack status"
	@echo "  make sandbox        build only the sandbox image"
	@echo "  make sandbox-ml     build the ML sandbox image (needs make sandbox first)"
	@echo "  make verify-sandbox check every language toolchain in the sandbox image"
	@echo "  make verify-ml      check the scientific Python stack in the ML image"
	@echo "  make test           run the backend and executor test suites"
	@echo "  make verify         format check + lint + build + tests (the one gate)"
	@echo "  make fmt            format Go and Rust sources"
	@echo "  make clean          stop the stack and remove the runtime volume"
	@echo ""
	@echo "Then open http://localhost:8080"

# `start` is the documented entrypoint; `run` is kept as an alias.
start: sandbox
	$(COMPOSE) up -d --build
	@echo ""
	@echo "CeesarCode is starting. Open http://localhost:8080"
	@echo "Logs: make logs"

run: start

stop:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f

ps:
	$(COMPOSE) ps

sandbox:
	docker build -f config/Dockerfile.sandbox -t $(SANDBOX_IMAGE) .

# The ML image layers the scientific stack on top of the base image, so the base must
# exist first. It is only used by interview rounds with sandboxProfile "modeling".
sandbox-ml: sandbox
	docker build -f config/Dockerfile.sandbox-ml \
		--build-arg BASE_IMAGE=$(SANDBOX_IMAGE) \
		-t $(SANDBOX_ML_IMAGE) .

verify-sandbox:
	docker run --rm $(SANDBOX_IMAGE) verify

verify-ml:
	docker run --rm $(SANDBOX_ML_IMAGE) python3 -c "import numpy, pandas, scipy, sklearn, statsmodels, pyarrow, matplotlib, torch; print('ml stack ok')"

test: test-backend test-executor

# The single verification entrypoint: everything a change must pass.
verify:
	@echo "==> gofmt (check only)"
	@cd src/backend && test -z "$$(gofmt -l .)" || { gofmt -l .; echo "gofmt needed"; exit 1; }
	@echo "==> cargo fmt (check only)"
	@cd src/executor && cargo fmt --check
	@echo "==> go vet"
	@cd src/backend && go vet ./...
	@echo "==> go build"
	@cd src/backend && go build ./...
	@echo "==> go test"
	@cd src/backend && go test ./...
	@echo "==> cargo test"
	@cd src/executor && cargo test
	@echo "==> frontend: undefined-name check"
	@cd src/frontend && npm run --silent lint
	@echo "==> frontend: production build"
	@cd src/frontend && npm run --silent build
	@echo ""
	@echo "verify: all checks passed"

test-backend:
	cd src/backend && go test ./...

test-executor:
	cd src/executor && cargo test

fmt:
	cd src/backend && gofmt -l -w .
	cd src/executor && cargo fmt

clean:
	$(COMPOSE) down -v
