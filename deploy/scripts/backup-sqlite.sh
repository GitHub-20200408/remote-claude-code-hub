#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage:
  backup-sqlite.sh --db /absolute/database.sqlite3 --output-dir /absolute/directory

Create a consistent online backup using Python's sqlite3 backup API. The source
is opened read-only and may remain in WAL mode with concurrent connections.
The backup is verified with integrity_check and foreign_key_check, then installed
with mode 0600 under a name containing its UTC timestamp and this process ID.
EOF
}

db=""
output_dir=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --db)
      [[ $# -ge 2 ]] || { printf 'error: --db requires a value\n' >&2; exit 2; }
      db="$2"
      shift 2
      ;;
    --output-dir)
      [[ $# -ge 2 ]] || { printf 'error: --output-dir requires a value\n' >&2; exit 2; }
      output_dir="$2"
      shift 2
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      printf 'error: unknown argument: %s\n' "$1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [[ -z "$db" || -z "$output_dir" ]]; then
  printf 'error: --db and --output-dir are required\n' >&2
  usage >&2
  exit 2
fi
if [[ "$db" != /* || "$output_dir" != /* ]]; then
  printf 'error: --db and --output-dir must be absolute paths\n' >&2
  exit 2
fi
if [[ ! -f "$db" ]]; then
  printf 'error: source database is not a regular file: %s\n' "$db" >&2
  exit 1
fi
if [[ ! -d "$output_dir" ]]; then
  printf 'error: output directory does not exist: %s\n' "$output_dir" >&2
  exit 1
fi
if ! command -v python3 >/dev/null 2>&1; then
  printf 'error: python3 with the sqlite3 standard-library module is required\n' >&2
  exit 1
fi

umask 077
db_base="$(basename -- "$db")"
temp_file="$(mktemp "$output_dir/.${db_base}.backup.XXXXXXXXXX")"
trap 'if [[ -n "${temp_file:-}" ]]; then rm -f -- "$temp_file" || true; fi' EXIT

python3 - "$db" "$temp_file" <<'PY'
import sqlite3
import sys
from urllib.parse import quote

source_path, destination_path = sys.argv[1:3]
source = None
destination = None
try:
    source_uri = "file:" + quote(source_path, safe="/") + "?mode=ro"
    source = sqlite3.connect(source_uri, uri=True)
    destination = sqlite3.connect(destination_path)
    source.backup(destination)

    integrity_rows = destination.execute("PRAGMA integrity_check").fetchall()
    if integrity_rows != [("ok",)]:
        raise RuntimeError(
            f"integrity_check returned {len(integrity_rows)} non-success result(s)"
        )
    if destination.execute("PRAGMA foreign_key_check").fetchone() is not None:
        raise RuntimeError("foreign_key_check reported at least one violation")
except (sqlite3.Error, RuntimeError) as exc:
    print(f"error: SQLite backup verification failed: {exc}", file=sys.stderr)
    sys.exit(1)
finally:
    if destination is not None:
        destination.close()
    if source is not None:
        source.close()
PY

chmod 0600 "$temp_file"
timestamp="$(date -u +%Y%m%dT%H%M%SZ)"
backup_base="${db_base%.sqlite3}"
final_file="$output_dir/${backup_base}-${timestamp}-$$.sqlite3"

mv -Tn -- "$temp_file" "$final_file"
if [[ -e "$temp_file" || -L "$temp_file" ]]; then
  printf 'error: refusing to overwrite existing backup: %s\n' "$final_file" >&2
  exit 1
fi
temp_file=""

printf 'Backup created and verified: %s\n' "$final_file"
