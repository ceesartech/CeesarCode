//! CeesarCode sandboxed executor.
//!
//! Every submission runs inside a throwaway Docker container. The container has no
//! network, a read-only root filesystem, a memory cap, a pid cap, and all Linux
//! capabilities dropped. The only writable path is the shared runtime volume, which
//! holds the submission itself.
//!
//! Two modes:
//!   judge  - run the submission once per `.in` file and compare stdout to the matching
//!            `.out` file. Expected outputs never enter the sandbox.
//!   run    - run the submission once with a caller-supplied stdin and return stdout,
//!            stderr, and the exit code. Used by the editor's Run button.
//!
//! Configuration (environment):
//!   CQ_SANDBOX_IMAGE   image with the language toolchains (default ceesarcode/sandbox:latest)
//!   CQ_SANDBOX_VOLUME  named volume shared with the sandbox (default ceesarcode-runtime)
//!   CQ_RUNTIME_DIR     mount point of that volume inside this process (default /runtime)
//!   CQ_DOCKER          docker client binary (default docker)

mod docker_lifecycle;

use anyhow::{anyhow, bail, Context, Result};
use docker_lifecycle::{run_container, CaptureStatus, TempDirGuard, DEADLINE_CLEANUP_MARGIN};
use serde::{Deserialize, Serialize};
use std::io::Read;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

const DEFAULT_TIMEOUT_SECONDS: u64 = 10;
const DEFAULT_MEMORY_MB: u64 = 256;

#[derive(Deserialize)]
struct Job {
    submission_id: String,
    #[serde(default)]
    problem_bundle: String,
    submission_dir: String,
    language: String,
    /// "judge" (default) or "run".
    #[serde(default = "default_mode")]
    mode: String,
    /// stdin for run mode.
    #[serde(default)]
    stdin: String,
    /// Exact judge cases whose inputs must stay out of the submission mount.
    #[serde(default)]
    stdin_only: bool,
    #[serde(default)]
    timeout_seconds: u64,
    /// Whole-job wall-clock budget in seconds. 0 means no whole-job deadline.
    #[serde(default)]
    deadline_seconds: u64,
    #[serde(default)]
    memory_mb: u64,
    /// CPU limit for the sandbox.
    #[serde(default)]
    cpus: u32,
    /// Process limit for the sandbox.
    #[serde(default)]
    pids_limit: u32,
    /// Optional sandbox image override. The caller allowlists it; the executor never
    /// derives an image from submission content.
    #[serde(default)]
    image: String,
    /// exact | numeric | metric | benchmark. Selects how output is compared.
    #[serde(default)]
    evaluator: String,
    /// Optional dataset directory to stage read-only at /data for modeling rounds.
    #[serde(default)]
    dataset_dir: String,
}

fn default_mode() -> String {
    "judge".to_string()
}

#[derive(Serialize, Default)]
struct ExecutionResult {
    verdict: String,
    tests: Vec<TestResult>,
    #[serde(skip_serializing_if = "String::is_empty")]
    stdout: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    stderr: String,
    #[serde(skip_serializing_if = "is_zero")]
    exit_code: i32,
}

fn is_zero(n: &i32) -> bool {
    *n == 0
}

#[derive(Serialize)]
struct TestResult {
    name: String,
    status: String,
    time_ms: u64,
    message: String,
}

/// How to build and run one language inside the sandbox.
struct LangSpec {
    /// The source file the submission must provide.
    source: &'static str,
    /// Shell command run in the submission directory. May compile and then run.
    cmd: &'static str,
    /// True when the language is judged by executing a SQLite script.
    sql: bool,
}

fn lang_spec(language: &str) -> Option<LangSpec> {
    let spec = match language {
        "python" => LangSpec { source: "Main.py", cmd: "python3 Main.py", sql: false },
        "cpp" => LangSpec {
            source: "Main.cpp",
            cmd: "g++ -O2 -std=c++17 -o main Main.cpp && ./main",
            sql: false,
        },
        "c" => LangSpec {
            source: "Main.c",
            cmd: "gcc -O2 -std=c11 -o main Main.c && ./main",
            sql: false,
        },
        "java" => LangSpec { source: "Main.java", cmd: "javac -d . Main.java && java Main", sql: false },
        "kotlin" => LangSpec {
            source: "Main.kt",
            cmd: "kotlinc Main.kt -include-runtime -d Main.jar && java -jar Main.jar",
            sql: false,
        },
        "scala" => LangSpec {
            source: "Main.scala",
            cmd: "scalac -d . Main.scala && scala Main",
            sql: false,
        },
        "go" => LangSpec { source: "main.go", cmd: "go run main.go", sql: false },
        "rust" => LangSpec { source: "main.rs", cmd: "rustc -O -o main main.rs && ./main", sql: false },
        "swift" => LangSpec { source: "main.swift", cmd: "swift main.swift", sql: false },
        "ruby" => LangSpec { source: "main.rb", cmd: "ruby main.rb", sql: false },
        "javascript" => LangSpec { source: "main.js", cmd: "node main.js", sql: false },
        "typescript" => LangSpec {
            source: "main.ts",
            cmd: "tsc --outDir . --target ES2020 --module commonjs --skipLibCheck main.ts && node main.js",
            sql: false,
        },
        "bash" | "sh" => LangSpec { source: "script.sh", cmd: "bash script.sh", sql: false },
        "sql" => LangSpec {
            source: "Main.sql",
            // Works with either a prebuilt database (db.sqlite, staged by the executor) or a
            // schema.sql it stages and applies first.
            cmd: "if [ -f schema.sql ]; then sqlite3 -batch db.sqlite < schema.sql; fi; \
                  sqlite3 -batch db.sqlite < Main.sql",
            sql: true,
        },
        _ => return None,
    };
    Some(spec)
}

fn env_or(key: &str, default: &str) -> String {
    std::env::var(key).unwrap_or_else(|_| default.to_string())
}

/// Only the exact value "volume" selects whole-volume mode; any other value
/// (including typos) fails safe to "job".
fn resolve_scope(raw: &str) -> &'static str {
    match raw {
        "job" => "job",
        "volume" => "volume",
        other => {
            eprintln!("executor: unrecognised CQ_SANDBOX_SCOPE={other:?}, defaulting to \"job\"");
            "job"
        }
    }
}

/// Compute a sibling directory next to `submission` (e.g. `<runtime>/<subid>.checker`)
/// so host-staged artifacts never live inside the candidate-writable submission dir.
fn sibling_dir(submission: &Path, suffix: &str) -> PathBuf {
    let parent = submission.parent().unwrap_or_else(|| Path::new(""));
    let name = submission
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("submission");
    let clean_suffix = suffix.trim_start_matches('.');
    parent.join(format!("{name}.{clean_suffix}"))
}

/// Reject any path that escapes the runtime volume. Without this a caller-controlled
/// `submission_dir` such as `/runtime/../../etc` would be mounted into the sandbox.
fn validate_under_runtime(path: &str, runtime_dir: &str) -> Result<PathBuf> {
    let runtime = Path::new(runtime_dir)
        .canonicalize()
        .with_context(|| format!("runtime dir {runtime_dir} is not accessible"))?;
    let candidate = Path::new(path);
    // The path may not exist yet, so canonicalize the parent that does.
    let resolved = if candidate.exists() {
        candidate.canonicalize()?
    } else {
        let parent = candidate
            .parent()
            .ok_or_else(|| anyhow!("submission_dir {path} has no parent"))?;
        parent
            .canonicalize()
            .with_context(|| format!("submission_dir parent for {path} is not accessible"))?
            .join(
                candidate
                    .file_name()
                    .ok_or_else(|| anyhow!("submission_dir {path} has no file name"))?,
            )
    };
    if !resolved.starts_with(&runtime) {
        bail!(
            "submission_dir {} resolves outside the runtime dir {}",
            resolved.display(),
            runtime.display()
        );
    }
    Ok(resolved)
}

/// Everything one `docker run` needs, resolved once per job so the argv builder stays pure.
#[derive(Clone)]
struct SandboxSpec {
    docker: String,
    image: String,
    volume: String,
    /// "job" mounts only this submission's directory; "volume" mounts the whole volume.
    scope: String,
    /// Directory under the volume to expose when scope is "job".
    subpath: String,
    /// Working directory inside the container.
    workdir: String,
    memory_mb: u64,
    cpus: u32,
    pids: u32,
    /// Keep the frozen sources unchanged across private cases.
    read_only_workspace: bool,
    /// Mount the staged dataset read-only at /data.
    dataset: bool,
    /// When true, mount only `<subpath>.checker` read-only at /check and omit /runtime and /data.
    checker: bool,
}

