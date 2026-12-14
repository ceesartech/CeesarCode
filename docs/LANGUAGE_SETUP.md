# Language setup

You do not need language toolchains on the host to run or grade submissions. Both local start commands build `ceesarcode/sandbox:latest` from `config/Dockerfile.sandbox`. The image contains Python, C, C++, Java, Kotlin, Scala, Go, Rust, Swift, Ruby, JavaScript, TypeScript, Bash, and SQLite for SQL. The executor's `lang_spec` is the source of truth for filenames and invocation. A problem or interview round can limit its own supported choices.

1. Follow the [practice](LOCAL_PRACTICE_SETUP.md) or [interview](LOCAL_INTERVIEW_SETUP.md) setup. You can build just the base image with `make sandbox`.
2. Run `make verify-sandbox` to check the toolchains in the existing base image. That checks binaries, not end-to-end grading.
3. For an ML round with the modeling sandbox profile, run `make sandbox-ml` before starting the round. Use `make verify-ml` to check imports in the scientific Python image.

See the [sandbox guide](SANDBOX.md) for isolation and limits. The older host language installers and all-in-one container configurations are not the supported startup path.
