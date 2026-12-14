# CeesarCode: clone and run.
#
#   make start           build the sandbox and start the local HTTPS stack
#   make start-practice  start the loopback HTTP stack without requiring keys
#   make stop            stop the stack
#   make logs            follow application logs
#   make test            run the backend and executor test suites
#
# Local HTTPS requires Docker and OpenSSL. HTTP practice requires only Docker.

SHELL := /bin/bash
COMPOSE := docker compose
COMPOSE_PRACTICE := $(COMPOSE) --env-file /dev/null -f docker-compose.yml
COMPOSE_LOCAL_HTTPS := $(COMPOSE) -f docker-compose.yml -f docker-compose.local-https.yml
LOCAL_TLS_DIR ?= $(HOME)/.config/ceesarcode/local-tls
SANDBOX_IMAGE := ceesarcode/sandbox:latest
SANDBOX_ML_IMAGE := ceesarcode/sandbox-ml:latest

.DEFAULT_GOAL := help

.PHONY: help start run start-practice stop logs ps start-local-https stop-local-https logs-local-https setup-code sandbox sandbox-ml verify-sandbox verify-ml test test-backend test-executor verify fmt clean

help:
	@echo "CeesarCode:"
	@echo "  make start          build and start local HTTPS with browser pairing"
	@echo "  make start-practice start HTTP practice without setting up keys"
	@echo "  make setup-code     mint a one-time pairing code for Interview Mode"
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
	@echo "After make start, open https://127.0.0.1:8443"
	@echo "After make start-practice, open http://127.0.0.1:8080"

start: start-local-https

# Keep the keyless profile isolated from a manual deployment's settings.
start-practice:
	bash scripts/check-practice-docker.sh
	$(MAKE) sandbox
	COMPOSE_PROFILES= CQ_PUBLISH=127.0.0.1:8080 CQ_INTERVIEWER_TOKEN= CQ_BEHIND_TLS_PROXY= CQ_TLS_CERT= CQ_TLS_KEY= \
		GEMINI_API_KEY= OPENAI_API_KEY= OPENROUTER_API_KEY= CLOUDFLARE_API_TOKEN= CLOUDFLARE_ACCOUNT_ID= TAVILY_API_KEY= \
		CQ_DISABLE_TEMPORARY_LLM_KEYS=1 $(COMPOSE_PRACTICE) up --build --wait --wait-timeout 120
	@echo ""
	@echo "CeesarCode practice is ready at http://127.0.0.1:8080"
	@echo "Logs: $(COMPOSE_PRACTICE) logs app"

start-local-https: sandbox
	CQ_LOCAL_TLS_DIR="$(LOCAL_TLS_DIR)" ./scripts/local-tls.sh
	CQ_PUBLISH=127.0.0.1:8443 CQ_LOCAL_TLS_DIR="$(LOCAL_TLS_DIR)" $(COMPOSE_LOCAL_HTTPS) up -d --build
	@echo ""
	@echo "CeesarCode local HTTPS is starting at https://127.0.0.1:8443"
	@echo "Trust this public CA once in your browser or OS trust store (do not bypass warnings):"
	@echo "  $(LOCAL_TLS_DIR)/ca.crt"
	@echo "Then open https://127.0.0.1:8443, choose Start an interview, and run:"
	@echo "  make setup-code"

stop-local-https:
	CQ_PUBLISH=127.0.0.1:8443 CQ_LOCAL_TLS_DIR="$(LOCAL_TLS_DIR)" $(COMPOSE_LOCAL_HTTPS) down

logs-local-https:
	CQ_PUBLISH=127.0.0.1:8443 CQ_LOCAL_TLS_DIR="$(LOCAL_TLS_DIR)" $(COMPOSE_LOCAL_HTTPS) logs -f

setup-code:
	@test -t 1 || { echo "Run make setup-code in a local terminal; do not redirect the code." >&2; exit 1; }
	@CQ_PUBLISH=127.0.0.1:8443 CQ_LOCAL_TLS_DIR="$(LOCAL_TLS_DIR)" $(COMPOSE_LOCAL_HTTPS) exec app /app/server -issue-setup-code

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
	@echo "==> practice startup contract tests"
	@node --test scripts/start-practice.test.mjs
	@echo "==> frontend: API tests"
	@cd src/frontend && node --test scripts/interview-api.test.mjs
	@echo "==> frontend: home navigation tests"
	@cd src/frontend && node --test scripts/home-navigation.test.mjs
	@echo "==> frontend: practice workspace tests"
	@cd src/frontend && node --test scripts/practice-workspace.test.mjs
	@echo "==> frontend: verified coding pilot tests"
	@cd src/frontend && node --test scripts/verified-coding-pilot.test.mjs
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
