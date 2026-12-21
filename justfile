set shell := ["/bin/bash", "-euo", "pipefail", "-c"]
set dotenv-load := false

compose := "docker compose"
compose_practice := compose + " --env-file /dev/null -f docker-compose.yml"
compose_https := compose + " -f docker-compose.yml -f docker-compose.local-https.yml"
home := env("HOME", "")
local_tls_dir := env("LOCAL_TLS_DIR", if home == "" { "" } else { home + "/.config/ceesarcode/local-tls" })
sandbox_image := "ceesarcode/sandbox:latest"
ml_image := "ceesarcode/sandbox-ml:latest"
build_sandbox := "docker build -f config/Dockerfile.sandbox -t " + sandbox_image + " ."

_default:
    @{{ quote(just_executable()) }} --list

alias start := start-local-https
alias run := start-local-https

# Start keyless practice at http://127.0.0.1:8080 and wait for health.
start-practice:
    # Keep the Engine check inside this recipe so --no-deps cannot bypass it.
    bash scripts/check-practice-docker.sh
    {{ build_sandbox }}
    COMPOSE_PROFILES= CQ_PUBLISH=127.0.0.1:8080 CQ_INTERVIEWER_TOKEN= CQ_BEHIND_TLS_PROXY= CQ_TLS_CERT= CQ_TLS_KEY= \
        GEMINI_API_KEY= OPENAI_API_KEY= OPENROUTER_API_KEY= CLOUDFLARE_API_TOKEN= CLOUDFLARE_ACCOUNT_ID= TAVILY_API_KEY= \
        CQ_DISABLE_TEMPORARY_LLM_KEYS=1 {{ compose_practice }} up --build --wait --wait-timeout 120
    @echo ""
    @echo "CeesarCode practice is ready at http://127.0.0.1:8080"
    @echo "Logs: {{ compose_practice }} logs app"

# Start local HTTPS interviews and browser pairing (also available as `just start`).
start-local-https: sandbox
    @test -n {{ quote(local_tls_dir) }} || { echo "Set LOCAL_TLS_DIR or HOME before using local HTTPS." >&2; exit 1; }
    CQ_LOCAL_TLS_DIR={{ quote(local_tls_dir) }} ./scripts/local-tls.sh
    CQ_PUBLISH=127.0.0.1:8443 CQ_LOCAL_TLS_DIR={{ quote(local_tls_dir) }} {{ compose_https }} up -d --build
    @echo ""
    @echo "CeesarCode local HTTPS is starting at https://127.0.0.1:8443"
    @echo "Trust this public CA once in your browser or OS trust store (do not bypass warnings):"
    @printf '  %s/ca.crt\n' {{ quote(local_tls_dir) }}
    @echo "Then open https://127.0.0.1:8443, choose Start an interview, and run:"
    @echo "  just setup-code"

# Stop the local HTTPS stack without deleting data.
stop-local-https:
    @test -n {{ quote(local_tls_dir) }} || { echo "Set LOCAL_TLS_DIR or HOME before using local HTTPS." >&2; exit 1; }
    CQ_PUBLISH=127.0.0.1:8443 CQ_LOCAL_TLS_DIR={{ quote(local_tls_dir) }} {{ compose_https }} down

# Follow local HTTPS application logs.
logs-local-https:
    @test -n {{ quote(local_tls_dir) }} || { echo "Set LOCAL_TLS_DIR or HOME before using local HTTPS." >&2; exit 1; }
    CQ_PUBLISH=127.0.0.1:8443 CQ_LOCAL_TLS_DIR={{ quote(local_tls_dir) }} {{ compose_https }} logs -f

# Mint a one-time browser pairing code in a local terminal.
setup-code:
    @test -t 1 || { echo "Run just setup-code in a local terminal; do not redirect the code." >&2; exit 1; }
    @test -n {{ quote(local_tls_dir) }} || { echo "Set LOCAL_TLS_DIR or HOME before using local HTTPS." >&2; exit 1; }
    @CQ_PUBLISH=127.0.0.1:8443 CQ_LOCAL_TLS_DIR={{ quote(local_tls_dir) }} {{ compose_https }} exec app /app/server -issue-setup-code

# Stop the stack without deleting data.
stop:
    {{ compose }} down

# Follow application logs.
logs:
    {{ compose }} logs -f

# Show stack status.
ps:
    {{ compose }} ps

# Build the base language sandbox image.
sandbox:
    {{ build_sandbox }}

# Build the modeling sandbox on top of the base image.
sandbox-ml: sandbox
    docker build -f config/Dockerfile.sandbox-ml --build-arg BASE_IMAGE={{ sandbox_image }} -t {{ ml_image }} .

# Check the language toolchains in the base image.
verify-sandbox:
    docker run --rm {{ sandbox_image }} verify

# Check the scientific Python packages in the modeling image.
verify-ml:
    docker run --rm {{ ml_image }} python3 -c "import numpy, pandas, scipy, sklearn, statsmodels, pyarrow, matplotlib, torch; print('ml stack ok')"

# Run the backend and executor test suites.
test: test-backend test-executor

# Run the format checks, lint, builds, and tests without Docker.
verify:
    @echo "==> gofmt (check only)"
    @cd src/backend && unformatted=$(gofmt -l .) && if [[ -n "$unformatted" ]]; then printf '%s\n' "$unformatted" "gofmt needed" >&2; exit 1; fi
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

# Run the Go backend tests.
test-backend:
    cd src/backend && go test ./...

# Run the Rust executor tests.
test-executor:
    cd src/executor && cargo test

# Format Go and Rust sources.
fmt:
    cd src/backend && gofmt -l -w .
    cd src/executor && cargo fmt

# Stop the stack and delete its runtime volume.
clean:
    {{ compose }} down -v

# List available commands.
help: _default
