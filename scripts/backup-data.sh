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

strip_trailing_slashes() {
  local p="$1"
  while [[ "$p" != "/" && "$p" == */ ]]; do
    p="${p%/}"
  done
  printf '%s' "$p"
}

# Collect regular, non-symlink generated archives in $1 matching
# ceesarcode-data-YYYYMMDDTHHMMSSZ.tar.gz, excluding $2 (the current archive name),
# sorted newest-first, using NUL-delimited records.
collect_other_generated_archives() {
  local dir="$1"
  local exclude_name="$2"
  local -a found=()
  local f base

  while IFS= read -r -d '' f; do
    base="$(basename "$f")"
    if [[ "$base" =~ ^ceesarcode-data-[0-9]{8}T[0-9]{6}Z\.tar\.gz$ && "$base" != "$exclude_name" ]]; then
      found+=("$f")
    fi
  done < <(find "$dir" -maxdepth 1 -type f -print0)

  if ((${#found[@]} > 0)); then
    printf '%s\0' "${found[@]}" | LC_ALL=C sort -z -r
  fi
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

data_dir_clean="$(strip_trailing_slashes "$data_dir")"
out_dir_clean="$(strip_trailing_slashes "$out_dir")"

if [[ -L "$data_dir_clean" ]]; then
  echo "refusing symlink data directory: $data_dir_clean" >&2
  exit 1
fi

if [[ ! -d "$data_dir_clean" ]]; then
  echo "data directory does not exist: $data_dir_clean" >&2
  exit 1
fi

if [[ -L "$out_dir_clean" ]]; then
  echo "refusing symlink output directory: $out_dir_clean" >&2
  exit 1
fi

if [[ -e "$out_dir_clean" && ! -d "$out_dir_clean" ]]; then
  echo "output path exists and is not a directory: $out_dir_clean" >&2
  exit 1
fi

if ! [[ "$keep" =~ ^[1-9][0-9]*$ ]]; then
  echo "--keep must be a positive integer (got: $keep)" >&2
  exit 2
fi

timestamp="$(date -u +%Y%m%dT%H%M%SZ)"
archive_name="ceesarcode-data-${timestamp}.tar.gz"
if [[ "$out_dir_clean" == "/" ]]; then
  archive_path="/${archive_name}"
else
  archive_path="${out_dir_clean}/${archive_name}"
fi

if [[ "$dry_run" == true ]]; then
  printf '[dry-run] would ensure output directory: %s\n' "$out_dir_clean"
  printf '[dry-run] would create archive: %s (mode 0600) from %s\n' "$archive_path" "$data_dir_clean"
  if [[ -d "$out_dir_clean" ]]; then
    other_archives=()
    while IFS= read -r -d '' f; do
      other_archives+=("$f")
    done < <(collect_other_generated_archives "$out_dir_clean" "$archive_name")
    keep_others=$((keep - 1))
    if ((${#other_archives[@]} > keep_others)); then
      prune_count=$((${#other_archives[@]} - keep_others))
      printf '[dry-run] would prune %d oldest backup(s) to keep %d\n' "$prune_count" "$keep"
    fi
  fi
  exit 0
fi

mkdir -p "$out_dir_clean"
if [[ -L "$out_dir_clean" || ! -d "$out_dir_clean" ]]; then
  echo "invalid output directory: $out_dir_clean" >&2
  exit 1
fi

umask 077
tmp_archive="$(mktemp "${out_dir_clean}/.ceesarcode-data.XXXXXX")"
trap 'rm -f "$tmp_archive"' EXIT
chmod 0600 "$tmp_archive"

tar -czf "$tmp_archive" -C "$data_dir_clean" .
if [[ -L "$archive_path" || -e "$archive_path" ]]; then
  echo "refusing to overwrite existing archive or symlink: $archive_path" >&2
  exit 1
fi
ln "$tmp_archive" "$archive_path"
rm -f "$tmp_archive"
printf 'created backup: %s\n' "$archive_path"

other_archives=()
while IFS= read -r -d '' f; do
  other_archives+=("$f")
done < <(collect_other_generated_archives "$out_dir_clean" "$archive_name")

keep_others=$((keep - 1))
if ((${#other_archives[@]} > keep_others)); then
  for ((i = keep_others; i < ${#other_archives[@]}; i++)); do
    rm -f -- "${other_archives[$i]}"
    printf 'pruned old backup: %s\n' "${other_archives[$i]}"
  done
fi
