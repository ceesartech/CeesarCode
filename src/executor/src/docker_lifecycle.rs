use anyhow::{anyhow, bail, Context, Result};
use serde::Deserialize;
use std::io::{Read, Write};
use std::os::unix::fs::DirBuilderExt;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::thread;
use std::time::{Duration, Instant};

/// Cap on captured stdout and stderr per run. A submission that prints without bound is
/// truncated here instead of exhausting this process's memory.
pub const MAX_OUTPUT_BYTES: usize = 64 * 1024;

/// Reserved at the end of a whole-job deadline (and per-container finalization) so
/// state inspection and container removal finish before the caller's backstop.
pub const DEADLINE_CLEANUP_MARGIN: Duration = Duration::from_secs(5);

const WAIT_POLL_INTERVAL: Duration = Duration::from_millis(20);
const INSPECT_POLL_INTERVAL: Duration = Duration::from_millis(100);
const INSPECT_TIMEOUT: Duration = Duration::from_secs(1);

static CID_DIR_SEQ: AtomicU64 = AtomicU64::new(0);

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum CaptureStatus {
    Complete,
    Truncated,
    ReadError,
}

/// A finished container run.
pub struct RunOut {
    pub stdout: String,
    pub stdout_status: CaptureStatus,
    pub stderr: String,
    pub exit_code: i32,
    pub timed_out: bool,
    pub elapsed_ms: u64,
}

pub struct TempDirGuard(pub Option<PathBuf>);

impl Drop for TempDirGuard {
    fn drop(&mut self) {
        if let Some(path) = self.0.take() {
            let _ = std::fs::remove_dir_all(path);
        }
    }
}

#[derive(Debug, Clone, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "PascalCase")]
pub struct ContainerState {
    pub status: String,
    pub started_at: String,
    pub finished_at: String,
    pub error: String,
    pub exit_code: i32,
}

/// Validate that a cidfile contains a plain 64-hex-character daemon container ID.
fn validate_container_id(raw: &str) -> Option<String> {
    let trimmed = raw.trim();
    if trimmed.len() == 64 && trimmed.bytes().all(|b| b.is_ascii_hexdigit()) {
        Some(trimmed.to_string())
    } else {
        None
    }
}

fn is_real_timestamp(ts: &str) -> bool {
    let t = ts.trim();
    !t.is_empty() && !t.starts_with("0001-01-01")
}

/// A container run completed normally only when the daemon confirms it exited with
/// real start/finish timestamps, an empty daemon error, and an exit code matching the
/// normally reaped `docker run` client.
fn verify_completed_state(
    state: &ContainerState,
    client_exit: Option<i32>,
) -> std::result::Result<i32, &'static str> {
    let exit = client_exit.ok_or("docker client terminated by signal")?;
    if state.status != "exited" {
        return Err("container status is not exited");
    }
    if !is_real_timestamp(&state.started_at) {
        return Err("container has no valid StartedAt timestamp");
    }
    if !is_real_timestamp(&state.finished_at) {
        return Err("container has no valid FinishedAt timestamp");
    }
    if !state.error.is_empty() {
        return Err("container state reported daemon error");
    }
    if state.exit_code != exit {
        return Err("container exit code does not match client exit code");
    }
    Ok(state.exit_code)
}

/// Classify a timeout as a candidate Time Limit Exceeded only if the daemon confirmed
/// the container was running before the cutoff AND it is still running at cutoff.
pub fn classify_timeout(
    confirmed_running_before_cutoff: bool,
    cutoff_state: Option<&ContainerState>,
) -> bool {
    confirmed_running_before_cutoff && cutoff_state.is_some_and(is_running)
}

fn is_running(state: &ContainerState) -> bool {
    state.status == "running" && state.error.is_empty() && is_real_timestamp(&state.started_at)
}

fn completion_within_budget<T>(
    status: T,
    observed_at: Instant,
    cutoff: Instant,
) -> Option<(T, Instant)> {
    (observed_at < cutoff).then_some((status, observed_at))
}