impl SandboxSpec {
    fn from_job(job: &Job, submission_dir: &Path, memory_mb: u64) -> SandboxSpec {
        let raw_scope = env_or("CQ_SANDBOX_SCOPE", "job");
        let scope = resolve_scope(&raw_scope).to_string();
        let image = if job.image.is_empty() {
            env_or("CQ_SANDBOX_IMAGE", "ceesarcode/sandbox:latest")
        } else {
            job.image.clone()
        };
        // Submissions are direct children of the runtime dir, so the volume subpath is
        // just the directory name.
        let subpath = submission_dir
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or_default()
            .to_string();
        let workdir = if scope == "job" && !subpath.is_empty() {
            "/runtime".to_string()
        } else {
            submission_dir.to_string_lossy().to_string()
        };
        SandboxSpec {
            docker: env_or("CQ_DOCKER", "docker"),
            image,
            volume: env_or("CQ_SANDBOX_VOLUME", "ceesarcode-runtime"),
            scope,
            subpath,
            workdir,
            memory_mb,
            cpus: if job.cpus == 0 { 1 } else { job.cpus },
            pids: if job.pids_limit == 0 {
                128
            } else {
                job.pids_limit
            },
            read_only_workspace: job.stdin_only,
            dataset: !job.dataset_dir.is_empty(),
            checker: false,
        }
    }
}

/// Build the `docker run` argv for one execution. Kept pure so it can be unit tested
/// without a Docker daemon.
fn docker_argv(sandbox: &SandboxSpec, container_name: &str, cmd: &str) -> Vec<String> {
    let mem = format!("{}m", sandbox.memory_mb);
    let mut argv: Vec<String> = vec![
        sandbox.docker.clone(),
        "run".into(),
        "-i".into(),
        "--name".into(),
        container_name.into(),
        "--network=none".into(),
        "--log-driver=none".into(),
        format!("--memory={mem}"),
        format!("--memory-swap={mem}"),
        format!("--cpus={}", sandbox.cpus),
        format!("--pids-limit={}", sandbox.pids),
        "--read-only".into(),
        "--tmpfs=/tmp:rw,size=64m,exec".into(),
        "--cap-drop=ALL".into(),
        "--security-opt=no-new-privileges".into(),
        "--label=ceesarcode.sandbox=true".into(),
    ];

    // Numerics must be deterministic and must not trip --pids-limit. An unpinned BLAS
    // spawns one thread per host core, which both varies results and blows the cap.
    for (key, value) in [
        ("HOME", "/tmp"),
        ("TMPDIR", "/tmp"),
        ("GOCACHE", "/tmp/go-cache"),
        ("GOPATH", "/tmp/go"),
        ("GOFLAGS", "-mod=mod"),
        ("OMP_NUM_THREADS", "1"),
        ("OPENBLAS_NUM_THREADS", "1"),
        ("MKL_NUM_THREADS", "1"),
        ("NUMEXPR_NUM_THREADS", "1"),
        ("PYTHONHASHSEED", "0"),
    ] {
        argv.push("-e".into());
        argv.push(format!("{key}={value}"));
    }

    if sandbox.checker {
        // Checker containers mount only the isolated read-only checker directory.
        if !sandbox.subpath.is_empty() {
            argv.push("--mount".into());
            argv.push(format!(
                "type=volume,source={},target=/check,volume-subpath={}.checker,readonly",
                sandbox.volume, sandbox.subpath
            ));
        }
        argv.push("-w".into());
        argv.push(sandbox.workdir.clone());
    } else {
        // Scope the mount to this job so one submission cannot read another's files.
        if sandbox.scope == "job" && !sandbox.subpath.is_empty() {
            let access = if sandbox.read_only_workspace {
                ",readonly"
            } else {
                ""
            };
            argv.push("--mount".into());
            argv.push(format!(
                "type=volume,source={},target=/runtime,volume-subpath={}{}",
                sandbox.volume, sandbox.subpath, access
            ));
        } else {
            argv.push("-v".into());
            argv.push(format!("{}:/runtime", sandbox.volume));
        }

        argv.push("-w".into());
        argv.push(sandbox.workdir.clone());

        // A modeling round gets its dataset read-only from a sibling directory so it is
        // never writable through /runtime.
        if sandbox.dataset && !sandbox.subpath.is_empty() {
            argv.push("--mount".into());
            argv.push(format!(
                "type=volume,source={},target=/data,volume-subpath={}.dataset,readonly",
                sandbox.volume, sandbox.subpath
            ));
        }
    }

    argv.push(sandbox.image.clone());
    argv.push("sh".into());
    argv.push("-c".into());
    argv.push(cmd.into());
    argv
}

/// Collect .in paths for the trusted executor. Only public bundles expose their inputs
/// or support files in the sandbox mount. Expected outputs are never copied.
fn stage_inputs(cases: &Path, submission_dir: &Path, stdin_only: bool) -> Result<Vec<PathBuf>> {
    let inputs_dir = submission_dir.join("inputs");
    if !stdin_only {
        std::fs::create_dir_all(&inputs_dir)?;
    }
    let mut staged = Vec::new();
    for entry in std::fs::read_dir(cases)? {
        let entry = entry?;
        let path = entry.path();
        match path.extension().and_then(|e| e.to_str()) {
            Some("in") => {
                if !stdin_only {
                    let name = path
                        .file_name()
                        .ok_or_else(|| anyhow!("input file without a name"))?;
                    std::fs::copy(&path, inputs_dir.join(name))?;
                }
                staged.push(path);
            }
            // A SQL problem needs its schema or a prebuilt database inside the sandbox.
            Some("sql") if !stdin_only => {
                if path.file_name().and_then(|n| n.to_str()) == Some("schema.sql") {
                    std::fs::copy(&path, submission_dir.join("schema.sql"))?;
                }
            }
            Some("db") if !stdin_only => {
                std::fs::copy(&path, submission_dir.join("db.sqlite"))?;
            }
            _ => {}
        }
    }
    staged.sort();
    Ok(staged)
}

fn compare(expected: &str, actual: &str) -> bool {
    // Trailing whitespace is not part of the answer; interior whitespace is.
    expected.trim() == actual.trim()
}

/// Parse every whitespace-separated token as a float. Returns None if any token is not a
/// number, so a malformed answer cannot silently match a shorter expected list.
fn parse_floats(s: &str) -> Option<Vec<f64>> {
    let mut out = Vec::new();
    for token in s.split_whitespace() {
        out.push(token.parse::<f64>().ok()?);
    }
    Some(out)
}

/// Numeric comparison with a relative and absolute tolerance. An exact string match would
/// reject a correct ML or Quant answer over float formatting alone.
fn compare_numeric(expected: &str, actual: &str) -> bool {
    let (exp, act) = match (parse_floats(expected), parse_floats(actual)) {
        (Some(e), Some(a)) => (e, a),
        _ => return false,
    };
    if exp.is_empty() || exp.len() != act.len() {
        return false;
    }
    const ABS: f64 = 1e-4;
    const REL: f64 = 1e-4;
    exp.iter()
        .zip(act.iter())
        .all(|(e, a)| e.is_finite() && a.is_finite() && (e - a).abs() <= ABS.max(REL * e.abs()))
}

/// Copy a dataset tree into a fresh sibling directory so it can be mounted read-only at /data.
fn stage_dataset(src: &str, dest: &Path) -> Result<()> {
    let src_path = Path::new(src);
    if !src_path.is_dir() {
        bail!("dataset_dir {src} is not a directory");
    }
    copy_tree(src_path, dest)
}

fn copy_tree(src: &Path, dest: &Path) -> Result<()> {
    std::fs::create_dir_all(dest)?;
    for entry in std::fs::read_dir(src)? {
        let entry = entry?;
        let from = entry.path();
        let to = dest.join(entry.file_name());
        if from.is_dir() {
            copy_tree(&from, &to)?;
        } else {
            std::fs::copy(&from, &to)?;
        }
    }
    Ok(())
}

/// Result of a trusted checker script.
#[derive(Deserialize)]
struct CheckerReport {
    ok: bool,
}

/// Run the problem's trusted checker after the candidate container has exited. The checker
/// sees the private expected output, so it runs in its own short-lived container rather
/// than alongside the submission.
fn run_checker(
    sandbox: &SandboxSpec,
    checker_dir: &Path,
    submission_id: &str,
    index: usize,
    expected: &str,
    actual: &str,
    timeout: Duration,
) -> Result<CheckerReport> {
    std::fs::write(checker_dir.join("expected.out"), expected)?;
    std::fs::write(checker_dir.join("actual.out"), actual)?;

    let mut checker_sandbox = sandbox.clone();
    checker_sandbox.workdir = "/check".to_string();
    checker_sandbox.dataset = false;
    checker_sandbox.checker = true;

    let name = checker_container_name_for(submission_id, index);
    let cmd = "python3 /check/checker.py --expected /check/expected.out --actual /check/actual.out";
    let argv = docker_argv(&checker_sandbox, &name, cmd);
    let out = run_container(argv, "", timeout, &name)?;
    if out.timed_out {
        bail!("checker timed out");
    }
    if out.exit_code != 0 {
        bail!("checker exited with code {}", out.exit_code);
    }
    if out.stdout_status != CaptureStatus::Complete {
        bail!("checker output incomplete");
    }
    let trimmed = out.stdout.trim();
    serde_json::from_str(trimmed).map_err(|_| anyhow!("checker did not return valid JSON"))
}

