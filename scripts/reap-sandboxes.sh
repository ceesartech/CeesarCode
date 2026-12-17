#!/usr/bin/env bash
set -euo pipefail

# Reap stale CeesarCode sandbox containers (cq-*) older than --max-age-minutes.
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
  echo "--max-age-minutes must be a non-negative integer (got: $max_age_minutes)" >&2
  exit 2
fi

if [[ -z "$name_prefix" || "$name_prefix" == -* ]]; then
  echo "--name-prefix must be a non-empty prefix not starting with '-'" >&2
  exit 2
fi

parse_utc_epoch() {
  local raw="$1"
  local norm="${raw/T/ }"
  norm="${norm%%.*}"
  norm="${norm%%Z*}"
  norm="${norm%% +*}"
  norm="${norm%% UTC*}"
  if date -u -d "$norm" +%s >/dev/null 2>&1; then
    date -u -d "$norm" +%s
  elif date -u -j -f "%Y-%m-%d %H:%M:%S" "$norm" +%s >/dev/null 2>&1; then
    date -u -j -f "%Y-%m-%d %H:%M:%S" "$norm" +%s
  else
    return 1
  fi
}

now_epoch="$(date -u +%s)"
cutoff_seconds=$((max_age_minutes * 60))

while IFS=$'\t' read -r cname created_at; do
  [[ -n "$cname" ]] || continue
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
      printf '[dry-run] would remove stale sandbox container: %s (age: %dm)\n' "$cname" "$age_minutes"
    else
      docker rm -f "$cname" >/dev/null
      printf 'removed stale sandbox container: %s (age: %dm)\n' "$cname" "$age_minutes"
    fi
  fi
done < <(docker ps -a --filter "name=^/${name_prefix}" --format '{{.Names}}\t{{.CreatedAt}}')
