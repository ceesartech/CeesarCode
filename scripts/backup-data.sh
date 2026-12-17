#!/usr/bin/env bash
set -euo pipefail

# Back up the CeesarCode data directory to a compressed tarball (mode 0600)
# and rotate local backups keeping the newest --keep archives.
#
# Usage:
#   scripts/backup-data.sh [--data-dir <dir>] [--out-dir <dir>] [--keep <N>] [--dry-run]
#
# Restore:
#   mkdir -p ./data && tar -xzf <out-dir>/ceesarcode-data-<UTC>.tar.gz -C ./data

data_dir="./data"
out_dir="./backups"
keep=7
dry_run=false

usage() {
  cat <<'EOF'
Usage: backup-data.sh [--data-dir <dir>] [--out-dir <dir>] [--keep <N>] [--dry-run]
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
  --data-dir)
    [[ $# -ge 2 ]] || {
      echo "missing value for --data-dir" >&2
      exit 2
    }
    data_dir="$2"
    shift 2
    ;;
  --out-dir)
    [[ $# -ge 2 ]] || {
      echo "missing value for --out-dir" >&2
      exit 2
    }
    out_dir="$2"
    shift 2
    ;;
  --keep)
    [[ $# -ge 2 ]] || {
      echo "missing value for --keep" >&2
      exit 2
    }
    keep="$2"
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

if [[ ! -d "$data_dir" ]]; then
  echo "data directory does not exist: $data_dir" >&2
  exit 1
fi

if ! [[ "$keep" =~ ^[1-9][0-9]*$ ]]; then
  echo "--keep must be a positive integer (got: $keep)" >&2
  exit 2
fi

timestamp="$(date -u +%Y%m%dT%H%M%SZ)"
archive_name="ceesarcode-data-${timestamp}.tar.gz"
archive_path="${out_dir%/}/${archive_name}"

if [[ "$dry_run" == true ]]; then
  printf '[dry-run] would ensure output directory: %s\n' "$out_dir"
  printf '[dry-run] would create archive: %s (mode 0600) from %s\n' "$archive_path" "$data_dir"
  if [[ -d "$out_dir" ]]; then
    shopt -s nullglob
    existing=("${out_dir%/}"/ceesarcode-data-*.tar.gz)
    shopt -u nullglob
    total_after=$((${#existing[@]} + 1))
    if ((total_after > keep)); then
      prune_count=$((total_after - keep))
      printf '[dry-run] would prune %d oldest backup(s) to keep %d\n' "$prune_count" "$keep"
    fi
  fi
  exit 0
fi

mkdir -p "$out_dir"
tmp_archive="${archive_path}.tmp.$$"
trap 'rm -f "$tmp_archive"' EXIT

umask 077
tar -czf "$tmp_archive" -C "$data_dir" .
chmod 0600 "$tmp_archive"
mv -f "$tmp_archive" "$archive_path"
printf 'created backup: %s\n' "$archive_path"

shopt -s nullglob
backups=("${out_dir%/}"/ceesarcode-data-*.tar.gz)
shopt -u nullglob

if ((${#backups[@]} > keep)); then
  # UTC YYYYMMDDTHHMMSSZ filenames sort chronologically.
  IFS=$'\n' read -r -d '' -a sorted < <(printf '%s\n' "${backups[@]}" | LC_ALL=C sort -r && printf '\0') || true
  for ((i = keep; i < ${#sorted[@]}; i++)); do
    rm -f "${sorted[$i]}"
    printf 'pruned old backup: %s\n' "${sorted[$i]}"
  done
fi