fn container_name_for(submission_id: &str, index: usize) -> String {
    // submission_id is a server-generated UUID, but sanitize anyway so a hostile value
    // cannot inject extra docker flags through --name.
    let safe: String = submission_id
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '-')
        .take(48)
        .collect();
    format!("cq-{safe}-{index}")
}

fn checker_container_name_for(submission_id: &str, index: usize) -> String {
    let safe: String = submission_id
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '-')
        .take(40)
        .collect();
    format!("cq-{safe}-checker-{index}")
}

fn remaining_budget(deadline: Option<Instant>, now: Instant) -> Option<Duration> {
    deadline.map(|d| d.saturating_duration_since(now))
}

/// Compute the timeout for the next container given the per-case limit, the remaining
/// whole-job budget (`None` when unbounded), and the cleanup margin. Returns `None`
/// when the remaining budget cannot accommodate a container run plus `margin`.
fn case_timeout(
    per_case: Duration,
    remaining: Option<Duration>,
    margin: Duration,
) -> Option<Duration> {
    match remaining {
        None => Some(per_case),
        Some(rem) => {
            let usable = rem.checked_sub(margin)?;
            if usable.is_zero() {
                None
            } else {
                Some(per_case.min(usable))
            }
        }
    }
}

fn execute(job: &Job) -> Result<ExecutionResult> {
    let job_started = Instant::now();
    let deadline = if job.deadline_seconds == 0 {
        None
    } else {
        Some(job_started + Duration::from_secs(job.deadline_seconds))
    };

    let spec = lang_spec(&job.language)
        .ok_or_else(|| anyhow!("Unsupported language: {}", job.language))?;

    let runtime_dir = env_or("CQ_RUNTIME_DIR", "/runtime");
    let submission_dir = validate_under_runtime(&job.submission_dir, &runtime_dir)?;

    let source = submission_dir.join(spec.source);
    if !source.exists() {
        return Ok(ExecutionResult {
            verdict: "Error".into(),
            tests: vec![TestResult {
                name: "error".into(),
                status: "IE".into(),
                time_ms: 0,
                message: format!("{} not found in submission", spec.source),
            }],
            ..Default::default()
        });
    }

    let timeout = Duration::from_secs(if job.timeout_seconds == 0 {
        DEFAULT_TIMEOUT_SECONDS
    } else {
        job.timeout_seconds
    });
    let memory_mb = if job.memory_mb == 0 {
        DEFAULT_MEMORY_MB
    } else {
        job.memory_mb
    };
    let sandbox = SandboxSpec::from_job(job, &submission_dir, memory_mb);

    if job.mode == "run" {
        return run_mode(job, &spec, &sandbox, &submission_dir, timeout, deadline);
    }
    judge_mode(job, &spec, &sandbox, &submission_dir, timeout, deadline)
}

#[allow(clippy::too_many_arguments)]
fn run_mode(
    job: &Job,
    spec: &LangSpec,
    sandbox: &SandboxSpec,
    submission_dir: &Path,
    timeout: Duration,
    deadline: Option<Instant>,
) -> Result<ExecutionResult> {
    let run_timeout = match case_timeout(
        timeout,
        remaining_budget(deadline, Instant::now()),
        DEADLINE_CLEANUP_MARGIN,
    ) {
        Some(t) => t,
        None => {
            return Ok(ExecutionResult {
                verdict: "Time Limit Exceeded".into(),
                tests: vec![TestResult {
                    name: "run".into(),
                    status: "TLE".into(),
                    time_ms: 0,
                    message: "Job deadline exceeded".into(),
                }],
                ..Default::default()
            });
        }
    };
    if spec.sql {
        stage_problem_data(&job.problem_bundle, submission_dir)?;
    }
    let name = container_name_for(&job.submission_id, 0);
    let argv = docker_argv(sandbox, &name, spec.cmd);
    let out = run_container(argv, &job.stdin, run_timeout, &name)?;

    let verdict = if out.timed_out {
        "Time Limit Exceeded"
    } else if out.exit_code == 0 {
        "Accepted"
    } else {
        "Rejected"
    };
    Ok(ExecutionResult {
        verdict: verdict.into(),
        tests: vec![TestResult {
            name: "run".into(),
            status: if out.timed_out {
                "TLE".into()
            } else if out.exit_code == 0 {
                "AC".into()
            } else {
                "RE".into()
            },
            time_ms: out.elapsed_ms,
            message: if out.timed_out {
                format!("Killed after {}s", run_timeout.as_secs())
            } else {
                out.stderr.clone()
            },
        }],
        stdout: out.stdout,
        stderr: out.stderr,
        exit_code: out.exit_code,
    })
}

/// Locate the test directory. Most problems keep it at `<bundle>/public`; SQL problems
/// keep it at `<bundle>/sql/public`.
fn resolve_public(bundle: &Path) -> Option<PathBuf> {
    [bundle.join("public"), bundle.join("sql").join("public")]
        .into_iter()
        .find(|candidate| candidate.is_dir())
}

fn error_result(message: &str) -> ExecutionResult {
    ExecutionResult {
        verdict: "Error".into(),
        tests: vec![TestResult {
            name: "error".into(),
            status: "IE".into(),
            time_ms: 0,
            message: message.to_string(),
        }],
        ..Default::default()
    }
}

fn stage_problem_data(problem_bundle: &str, submission_dir: &Path) -> Result<()> {
    if let Some(public) = resolve_public(Path::new(problem_bundle)) {
        for entry in std::fs::read_dir(&public)? {
            let path = entry?.path();
            match path.extension().and_then(|e| e.to_str()) {
                Some("sql") if path.file_name().and_then(|n| n.to_str()) == Some("schema.sql") => {
                    std::fs::copy(&path, submission_dir.join("schema.sql"))?;
                }
                Some("db") => {
                    std::fs::copy(&path, submission_dir.join("db.sqlite"))?;
                }
                _ => {}
            }
        }
    }
    Ok(())
}

/// Status and verdict for a case killed by its timeout. When the whole-job budget clamped
/// the case below its own limit, the kill reflects the queue, not the candidate's code, so
/// it is an infrastructure error rather than a time limit.
fn timed_out_outcome(clamped_by_job_budget: bool) -> (&'static str, &'static str) {
    if clamped_by_job_budget {
        ("IE", "Error")
    } else {
        ("TLE", "Rejected")
    }
}

fn verdict_rank(verdict: &str) -> u8 {
    match verdict {
        "Error" => 3,
        "Time Limit Exceeded" => 2,
        "Rejected" => 1,
        _ => 0,
    }
}

/// Keep the worst verdict seen so far. An infrastructure failure (`Error`) must never
/// be masked by a later case failure or whole-job deadline, while preserving the
/// existing `Time Limit Exceeded > Rejected > Accepted` ordering for non-Error verdicts.
fn worse_verdict(current: &'static str, next: &'static str) -> &'static str {
    if verdict_rank(next) > verdict_rank(current) {
        next
    } else {
        current
    }
}

fn judge_capture_failure(
    status: CaptureStatus,
) -> Option<(&'static str, &'static str, &'static str)> {
    match status {
        CaptureStatus::Complete => None,
        CaptureStatus::Truncated => Some(("WA", "Rejected", "Output exceeded capture limit")),
        CaptureStatus::ReadError => Some(("IE", "Error", "Could not capture test output")),
    }
}

