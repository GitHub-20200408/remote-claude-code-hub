#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage:
  restore-sqlite.sh --db /absolute/database.sqlite3 \
    --backup /absolute/verified-backup.sqlite3 \
    --service-unit NAME.service --yes

Run as root. Verify the backup, stop the service, checkpoint the old database,
and move its db/-wal/-shm files into a unique rollback directory on the same
filesystem. Install the backup and restore the old database's owner/group/mode.
On failure, attempt to restore the old files and restart the old service.
The rollback directory is retained after a successful restore.
EOF
}

db=""
backup=""
service_unit=""
confirmed=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --db)
      [[ $# -ge 2 ]] || { printf 'error: --db requires a value\n' >&2; exit 2; }
      db="$2"
      shift 2
      ;;
    --backup)
      [[ $# -ge 2 ]] || { printf 'error: --backup requires a value\n' >&2; exit 2; }
      backup="$2"
      shift 2
      ;;
    --service-unit)
      [[ $# -ge 2 ]] || { printf 'error: --service-unit requires a value\n' >&2; exit 2; }
      service_unit="$2"
      shift 2
      ;;
    --yes)
      confirmed=1
      shift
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

if [[ -z "$db" || -z "$backup" || -z "$service_unit" ]]; then
  printf 'error: --db, --backup, and --service-unit are required\n' >&2
  usage >&2
  exit 2
fi
if [[ "$db" != /* || "$backup" != /* ]]; then
  printf 'error: --db and --backup must be absolute paths\n' >&2
  exit 2
fi
if (( confirmed != 1 )); then
  printf 'error: --yes is required to confirm service interruption and database replacement\n' >&2
  exit 2
fi
if (( EUID != 0 )); then
  printf 'error: restore-sqlite.sh must run as root\n' >&2
  exit 1
fi
if [[ "$service_unit" == -* || ! "$service_unit" =~ ^[A-Za-z0-9_.@:-]+\.service$ ]]; then
  printf 'error: --service-unit must be a plain .service unit name: %s\n' "$service_unit" >&2
  exit 2
fi
if [[ ! -f "$db" || -L "$db" ]]; then
  printf 'error: --db must be an existing regular file, not a symlink: %s\n' "$db" >&2
  exit 1
fi
if [[ ! -f "$backup" || -L "$backup" ]]; then
  printf 'error: --backup must be a regular file, not a symlink: %s\n' "$backup" >&2
  exit 1
fi
if [[ "$db" -ef "$backup" ]]; then
  printf 'error: --db and --backup must refer to different files\n' >&2
  exit 1
fi
for command_name in python3 systemctl install stat mktemp; do
  if ! command -v "$command_name" >/dev/null 2>&1; then
    printf 'error: required command not found: %s\n' "$command_name" >&2
    exit 1
  fi
done

path_exists() {
  [[ -e "$1" || -L "$1" ]]
}

suffixes=("" "-wal" "-shm")
for suffix in "${suffixes[@]}"; do
  if path_exists "$db$suffix" && [[ ! -f "$db$suffix" || -L "$db$suffix" ]]; then
    printf 'error: database file must be regular and not a symlink: %s\n' "$db$suffix" >&2
    exit 1
  fi
done

db_dir="$(dirname -- "$db")"
db_base="$(basename -- "$db")"
original_owner="$(stat -c '%u:%g' -- "$db")"
original_mode="$(stat -c '%a' -- "$db")"

umask 077
new_db_temp="$(mktemp "$db_dir/.${db_base}.restore-new.XXXXXXXXXX")"
rollback_dir=""
transaction_started=0
new_db_installed=0
completed=0
moved=(0 0 0)

rollback_restore() {
  local failed=0
  local index suffix live_file rollback_file quarantine_dir

  printf 'error: restore failed; attempting to restore original files and restart %s\n' "$service_unit" >&2
  if ! systemctl stop -- "$service_unit"; then
    printf 'error: rollback could not stop %s\n' "$service_unit" >&2
    failed=1
  fi

  quarantine_dir="$rollback_dir/failed-new"
  if (( new_db_installed )); then
    if ! mkdir -p -- "$quarantine_dir"; then
      printf 'error: could not create rollback quarantine directory: %s\n' "$quarantine_dir" >&2
      failed=1
    else
      for suffix in "${suffixes[@]}"; do
        live_file="$db$suffix"
        if path_exists "$live_file"; then
          if ! mv -fT -- "$live_file" "$quarantine_dir/$db_base$suffix"; then
            printf 'error: could not quarantine new database file: %s\n' "$live_file" >&2
            failed=1
          fi
        fi
      done
    fi
  fi

  for index in 2 1 0; do
    if [[ "${moved[$index]}" == "1" ]]; then
      suffix="${suffixes[$index]}"
      live_file="$db$suffix"
      rollback_file="$rollback_dir/$db_base$suffix"
      if path_exists "$live_file"; then
        if ! mkdir -p -- "$quarantine_dir"; then
          printf 'error: could not create rollback quarantine directory: %s\n' "$quarantine_dir" >&2
          failed=1
          continue
        fi
        if ! mv -fT -- "$live_file" "$quarantine_dir/$db_base$suffix"; then
          printf 'error: could not quarantine replacement file: %s\n' "$live_file" >&2
          failed=1
          continue
        fi
      fi
      if ! mv -fT -- "$rollback_file" "$live_file"; then
        printf 'error: could not restore original database file: %s\n' "$rollback_file" >&2
        failed=1
      fi
    fi
  done

  if ! systemctl start -- "$service_unit"; then
    printf 'error: rollback could not restart %s\n' "$service_unit" >&2
    failed=1
  fi
  return "$failed"
}

handle_exit() {
  local status=$?
  trap - EXIT
  if [[ -n "${new_db_temp:-}" ]]; then
    rm -f -- "$new_db_temp" || true
  fi
  if (( status != 0 && transaction_started && ! completed )); then
    if rollback_restore; then
      printf 'Rollback restored the original files and restarted %s; directory retained: %s\n' \
        "$service_unit" "$rollback_dir" >&2
    else
      printf 'error: rollback completed with errors; inspect before retrying: %s\n' "$rollback_dir" >&2
    fi
  fi
  exit "$status"
}
trap handle_exit EXIT

install -m 0600 -- "$backup" "$new_db_temp"

python3 - "$new_db_temp" <<'PY'
import sqlite3
import sys
from urllib.parse import quote

path = sys.argv[1]
connection = None
try:
    uri = "file:" + quote(path, safe="/") + "?mode=ro"
    connection = sqlite3.connect(uri, uri=True)
    integrity_rows = connection.execute("PRAGMA integrity_check").fetchall()
    if integrity_rows != [("ok",)]:
        raise RuntimeError(
            f"integrity_check returned {len(integrity_rows)} non-success result(s)"
        )
    if connection.execute("PRAGMA foreign_key_check").fetchone() is not None:
        raise RuntimeError("foreign_key_check reported at least one violation")
except (sqlite3.Error, RuntimeError) as exc:
    print(f"error: backup verification failed: {exc}", file=sys.stderr)
    sys.exit(1)
finally:
    if connection is not None:
        connection.close()
PY

rollback_dir="$(mktemp -d "$db_dir/.${db_base}.restore-rollback.XXXXXXXXXX")"
transaction_started=1
systemctl stop -- "$service_unit"

python3 - "$db" <<'PY'
import sqlite3
import sys

path = sys.argv[1]
connection = None
try:
    connection = sqlite3.connect(path)
    result = connection.execute("PRAGMA wal_checkpoint(TRUNCATE)").fetchone()
    if result is None or result[0] != 0:
        raise RuntimeError("WAL checkpoint is busy; no database files were moved")
except (sqlite3.Error, RuntimeError) as exc:
    print(f"error: old database checkpoint failed: {exc}", file=sys.stderr)
    sys.exit(1)
finally:
    if connection is not None:
        connection.close()
PY

for index in "${!suffixes[@]}"; do
  suffix="${suffixes[$index]}"
  if path_exists "$db$suffix"; then
    mv -T -- "$db$suffix" "$rollback_dir/$db_base$suffix"
    moved[index]=1
  fi
done

mv -fT -- "$new_db_temp" "$db"
new_db_installed=1
new_db_temp=""
chown -- "$original_owner" "$db"
chmod -- "$original_mode" "$db"
systemctl start -- "$service_unit"

completed=1
printf 'Database restored and service started: %s\n' "$service_unit"
printf 'Rollback directory retained: %s\n' "$rollback_dir"
