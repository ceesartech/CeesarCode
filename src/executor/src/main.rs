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

use anyhow::{anyhow, bail, Context, Result};
use serde::{Deserialize, Serialize};
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::mpsc;
use std::thread;
use std::time::{Duration, Instant};

/// Cap on captured stdout and stderr per run. A submission that prints without bound is
/// truncated here instead of exhausting this process's memory.
const MAX_OUTPUT_BYTES: usize = 64 * 1024;

const DEFAULT_TIMEOUT_SECONDS: u64 = 10;
const DEFAULT_MEMORY_MB: u64 = 256;
/// Reserved at the end of a whole-job deadline so container kill and removal
/// finish before the caller's backstop terminates the executor process.
const DEADLINE_CLEANUP_MARGIN: Duration = Duration::from_secs(5);
/// Bound each Docker cleanup invocation (`docker kill`, `docker rm -f`) so a wedged
/// daemon cannot hang the watchdog past the whole-job deadline.
const CLEANUP_COMMAND_TIMEOUT: Duration = Duration::from_secs(10);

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

/// A finished container run.
struct RunOut {
    stdout: String,
    stderr: String,
    exit_code: i32,
    timed_out: bool,
    elapsed_ms: u64,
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

struct TempDirGuard(Option<PathBuf>);

impl Drop for TempDirGuard {
    fn drop(&mut self) {
        if let Some(path) = self.0.take() {
            let _ = std::fs::remove_dir_all(path);
        }
    }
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
        "--rm".into(),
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
            argv.push("--mount".into());
            argv.push(format!(
                "type=volume,source={},target=/runtime,volume-subpath={}",
                sandbox.volume, sandbox.subpath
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

/// Read a stream, keeping at most `MAX_OUTPUT_BYTES` but draining the rest so the
/// writer never blocks on a full pipe.
fn read_capped<R: Read>(mut r: R) -> String {
    let mut kept: Vec<u8> = Vec::new();
    let mut buf = [0u8; 8192];
    loop {
        match r.read(&mut buf) {
            Ok(0) => break,
            Ok(n) => {
                if kept.len() < MAX_OUTPUT_BYTES {
                    let room = MAX_OUTPUT_BYTES - kept.len();
                    kept.extend_from_slice(&buf[..room.min(n)]);
                }
            }
            Err(_) => break,
        }
    }
    String::from_utf8_lossy(&kept).to_string()
}

/// Spawn `program` with `args` (stdout/stderr suppressed) and wait up to `timeout`.
/// Returns `true` if the child exited with a zero status, `false` on non-zero exit,
/// spawn failure, or timeout (after killing and reaping the child).
fn run_command_with_timeout(program: &str, args: &[&str], timeout: Duration) -> bool {
    let mut child = match Command::new(program)
        .args(args)
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
    {
        Ok(c) => c,
        Err(err) => {
            eprintln!(
                "executor: failed to spawn {program} {}: {err}",
                args.join(" ")
            );
            return false;
        }
    };

    let deadline = Instant::now() + timeout;
    loop {
        match child.try_wait() {
            Ok(Some(status)) => return status.success(),
            Ok(None) => {
                if Instant::now() >= deadline {
                    eprintln!(
                        "executor: {} {} timed out after {}ms; killing",
                        program,
                        args.join(" "),
                        timeout.as_millis()
                    );
                    let _ = child.kill();
                    let _ = child.wait();
                    return false;
                }
                let remaining = deadline.saturating_duration_since(Instant::now());
                thread::sleep(remaining.min(Duration::from_millis(25)));
            }
            Err(err) => {
                eprintln!(
                    "executor: error waiting on {program} {}: {err}",
                    args.join(" ")
                );
                let _ = child.kill();
                let _ = child.wait();
                return false;
            }
        }
    }
}

fn run_container(
    argv: Vec<String>,
    stdin_data: &str,
    timeout: Duration,
    container_name: &str,
) -> Result<RunOut> {
    let started = Instant::now();
    let mut child = Command::new(&argv[0])
        .args(&argv[1..])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .with_context(|| format!("failed to start {}", argv[0]))?;

    let mut child_stdin = child
        .stdin
        .take()
        .ok_or_else(|| anyhow!("no stdin handle"))?;
    let child_stdout = child
        .stdout
        .take()
        .ok_or_else(|| anyhow!("no stdout handle"))?;
    let child_stderr = child
        .stderr
        .take()
        .ok_or_else(|| anyhow!("no stderr handle"))?;

    // Feed stdin on its own thread: a submission that never reads must not deadlock us.
    let input = stdin_data.to_string();
    let writer = thread::spawn(move || {
        let _ = child_stdin.write_all(input.as_bytes());
        // Dropping the handle closes the pipe, which signals EOF to the program.
    });

    let out_reader = thread::spawn(move || read_capped(child_stdout));
    let err_reader = thread::spawn(move || read_capped(child_stderr));

    // Watchdog: if the container outlives the budget, kill it by name. Killing the
    // container (not just the client) is what actually stops the submission.
    let (done_tx, done_rx) = mpsc::channel::<()>();
    let docker = argv[0].clone();
    let name = container_name.to_string();
    let watchdog = thread::spawn(move || -> bool {
        match done_rx.recv_timeout(timeout) {
            Ok(()) => false,
            Err(_) => {
                let _ =
                    run_command_with_timeout(&docker, &["kill", &name], CLEANUP_COMMAND_TIMEOUT);
                for attempt in 0..3 {
                    let removed = run_command_with_timeout(
                        &docker,
                        &["rm", "-f", &name],
                        CLEANUP_COMMAND_TIMEOUT,
                    );
                    if removed {
                        break;
                    }
                    if attempt < 2 {
                        thread::sleep(Duration::from_millis(200));
                    }
                }
                true
            }
        }
    });

    let status = child.wait()?;
    // Release the watchdog, then learn whether it already fired.
    let _ = done_tx.send(());
    let timed_out = watchdog.join().unwrap_or(false);

    let _ = writer.join();
    let stdout = out_reader.join().unwrap_or_default();
    let stderr = err_reader.join().unwrap_or_default();

    Ok(RunOut {
        stdout,
        stderr,
        exit_code: status.code().unwrap_or(-1),
        timed_out,
        elapsed_ms: started.elapsed().as_millis() as u64,
    })
}

/// Copy a problem's public inputs into the submission directory so the sandbox can read
/// them. Expected outputs (`.out`) are deliberately never copied: a submission that could
/// read them would just print the answer.
fn stage_inputs(problem_public: &Path, submission_dir: &Path) -> Result<Vec<PathBuf>> {
    let inputs_dir = submission_dir.join("inputs");
    std::fs::create_dir_all(&inputs_dir)?;
    let mut staged = Vec::new();
    for entry in std::fs::read_dir(problem_public)? {
        let entry = entry?;
        let path = entry.path();
        match path.extension().and_then(|e| e.to_str()) {
            Some("in") => {
                let name = path
                    .file_name()
                    .ok_or_else(|| anyhow!("input file without a name"))?;
                std::fs::copy(&path, inputs_dir.join(name))?;
                staged.push(path);
            }
            // A SQL problem needs its schema or a prebuilt database inside the sandbox.
            Some("sql") => {
                if path.file_name().and_then(|n| n.to_str()) == Some("schema.sql") {
                    std::fs::copy(&path, submission_dir.join("schema.sql"))?;
                }
            }
            Some("db") => {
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
#[derive(Deserialize, Default)]
#[allow(dead_code)]
struct CheckerReport {
    #[serde(default)]
    ok: bool,
    #[serde(default)]
    score: f64,
    #[serde(default)]
    message: String,
    #[serde(default)]
    flags: Vec<String>,
}

/// Run the problem's trusted checker after the candidate container has exited. The checker
/// sees the private expected output, so it runs in its own short-lived container rather
/// than alongside the submission.
fn run_checker(
    sandbox: &SandboxSpec,
    checker_dir: &Path,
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

    let name = container_name_for("checker", 0);
    let cmd = "python3 /check/checker.py --expected /check/expected.out --actual /check/actual.out";
    let argv = docker_argv(&checker_sandbox, &name, cmd);
    let out = run_container(argv, "", timeout, &name)?;
    if out.timed_out {
        bail!("checker timed out");
    }
    let trimmed = out.stdout.trim();
    let head: String = trimmed.chars().take(200).collect();
    serde_json::from_str(trimmed).with_context(|| format!("checker did not return JSON: {head}"))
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

#[allow(clippy::too_many_arguments)]
fn judge_mode(
    job: &Job,
    spec: &LangSpec,
    sandbox: &SandboxSpec,
    submission_dir: &Path,
    timeout: Duration,
    deadline: Option<Instant>,
) -> Result<ExecutionResult> {
    let public = match resolve_public(Path::new(&job.problem_bundle)) {
        Some(p) => p,
        None => return Ok(error_result("Test cases not found")),
    };

    stage_problem_data(&job.problem_bundle, submission_dir)?;
    let inputs = stage_inputs(&public, submission_dir)?;

    let evaluator = if job.evaluator.is_empty() {
        "exact".to_string()
    } else {
        job.evaluator.clone()
    };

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
        for entry in std::fs::read_dir(&public)? {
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
        let passed = match evaluator.as_str() {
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
                match run_checker(sandbox, dir, &expected, &out.stdout, checker_budget) {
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
            let message = match evaluator.as_str() {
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
    fn read_capped_truncates_but_drains() {
        let big = "x".repeat(MAX_OUTPUT_BYTES * 2);
        let out = read_capped(big.as_bytes());
        assert_eq!(out.len(), MAX_OUTPUT_BYTES);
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
}