#[allow(clippy::too_many_arguments)]
fn judge_mode(
    job: &Job,
    spec: &LangSpec,
    sandbox: &SandboxSpec,
    submission_dir: &Path,
    timeout: Duration,
    deadline: Option<Instant>,
) -> Result<ExecutionResult> {
    let evaluator = if job.evaluator.is_empty() {
        "exact"
    } else {
        job.evaluator.as_str()
    };
    let bundle = Path::new(&job.problem_bundle);
    let case_dir = if job.stdin_only {
        if job.language != "python" || evaluator != "exact" || !job.dataset_dir.is_empty() {
            return Ok(error_result(
                "Stdin-only cases require exact Python grading without a dataset",
            ));
        }
        if sandbox.scope != "job" || sandbox.subpath.is_empty() || !sandbox.read_only_workspace {
            return Ok(error_result(
                "Private cases require an isolated read-only mount",
            ));
        }
        // Older executors do not recognize this layout and cannot mount these inputs.
        let dir = bundle.join("stdin-only");
        if !dir.is_dir() {
            return Ok(error_result("Private test cases not found"));
        }
        dir
    } else {
        let Some(public) = resolve_public(bundle) else {
            return Ok(error_result("Test cases not found"));
        };
        stage_problem_data(&job.problem_bundle, submission_dir)?;
        public
    };
    let inputs = stage_inputs(&case_dir, submission_dir, job.stdin_only)?;

    let mut _dataset_guard = TempDirGuard(None);
    if !job.dataset_dir.is_empty() {
        let dataset_dest = sibling_dir(submission_dir, "dataset");
        std::fs::create_dir(&dataset_dest)
            .with_context(|| format!("failed to create dataset dir {}", dataset_dest.display()))?;
        _dataset_guard = TempDirGuard(Some(dataset_dest.clone()));
        stage_dataset(&job.dataset_dir, &dataset_dest)?;
    }

    // A metric or benchmark round is graded by the problem's trusted checker, which is
    // staged in a fresh sibling directory so the submission can never read or modify it.
    let mut _checker_guard = TempDirGuard(None);
    let checker_dir = if evaluator == "metric" || evaluator == "benchmark" {
        let checker_src = Path::new(&job.problem_bundle)
            .join("checker")
            .join("checker.py");
        if !checker_src.exists() {
            return Ok(error_result("Checker script not found"));
        }
        let dir = sibling_dir(submission_dir, "checker");
        std::fs::create_dir(&dir)
            .with_context(|| format!("failed to create checker dir {}", dir.display()))?;
        _checker_guard = TempDirGuard(Some(dir.clone()));
        std::fs::copy(&checker_src, dir.join("checker.py"))?;
        Some(dir)
    } else {
        None
    };

    // Non-SQL tests are driven by .in files. SQL tests have no stdin, so they are driven by
    // the expected .out files and the database staged above.
    let mut cases: Vec<(String, Option<PathBuf>, PathBuf)> = Vec::new();
    if spec.sql {
        for entry in std::fs::read_dir(&case_dir)? {
            let p = entry?.path();
            if p.extension().and_then(|e| e.to_str()) == Some("out") {
                let name = p
                    .file_stem()
                    .and_then(|s| s.to_str())
                    .unwrap_or("unknown")
                    .to_string();
                cases.push((name, None, p));
            }
        }
    } else {
        for p in &inputs {
            let name = p
                .file_stem()
                .and_then(|s| s.to_str())
                .unwrap_or("unknown")
                .to_string();
            cases.push((name, Some(p.clone()), p.with_extension("out")));
        }
    }
    cases.sort_by(|a, b| a.0.cmp(&b.0));
    if cases.is_empty() {
        return Ok(error_result("No test cases found"));
    }

    let mut results = Vec::new();
    let mut verdict = "Accepted";

    for (index, (name, input_path, expected_path)) in cases.iter().enumerate() {
        let case_budget = match case_timeout(
            timeout,
            remaining_budget(deadline, Instant::now()),
            DEADLINE_CLEANUP_MARGIN,
        ) {
            Some(t) => t,
            None => {
                // A case that never ran says nothing about the candidate's code, so it is an
                // infrastructure error, not a time limit the candidate could be scored on.
                for (rem_name, _, _) in &cases[index..] {
                    results.push(TestResult {
                        name: rem_name.clone(),
                        status: "IE".into(),
                        time_ms: 0,
                        message: "Job deadline exceeded; test case not run".into(),
                    });
                }
                verdict = worse_verdict(verdict, "Error");
                break;
            }
        };

        let stdin_data = match input_path {
            Some(p) if job.stdin_only => {
                std::fs::read_to_string(p).context("Private input unreadable")?
            }
            Some(p) => std::fs::read_to_string(p).unwrap_or_default(),
            None => String::new(),
        };

        let expected = match std::fs::read_to_string(expected_path) {
            Ok(v) => v,
            Err(_) => {
                results.push(TestResult {
                    name: name.clone(),
                    status: "IE".into(),
                    time_ms: 0,
                    message: "Expected output file missing".into(),
                });
                verdict = worse_verdict(verdict, "Error");
                continue;
            }
        };

        let container = container_name_for(&job.submission_id, index);
        let argv = docker_argv(sandbox, &container, spec.cmd);
        let out = run_container(argv, &stdin_data, case_budget, &container)?;

        if out.timed_out {
            let (status, case_verdict) = timed_out_outcome(case_budget < timeout);
            results.push(TestResult {
                name: name.clone(),
                status: status.into(),
                time_ms: out.elapsed_ms,
                message: format!("Killed after {}s", case_budget.as_secs()),
            });
            verdict = worse_verdict(verdict, case_verdict);
            continue;
        }
        if out.exit_code != 0 {
            results.push(TestResult {
                name: name.clone(),
                status: "RE".into(),
                time_ms: out.elapsed_ms,
                message: format!("Runtime error: {}", out.stderr.trim()),
            });
            verdict = worse_verdict(verdict, "Rejected");
            continue;
        }
        if let Some((status, case_verdict, message)) = judge_capture_failure(out.stdout_status) {
            results.push(TestResult {
                name: name.clone(),
                status: status.into(),
                time_ms: out.elapsed_ms,
                message: message.into(),
            });
            verdict = worse_verdict(verdict, case_verdict);
            if case_verdict == "Error" {
                break;
            }
            continue;
        }
        let passed = match evaluator {
            "numeric" => compare_numeric(&expected, &out.stdout),
            "metric" | "benchmark" => {
                let dir = checker_dir
                    .as_deref()
                    .ok_or_else(|| anyhow!("checker dir missing"))?;
                let checker_budget = match case_timeout(
                    timeout,
                    remaining_budget(deadline, Instant::now()),
                    DEADLINE_CLEANUP_MARGIN,
                ) {
                    Some(t) => t,
                    None => {
                        for (rem_name, _, _) in &cases[index..] {
                            results.push(TestResult {
                                name: rem_name.clone(),
                                status: "IE".into(),
                                time_ms: 0,
                                message: "Job deadline exceeded; test case not run".into(),
                            });
                        }
                        verdict = worse_verdict(verdict, "Error");
                        break;
                    }
                };
                match run_checker(
                    sandbox,
                    dir,
                    &job.submission_id,
                    index,
                    &expected,
                    &out.stdout,
                    checker_budget,
                ) {
                    Ok(report) => report.ok,
                    Err(err) => {
                        results.push(TestResult {
                            name: name.clone(),
                            status: "IE".into(),
                            time_ms: out.elapsed_ms,
                            message: format!("Checker failed: {err}"),
                        });
                        verdict = worse_verdict(verdict, "Error");
                        continue;
                    }
                }
            }
            _ => compare(&expected, &out.stdout),
        };

        if passed {
            results.push(TestResult {
                name: name.clone(),
                status: "AC".into(),
                time_ms: out.elapsed_ms,
                message: "Test passed successfully".into(),
            });
        } else {
            let message = match evaluator {
                "numeric" => "Answer outside numeric tolerance".to_string(),
                "metric" | "benchmark" => "Metric requirement not met".to_string(),
                _ => format!(
                    "Expected: '{}', Got: '{}'",
                    expected.trim(),
                    out.stdout.trim()
                ),
            };
            results.push(TestResult {
                name: name.clone(),
                status: "WA".into(),
                time_ms: out.elapsed_ms,
                message,
            });
            verdict = worse_verdict(verdict, "Rejected");
        }
    }

    Ok(ExecutionResult {
        verdict: verdict.into(),
        tests: results,
        ..Default::default()
    })
}

