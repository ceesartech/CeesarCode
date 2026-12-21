# CeesarCode

Practice coding and system design, or run timed interviews for Software Engineering, Machine Learning Engineering, Quant Research, and Quant Development. Coding runs and grading use Docker sandboxes. AI features are optional.

![CeesarCode landing page with interview, practice, and resume options and four supported tracks](docs/screenshots/landing-page.png)

## Quick start

Install [Just](https://github.com/casey/just) (tested with 1.59.0) and Docker, then clone the repository. Run `just` from the repository root to list commands. If you used an earlier checkout, replace `make <command>` with `just <command>`.

| What you want | Command | Open |
| --- | --- | --- |
| Keyless practice with no certificate setup | `just start-practice` | `http://127.0.0.1:8080` after the health check passes |
| Local interviews with browser pairing and optional AI | `just start` | `https://127.0.0.1:8443` after trusting the local certificate authority |

Both modes require Docker with Compose v2 and job-scoped volume mounts. Practice requires Docker Engine 28 or later. The HTTPS setup also requires OpenSSL. Both publish only to loopback and use the same Compose project, so finish any active interview before switching modes. See [practice setup](docs/LOCAL_PRACTICE_SETUP.md) and [interview setup](docs/LOCAL_INTERVIEW_SETUP.md).

## What you can do

- **Browse practice problems** by title or type. Open a coding problem to use the Monaco editor. **Run** executes sample or custom input without grading; **Submit** grades against the problem's tests. System design problems open an ungraded canvas.
- **Start an interview** with built-in questions or an optional question pool. The server owns the timer. **Finish** freezes your draft and starts grading where applicable. If the sandbox cannot launch, the attempt is unscored rather than marked as a candidate runtime error.
- **Open an existing interview** with its session ID. Automated verdicts, LLM feedback, and human interviewer ratings are separate. Private cases are not shown in candidate reports.
- **Enable optional AI tools** by running `just setup-code` in your local terminal after HTTPS startup. Pair the browser, then choose a provider and model in **Question Pool**. The provider key can be entered in the paired browser instead of on the command line. Supported interview providers are Gemini, OpenAI, OpenRouter, and Cloudflare Workers AI. Grading does not need a provider key.

The [verified coding pilot](docs/LOCAL_INTERVIEW_SETUP.md#try-the-verified-coding-pilot) is off by default and can be enabled per track for Software Engineering, ML Engineering, and Quant Research. [Researched Coding Draft](docs/BACKEND_API.md#researched-coding-draft-preview) is a separate, ungraded preview that uses Tavily for sources.

## Development and operations

Use `just logs` to diagnose startup and `just stop` to stop the stack without deleting its data. `just sandbox-ml` builds the additional scientific Python image required for modeling rounds. `just verify` runs format checks, lint, tests, and builds without contacting Docker. See [developer setup](docs/README.md#development) for prerequisites and [local memory sizing](docs/SANDBOX.md#local-memory-sizing) for Docker Desktop estimates.

The React frontend talks to a Go API, which calls a Rust executor for coding runs. The executor starts short-lived containers with no network, a read-only root filesystem, and resource limits. The app itself holds the Docker socket. Read the [sandbox security model](docs/SANDBOX.md) before deploying outside a dedicated local machine.

[Documentation](docs/README.md) · [Backend API](docs/BACKEND_API.md) · [User interface](docs/UI-OVERVIEW.md) · [Deployment guidance](docs/PRODUCTION_DEPLOYMENT.md)
