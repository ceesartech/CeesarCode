# CeesarCode documentation

## Start here

- [Local practice](LOCAL_PRACTICE_SETUP.md): keyless Docker setup, sample Run, and graded Submit.
- [Local interviews](LOCAL_INTERVIEW_SETUP.md): HTTPS trust, pairing, optional provider keys, and the verified coding pilot.
- [User interface](UI-OVERVIEW.md): home, practice, interviews, and review.
- [Interview format](INTERVIEW-FORMAT.md): tracks, round lifecycle, and scoring.

## Reference

- [Backend API](BACKEND_API.md): routes, access checks, and configuration.
- [Sandbox](SANDBOX.md): execution, private cases, [local memory sizing](SANDBOX.md#local-memory-sizing), and failure handling.
- [Languages](LANGUAGE_SETUP.md): base and scientific Python images.
- [Question generation](AI_QUESTION_GENERATION.md): distinguish pools, researched previews, and practice authoring.
- [Pair and design assistance](PAIR-AGENT.md): separate from the interview judge.
- [Multi-part problems](MULTI_PART_QUESTIONS.md): practice bundles with independent parts.
- [Deployment guidance](PRODUCTION_DEPLOYMENT.md): the maintained Compose configuration and its limits.

## Development

The repository root has the `justfile` and the active Compose files. Run `just` to list the development commands. `src/frontend` contains the React app, `src/backend` the Go API, and `src/executor` the Rust runner. `config` holds the image build definitions. `data/problems` contains the mounted practice library; `data/interviews` contains the track, round, and fixture definitions along with gitignored local interview state. Do not delete local data to refresh the app.

For verification, use [Just](https://github.com/casey/just), Go 1.25.1 or later, Node.js 20 and npm, and a Rust toolchain with `rustfmt`. From the repository root:

```sh
npm --prefix src/frontend ci
just verify
```

`just verify` uses the Go and Cargo lockfiles, runs the test suites, and builds the frontend. It does not start a Docker daemon. Use `just start-practice` or `just start` to verify changes against real containers. `npm --prefix src/frontend run dev` starts the Vite frontend for iteration; its API proxy needs a backend separately. A Vite build alone does not execute submissions.

[Decision records](decisions/) describe architectural choices, including superseded ones. [Change proposals](specs/) track acceptance checks. [Changelog](CHANGELOG.md) records historical features and is not a current feature list.