fn main() -> Result<()> {
    let mut raw = String::new();
    std::io::stdin().read_to_string(&mut raw)?;
    let job: Job = serde_json::from_str(&raw).context("invalid job JSON")?;
    // Only the submission id and language go to the log; submission contents do not.
    eprintln!(
        "executor: id={} lang={} mode={}",
        job.submission_id, job.language, job.mode
    );
    let result = execute(&job)?;
    println!("{}", serde_json::to_string(&result)?);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use docker_lifecycle::{
        classify_timeout, read_capped, run_command_with_timeout, ContainerState, MAX_OUTPUT_BYTES,
    };

    #[test]
    fn resolve_public_finds_both_layouts() {
        let root = std::env::temp_dir().join("cq-resolve-public-test");
        std::fs::remove_dir_all(&root).ok();

        // Standard layout: <bundle>/public
        let plain = root.join("plain").join("v1");
        std::fs::create_dir_all(plain.join("public")).unwrap();
        assert_eq!(resolve_public(&plain), Some(plain.join("public")));

        // SQL layout: <bundle>/sql/public
        let sql = root.join("sql").join("v1");
        std::fs::create_dir_all(sql.join("sql").join("public")).unwrap();
        assert_eq!(resolve_public(&sql), Some(sql.join("sql").join("public")));

        // Neither.
        let empty = root.join("empty");
        std::fs::create_dir_all(&empty).unwrap();
        assert_eq!(resolve_public(&empty), None);

        std::fs::remove_dir_all(&root).ok();
    }

    #[test]
    fn sql_spec_uses_a_database_not_a_stub() {
        let spec = lang_spec("sql").unwrap();
        assert!(spec.sql, "sql must be flagged as sql");
        // The old executor returned the query text as its own output and accepted it.
        assert!(spec.cmd.contains("sqlite3"), "sql must actually execute");
        assert!(spec.cmd.contains("Main.sql"));
    }

    #[test]
    fn every_advertised_language_has_a_spec() {
        for lang in [
            "python",
            "cpp",
            "c",
            "java",
            "kotlin",
            "scala",
            "go",
            "rust",
            "swift",
            "ruby",
            "javascript",
            "typescript",
            "bash",
            "sh",
            "sql",
        ] {
            assert!(lang_spec(lang).is_some(), "missing spec for {lang}");
        }
        assert!(lang_spec("cobol").is_none());
    }

    #[test]
    fn c_and_cpp_use_their_own_source_files() {
        // Regression: C used to read Main.cpp and then invoke gcc.
        assert_eq!(lang_spec("c").unwrap().source, "Main.c");
        assert_eq!(lang_spec("cpp").unwrap().source, "Main.cpp");
        assert!(lang_spec("c").unwrap().cmd.contains("Main.c"));
        assert!(!lang_spec("c").unwrap().cmd.contains("Main.cpp"));
    }

    #[test]
    fn compare_ignores_surrounding_whitespace_only() {
        assert!(compare("1 2 3\n", "1 2 3"));
        assert!(compare("accepted", "  accepted  \n"));
        assert!(!compare("1 2 3", "1  2 3"));
        assert!(!compare("1 2 3", "1 2"));
    }

    fn test_sandbox(scope: &str, subpath: &str) -> SandboxSpec {
        SandboxSpec {
            docker: "docker".into(),
            image: "ceesarcode/sandbox:latest".into(),
            volume: "ceesarcode-runtime".into(),
            scope: scope.into(),
            subpath: subpath.into(),
            workdir: if scope == "job" {
                "/runtime".into()
            } else {
                format!("/runtime/{subpath}")
            },
            memory_mb: 256,
            cpus: 1,
            pids: 128,
            read_only_workspace: false,
            dataset: false,
            checker: false,
        }
    }

    #[test]
    fn docker_argv_locks_down_the_sandbox() {
        let sandbox = test_sandbox("job", "abc");
        let argv = docker_argv(&sandbox, "cq-abc-0", "python3 Main.py");
        let joined = argv.join(" ");
        assert!(joined.contains("--network=none"), "no network isolation");
        assert!(
            joined.contains("--log-driver=none"),
            "daemon logging must be disabled"
        );
        assert!(joined.contains("--read-only"), "rootfs must be read-only");
        assert!(
            joined.contains("--cap-drop=ALL"),
            "capabilities must be dropped"
        );
        assert!(joined.contains("--security-opt=no-new-privileges"));
        assert!(joined.contains("--label=ceesarcode.sandbox=true"));
        assert!(joined.contains("--memory=256m"));
        assert!(joined.contains("--pids-limit=128"));
        assert!(joined.contains("-w /runtime"));
        assert!(joined.ends_with("python3 Main.py"));
    }

    #[test]
    fn job_scope_mounts_only_this_submission() {
        // Regression: the whole runtime volume was mounted, so every concurrent
        // submission could read every other one's files.
        let sandbox = test_sandbox("job", "abc");
        let joined = docker_argv(&sandbox, "cq-abc-0", "python3 Main.py").join(" ");
        assert!(
            joined.contains("volume-subpath=abc"),
            "mount must be scoped to the job: {joined}"
        );
        assert!(
            !joined.contains("-v ceesarcode-runtime:/runtime"),
            "whole-volume mount leaks sibling submissions"
        );

        let shared = test_sandbox("volume", "abc");
        let shared_joined = docker_argv(&shared, "cq-abc-0", "python3 Main.py").join(" ");
        assert!(shared_joined.contains("-v ceesarcode-runtime:/runtime"));
    }

    #[test]
    fn blas_threads_are_pinned() {
        // An unpinned BLAS spawns one thread per host core, which varies results and
        // trips --pids-limit.
        let sandbox = test_sandbox("job", "abc");
        let joined = docker_argv(&sandbox, "cq-abc-0", "python3 Main.py").join(" ");
        for key in [
            "OMP_NUM_THREADS=1",
            "OPENBLAS_NUM_THREADS=1",
            "MKL_NUM_THREADS=1",
            "NUMEXPR_NUM_THREADS=1",
            "PYTHONHASHSEED=0",
        ] {
            assert!(joined.contains(key), "missing {key}: {joined}");
        }
    }

    #[test]
    fn numeric_compare_respects_tolerance() {
        // A correct ML answer must not fail over float formatting.
        assert!(compare_numeric("0.5\n", "0.50001"));
        assert!(compare_numeric("1 2 3", "1.00001 2 3"));
        assert!(!compare_numeric("0.5", "0.6"));
        // Shape changes are failures, not tolerance questions.
        assert!(!compare_numeric("1 2 3", "1 2"));
        assert!(!compare_numeric("1 2", "1 2 3"));
        // A non-numeric answer never matches.
        assert!(!compare_numeric("1 2", "one two"));
    }

    #[test]
    fn dataset_mounts_read_only() {
        let mut sandbox = test_sandbox("job", "abc");
        sandbox.dataset = true;
        let joined = docker_argv(&sandbox, "cq-abc-0", "python3 Main.py").join(" ");
        assert!(
            joined.contains("target=/data,volume-subpath=abc.dataset,readonly"),
            "dataset must be read-only at /data: {joined}"
        );
        assert!(
            !joined.contains("abc/dataset"),
            "writable dataset alias under submission dir must not be mounted: {joined}"
        );

        let plain = test_sandbox("job", "abc");
        let plain_joined = docker_argv(&plain, "cq-abc-0", "python3 Main.py").join(" ");
        assert!(!plain_joined.contains("target=/data"));
    }

    #[test]
    fn resolve_scope_defaults_unknown_to_job() {
        assert_eq!(resolve_scope("job"), "job");
        assert_eq!(resolve_scope("volume"), "volume");
        assert_eq!(resolve_scope("vol"), "job");
        assert_eq!(resolve_scope("VOLUME"), "job");
        assert_eq!(resolve_scope(""), "job");
    }

    #[test]
    fn numeric_compare_rejects_non_finite() {
        assert!(!compare_numeric("nan", "nan"));
        assert!(!compare_numeric("1.0", "nan"));
        assert!(!compare_numeric("nan", "1.0"));
        assert!(!compare_numeric("inf", "inf"));
        assert!(!compare_numeric("inf", "1.0"));
        assert!(!compare_numeric("1.0", "inf"));
        assert!(!compare_numeric("-inf", "-inf"));
        assert!(!compare_numeric("1.0", "-inf"));
    }

    #[test]
    fn sibling_dir_is_outside_submission_dir() {
        let submission = Path::new("/runtime/sub-123");
        let checker = sibling_dir(submission, "checker");
        assert_eq!(checker, Path::new("/runtime/sub-123.checker"));
        assert!(!checker.starts_with(submission));
        assert_eq!(checker.parent(), submission.parent());

        let dataset = sibling_dir(submission, ".dataset");
        assert_eq!(dataset, Path::new("/runtime/sub-123.dataset"));
        assert!(!dataset.starts_with(submission));
    }

    #[test]
    fn checker_sandbox_mounts_only_checker_dir_readonly() {
        let mut sandbox = test_sandbox("job", "abc");
        sandbox.dataset = true;
        sandbox.checker = true;
        sandbox.workdir = "/check".to_string();
        let joined = docker_argv(
            &sandbox,
            "cq-checker-0",
            "python3 /check/checker.py --expected /check/expected.out --actual /check/actual.out",
        )
        .join(" ");
        assert!(joined.contains("target=/check,volume-subpath=abc.checker,readonly"));
        assert!(!joined.contains("target=/runtime"));
        assert!(!joined.contains("target=/data"));

        let candidate = test_sandbox("job", "abc");
        let candidate_joined = docker_argv(&candidate, "cq-abc-0", "python3 Main.py").join(" ");
        assert!(!candidate_joined.contains("target=/check"));
        assert!(!candidate_joined.contains("abc.checker"));
    }

    #[test]
    fn container_name_rejects_injection() {
        let name = container_name_for("a b; --privileged", 3);
        assert_eq!(name, "cq-ab--privileged-3");
        assert!(!name.contains(';'));
        assert!(!name.contains(' '));
    }

    #[test]
    fn validate_rejects_traversal_out_of_runtime() {
        let tmp = std::env::temp_dir();
        let runtime = tmp.join("cq-runtime-test");
        std::fs::create_dir_all(&runtime).unwrap();
        let runtime_str = runtime.to_string_lossy().to_string();

        let ok = runtime.join("sub-1");
        std::fs::create_dir_all(&ok).unwrap();
        assert!(validate_under_runtime(&ok.to_string_lossy(), &runtime_str).is_ok());

        let escaped = format!("{runtime_str}/../etc");
        assert!(
            validate_under_runtime(&escaped, &runtime_str).is_err(),
            "traversal must be rejected"
        );

        std::fs::remove_dir_all(&runtime).ok();
    }

    #[test]
    fn private_cases_use_read_only_source_and_fresh_scratch() {
        let mut sandbox = test_sandbox("job", "abc");
        sandbox.read_only_workspace = true;
        let argv = docker_argv(&sandbox, "cq-abc-0", "python3 Main.py");
        assert!(argv
            .iter()
            .any(|arg| arg.ends_with("target=/runtime,volume-subpath=abc,readonly")));
        assert!(argv.iter().any(|arg| arg.starts_with("--tmpfs=/tmp:")));
    }

    #[test]
    fn incomplete_judge_capture_never_preserves_acceptance() {
        let (status, verdict, _) = judge_capture_failure(CaptureStatus::Truncated).unwrap();
        assert_eq!(status, "WA");
        assert_eq!(worse_verdict("Accepted", verdict), "Rejected");
        let (status, verdict, _) = judge_capture_failure(CaptureStatus::ReadError).unwrap();
        assert_eq!(status, "IE");
        assert_eq!(worse_verdict("Accepted", verdict), "Error");
        assert!(judge_capture_failure(CaptureStatus::Complete).is_none());
    }

    #[test]
    fn stdin_only_inputs_never_enter_submission_directory() -> Result<()> {
        let scratch = std::env::temp_dir().join(format!("cq-stdin-only-{}", std::process::id()));
        std::fs::create_dir(&scratch)?;
        let _guard = TempDirGuard(Some(scratch.clone()));
        let private = scratch.join("stdin-only");
        let submission = scratch.join("submission");
        std::fs::create_dir(&private)?;
        std::fs::create_dir(&submission)?;
        std::fs::write(private.join("01.in"), "first\n")?;
        std::fs::write(private.join("02.in"), "second\n")?;
        std::fs::write(private.join("01.out"), "expected\n")?;
        assert!(
            resolve_public(&scratch).is_none(),
            "legacy executor must refuse this layout"
        );
        let inputs = stage_inputs(&private, &submission, true)?;
        assert_eq!(inputs, [private.join("01.in"), private.join("02.in")]);
        assert_eq!(std::fs::read_to_string(&inputs[0])?, "first\n");
        assert_eq!(std::fs::read_dir(&submission)?.count(), 0);
        Ok(())
    }

    #[test]
    fn read_capped_truncates_but_drains() {
        let big = "x".repeat(MAX_OUTPUT_BYTES * 2);
        let (out, status) = read_capped(big.as_bytes());
        assert_eq!(out.len(), MAX_OUTPUT_BYTES);
        assert_eq!(status, CaptureStatus::Truncated);
        assert_eq!(
            read_capped(&big.as_bytes()[..MAX_OUTPUT_BYTES]).1,
            CaptureStatus::Complete
        );
    }

    #[test]
    fn case_timeout_plenty_and_tight_and_exhausted_and_unbounded() {
        let per_case = Duration::from_secs(10);
        let margin = Duration::from_secs(5);

        // Budget plenty: per-case limit wins.
        assert_eq!(
            case_timeout(per_case, Some(Duration::from_secs(100)), margin),
            Some(Duration::from_secs(10))
        );

        // Budget tight: clamped to remaining - margin.
        assert_eq!(
            case_timeout(per_case, Some(Duration::from_secs(8)), margin),
            Some(Duration::from_secs(3))
        );

        // Budget exhausted at exact margin: no usable time left.
        assert_eq!(
            case_timeout(per_case, Some(Duration::from_secs(5)), margin),
            None
        );

        // Budget below margin: must not underflow, returns None.
        assert_eq!(
            case_timeout(per_case, Some(Duration::from_secs(2)), margin),
            None
        );
        assert_eq!(case_timeout(per_case, Some(Duration::ZERO), margin), None);

        // Deadline 0 (unbounded): per-case limit is unchanged.
        assert_eq!(case_timeout(per_case, None, margin), Some(per_case));
    }

    #[test]
    fn job_deserializes_without_deadline_seconds() {
        let json = r#"{
            "submission_id": "sub-1",
            "submission_dir": "/runtime/sub-1",
            "language": "python"
        }"#;
        let job: Job = serde_json::from_str(json).unwrap();
        assert_eq!(job.deadline_seconds, 0);

        let json_with_deadline = r#"{
            "submission_id": "sub-2",
            "submission_dir": "/runtime/sub-2",
            "language": "python",
            "deadline_seconds": 300
        }"#;
        let job2: Job = serde_json::from_str(json_with_deadline).unwrap();
        assert_eq!(job2.deadline_seconds, 300);
    }

    #[test]
    fn timed_out_outcome_blames_the_candidate_only_for_its_own_limit() {
        // Killed at its own per-case limit: a real time limit on the candidate's code.
        assert_eq!(timed_out_outcome(false), ("TLE", "Rejected"));
        // Killed early because the job budget clamped it: infrastructure, never scored.
        assert_eq!(timed_out_outcome(true), ("IE", "Error"));
    }

    #[test]
    fn worse_verdict_preserves_error_and_non_error_precedence() {
        // Error must never be downgraded by any other verdict.
        assert_eq!(worse_verdict("Error", "Time Limit Exceeded"), "Error");
        assert_eq!(worse_verdict("Error", "Rejected"), "Error");
        assert_eq!(worse_verdict("Error", "Accepted"), "Error");
        assert_eq!(worse_verdict("Error", "Error"), "Error");

        // Error must upgrade every non-Error verdict.
        assert_eq!(worse_verdict("Accepted", "Error"), "Error");
        assert_eq!(worse_verdict("Rejected", "Error"), "Error");
        assert_eq!(worse_verdict("Time Limit Exceeded", "Error"), "Error");

        // Existing non-Error ordering: Time Limit Exceeded > Rejected > Accepted.
        assert_eq!(
            worse_verdict("Accepted", "Time Limit Exceeded"),
            "Time Limit Exceeded"
        );
        assert_eq!(
            worse_verdict("Rejected", "Time Limit Exceeded"),
            "Time Limit Exceeded"
        );
        assert_eq!(
            worse_verdict("Time Limit Exceeded", "Rejected"),
            "Time Limit Exceeded"
        );
        assert_eq!(
            worse_verdict("Time Limit Exceeded", "Accepted"),
            "Time Limit Exceeded"
        );
        assert_eq!(worse_verdict("Accepted", "Rejected"), "Rejected");
        assert_eq!(worse_verdict("Rejected", "Accepted"), "Rejected");
        assert_eq!(worse_verdict("Accepted", "Accepted"), "Accepted");
    }

    #[test]
    fn run_command_with_timeout_bounds_slow_command_and_passes_fast_command() {
        assert!(run_command_with_timeout(
            "true",
            &[],
            Duration::from_secs(2)
        ));
        assert!(!run_command_with_timeout(
            "false",
            &[],
            Duration::from_secs(2)
        ));

        let started = Instant::now();
        let ok = run_command_with_timeout("sleep", &["5"], Duration::from_millis(100));
        let elapsed = started.elapsed();
        assert!(!ok, "timed-out command must return false");
        assert!(
            elapsed < Duration::from_secs(2),
            "timed-out sleep took too long: {elapsed:?}"
        );
    }

    static ENV_LOCK: std::sync::Mutex<()> = std::sync::Mutex::new(());
    static TEST_SEQ: std::sync::atomic::AtomicU64 = std::sync::atomic::AtomicU64::new(0);

    struct EnvGuard {
        _lock: std::sync::MutexGuard<'static, ()>,
        prev_docker: Option<String>,
        prev_runtime: Option<String>,
    }

    impl EnvGuard {
        fn set(docker: &Path, runtime: &Path) -> Self {
            let lock = ENV_LOCK.lock().unwrap_or_else(|e| e.into_inner());
            let prev_docker = std::env::var("CQ_DOCKER").ok();
            let prev_runtime = std::env::var("CQ_RUNTIME_DIR").ok();
            std::env::set_var("CQ_DOCKER", docker);
            std::env::set_var("CQ_RUNTIME_DIR", runtime);
            Self {
                _lock: lock,
                prev_docker,
                prev_runtime,
            }
        }
    }

    impl Drop for EnvGuard {
        fn drop(&mut self) {
            match &self.prev_docker {
                Some(v) => std::env::set_var("CQ_DOCKER", v),
                None => std::env::remove_var("CQ_DOCKER"),
            }
            match &self.prev_runtime {
                Some(v) => std::env::set_var("CQ_RUNTIME_DIR", v),
                None => std::env::remove_var("CQ_RUNTIME_DIR"),
            }
        }
    }

    struct HermeticFixture {
        runtime: PathBuf,
        sub_dir: PathBuf,
        bundle: PathBuf,
        docker: PathBuf,
        log: PathBuf,
        _guard: TempDirGuard,
    }

    fn setup_hermetic_fixture(script_body: &str) -> HermeticFixture {
        use std::os::unix::fs::PermissionsExt;
        let seq = TEST_SEQ.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
        let root =
            std::env::temp_dir().join(format!("cq-fake-docker-{}-{seq}", std::process::id()));
        std::fs::create_dir(&root).unwrap();
        let runtime = root.join("runtime");
        let sub_dir = runtime.join("sub-1");
        let bundle = root.join("bundle");
        let public = bundle.join("public");
        let docker = root.join("fake-docker.sh");
        let log = root.join("docker.log");

        std::fs::create_dir_all(&sub_dir).unwrap();
        std::fs::create_dir_all(&public).unwrap();
        std::fs::write(sub_dir.join("Main.py"), "print(input())\n").unwrap();
        std::fs::write(public.join("01.in"), "hello\n").unwrap();
        std::fs::write(public.join("01.out"), "hello\n").unwrap();

        let full_script = format!(
            "#!/bin/sh\nset -eu\nLOG_FILE=\"{}\"\n{script_body}\n",
            log.display()
        );
        std::fs::write(&docker, full_script).unwrap();
        std::fs::set_permissions(&docker, std::fs::Permissions::from_mode(0o755)).unwrap();

        HermeticFixture {
            runtime,
            sub_dir,
            bundle,
            docker,
            log,
            _guard: TempDirGuard(Some(root)),
        }
    }

    fn base_job(fix: &HermeticFixture, mode: &str) -> Job {
        Job {
            submission_id: "sub-1".into(),
            problem_bundle: fix.bundle.to_string_lossy().to_string(),
            submission_dir: fix.sub_dir.to_string_lossy().to_string(),
            language: "python".into(),
            mode: mode.into(),
            stdin: "hello\n".into(),
            stdin_only: false,
            timeout_seconds: 5,
            deadline_seconds: 0,
            memory_mb: 256,
            cpus: 1,
            pids_limit: 128,
            image: String::new(),
            evaluator: String::new(),
            dataset_dir: String::new(),
        }
    }

    fn execute_fixture(fix: &HermeticFixture, job: &Job) -> Result<ExecutionResult> {
        let _env = EnvGuard::set(&fix.docker, &fix.runtime);
        execute(job)
    }

    #[test]
    fn fake_docker_no_container_never_started_is_infra_error() {
        let fix = setup_hermetic_fixture(
            r#"
echo "$@" >> "$LOG_FILE"
case "$1" in
  run) exit 125 ;;
  *) exit 1 ;;
