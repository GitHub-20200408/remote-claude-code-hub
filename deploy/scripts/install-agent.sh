#!/usr/bin/env bash
set -euo pipefail

readonly SERVICE_NAME="remote-claude-agent.service"
readonly BINARY_TARGET="/usr/local/bin/remote-claude-agent"
readonly CONFIG_DIR="/etc/remote-claude-agent"
readonly CONFIG_TARGET="$CONFIG_DIR/config.yaml"
readonly TOKEN_TARGET="$CONFIG_DIR/agent.token"
readonly DATA_DIR="/var/lib/remote-claude-agent"
readonly LOG_DIR="/var/log/remote-claude-agent"
readonly UNIT_TARGET="/etc/systemd/system/$SERVICE_NAME"

usage() {
  printf 'usage: %s --binary PATH --config PATH --token-file PATH --user USER [--no-start]\n' "${0##*/}" >&2
}

die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

trim() {
  local value="$1"
  value="${value#"${value%%[![:space:]]*}"}"
  value="${value%"${value##*[![:space:]]}"}"
  printf '%s' "$value"
}

scalar_value=""
parse_scalar() {
  local value
  value="$(trim "$1")"
  if [[ "$value" =~ ^\"([^\"]*)\"[[:space:]]*(#.*)?$ ]]; then
    scalar_value="${BASH_REMATCH[1]}"
  elif [[ "$value" =~ ^\'([^\']*)\'[[:space:]]*(#.*)?$ ]]; then
    scalar_value="${BASH_REMATCH[1]}"
  else
    value="${value%%[[:space:]]#*}"
    scalar_value="$(trim "$value")"
    [[ -n "$scalar_value" ]]
  fi
}

validate_config() {
  local file="$1"
  local line content section="" child_indent=-1 indent raw
  local seen_control_plane=0 seen_security=0
  local seen_url=0 seen_allow_insecure=0 seen_token_file=0
  local url="" allow_insecure="" token_file=""

  [[ -f "$file" && -r "$file" ]] || die "config is not a readable file: $file"
  while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line%$'\r'}"
    [[ "$line" != *$'\t'* ]] || die "config contains tab indentation: $file"
    content="$(trim "$line")"
    [[ -n "$content" && "${content:0:1}" != "#" ]] || continue
    [[ "$content" != "---" && "$content" != "..." ]] || die "multi-document YAML is not supported: $file"

    if [[ "$line" != ' '* ]]; then
      child_indent=-1
      if [[ "$line" =~ ^control_plane:[[:space:]]*(#.*)?$ ]]; then
        ((seen_control_plane == 0)) || die "duplicate control_plane section: $file"
        seen_control_plane=1
        section="control_plane"
      elif [[ "$line" =~ ^security:[[:space:]]*(#.*)?$ ]]; then
        ((seen_security == 0)) || die "duplicate security section: $file"
        seen_security=1
        section="security"
      else
        section=""
      fi
      continue
    fi

    [[ -n "$section" ]] || continue
    content="${line#"${line%%[! ]*}"}"
    indent=$((${#line} - ${#content}))
    if ((child_indent < 0)); then
      child_indent=$indent
    fi
    ((indent >= child_indent)) || die "inconsistent indentation in $section: $file"
    ((indent == child_indent)) || continue

    if [[ "$section" == "control_plane" && "$content" =~ ^url:[[:space:]]+(.+)$ ]]; then
      ((seen_url == 0)) || die "duplicate control_plane.url: $file"
      parse_scalar "${BASH_REMATCH[1]}" || die "invalid control_plane.url scalar: $file"
      url="$scalar_value"
      seen_url=1
    elif [[ "$section" == "control_plane" && "$content" =~ ^allow_insecure:[[:space:]]+(.+)$ ]]; then
      ((seen_allow_insecure == 0)) || die "duplicate control_plane.allow_insecure: $file"
      parse_scalar "${BASH_REMATCH[1]}" || die "invalid control_plane.allow_insecure scalar: $file"
      allow_insecure="$scalar_value"
      seen_allow_insecure=1
    elif [[ "$section" == "security" && "$content" =~ ^token_file:[[:space:]]+(.+)$ ]]; then
      ((seen_token_file == 0)) || die "duplicate security.token_file: $file"
      parse_scalar "${BASH_REMATCH[1]}" || die "invalid security.token_file scalar: $file"
      token_file="$scalar_value"
      seen_token_file=1
    fi
  done < "$file"

  ((seen_url == 1)) || die "control_plane.url is required: $file"
  [[ "$url" =~ ^wss://[^/[:space:]]+(/[^[:space:]]*)?$ ]] || die "control_plane.url must be an absolute wss URL: $file"
  ((seen_allow_insecure == 1)) || die "control_plane.allow_insecure is required: $file"
  [[ "$allow_insecure" == "false" ]] || die "control_plane.allow_insecure must be false: $file"
  ((seen_token_file == 1)) || die "security.token_file is required: $file"
  [[ "$token_file" == "$TOKEN_TARGET" ]] || die "security.token_file must be $TOKEN_TARGET: $file"
}

escape_sed_replacement() {
  local value="$1"
  value="${value//\\/\\\\}"
  value="${value//&/\\&}"
  value="${value//|/\\|}"
  printf '%s' "$value"
}

install_protected_file() {
  local source="$1" target="$2" group="$3"
  if [[ -L "$target" || ( -e "$target" && ! -f "$target" ) ]]; then
    die "refusing non-regular target: $target"
  fi
  if [[ ! -e "$target" ]]; then
    install -o root -g "$group" -m 0640 "$source" "$target"
  else
    printf 'info: preserving existing file %s\n' "$target"
  fi
  chown root:"$group" "$target"
  chmod 0640 "$target"
}

binary_source=""
config_source=""
token_source=""
runtime_user=""
no_start=0
while (($# > 0)); do
  case "$1" in
    --binary|--config|--token-file|--user)
      (($# >= 2)) || { usage; exit 2; }
      option="$1"
      value="$2"
      [[ -n "$value" ]] || die "$option requires a non-empty value"
      case "$option" in
        --binary) binary_source="$value" ;;
        --config) config_source="$value" ;;
        --token-file) token_source="$value" ;;
        --user) runtime_user="$value" ;;
      esac
      shift 2
      ;;
    --no-start)
      no_start=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      usage
      exit 2
      ;;
  esac
done

((EUID == 0)) || die "run as root"
[[ -n "$binary_source" && -n "$config_source" && -n "$token_source" && -n "$runtime_user" ]] || { usage; exit 2; }
for source_path in "$binary_source" "$config_source" "$token_source"; do
  [[ "$source_path" == /* ]] || die "source paths must be absolute: $source_path"
  [[ -f "$source_path" && -r "$source_path" ]] || die "source is not a readable file: $source_path"
done
for command_name in id getent install sed systemctl mktemp; do
  command -v "$command_name" >/dev/null 2>&1 || die "required command not found: $command_name"
done
id "$runtime_user" >/dev/null 2>&1 || die "user does not exist: $runtime_user"
runtime_group="$(id -gn "$runtime_user")"
passwd_entry="$(getent passwd "$runtime_user")"
[[ -n "$passwd_entry" ]] || die "passwd entry not found: $runtime_user"
IFS=: read -r _ _ _ _ _ runtime_home _ <<< "$passwd_entry"
[[ -n "$runtime_home" && "$runtime_home" == /* ]] || die "user home must be a non-empty absolute path: $runtime_user"

script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
unit_template="$script_dir/../systemd/$SERVICE_NAME"
[[ -f "$unit_template" && -r "$unit_template" ]] || die "unit template not found: $unit_template"
for placeholder in RUNTIME_USER RUNTIME_GROUP RUNTIME_HOME; do
  grep -Fq "<$placeholder>" "$unit_template" || die "unit template is missing <$placeholder>"
done

validate_config "$config_source"
if [[ -e "$CONFIG_TARGET" ]]; then
  validate_config "$CONFIG_TARGET"
fi

install -d -o root -g "$runtime_group" -m 0750 "$CONFIG_DIR"
install_protected_file "$config_source" "$CONFIG_TARGET" "$runtime_group"
install_protected_file "$token_source" "$TOKEN_TARGET" "$runtime_group"
install -d -o "$runtime_user" -g "$runtime_group" -m 0700 "$DATA_DIR"
install -d -o "$runtime_user" -g "$runtime_group" -m 0750 "$LOG_DIR"
install -d -o "$runtime_user" -g "$runtime_group" -m 0700 "$DATA_DIR/tmux"
if [[ -e "$BINARY_TARGET" && "$binary_source" -ef "$BINARY_TARGET" ]]; then
  chown root:root "$BINARY_TARGET"
  chmod 0755 "$BINARY_TARGET"
else
  install -o root -g root -m 0755 "$binary_source" "$BINARY_TARGET"
fi

rendered_unit="$(mktemp)"
trap 'rm -f -- "$rendered_unit"' EXIT
escaped_user="$(escape_sed_replacement "$runtime_user")"
escaped_group="$(escape_sed_replacement "$runtime_group")"
escaped_home="$(escape_sed_replacement "$runtime_home")"
sed \
  -e "s|<RUNTIME_USER>|$escaped_user|g" \
  -e "s|<RUNTIME_GROUP>|$escaped_group|g" \
  -e "s|<RUNTIME_HOME>|$escaped_home|g" \
  "$unit_template" > "$rendered_unit"
if grep -Eq '<RUNTIME_(USER|GROUP|HOME)>' "$rendered_unit"; then
  die "unit template rendering failed"
fi
install -o root -g root -m 0644 "$rendered_unit" "$UNIT_TARGET"

systemctl daemon-reload
systemctl enable "$SERVICE_NAME"
if ((no_start == 0)); then
  systemctl restart "$SERVICE_NAME"
fi
printf 'info: agent installation complete%s\n' "$([[ $no_start == 1 ]] && printf ' (service not started)' || true)"
