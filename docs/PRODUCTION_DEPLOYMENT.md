# Deployment guidance

The maintained configuration is the root `docker-compose.yml`, with `docker-compose.local-https.yml` used only by the local HTTPS recipes in the `justfile` for browser pairing. For use on your own machine, follow [local interview setup](LOCAL_INTERVIEW_SETUP.md) or [local practice setup](LOCAL_PRACTICE_SETUP.md).

For a manually managed deployment, review these requirements before exposing a port:

1. Use a dedicated Docker host. The application mounts the Docker socket and is root-equivalent on that host. Do not share it with unrelated services or treat the container sandbox as a multi-tenant security boundary.
2. Build the required sandbox images on the daemon the application uses. Keep job-scoped mounts enabled and retain the shared runtime volume defined in the root Compose file.
3. Configure an interviewer token and HTTPS before exposing the service beyond loopback. If a trusted reverse proxy terminates TLS, it must be the only path to the application listener. See [access and hardening](BACKEND_API.md#access-and-hardening) for exact configuration, including `CQ_PUBLISH` and the trusted proxy option. Never use the local pairing overlay for remote access.
4. Back up the mounted `data` directory and protect private interview inputs, reports, and reviewer notes. Check health and run a representative fixture through both execution and grading before allowing real sessions. See [sandbox verification](SANDBOX.md#verifying-it).

The older gamma, Fly, Render, and all-in-one language configurations are not validated deployment paths for the current executor. They do not replace the root Compose file's socket and runtime-volume wiring. Do not promote them to production without a separate deployment review.