esac
"#,
        );
        let judge_res = execute_fixture(&fix, &base_job(&fix, "judge"));
        assert!(
            judge_res.is_err(),
            "missing container in judge must be Err, got Ok"
        );
        let run_res = execute_fixture(&fix, &base_job(&fix, "run"));
        assert!(
            run_res.is_err(),
            "missing container in run must be Err, got Ok"
        );

        let cid = "a".repeat(64);
        let fix_created = setup_hermetic_fixture(&format!(
            r#"
echo "$@" >> "$LOG_FILE"
cmd="$1"; shift
case "$cmd" in
  run)
    cidfile=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "--cidfile" ]; then cidfile="$2"; shift 2; continue; fi
      shift
    done
    [ -n "$cidfile" ] && printf '%s\n' "{cid}" > "$cidfile"
    exit 125
    ;;
  inspect)
    printf '{{"Status":"created","StartedAt":"0001-01-01T00:00:00Z","FinishedAt":"0001-01-01T00:00:00Z","Error":"","ExitCode":0}}\n'
    ;;
  rm) exit 0 ;;
esac
"#
        ));
        let res = execute_fixture(&fix_created, &base_job(&fix_created, "judge"));
        assert!(res.is_err(), "never-started container must be Err");
        let log = std::fs::read_to_string(&fix_created.log).unwrap_or_default();
        assert!(
            log.contains(&format!("rm -f -v {cid}")),
            "expected rm -f -v cleanup, log: {log}"
        );
    }

    #[test]
    fn fake_docker_confirmed_125_126_127_remain_candidate_re() {
        let cid = "b".repeat(64);
        for code in [125, 126, 127] {
            let fix = setup_hermetic_fixture(&format!(
                r#"
echo "$@" >> "$LOG_FILE"
cmd="$1"; shift
case "$cmd" in
  run)
    cidfile=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "--cidfile" ]; then cidfile="$2"; shift 2; continue; fi
      shift
    done
    [ -n "$cidfile" ] && printf '%s\n' "{cid}" > "$cidfile"
    exit {code}
    ;;
  inspect)
    printf '{{"Status":"exited","StartedAt":"2026-01-01T00:00:01Z","FinishedAt":"2026-01-01T00:00:02Z","Error":"","ExitCode":{code}}}\n'
    ;;
  rm) exit 0 ;;
