# Deployment guidance

The maintained configuration is the root `docker-compose.yml`, with `docker-compose.local-https.yml` used only by `make start` for local browser pairing. For use on your own machine, follow [local interview setup](LOCAL_INTERVIEW_SETUP.md) or [local practice setup](LOCAL_PRACTICE_SETUP.md).

For a manually managed deployment, review these requirements before exposing a port:

1. Use a dedicated Docker host. The application mounts the Docker socket and is root-equivalent on that host. Do not share it with unrelated services or treat the container sandbox as a multi-tenant security boundary.
2. Build the required sandbox images on the daemon the application uses. Keep job-scoped mounts enabled and retain the shared runtime volume defined in the root Compose file.
3. Configure an interviewer token and HTTPS before exposing the service beyond loopback. If a trusted reverse proxy terminates TLS, it must be the only path to the application listener. See [access and hardening](BACKEND_API.md#access-and-hardening) for exact configuration, including `CQ_PUBLISH` and the trusted proxy option. Never use the local pairing overlay for remote access.
4. Back up the mounted `data` directory and protect private interview inputs, reports, and reviewer notes. Check health and run a representative fixture through both execution and grading before allowing real sessions. See [sandbox verification](SANDBOX.md#verifying-it).

The older gamma, Fly, Render, and all-in-one language configurations are not validated deployment paths for the current executor. They do not replace the root Compose file's socket and runtime-volume wiring. Do not promote them to production without a separate deployment review.

## Readiness and Operations

### Liveness vs. Readiness

- `GET /api/health` is the lightweight liveness probe and returns HTTP `200` when the Go HTTP server is running.
- `GET /api/ready` is the dependency-checked readiness probe. It verifies that `CQ_DATA_DIR` is readable, the Docker daemon responds to `docker info`, and the configured sandbox image (`CQ_SANDBOX_IMAGE`, defaulting to `ceesarcode/sandbox:latest`) is present. It returns HTTP `200` (`{"status":"ready","checks":{...}}`) when all checks pass, or HTTP `503` (`{"status":"not_ready","checks":{...}}`) when any dependency is unavailable.

### Data Backup and Restore

Use `scripts/backup-data.sh` to create compressed `0600` tarballs of `./data` and rotate old backups:

```bash
# Preview planned actions without writing
./scripts/backup-data.sh --data-dir ./data --out-dir ./backups --keep 7 --dry-run

# Create a backup and keep the newest 7 archives
./scripts/backup-data.sh --data-dir ./data --out-dir ./backups --keep 7
```

To restore from a backup archive into `./data`:

```bash
mkdir -p ./data && tar -xzf ./backups/ceesarcode-data-<UTC>.tar.gz -C ./data
```

### Reaping Stale Sandbox Containers

If an executor process is killed mid-run, orphaned `cq-*` sandbox containers can remain on the Docker host. Use `scripts/reap-sandboxes.sh` to list or remove stale sandbox containers without touching the main application container or unrelated containers:

```bash
# Preview stale cq-* containers older than 30 minutes
./scripts/reap-sandboxes.sh --max-age-minutes 30 --dry-run

# Force-remove stale cq-* containers older than 30 minutes
./scripts/reap-sandboxes.sh --max-age-minutes 30
```