/// Read a stream, keeping at most `MAX_OUTPUT_BYTES` but draining the rest so the
/// writer never blocks on a full pipe.
pub fn read_capped<R: Read>(mut r: R) -> (String, CaptureStatus) {
    let mut kept: Vec<u8> = Vec::new();
    let mut buf = [0u8; 8192];
    let mut status = CaptureStatus::Complete;
    loop {
        match r.read(&mut buf) {
            Ok(0) => break,
            Ok(n) => {
                let room = MAX_OUTPUT_BYTES - kept.len();
                if n > room {
                    status = CaptureStatus::Truncated;
                }
                kept.extend_from_slice(&buf[..room.min(n)]);
            }
            Err(err) if err.kind() == std::io::ErrorKind::Interrupted => continue,
            Err(_) => {
                status = CaptureStatus::ReadError;
                break;
            }
        }
    }
    (String::from_utf8_lossy(&kept).to_string(), status)
}

/// Spawn `program` with `args` (stdout/stderr suppressed) and wait up to `timeout`.
/// Returns `true` if the child exited with a zero status, `false` on non-zero exit,
/// spawn failure, or timeout (after killing and reaping the child).
pub fn run_command_with_timeout(program: &str, args: &[&str], timeout: Duration) -> bool {
    if timeout.is_zero() {
        return false;
    }
    let mut child = match Command::new(program)
        .args(args)
        .stdin(Stdio::null())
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

fn join_before<T>(handle: thread::JoinHandle<T>, deadline: Instant) -> Result<T> {
    while !handle.is_finished() {
        let remaining = deadline.saturating_duration_since(Instant::now());
        if remaining.is_zero() {
            bail!("sandbox client stream did not close before deadline");
        }
        thread::sleep(remaining.min(WAIT_POLL_INTERVAL));
    }
    handle
        .join()
        .map_err(|_| anyhow!("sandbox client stream worker failed"))
}

fn run_command_capture_stdout(program: &str, args: &[&str], timeout: Duration) -> Result<String> {
    if timeout.is_zero() {
        bail!("command budget exhausted");
    }
    let mut child = Command::new(program)
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .with_context(|| format!("failed to spawn {program}"))?;

    let child_stdout = child
        .stdout
        .take()
        .ok_or_else(|| anyhow!("no stdout handle"))?;
    let reader = thread::spawn(move || read_capped(child_stdout));

    let deadline = Instant::now() + timeout;
    let status = loop {
        match child.try_wait() {
            Ok(Some(status)) => break status,
            Ok(None) => {
                if Instant::now() >= deadline {
                    let _ = child.kill();
                    let _ = child.wait();
                    bail!("{program} timed out after {}ms", timeout.as_millis());
                }
                let remaining = deadline.saturating_duration_since(Instant::now());
                thread::sleep(remaining.min(Duration::from_millis(20)));
            }
            Err(err) => {
                let _ = child.kill();
                let _ = child.wait();
                return Err(err.into());
            }
        }
    };

    if !status.success() {
        bail!("{program} exited with non-zero status");
    }
    let (stdout, capture_status) = join_before(reader, deadline)?;
    if capture_status != CaptureStatus::Complete {
        bail!("{program} output was incomplete");
    }
    Ok(stdout)
}

fn create_cid_dir() -> Result<(PathBuf, TempDirGuard)> {
    let seq = CID_DIR_SEQ.fetch_add(1, Ordering::Relaxed);
    let dir = std::env::temp_dir().join(format!("cq-cid-{}-{seq}", std::process::id()));
    std::fs::DirBuilder::new()
        .mode(0o700)
        .create(&dir)
        .with_context(|| format!("failed to create cid dir {}", dir.display()))?;
    let cid_path = dir.join("cid");
    Ok((cid_path, TempDirGuard(Some(dir))))
}

fn read_validated_cid(cid_path: &Path) -> Option<String> {
    let raw = std::fs::read_to_string(cid_path).ok()?;
    validate_container_id(&raw)
}

fn inspect_container_state(docker: &str, id: &str, timeout: Duration) -> Result<ContainerState> {
    let out = run_command_capture_stdout(
        docker,
        &[
            "inspect",
            "--type",
            "container",
            "--format",
            "{{json .State}}",
            id,
        ],
        timeout,
    )?;
    serde_json::from_str::<ContainerState>(out.trim())
        .map_err(|_| anyhow!("invalid container state JSON"))
}

fn remove_container(docker: &str, id: &str, timeout: Duration) -> bool {
    run_command_with_timeout(docker, &["rm", "-f", "-v", id], timeout)
}

fn inject_cidfile(mut argv: Vec<String>, cid_path: &Path) -> Result<Vec<String>> {
    if argv.len() < 2 || argv[1] != "run" {
        bail!("invalid docker run argv");
    }
    let cid_str = cid_path.to_string_lossy().into_owned();
    argv.splice(2..2, ["--cidfile".to_string(), cid_str]);
    Ok(argv)
}

pub fn run_container(
    argv: Vec<String>,
    stdin_data: &str,
    timeout: Duration,
    container_name: &str,
) -> Result<RunOut> {
    let (cid_path, _cid_guard) = create_cid_dir()?;
    let run_argv = inject_cidfile(argv, &cid_path)?;
    let docker = run_argv[0].clone();

    let started = Instant::now();
    let exec_cutoff = started + timeout;
    let final_deadline = exec_cutoff + DEADLINE_CLEANUP_MARGIN;

    let mut child = Command::new(&run_argv[0])
        .args(&run_argv[1..])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .with_context(|| format!("failed to start {}", run_argv[0]))?;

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
    });

    let out_reader = thread::spawn(move || read_capped(child_stdout));
    let err_reader = thread::spawn(move || read_capped(child_stderr));

    let mut cached_cid: Option<String> = None;
    let mut confirmed_running = false;
    let mut last_inspect = Instant::now()
        .checked_sub(INSPECT_POLL_INTERVAL)
        .unwrap_or_else(Instant::now);

    let exit_status = loop {
        match child.try_wait() {
            Ok(Some(status)) => break Ok(Some((status, Instant::now()))),
            Err(err) => break Err(err),
            Ok(None) => {
                let now = Instant::now();
                if now >= exec_cutoff {
                    break Ok(None);
                }
                if !confirmed_running {
                    if cached_cid.is_none() {
                        cached_cid = read_validated_cid(&cid_path);
                    }
                    if let Some(ref cid) = cached_cid {
                        if now.duration_since(last_inspect) >= INSPECT_POLL_INTERVAL {
                            last_inspect = now;
                            let inspect_bound = exec_cutoff
                                .saturating_duration_since(now)
                                .min(INSPECT_TIMEOUT);
                            if let Ok(state) = inspect_container_state(&docker, cid, inspect_bound)
                            {
                                confirmed_running =
                                    Instant::now() < exec_cutoff && is_running(&state);
                            }
                        }
                    }
                }
                let sleep_for = exec_cutoff
                    .saturating_duration_since(Instant::now())
                    .min(WAIT_POLL_INTERVAL);
                if !sleep_for.is_zero() {
                    thread::sleep(sleep_for);
                }
            }
        }
    };

    // A late poll cannot prove the client exited within budget. Docker can
    // run remotely, so its wall-clock timestamps cannot resolve this race.
    let completion = exit_status.as_ref().ok().and_then(|exit| {
        let (status, observed_at) = exit.as_ref()?;
        completion_within_budget(status, *observed_at, exec_cutoff)
    });
    if let Some((status, observed_at)) = completion {
        let elapsed_ms = observed_at.duration_since(started).as_millis() as u64;

        let cid = cached_cid.or_else(|| read_validated_cid(&cid_path));
        let Some(cid) = cid else {
            eprintln!(
                "executor: container id missing or invalid after exit; reconciliation_name={container_name}"
            );
            bail!("sandbox container id missing after exit (name={container_name})");
        };

        let inspect_rem = final_deadline
            .saturating_duration_since(Instant::now())
            .min(INSPECT_TIMEOUT);
        let inspect_res = inspect_container_state(&docker, &cid, inspect_rem);

        let rm_rem = final_deadline.saturating_duration_since(Instant::now());
        let rm_ok = remove_container(&docker, &cid, rm_rem);
        if !rm_ok {
            eprintln!("executor: failed to remove container id={cid} name={container_name}");
        }

        let state = inspect_res
            .with_context(|| format!("sandbox state inspection failed (name={container_name})"))?;
        let verified_exit = verify_completed_state(&state, status.code()).map_err(|reason| {
            anyhow!("sandbox did not complete cleanly: {reason} (name={container_name})")
        })?;

        if !rm_ok {
            bail!("sandbox cleanup failed (name={container_name})");
        }

        join_before(writer, final_deadline)?;
        let (stdout, stdout_status) = join_before(out_reader, final_deadline)?;
        let (stderr, _) = join_before(err_reader, final_deadline)?;
        return Ok(RunOut {
            stdout,
            stdout_status,
            stderr,
            exit_code: verified_exit,
            timed_out: false,
            elapsed_ms,
        });
    }

    // Reached execution cutoff without normal client exit.
    let cid = cached_cid.or_else(|| read_validated_cid(&cid_path));
    let inspect_rem = final_deadline
        .saturating_duration_since(Instant::now())
        .min(INSPECT_TIMEOUT);
    let cutoff_state = if matches!(exit_status, Ok(None)) && confirmed_running {
        cid.as_deref()
            .and_then(|id| inspect_container_state(&docker, id, inspect_rem).ok())
    } else {
        None
    };
    let is_candidate_tle = classify_timeout(confirmed_running, cutoff_state.as_ref());

    let _ = child.kill();
    let _ = child.wait();

    // The client may have recorded the ID between the cutoff and being reaped.
    // It is safe to remove that owned container, but not to grade its run.
    let Some(cid) = cid.or_else(|| read_validated_cid(&cid_path)) else {
        eprintln!(
            "executor: container id missing or invalid after client stopped; reconciliation_name={container_name}"
        );
        bail!("sandbox completion not confirmed (name={container_name})");
    };
    let rm_rem = final_deadline.saturating_duration_since(Instant::now());
    let rm_ok = remove_container(&docker, &cid, rm_rem);

    if !rm_ok {
        eprintln!("executor: failed to remove timed-out container id={cid} name={container_name}");
        bail!("sandbox cleanup failed after timeout (name={container_name})");
    }

    exit_status
        .with_context(|| format!("failed waiting on sandbox client (name={container_name})"))?;
    if !is_candidate_tle {
        bail!("sandbox timeout not confirmed as running candidate (name={container_name})");
    }

    join_before(writer, final_deadline)?;
    let (stdout, stdout_status) = join_before(out_reader, final_deadline)?;
    let (stderr, _) = join_before(err_reader, final_deadline)?;
    Ok(RunOut {
        stdout,
        stdout_status,
        stderr,
        exit_code: -1,
        timed_out: true,
        elapsed_ms: timeout.as_millis() as u64,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn successful_exit_observed_at_or_after_cutoff_cannot_be_graded() {
        let before = Instant::now();
        let cutoff = before + Duration::from_millis(5);
        assert_eq!(
            completion_within_budget(0, before, cutoff),
            Some((0, before))
        );
        assert!(completion_within_budget(0, cutoff, cutoff).is_none());
        assert!(completion_within_budget(0, cutoff + Duration::from_millis(1), cutoff).is_none());
    }
}