esac
"#
            ));
            let _env = EnvGuard::set(&fix.docker, &fix.runtime);
            let res =
                execute(&base_job(&fix, "judge")).expect("confirmed container exit must succeed");
            assert_eq!(res.verdict, "Rejected");
            assert_eq!(res.tests[0].status, "RE");
            let log = std::fs::read_to_string(&fix.log).unwrap_or_default();
            assert!(
                log.contains(&format!("rm -f -v {cid}")),
                "expected rm -f -v cleanup, log: {log}"
            );
        }
    }

    #[test]
    fn fake_docker_valid_stdout_and_stdin_run_and_judge() {
        let cid = "c".repeat(64);
        let fix = setup_hermetic_fixture(&format!(
            r#"
echo "$@" >> "$LOG_FILE"
cmd="$1"; shift
case "$cmd" in
  run)
    cidfile=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "--cidfile" ]; then cidfile="$2"; shift 2; continue; fi
      shift
    done
    [ -n "$cidfile" ] && printf '%s\n' "{cid}" > "$cidfile"
    cat
    exit 0
    ;;
  inspect)
    printf '{{"Status":"exited","StartedAt":"2026-01-01T00:00:01Z","FinishedAt":"2026-01-01T00:00:02Z","Error":"","ExitCode":0}}\n'
    ;;
  rm) exit 0 ;;
esac
"#
        ));
        let _env = EnvGuard::set(&fix.docker, &fix.runtime);
        let run_res = execute(&base_job(&fix, "run")).expect("valid run");
        assert_eq!(run_res.verdict, "Accepted");
        assert_eq!(run_res.stdout, "hello\n");
        assert_eq!(run_res.exit_code, 0);

        let judge_res = execute(&base_job(&fix, "judge")).expect("valid judge");
        assert_eq!(judge_res.verdict, "Accepted");
        assert_eq!(judge_res.tests[0].status, "AC");

        let expected = "x".repeat(MAX_OUTPUT_BYTES);
        std::fs::write(fix.bundle.join("public/01.out"), &expected).unwrap();
        std::fs::write(fix.bundle.join("public/01.in"), format!("{expected}extra")).unwrap();
        let overflow =
            execute(&base_job(&fix, "judge")).expect("output limit is a candidate result");
        assert_eq!(overflow.verdict, "Rejected");
        assert_eq!(overflow.tests[0].status, "WA");
    }

    #[test]
    fn fake_docker_inconsistent_state_is_infra_error() {
        let cid = "d".repeat(64);
        for inspect_json in [
            r#"{"Status":"exited","StartedAt":"2026-01-01T00:00:01Z","FinishedAt":"2026-01-01T00:00:02Z","Error":"","ExitCode":1}"#,
            r#"{"Status":"exited","StartedAt":"2026-01-01T00:00:01Z","FinishedAt":"2026-01-01T00:00:02Z","Error":"oci error","ExitCode":0}"#,
            r#"{"Status":"exited","StartedAt":"2026-01-01T00:00:01Z","FinishedAt":"0001-01-01T00:00:00Z","Error":"","ExitCode":0}"#,
            r#"{"Status":"exited","StartedAt":"2026-01-01T00:00:01Z","FinishedAt":"2026-01-01T00:00:02Z","Error":""}"#,
        ] {
            let fix = setup_hermetic_fixture(&format!(
                r#"
echo "$@" >> "$LOG_FILE"
cmd="$1"; shift
case "$cmd" in
  run)
    cidfile=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "--cidfile" ]; then cidfile="$2"; shift 2; continue; fi
      shift
    done
    [ -n "$cidfile" ] && printf '%s\n' "{cid}" > "$cidfile"
    printf 'hello\n'
    exit 0
    ;;
  inspect) printf '%s\n' '{inspect_json}' ;;
  rm) exit 0 ;;
