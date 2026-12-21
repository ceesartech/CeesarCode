# Local Docker practice

Install [Just](https://github.com/casey/just) and use a local Docker daemon on Docker Desktop or Docker Engine **28.0.0 or later**, with BuildKit and Compose v2. Earlier Engine versions do not guarantee [localhost port isolation](https://docs.docker.com/engine/network/port-publishing/) on a shared network. The judge also requires job-scoped volume mounts. The app and base language sandbox select tool binaries for Linux AMD64 or ARM64.

1. From the repository root, run `just start-practice`. It builds the sandbox and app, then waits for the app's HTTP health check. Open `http://127.0.0.1:8080` when it prints that the app is ready. No certificate, interviewer token, or provider key is needed for practice.
2. Choose **Browse practice problems**. Open **Mean of N Floats** and leave its Python starter code in place. Choose **Sample** and **Run**; expect `2.5` in standard output. Then choose **Submit**; expect **Accepted** from the problem's test suite. A Run result is not a grade.
3. Use `docker compose --env-file /dev/null -f docker-compose.yml down` to stop this mode without deleting saved problems or the runtime volume.

`just start-practice` checks the Engine version before building, uses only the base Compose file, ignores the repository `.env`, and fixes the published port to IPv4 loopback. It does not pass interviewer or provider credentials to the app. If the port is already in use, stop the conflicting service first. For a health-check failure, run `docker compose --env-file /dev/null -f docker-compose.yml logs --tail 50 app`. If the build itself fails, use the first failing build step from `just start-practice` rather than the application logs.

Practice and local HTTPS share the application service. Switch only when no interview is in progress. For browser pairing or the verified coding pilot, use [local HTTPS setup](LOCAL_INTERVIEW_SETUP.md) and `just start` instead.
