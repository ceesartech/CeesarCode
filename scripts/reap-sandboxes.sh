#!/usr/bin/env bash
set -euo pipefail

# Reap stale CeesarCode sandbox containers (cq-* with label ceesarcode.sandbox=true)
# older than --max-age-minutes.
# Never targets the main application container or unrelated Docker containers.
#
# Usage:
#   scripts/reap-sandboxes.sh [--max-age-minutes <N>] [--name-prefix <prefix>] [--dry-run]

max_age_minutes=30
name_prefix="cq-"
dry_run=false

usage() {
  cat <<'EOF'
Usage: reap-sandboxes.sh [--max-age-minutes <N>] [--name-prefix <prefix>] [--dry-run]
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
  --max-age-minutes)
    [[ $# -ge 2 ]] || {
      echo "missing value for --max-age-minutes" >&2
      exit 2
    }
    max_age_minutes="$2"
    shift 2
    ;;
  --name-prefix)
    [[ $# -ge 2 ]] || {
      echo "missing value for --name-prefix" >&2
      exit 2
    }
    name_prefix="$2"
    shift 2
    ;;
  --dry-run)
    dry_run=true
    shift
    ;;
  -h | --help)
    usage
    exit 0
    ;;
  *)
    echo "unknown argument: $1" >&2
    usage >&2
    exit 2
    ;;
  esac
done

if ! [[ "$max_age_minutes" =~ ^[0-9]+$ ]]; then
  echo "--max-age-minutes must be a positive integer (got: $max_age_minutes)" >&2
  exit 2
fi

trimmed_age="${max_age_minutes#"${max_age_minutes%%[!0]*}"}"
if [[ -z "$trimmed_age" ]]; then
  echo "--max-age-minutes must be a positive integer (got: $max_age_minutes)" >&2
  exit 2
fi
if ((${#trimmed_age} > 7)); then
  echo "--max-age-minutes is out of range (got: $max_age_minutes)" >&2
  exit 2
fi
max_age_minutes=$((10#$trimmed_age))
if ((max_age_minutes < 1 || max_age_minutes > 5256000)); then
  echo "--max-age-minutes must be between 1 and 5256000 (got: $max_age_minutes)" >&2
  exit 2
fi

if ! [[ "$name_prefix" =~ ^cq-[A-Za-z0-9_.-]*$ ]]; then
  echo "--name-prefix must start with 'cq-' and contain only [A-Za-z0-9_.-] (got: $name_prefix)" >&2
  exit 2
fi

parse_utc_epoch() {
  local raw="$1"
  python3 - "$raw" <<'PY'
import re
import sys
from datetime import datetime

raw = sys.argv[1].strip()
if not raw:
    sys.exit(1)

# Docker ps {{.CreatedAt}} format: "2026-04-17 12:34:56 -0700 PDT"
m = re.match(r"^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}) ([+-]\d{4})(?:\s+.*)?$", raw)
if m:
    dt = datetime.strptime(f"{m.group(1)} {m.group(2)}", "%Y-%m-%d %H:%M:%S %z")
    print(int(dt.timestamp()))
    sys.exit(0)

# ISO-8601 format (e.g. docker inspect .Created): "2026-04-17T19:34:56.123456789Z"
iso = raw
if iso.endswith("Z"):
    iso = iso[:-1] + "+00:00"
iso = re.sub(r"\.\d+(?=[+-]\d{2}:\d{2}$)", "", iso)
try:
    dt = datetime.fromisoformat(iso)
except ValueError:
    sys.exit(1)
if dt.tzinfo is None:
    sys.exit(1)
print(int(dt.timestamp()))
PY
}

now_epoch="$(date -u +%s)"
cutoff_seconds=$((max_age_minutes * 60))

if ! ps_output="$(docker ps -a --filter "label=ceesarcode.sandbox=true" --filter "name=^/${name_prefix}" --format '{{.ID}}\t{{.Names}}\t{{.CreatedAt}}')"; then
  echo "docker ps failed" >&2
  exit 1
fi

while IFS=$'\t' read -r cid cname created_at; do
  [[ -n "$cid" && -n "$cname" ]] || continue
  # Defense in depth: only touch containers matching the exact sandbox prefix.
  if [[ "$cname" != "${name_prefix}"* ]]; then
    continue
  fi
  if ! created_epoch="$(parse_utc_epoch "$created_at")"; then
    continue
  fi
  age_seconds=$((now_epoch - created_epoch))
  if ((age_seconds >= cutoff_seconds)); then
    age_minutes=$((age_seconds / 60))
    if [[ "$dry_run" == true ]]; then
      printf '[dry-run] would remove stale sandbox container: %s (%s, age: %dm)\n' "$cid" "$cname" "$age_minutes"
    else
      docker rm -f -- "$cid" >/dev/null
      printf 'removed stale sandbox container: %s (%s, age: %dm)\n' "$cid" "$cname" "$age_minutes"
    fi
  fi
done <<<"$ps_output"
