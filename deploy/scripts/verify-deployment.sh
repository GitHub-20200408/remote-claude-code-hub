#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
deploy_dir="$(cd -- "$script_dir/.." && pwd)"
work_dir=""
writer_pids=()

usage() {
  cat >&2 <<EOF
usage:
  ${0##*/} static
  ${0##*/} self-test
  ${0##*/} live --url https://DOMAIN [--netrc-file PATH] [--http-url http://DOMAIN:PORT]
EOF
}

die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

cleanup() {
  if [[ -n "$work_dir" && -d "$work_dir" ]]; then
    : > "$work_dir/.stop-writers" 2>/dev/null || true
    local pid
    for pid in "${writer_pids[@]}"; do
      kill "$pid" 2>/dev/null || true
    done
    for pid in "${writer_pids[@]}"; do
      wait "$pid" 2>/dev/null || true
    done
    rm -rf -- "$work_dir" || true
  fi
}
trap cleanup EXIT

escape_sed_replacement() {
  local value="$1"
  value="${value//\\/\\\\}"
  value="${value//&/\\&}"
  value="${value//|/\\|}"
  printf '%s' "$value"
}

run_static() {
  (($# == 0)) || { usage; exit 2; }
  local skipped=0 script
  local scripts=()
  shopt -s globstar nullglob
  scripts=("$deploy_dir"/**/*.sh)
  shopt -u globstar nullglob
  ((${#scripts[@]} > 0)) || die "no shell scripts found under $deploy_dir"
  for script in "${scripts[@]}"; do
    bash -n "$script"
    printf 'ok: bash -n %s\n' "${script#"$deploy_dir"/}"
  done

  local unit_templates=()
  shopt -s nullglob
  unit_templates=("$deploy_dir"/systemd/*.service)
  shopt -u nullglob
  ((${#unit_templates[@]} > 0)) || die "no systemd unit templates found"
  if command -v systemd-analyze >/dev/null 2>&1; then
    command -v sed >/dev/null 2>&1 || die "sed is required for systemd template verification"
    local true_path template rendered
    true_path="$(type -P true)" || die "an external true executable is required for systemd verification"
    for template in "${unit_templates[@]}"; do
      rendered="$work_dir/${template##*/}"
      sed -E \
        -e 's|<RUNTIME_USER>|root|g' \
        -e 's|<RUNTIME_GROUP>|root|g' \
        -e 's|<RUNTIME_HOME>|/|g' \
        -e "s|^ExecStart=/usr/local/bin/[^[:space:]]+|ExecStart=$true_path|" \
        "$template" > "$rendered"
      if grep -Eq '<RUNTIME_(USER|GROUP|HOME)>' "$rendered"; then
        die "unrendered runtime placeholders remain in $template"
      fi
      systemd-analyze verify "$rendered"
      printf 'ok: systemd-analyze %s (runtime executable replaced for offline validation)\n' "${template##*/}"
    done
  else
    printf 'skip: systemd-analyze is unavailable; systemd templates were not syntax-checked\n'
    skipped=$((skipped + 1))
  fi

  local nginx_templates=()
  shopt -s nullglob
  nginx_templates=("$deploy_dir"/nginx/*.conf)
  shopt -u nullglob
  ((${#nginx_templates[@]} > 0)) || die "no Nginx templates found"
  if command -v nginx >/dev/null 2>&1; then
    command -v openssl >/dev/null 2>&1 || die "openssl is required to create a temporary certificate for Nginx validation"
    command -v sed >/dev/null 2>&1 || die "sed is required for Nginx template verification"
    local certificate="$work_dir/nginx-test.crt" private_key="$work_dir/nginx-test.key"
    openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=localhost' \
      -keyout "$private_key" -out "$certificate" >/dev/null 2>&1
    : > "$work_dir/empty-htpasswd"
    local escaped_certificate escaped_key escaped_htpasswd
    escaped_certificate="$(escape_sed_replacement "$certificate")"
    escaped_key="$(escape_sed_replacement "$private_key")"
    escaped_htpasswd="$(escape_sed_replacement "$work_dir/empty-htpasswd")"

    local template rendered wrapper prefix
    for template in "${nginx_templates[@]}"; do
      rendered="$work_dir/rendered-${template##*/}"
      wrapper="$work_dir/nginx-${template##*/}"
      prefix="$work_dir/nginx-prefix-${template##*/}"
      mkdir -p "$prefix"
      sed -E \
        -e 's|^([[:space:]]*listen[[:space:]]+)80;|\118080;|' \
        -e 's|^([[:space:]]*listen[[:space:]]+)\[::\]:80;|\1[::]:18080;|' \
        -e 's|^([[:space:]]*listen[[:space:]]+)443 ssl;|\118443 ssl;|' \
        -e 's|^([[:space:]]*listen[[:space:]]+)\[::\]:443 ssl;|\1[::]:18443 ssl;|' \
        -e "s|^([[:space:]]*ssl_certificate[[:space:]]+)[^;]+;|\1\"$escaped_certificate\";|" \
        -e "s|^([[:space:]]*ssl_certificate_key[[:space:]]+)[^;]+;|\1\"$escaped_key\";|" \
        -e "s|^([[:space:]]*auth_basic_user_file[[:space:]]+)[^;]+;|\1\"$escaped_htpasswd\";|" \
        "$template" > "$rendered"
      cat > "$wrapper" <<EOF
worker_processes 1;
pid "$work_dir/nginx-test.pid";
error_log stderr;
events { worker_connections 16; }
http {
    access_log off;
    include "$rendered";
}
EOF
      nginx -t -q -p "$prefix" -c "$wrapper"
      printf 'ok: nginx -t %s (temporary TLS and authentication fixtures)\n' "${template##*/}"
    done
  else
    printf 'skip: nginx is unavailable; Nginx templates were not syntax-checked\n'
    skipped=$((skipped + 1))
  fi

  if ((skipped > 0)); then
    printf 'static verification finished with %d skipped optional tool check(s)\n' "$skipped"
  else
    printf 'static verification passed\n'
  fi
}

run_self_test() {
  (($# == 0)) || { usage; exit 2; }
  command -v python3 >/dev/null 2>&1 || die "python3 with sqlite3 support is required for self-test"
  local backup_script="$script_dir/backup-sqlite.sh"
  [[ -f "$backup_script" && -r "$backup_script" ]] || die "backup script not found: $backup_script"

  local database="$work_dir/source.sqlite3" backup_dir="$work_dir/backups"
  mkdir -p "$backup_dir"
  python3 - "$database" <<'PY'
import sqlite3
import sys

path = sys.argv[1]
connection = sqlite3.connect(path)
try:
    mode = connection.execute("PRAGMA journal_mode=WAL").fetchone()[0]
    if mode.lower() != "wal":
        raise RuntimeError(f"could not enable WAL mode: {mode}")
    connection.execute("CREATE TABLE expected_entries (id INTEGER PRIMARY KEY, payload TEXT NOT NULL)")
    connection.execute("CREATE TABLE writer_activity (writer INTEGER NOT NULL, sequence INTEGER NOT NULL, PRIMARY KEY (writer, sequence))")
    connection.executemany(
        "INSERT INTO expected_entries(id, payload) VALUES (?, printf('row-%d:%d', ?, ?))",
        ((row_id, row_id, row_id * 17) for row_id in range(1, 201)),
    )
    connection.commit()
finally:
    connection.close()
PY

  local writer
  for writer in 1 2 3 4; do
    python3 - "$database" "$work_dir/writer-$writer.ready" "$work_dir/.stop-writers" "$writer" <<'PY' &
import os
import sqlite3
import sys
import time

path, ready_path, stop_path, writer = sys.argv[1:4] + [int(sys.argv[4])]
connection = sqlite3.connect(path, timeout=30)
sequence = 0
deadline = time.monotonic() + 15
try:
    connection.execute("PRAGMA busy_timeout=30000")
    while not os.path.exists(stop_path) and time.monotonic() < deadline:
        sequence += 1
        with connection:
            connection.execute(
                "INSERT INTO writer_activity(writer, sequence) VALUES (?, ?)",
                (writer, sequence),
            )
        if sequence == 1:
            open(ready_path, "wb").close()
        time.sleep(0.005)
finally:
    connection.close()
PY
    writer_pids+=("$!")
  done

  local attempt all_ready pid
  all_ready=0
  for ((attempt = 0; attempt < 200; attempt++)); do
    all_ready=1
    for writer in 1 2 3 4; do
      [[ -f "$work_dir/writer-$writer.ready" ]] || all_ready=0
    done
    for pid in "${writer_pids[@]}"; do
      kill -0 "$pid" 2>/dev/null || die "a concurrent SQLite writer exited before backup"
    done
    ((all_ready == 1)) && break
    sleep 0.05
  done
  ((all_ready == 1)) || die "timed out waiting for concurrent SQLite writers"

  bash "$backup_script" --db "$database" --output-dir "$backup_dir"
  : > "$work_dir/.stop-writers"
  for pid in "${writer_pids[@]}"; do
    if ! wait "$pid"; then
      die "a concurrent SQLite writer failed"
    fi
  done
  writer_pids=()

  local backups=()
  shopt -s nullglob
  backups=("$backup_dir"/*.sqlite3)
  shopt -u nullglob
  ((${#backups[@]} == 1)) || die "expected exactly one SQLite backup, found ${#backups[@]}"
  [[ -f "${backups[0]}" ]] || die "backup is not a regular file"

  python3 - "${backups[0]}" <<'PY'
import sqlite3
import sys
from urllib.parse import quote

path = sys.argv[1]
uri = "file:" + quote(path, safe="/") + "?mode=ro"
connection = sqlite3.connect(uri, uri=True)
try:
    integrity = connection.execute("PRAGMA integrity_check").fetchall()
    if integrity != [("ok",)]:
        raise RuntimeError(f"backup integrity_check failed: {integrity}")
    if connection.execute("PRAGMA foreign_key_check").fetchone() is not None:
        raise RuntimeError("backup foreign_key_check failed")
    row_count = connection.execute("SELECT COUNT(*) FROM expected_entries").fetchone()[0]
    if row_count != 200:
        raise RuntimeError(f"backup has {row_count} expected rows, want 200")
    bad_rows = connection.execute(
        "SELECT COUNT(*) FROM expected_entries WHERE payload <> printf('row-%d:%d', id, id * 17)"
    ).fetchone()[0]
    if bad_rows:
        raise RuntimeError(f"backup contains {bad_rows} rows with incorrect payloads")
    activity_count = connection.execute("SELECT COUNT(*) FROM writer_activity").fetchone()[0]
    if activity_count < 4:
        raise RuntimeError("backup does not contain committed rows from all concurrent writers")
    print(f"self-test passed: consistent WAL backup, {row_count} expected rows, correct payloads, {activity_count} concurrent-write rows")
finally:
    connection.close()
PY
}

run_live() {
  local url="" netrc_file="" http_origin=""
  while (($# > 0)); do
    case "$1" in
      --url|--netrc-file|--http-url)
        (($# >= 2)) || { usage; exit 2; }
        if [[ "$1" == "--url" ]]; then
          url="$2"
        elif [[ "$1" == "--netrc-file" ]]; then
          netrc_file="$2"
        else
          http_origin="$2"
        fi
        shift 2
        ;;
      *) usage; exit 2 ;;
    esac
  done
  [[ -n "$url" ]] || { usage; exit 2; }
  [[ "$url" =~ ^https://([A-Za-z0-9.-]+|\[[0-9A-Fa-f:]+\])(:[0-9]+)?/?$ ]] || die "--url must be exactly an HTTPS origin such as https://hub.example.com"
  if [[ -z "$http_origin" ]]; then
    http_origin="http://${url#https://}"
  fi
  [[ "$http_origin" =~ ^http://([A-Za-z0-9.-]+|\[[0-9A-Fa-f:]+\])(:[0-9]+)?/?$ ]] || die "--http-url must be exactly an HTTP origin such as http://hub.example.com:8080"
  http_origin="${http_origin%/}"
  if [[ -n "$netrc_file" ]]; then
    [[ -f "$netrc_file" && -r "$netrc_file" ]] || die "netrc file is not readable: $netrc_file"
  fi
  command -v curl >/dev/null 2>&1 || die "curl is required for live verification"

  local https_origin="${url%/}"
  local curl_options=(
    --disable --silent --show-error --fail
    --connect-timeout 10 --max-time 30
    --proto '=https' --proto-redir '=https' --tlsv1.2
  )
  if [[ -n "$netrc_file" ]]; then
    curl_options+=(--netrc-file "$netrc_file")
  fi

  local health_body
  health_body="$(curl "${curl_options[@]}" "$https_origin/api/v1/health")"
  grep -Eq '"status"[[:space:]]*:[[:space:]]*"ok"' <<< "$health_body" || die "HTTPS health response does not report status ok"
  grep -Eq '"service"[[:space:]]*:[[:space:]]*"control-plane"' <<< "$health_body" || die "HTTPS health response is not from control-plane"
  printf 'ok: strict TLS HTTPS health check\n'

  local frontend_body
  frontend_body="$(curl "${curl_options[@]}" "$https_origin/")"
  grep -Eq '<title>[[:space:]]*Remote Claude Code Hub[[:space:]]*</title>' <<< "$frontend_body" || die "frontend title was not found at the HTTPS origin"
  printf 'ok: strict TLS HTTPS frontend check\n'

  local redirect_result status redirect_url
  redirect_result="$(curl --disable --silent --show-error \
    --connect-timeout 10 --max-time 30 --proto '=http' \
    --output /dev/null --write-out '%{http_code} %{redirect_url}' \
    "$http_origin/")"
  status="${redirect_result%% *}"
  redirect_url="${redirect_result#* }"
  case "$status" in
    301|302|303|307|308) ;;
    *) die "HTTP endpoint returned $status instead of an HTTPS redirect" ;;
  esac
  [[ "$redirect_url" == "$https_origin" || "$redirect_url" == "$https_origin/" ]] || die "HTTP redirect does not target the requested HTTPS origin"
  printf 'ok: HTTP redirects to HTTPS without sending netrc credentials\n'
  printf 'live verification passed\n'
}

(($# > 0)) || { usage; exit 2; }
mode="$1"
shift
case "$mode" in
  static|self-test)
    work_dir="$(mktemp -d)"
    case "$mode" in
      static) run_static "$@" ;;
      self-test) run_self_test "$@" ;;
    esac
    ;;
  live)
    run_live "$@"
    ;;
  *)
    usage
    exit 2
    ;;
esac
