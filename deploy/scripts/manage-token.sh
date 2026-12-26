#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage:
  manage-token.sh generate --file /absolute/path --group GROUP
  manage-token.sh rotate   --file /absolute/path --group GROUP

Generate a 256-bit random token with OpenSSL. generate refuses to replace an
existing file; rotate atomically replaces it without retaining the old token.
The installed file has mode 0640 and belongs to GROUP.
EOF
}

action=""
file=""
group=""

if [[ $# -gt 0 && ( $1 == "-h" || $1 == "--help" ) ]]; then
  usage
  exit 0
fi

if [[ $# -lt 1 ]]; then
  usage >&2
  exit 2
fi

case "$1" in
  generate | rotate)
    action="$1"
    shift
    ;;
  *)
    printf 'error: action must be generate or rotate\n' >&2
    usage >&2
    exit 2
    ;;
esac

while [[ $# -gt 0 ]]; do
  case "$1" in
    --file)
      [[ $# -ge 2 ]] || { printf 'error: --file requires a value\n' >&2; exit 2; }
      file="$2"
      shift 2
      ;;
    --group)
      [[ $# -ge 2 ]] || { printf 'error: --group requires a value\n' >&2; exit 2; }
      group="$2"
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

if [[ -z "$file" || -z "$group" ]]; then
  printf 'error: --file and --group are required\n' >&2
  usage >&2
  exit 2
fi
if [[ "$file" != /* ]]; then
  printf 'error: --file must be an absolute path: %s\n' "$file" >&2
  exit 2
fi
if [[ "$action" == "generate" && ( -e "$file" || -L "$file" ) ]]; then
  printf 'error: refusing to overwrite existing file: %s\n' "$file" >&2
  exit 1
fi

file_dir="$(dirname -- "$file")"
file_base="$(basename -- "$file")"
if [[ ! -d "$file_dir" ]]; then
  printf 'error: parent directory does not exist: %s\n' "$file_dir" >&2
  exit 1
fi
if ! command -v openssl >/dev/null 2>&1; then
  printf 'error: openssl is required\n' >&2
  exit 1
fi

umask 077
temp_file="$(mktemp "$file_dir/.${file_base}.tmp.XXXXXXXXXX")"
trap 'if [[ -n "${temp_file:-}" ]]; then rm -f -- "$temp_file" || true; fi' EXIT

openssl rand -hex 32 >"$temp_file"
chgrp -- "$group" "$temp_file"
chmod 0640 "$temp_file"

if [[ "$action" == "generate" ]]; then
  mv -Tn -- "$temp_file" "$file"
  if [[ -e "$temp_file" || -L "$temp_file" ]]; then
    printf 'error: refusing to overwrite a file created during generation: %s\n' "$file" >&2
    exit 1
  fi
else
  mv -fT -- "$temp_file" "$file"
fi
temp_file=""

printf 'Token %s successfully: %s\n' "$([[ "$action" == "generate" ]] && printf generated || printf rotated)" "$file"
