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

# Create three older dummy archives + manual archive to test --keep 2 rotation and manual preservation.
touch "${out_dir}/ceesarcode-data-20200101T000001Z.tar.gz"
touch "${out_dir}/ceesarcode-data-20200101T000002Z.tar.gz"
touch "${out_dir}/ceesarcode-data-20200101T000003Z.tar.gz"
printf 'keep-me\n' >"${out_dir}/ceesarcode-data-manual.tar.gz"
sleep 1
bash "$backup_script" --data-dir "$data_dir" --out-dir "$out_dir" --keep 2 >/dev/null
shopt -s nullglob
rotated=("${out_dir}"/ceesarcode-data-[0-9]*T[0-9]*Z.tar.gz)
shopt -u nullglob
assert_eq "${#rotated[@]}" "2" "rotation must keep newest 2 generated archives"
if [[ -e "${out_dir}/ceesarcode-data-20200101T000001Z.tar.gz" || -e "${out_dir}/ceesarcode-data-20200101T000002Z.tar.gz" ]]; then
  echo "FAIL: oldest archives were not rotated out" >&2
  exit 1
fi
if [[ ! -f "${out_dir}/ceesarcode-data-manual.tar.gz" ]]; then
  echo "FAIL: manual archive must never be deleted by rotation" >&2
  exit 1
fi

# --keep 1 must never delete the newly created archive, even if a future-dated archive exists.
touch "${out_dir}/ceesarcode-data-20990101T000000Z.tar.gz"
sleep 1
out_keep1="$(bash "$backup_script" --data-dir "$data_dir" --out-dir "$out_dir" --keep 1)"
created_keep1="${out_keep1#created backup: }"
created_keep1="${created_keep1%%$'\n'*}"
if [[ ! -f "$created_keep1" ]]; then
  echo "FAIL: --keep 1 deleted the newly created archive: $created_keep1" >&2
  exit 1
fi
if [[ -e "${out_dir}/ceesarcode-data-20990101T000000Z.tar.gz" ]]; then
  echo "FAIL: --keep 1 did not prune the other generated archive" >&2
  exit 1
fi
if [[ ! -f "${out_dir}/ceesarcode-data-manual.tar.gz" ]]; then
  echo "FAIL: manual archive must survive --keep 1" >&2
  exit 1
fi

# Symlink refusal for data_dir and out_dir (including trailing slash).
symlink_data="${tmp_dir}/data-link"
symlink_out="${tmp_dir}/out-link"
ln -s "$data_dir" "$symlink_data"
ln -s "$out_dir" "$symlink_out"
if bash "$backup_script" --data-dir "$symlink_data" --out-dir "$out_dir" >/dev/null 2>&1; then
  echo "FAIL: symlink data-dir must be rejected" >&2
  exit 1
fi
if bash "$backup_script" --data-dir "${symlink_data}/" --out-dir "$out_dir" >/dev/null 2>&1; then
  echo "FAIL: symlink data-dir with trailing slash must be rejected" >&2
  exit 1
fi
if bash "$backup_script" --data-dir "$data_dir" --out-dir "$symlink_out" >/dev/null 2>&1; then
  echo "FAIL: symlink out-dir must be rejected" >&2
  exit 1
fi
if bash "$backup_script" --data-dir "$data_dir" --out-dir "${symlink_out}/" >/dev/null 2>&1; then
  echo "FAIL: symlink out-dir with trailing slash must be rejected" >&2
  exit 1
fi

if bash "$backup_script" --data-dir "${tmp_dir}/missing" --out-dir "$out_dir" >/dev/null 2>&1; then
  echo "FAIL: missing data-dir must fail" >&2
  exit 1
fi

# --- Test reap-sandboxes.sh ---
fake_bin="${tmp_dir}/bin"
rm_log="${tmp_dir}/rm.log"
ps_args_log="${tmp_dir}/ps-args.log"
mkdir -p "$fake_bin"

format_docker_ts() {
  local mins_ago="$1"
  local offset="$2"
  local tz_label="$3"
  python3 - "$mins_ago" "$offset" "$tz_label" <<'PY'
import sys
from datetime import datetime, timedelta, timezone

mins_ago = int(sys.argv[1])
offset = sys.argv[2]
tz_label = sys.argv[3]
sign = 1 if offset[0] == "+" else -1
oh = int(offset[1:3])
om = int(offset[3:5])
tz = timezone(sign * timedelta(hours=oh, minutes=om))
dt = datetime.now(timezone.utc) - timedelta(minutes=mins_ago)
local_dt = dt.astimezone(tz)
print(local_dt.strftime(f"%Y-%m-%d %H:%M:%S {offset} {tz_label}"))
PY
}

ts_old_1="$(format_docker_ts 120 "+0000" "UTC")"
ts_old_2="$(format_docker_ts 45 "+0000" "UTC")"
ts_fresh="$(format_docker_ts 5 "+0000" "UTC")"
ts_app="$(format_docker_ts 180 "+0000" "UTC")"
ts_other="$(format_docker_ts 500 "+0000" "UTC")"
ts_neg_cutoff_stale="$(format_docker_ts 31 "-0700" "PDT")"
ts_pos_cutoff_fresh="$(format_docker_ts 29 "+0200" "CEST")"

