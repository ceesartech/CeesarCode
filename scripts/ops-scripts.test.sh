#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
backup_script="${repo_root}/scripts/backup-data.sh"
reap_script="${repo_root}/scripts/reap-sandboxes.sh"

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

assert_eq() {
  local got="$1"
  local want="$2"
  local msg="$3"
  if [[ "$got" != "$want" ]]; then
    printf 'FAIL: %s (got=%q want=%q)\n' "$msg" "$got" "$want" >&2
    exit 1
  fi
}

file_mode() {
  local path="$1"
  if stat -f '%Lp' "$path" >/dev/null 2>&1; then
    stat -f '%Lp' "$path"
  else
    stat -c '%a' "$path"
  fi
}

# --- Test backup-data.sh ---
data_dir="${tmp_dir}/data"
out_dir="${tmp_dir}/backups"
mkdir -p "${data_dir}/problems/demo"
printf 'hello-backup\n' >"${data_dir}/problems/demo/manifest.json"

dry_out="$(bash "$backup_script" --data-dir "$data_dir" --out-dir "$out_dir" --keep 2 --dry-run)"
if [[ -d "$out_dir" ]]; then
  echo "FAIL: --dry-run must not create out_dir" >&2
  exit 1
fi
if [[ "$dry_out" != *"[dry-run]"* ]]; then
  echo "FAIL: --dry-run output missing [dry-run] marker" >&2
  exit 1
fi

bash "$backup_script" --data-dir "$data_dir" --out-dir "$out_dir" --keep 2 >/dev/null
shopt -s nullglob
archives=("${out_dir}"/ceesarcode-data-*.tar.gz)
shopt -u nullglob
assert_eq "${#archives[@]}" "1" "expected 1 backup archive"
assert_eq "$(file_mode "${archives[0]}")" "600" "backup archive permissions must be 0600"

restore_dir="${tmp_dir}/restored"
mkdir -p "$restore_dir"
tar -xzf "${archives[0]}" -C "$restore_dir"
assert_eq "$(cat "${restore_dir}/problems/demo/manifest.json")" "hello-backup" "restored content matches"

# Create three older dummy archives to test --keep 2 rotation.
touch "${out_dir}/ceesarcode-data-20200101T000001Z.tar.gz"
touch "${out_dir}/ceesarcode-data-20200101T000002Z.tar.gz"
touch "${out_dir}/ceesarcode-data-20200101T000003Z.tar.gz"
bash "$backup_script" --data-dir "$data_dir" --out-dir "$out_dir" --keep 2 >/dev/null
shopt -s nullglob
rotated=("${out_dir}"/ceesarcode-data-*.tar.gz)
shopt -u nullglob
assert_eq "${#rotated[@]}" "2" "rotation must keep newest 2 archives"
if [[ -e "${out_dir}/ceesarcode-data-20200101T000001Z.tar.gz" || -e "${out_dir}/ceesarcode-data-20200101T000002Z.tar.gz" ]]; then
  echo "FAIL: oldest archives were not rotated out" >&2
  exit 1
fi

if bash "$backup_script" --data-dir "${tmp_dir}/missing" --out-dir "$out_dir" >/dev/null 2>&1; then
  echo "FAIL: missing data-dir must fail" >&2
  exit 1
fi

# --- Test reap-sandboxes.sh ---
fake_bin="${tmp_dir}/bin"
rm_log="${tmp_dir}/rm.log"
mkdir -p "$fake_bin"

epoch_ago() {
  local mins="$1"
  local now
  now="$(date -u +%s)"
  local target=$((now - mins * 60))
  if date -u -r "$target" '+%Y-%m-%d %H:%M:%S +0000 UTC' >/dev/null 2>&1; then
    date -u -r "$target" '+%Y-%m-%d %H:%M:%S +0000 UTC'
  else
    date -u -d "@${target}" '+%Y-%m-%d %H:%M:%S +0000 UTC'
  fi
}

ts_old_1="$(epoch_ago 120)"
ts_old_2="$(epoch_ago 45)"
ts_fresh="$(epoch_ago 5)"
ts_app="$(epoch_ago 180)"
ts_other="$(epoch_ago 500)"

cat >"${fake_bin}/docker" <<EOF
#!/usr/bin/env bash
set -euo pipefail
case "\${1:-}" in
  ps)
    printf 'cq-old-job-0\t%s\n' "$ts_old_1"
    printf 'cq-old-job-checker-0\t%s\n' "$ts_old_2"
    printf 'cq-fresh-job-1\t%s\n' "$ts_fresh"
    printf 'ceesarcode-app-1\t%s\n' "$ts_app"
    printf 'postgres-unrelated\t%s\n' "$ts_other"
    ;;
  rm)
    shift
    if [[ "\${1:-}" == "-f" ]]; then
      shift
    fi
    printf '%s\n' "\$*" >> "$rm_log"
    ;;
  *)
    echo "unexpected docker command: \$*" >&2
    exit 1
    ;;
esac
EOF
chmod +x "${fake_bin}/docker"

reap_dry="$(PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes 30 --dry-run)"
if [[ -e "$rm_log" ]]; then
  echo "FAIL: reap --dry-run must not call docker rm" >&2
  exit 1
fi
if [[ "$reap_dry" != *"cq-old-job-0"* || "$reap_dry" != *"cq-old-job-checker-0"* ]]; then
  echo "FAIL: reap --dry-run missing stale containers" >&2
  exit 1
fi
if [[ "$reap_dry" == *"cq-fresh-job-1"* || "$reap_dry" == *"ceesarcode-app-1"* || "$reap_dry" == *"postgres-unrelated"* ]]; then
  echo "FAIL: reap --dry-run targeted non-stale or non-sandbox container" >&2
  exit 1
fi

PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes 30 >/dev/null
removed="$(cat "$rm_log")"
assert_eq "$removed" $'cq-old-job-0\ncq-old-job-checker-0' "reap must remove only stale cq- containers"

# Idempotent when no containers match.
rm -f "$rm_log"
cat >"${fake_bin}/docker" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "ps" ]]; then
  exit 0
fi
exit 1
EOF
chmod +x "${fake_bin}/docker"
PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes 30 >/dev/null

echo "ops-scripts.test.sh: all checks passed"