esac
"#
            ));
            let _env = EnvGuard::set(&fix.docker, &fix.runtime);
            let res = execute(&base_job(&fix, "judge"));
            assert!(
                res.is_err(),
                "inconsistent state {inspect_json} must fail closed"
            );
            let log = std::fs::read_to_string(&fix.log).unwrap_or_default();
            assert!(
                log.contains(&format!("rm -f -v {cid}")),
                "expected cleanup for {inspect_json}"
            );
        }
    }

    #[test]
    fn fake_docker_cleanup_failure_and_invalid_cid_fail_closed() {
        let cid = "e".repeat(64);
        let fix_rm_fail = setup_hermetic_fixture(&format!(
            r#"
echo "$@" >> "$LOG_FILE"
cmd="$1"; shift
case "$cmd" in
  run)
    cidfile=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "--cidfile" ]; then cidfile="$2"; shift 2; continue; fi
      shift
    done
    [ -n "$cidfile" ] && printf '%s\n' "{cid}" > "$cidfile"
    printf 'hello\n'
    exit 0
    ;;
  inspect)
    printf '{{"Status":"exited","StartedAt":"2026-01-01T00:00:01Z","FinishedAt":"2026-01-01T00:00:02Z","Error":"","ExitCode":0}}\n'
    ;;
  rm) exit 1 ;;
esac
"#
        ));
        assert!(
            execute_fixture(&fix_rm_fail, &base_job(&fix_rm_fail, "judge")).is_err(),
            "rm failure must fail closed"
        );

        let fix_bad_cid = setup_hermetic_fixture(
            r#"
echo "$@" >> "$LOG_FILE"
cmd="$1"; shift
case "$cmd" in
  run)
    cidfile=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "--cidfile" ]; then cidfile="$2"; shift 2; continue; fi
      shift
    done
    [ -n "$cidfile" ] && printf '../not-a-64-hex-id\n' > "$cidfile"
    exit 0
    ;;
  inspect|rm) exit 0 ;;
esac
"#,
        );
        assert!(
            execute_fixture(&fix_bad_cid, &base_job(&fix_bad_cid, "judge")).is_err(),
            "invalid cid must fail closed"
        );
        let log = std::fs::read_to_string(&fix_bad_cid.log).unwrap_or_default();
        assert!(
            !log.contains("inspect"),
            "must not inspect invalid cid: {log}"
        );
        assert!(!log.contains("rm "), "must not rm invalid cid: {log}");
    }

    #[test]
    fn fake_docker_checker_requires_a_confirmed_exit_and_explicit_result() {
        let candidate_id = "e".repeat(64);
        let checker_id = "f".repeat(64);
        for (code, report, verdict, status) in [
            (
                1,
                r#"{"ok":true,"message":"CHECKER_TEST_OUTPUT"}"#,
                "Error",
                "IE",
            ),
            (0, "{}", "Error", "IE"),
            (0, r#"{"ok":false}"#, "Rejected", "WA"),
        ] {
            let fix = setup_hermetic_fixture(&format!(
                r#"
echo "$@" >> "$LOG_FILE"
cmd="$1"; shift
case "$cmd" in
  run)
    cidfile=""
    is_checker=0
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --cidfile) cidfile="$2"; shift 2 ;;
        *checker.py*) is_checker=1; shift ;;
        *) shift ;;
      esac
    done
    if [ "$is_checker" -eq 1 ]; then
      printf '%s\n' '{checker_id}' > "$cidfile"
      printf '%s\n' '{report}'
      exit {code}
    fi
    printf '%s\n' '{candidate_id}' > "$cidfile"
    printf 'hello\n'
    exit 0
    ;;
  inspect)
    exit_code=0
    for arg do
      if [ "$arg" = '{checker_id}' ]; then exit_code={code}; fi
    done
    printf '{{"Status":"exited","StartedAt":"2026-01-01T00:00:01Z","FinishedAt":"2026-01-01T00:00:02Z","Error":"","ExitCode":%s}}\n' "$exit_code"
    ;;
  rm) exit 0 ;;
esac
"#
            ));
            let checker_dir = fix.bundle.join("checker");
            std::fs::create_dir_all(&checker_dir).unwrap();
            std::fs::write(checker_dir.join("checker.py"), "print('{}')\n").unwrap();

            let _env = EnvGuard::set(&fix.docker, &fix.runtime);
            let mut job = base_job(&fix, "judge");
            job.evaluator = "metric".into();
            let res = execute(&job).expect("checker result classified");
            assert_eq!(res.verdict, verdict, "checker report {report}");
            assert_eq!(res.tests[0].status, status);
            assert!(
                !res.tests[0].message.contains("CHECKER_TEST_OUTPUT"),
                "checker output leaked into error: {}",
                res.tests[0].message
            );
            let log = std::fs::read_to_string(&fix.log).unwrap_or_default();
            assert!(
                !log.contains("cq-checker-0"),
                "must not use shared cq-checker-0: {log}"
            );
            assert!(
                log.contains("--name cq-sub-1-checker-0"),
                "checker name should include submission id and case: {log}"
            );
        }
    }

    #[test]
    fn timeout_requires_running_state_on_both_sides_of_the_cutoff() {
        let mut state = ContainerState {
            status: "running".into(),
            started_at: "2026-01-01T00:00:01Z".into(),
            finished_at: "0001-01-01T00:00:00Z".into(),
            error: String::new(),
            exit_code: 0,
        };
        assert!(classify_timeout(true, Some(&state)));
        assert!(!classify_timeout(false, Some(&state)));
        assert!(!classify_timeout(true, None));
        state.status = "exited".into();
        assert!(!classify_timeout(true, Some(&state)));
        state.status = "running".into();
        state.started_at = "0001-01-01T00:00:00Z".into();
        assert!(!classify_timeout(true, Some(&state)));
    }

    #[test]
    fn fake_docker_timeout_classification_end_to_end() {
        let cid = "1".repeat(64);
        // Case A: unconfirmed (still "created" before cutoff) => infrastructure error
        let fix_created = setup_hermetic_fixture(&format!(
            r#"
echo "$@" >> "$LOG_FILE"
cmd="$1"; shift
case "$cmd" in
  run)
    cidfile=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "--cidfile" ]; then cidfile="$2"; shift 2; continue; fi
      shift
    done
    [ -n "$cidfile" ] && printf '%s\n' "{cid}" > "$cidfile"
    kill -STOP "$$"
    ;;
  inspect)
    printf '{{"Status":"created","StartedAt":"0001-01-01T00:00:00Z","FinishedAt":"0001-01-01T00:00:00Z","Error":"","ExitCode":0}}\n'
    ;;
  rm) exit 0 ;;
esac
"#
        ));
        let _env1 = EnvGuard::set(&fix_created.docker, &fix_created.runtime);
        let mut job1 = base_job(&fix_created, "run");
        job1.timeout_seconds = 1;
        assert!(execute(&job1).is_err(), "unconfirmed timeout must be Err");
        drop(_env1);

        // Case B: confirmed running before cutoff AND still running at cutoff => candidate TLE
        let fix_running = setup_hermetic_fixture(&format!(
            r#"
echo "$@" >> "$LOG_FILE"
cmd="$1"; shift
case "$cmd" in
  run)
    cidfile=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "--cidfile" ]; then cidfile="$2"; shift 2; continue; fi
      shift
    done
    [ -n "$cidfile" ] && printf '%s\n' "{cid}" > "$cidfile"
    kill -STOP "$$"
    ;;
  inspect)
    printf '{{"Status":"running","StartedAt":"2026-01-01T00:00:01Z","FinishedAt":"0001-01-01T00:00:00Z","Error":"","ExitCode":0}}\n'
    ;;
  rm) exit 0 ;;
esac
"#
        ));
        let _env2 = EnvGuard::set(&fix_running.docker, &fix_running.runtime);
        let mut job2 = base_job(&fix_running, "run");
        job2.timeout_seconds = 1;
        let res2 = execute(&job2).expect("confirmed running timeout must be TLE");
        assert_eq!(res2.verdict, "Time Limit Exceeded");
        let log2 = std::fs::read_to_string(&fix_running.log).unwrap_or_default();
        assert!(
            log2.contains(&format!("rm -f -v {cid}")),
            "expected rm -f -v cleanup, log: {log2}"
        );
    }
}