cat >"${fake_bin}/docker" <<EOF
#!/usr/bin/env bash
set -euo pipefail
case "\${1:-}" in
  ps)
    printf '%s\n' "\$*" > "$ps_args_log"
    if [[ "\$*" != *"label=ceesarcode.sandbox=true"* ]]; then
      # Simulate Docker returning unlabeled containers if label filter were missing.
      printf 'id-app-0\tceesarcode\t%s\n' "$ts_app"
      printf 'id-app-1\tceesarcode-app-1\t%s\n' "$ts_app"
      printf 'id-metrics\tcq-metrics\t%s\n' "$ts_other"
      exit 0
    fi
    printf 'id-old-0\tcq-old-job-0\t%s\n' "$ts_old_1"
    printf 'id-old-1\tcq-old-job-checker-0\t%s\n' "$ts_old_2"
    printf 'id-neg-stale\tcq-neg-offset\t%s\n' "$ts_neg_cutoff_stale"
    printf 'id-pos-fresh\tcq-pos-offset\t%s\n' "$ts_pos_cutoff_fresh"
    printf 'id-fresh-1\tcq-fresh-job-1\t%s\n' "$ts_fresh"
    printf 'id-app-0\tceesarcode\t%s\n' "$ts_app"
    printf 'id-app-1\tceesarcode-app-1\t%s\n' "$ts_app"
    printf 'id-other\tpostgres-unrelated\t%s\n' "$ts_other"
    ;;
  rm)
    shift
    while [[ \$# -gt 0 ]]; do
      case "\$1" in
        -f | --) shift ;;
        *) break ;;
      esac
    done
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
if [[ "$reap_dry" != *"id-old-0"* || "$reap_dry" != *"id-old-1"* || "$reap_dry" != *"id-neg-stale"* ]]; then
  echo "FAIL: reap --dry-run missing stale containers" >&2
  exit 1
fi
if [[ "$reap_dry" == *"id-pos-fresh"* || "$reap_dry" == *"id-fresh-1"* || "$reap_dry" == *"ceesarcode"* || "$reap_dry" == *"postgres-unrelated"* ]]; then
  echo "FAIL: reap --dry-run targeted non-stale or non-sandbox container" >&2
  exit 1
fi

PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes 30 >/dev/null
removed="$(cat "$rm_log")"
assert_eq "$removed" $'id-old-0\nid-old-1\nid-neg-stale' "reap must remove only stale labeled cq- container IDs"
ps_args="$(cat "$ps_args_log")"
if [[ "$ps_args" != *"label=ceesarcode.sandbox=true"* ]]; then
  echo "FAIL: docker ps must filter by label=ceesarcode.sandbox=true" >&2
  exit 1
fi

# Base-10 parsing for 08 and 010 (would fail/be octal in bash without 10#).
rm -f "$rm_log"
PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes 08 >/dev/null
rm -f "$rm_log"
PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes 010 >/dev/null

# Invalid --max-age-minutes and --name-prefix must exit 2.
for bad_age in 0 00 -5 abc 99999999999999999999; do
  if PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes "$bad_age" >/dev/null 2>&1; then
    echo "FAIL: --max-age-minutes $bad_age must be rejected" >&2
    exit 1
  fi
done
for bad_prefix in ceesarcode postgres "" "-bad" "cq-*"; do
  if PATH="${fake_bin}:$PATH" bash "$reap_script" --name-prefix "$bad_prefix" >/dev/null 2>&1; then
    echo "FAIL: --name-prefix $bad_prefix must be rejected" >&2
    exit 1
  fi
done

# Unrelated cq-metrics without label must not be returned/removed when label filter is used.
rm -f "$rm_log"
cat >"${fake_bin}/docker" <<EOF
#!/usr/bin/env bash
set -euo pipefail
case "\${1:-}" in
  ps)
    if [[ "\$*" == *"label=ceesarcode.sandbox=true"* ]]; then
      exit 0
    fi
    printf 'id-metrics\tcq-metrics\t%s\n' "$ts_other"
    ;;
  rm)
    echo "FAIL: docker rm should not be called for unlabeled cq-metrics" >&2
    exit 1
    ;;
esac
EOF
chmod +x "${fake_bin}/docker"
PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes 30 >/dev/null

# Docker exit 23 failure must fail in BOTH normal and --dry-run modes.
cat >"${fake_bin}/docker" <<'EOF'
#!/usr/bin/env bash
exit 23
EOF
chmod +x "${fake_bin}/docker"
if PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes 30 >/dev/null 2>&1; then
  echo "FAIL: reap must exit non-zero when docker ps exits 23" >&2
  exit 1
fi
if PATH="${fake_bin}:$PATH" bash "$reap_script" --max-age-minutes 30 --dry-run >/dev/null 2>&1; then
  echo "FAIL: reap --dry-run must exit non-zero when docker ps exits 23" >&2
  exit 1
fi

echo "ops-scripts.test.sh: all checks passed"
