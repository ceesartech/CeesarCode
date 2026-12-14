# syntax=docker/dockerfile:1
#
# CeesarCode application image: builds the frontend, the Go backend, and the Rust
# executor, then ships them with the Docker CLI so the executor can start sandbox
# containers. This image is the only thing `docker compose up` needs to build.

FROM node:20-bookworm AS frontend
WORKDIR /src
COPY src/frontend/package.json src/frontend/package-lock.json* ./
# npm ci needs the lockfile; fall back to install so a clone without one still builds.
RUN if [ -f package-lock.json ]; then npm ci; else npm install; fi
COPY src/frontend/ ./
RUN npm run build

FROM golang:1.25-bookworm AS backend
WORKDIR /src
COPY src/backend/go.mod src/backend/go.sum* ./
RUN go mod download
COPY src/backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/server .

FROM rust:1.83-bookworm AS executor
WORKDIR /src
COPY src/executor/ ./
RUN cargo build --release

FROM ubuntu:24.04
# Fail a piped RUN if any stage of the pipe fails, so a broken download cannot
# silently produce an empty archive.
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/*

# Static Docker client only. The daemon is the host's, reached through the mounted socket.
ARG DOCKER_CLI_VERSION=27.3.1
ARG TARGETARCH
RUN case "${TARGETARCH}" in \
        amd64) docker_arch=x86_64 ;; \
        arm64) docker_arch=aarch64 ;; \
        *) echo "Unsupported Docker CLI target architecture: ${TARGETARCH}" >&2; exit 1 ;; \
    esac \
    && curl -fsSL "https://download.docker.com/linux/static/stable/${docker_arch}/docker-${DOCKER_CLI_VERSION}.tgz" \
        | tar -xz --strip-components=1 -C /usr/local/bin docker/docker \
    && docker --version

WORKDIR /app
COPY --from=frontend /src/dist ./web
COPY --from=backend  /out/server ./server
COPY --from=executor /src/target/release/executor ./executor

ENV CQ_WEB_DIR=/app/web \
    CQ_DATA_DIR=/app/data/problems \
    CQ_EXECUTOR=/app/executor \
    CQ_RUNTIME_DIR=/runtime \
    CQ_SANDBOX_IMAGE=ceesarcode/sandbox:latest \
    CQ_SANDBOX_VOLUME=ceesarcode-runtime \
    CQ_BIND=0.0.0.0

EXPOSE 8080
CMD ["/app/server"]
