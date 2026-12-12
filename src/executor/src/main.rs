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
    #[serde(default)]
    memory_mb: u64,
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

/// Build the `docker run` argv for one execution. Kept pure so it can be unit tested
/// without a Docker daemon.
fn docker_argv(
    docker: &str,
    image: &str,
    volume: &str,
    workdir_in_container: &str,
    memory_mb: u64,
    container_name: &str,
    cmd: &str,
) -> Vec<String> {
    let mem = format!("{memory_mb}m");
    let cpus = "1";
    let pids = "128";
    vec![
        docker.to_string(),
        "run".into(),
        "--rm".into(),
        "-i".into(),
        "--name".into(),
        container_name.into(),
        "--network=none".into(),
        format!("--memory={mem}"),
        format!("--memory-swap={mem}"),
        format!("--cpus={cpus}"),
        format!("--pids-limit={pids}"),
        "--read-only".into(),
        "--tmpfs=/tmp:rw,size=64m,exec".into(),
        "--cap-drop=ALL".into(),
        "--security-opt=no-new-privileges".into(),
        "-e".into(),
        "HOME=/tmp".into(),
        "-e".into(),
        "TMPDIR=/tmp".into(),
        "-e".into(),
        "GOCACHE=/tmp/go-cache".into(),
        "-e".into(),
        "GOPATH=/tmp/go".into(),
        "-e".into(),
        "GOFLAGS=-mod=mod".into(),
        "-v".into(),
        format!("{volume}:/runtime"),
        "-w".into(),
        workdir_in_container.into(),
        image.into(),
        "sh".into(),
        "-c".into(),
        cmd.into(),
    ]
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
                let _ = Command::new(&docker)
                    .args(["kill", &name])
                    .stdout(Stdio::null())
                    .stderr(Stdio::null())
                    .status();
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

fn execute(job: &Job) -> Result<ExecutionResult> {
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

    let docker = env_or("CQ_DOCKER", "docker");
    let image = env_or("CQ_SANDBOX_IMAGE", "ceesarcode/sandbox:latest");
    let volume = env_or("CQ_SANDBOX_VOLUME", "ceesarcode-runtime");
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
    let workdir = submission_dir.to_string_lossy().to_string();

    if job.mode == "run" {
        return run_mode(
            job, &spec, &docker, &image, &volume, &workdir, timeout, memory_mb,
        );
    }
    judge_mode(
        job, &spec, &docker, &image, &volume, &workdir, timeout, memory_mb,
    )
}

#[allow(clippy::too_many_arguments)]
fn run_mode(
    job: &Job,
    spec: &LangSpec,
    docker: &str,
    image: &str,
    volume: &str,
    workdir: &str,
    timeout: Duration,
    memory_mb: u64,
) -> Result<ExecutionResult> {
    if spec.sql {
        stage_problem_data(&job.problem_bundle, Path::new(workdir))?;
    }
    let name = container_name_for(&job.submission_id, 0);
    let argv = docker_argv(docker, image, volume, workdir, memory_mb, &name, spec.cmd);
    let out = run_container(argv, &job.stdin, timeout, &name)?;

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
                format!("Killed after {}s", timeout.as_secs())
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
    for candidate in [bundle.join("public"), bundle.join("sql").join("public")] {
        if candidate.is_dir() {
            return Some(candidate);
        }
    }
    None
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

#[allow(clippy::too_many_arguments)]
fn judge_mode(
    job: &Job,
    spec: &LangSpec,
    docker: &str,
    image: &str,
    volume: &str,
    workdir: &str,
    timeout: Duration,
    memory_mb: u64,
) -> Result<ExecutionResult> {
    let public = match resolve_public(Path::new(&job.problem_bundle)) {
        Some(p) => p,
        None => return Ok(error_result("Test cases not found")),
    };

    let submission_dir = Path::new(workdir);
    stage_problem_data(&job.problem_bundle, submission_dir)?;
    let inputs = stage_inputs(&public, submission_dir)?;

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
                verdict = "Error";
                continue;
            }
        };

        let container = container_name_for(&job.submission_id, index);
        let argv = docker_argv(
            docker, image, volume, workdir, memory_mb, &container, spec.cmd,
        );
        let out = run_container(argv, &stdin_data, timeout, &container)?;

        if out.timed_out {
            results.push(TestResult {
                name: name.clone(),
                status: "TLE".into(),
                time_ms: out.elapsed_ms,
                message: format!("Killed after {}s", timeout.as_secs()),
            });
            verdict = "Rejected";
            continue;
        }
        if out.exit_code != 0 {
            results.push(TestResult {
                name: name.clone(),
                status: "RE".into(),
                time_ms: out.elapsed_ms,
                message: format!("Runtime error: {}", out.stderr.trim()),
            });
            verdict = "Rejected";
            continue;
        }
        if compare(&expected, &out.stdout) {
            results.push(TestResult {
                name: name.clone(),
                status: "AC".into(),
                time_ms: out.elapsed_ms,
                message: "Test passed successfully".into(),
            });
        } else {
            results.push(TestResult {
                name: name.clone(),
                status: "WA".into(),
                time_ms: out.elapsed_ms,
                message: format!(
                    "Expected: '{}', Got: '{}'",
                    expected.trim(),
                    out.stdout.trim()
                ),
            });
            verdict = "Rejected";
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

    #[test]
    fn docker_argv_locks_down_the_sandbox() {
        let argv = docker_argv(
            "docker",
            "ceesarcode/sandbox:latest",
            "ceesarcode-runtime",
            "/runtime/abc",
            256,
            "cq-abc-0",
            "python3 Main.py",
        );
        let joined = argv.join(" ");
        assert!(joined.contains("--network=none"), "no network isolation");
        assert!(joined.contains("--read-only"), "rootfs must be read-only");
        assert!(
            joined.contains("--cap-drop=ALL"),
            "capabilities must be dropped"
        );
        assert!(joined.contains("--security-opt=no-new-privileges"));
        assert!(joined.contains("--memory=256m"));
        assert!(joined.contains("--pids-limit=128"));
        assert!(joined.contains("-v ceesarcode-runtime:/runtime"));
        assert!(joined.contains("-w /runtime/abc"));
        assert!(joined.ends_with("python3 Main.py"));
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
}
