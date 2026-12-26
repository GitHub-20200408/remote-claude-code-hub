#!/usr/bin/env bash
set -euo pipefail

readonly SERVICE_NAME="remote-claude-agent.service"
readonly BINARY_TARGET="/usr/local/bin/remote-claude-agent"
readonly CONFIG_DIR="/etc/remote-claude-agent"
readonly CONFIG_FILE="$CONFIG_DIR/config.yaml"
readonly DATA_DIR="/var/lib/remote-claude-agent"
readonly LOG_DIR="/var/log/remote-claude-agent"
readonly UNIT_TARGET="/etc/systemd/system/$SERVICE_NAME"

usage() {
  printf 'usage: %s [--purge]\n' "${0##*/}" >&2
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

agent_id_from_config() {
  local file="$1"
  local line content section="" child_indent=-1 indent raw agent_id=""
  local seen_agent=0 seen_id=0
  while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line%$'\r'}"
    [[ "$line" != *$'\t'* ]] || return 1
    content="$(trim "$line")"
    [[ -z "$content" || "${content:0:1}" == "#" ]] && continue
    if [[ "$line" != ' '* ]]; then
      child_indent=-1
      if [[ "$line" =~ ^agent:[[:space:]]*(#.*)?$ ]]; then
        ((seen_agent == 0)) || return 1
        seen_agent=1
        section="agent"
      else
        section=""
      fi
      continue
    fi
    [[ "$section" == "agent" ]] || continue
    content="${line#"${line%%[! ]*}"}"
    indent=$((${#line} - ${#content}))
    if ((child_indent < 0)); then
      child_indent=$indent
    fi
    ((indent >= child_indent)) || return 1
    ((indent == child_indent)) || continue
    if [[ "$content" =~ ^id:[[:space:]]+(.+)$ ]]; then
      ((seen_id == 0)) || return 1
      raw="$(trim "${BASH_REMATCH[1]}")"
      if [[ "$raw" =~ ^\"([^\"]+)\"[[:space:]]*(#.*)?$ ]]; then
        agent_id="${BASH_REMATCH[1]}"
      elif [[ "$raw" =~ ^\'([^\']+)\'[[:space:]]*(#.*)?$ ]]; then
        agent_id="${BASH_REMATCH[1]}"
      else
        raw="${raw%%[[:space:]]#*}"
        agent_id="$(trim "$raw")"
      fi
      seen_id=1
    fi
  done < "$file"
  ((seen_id == 1)) || return 1
  [[ "$agent_id" =~ ^[A-Za-z0-9_-]+$ ]] || return 1
  printf '%s' "$agent_id"
}

verify_no_agent_tmux_sessions() {
  if [[ ! -r "$CONFIG_FILE" ]]; then
    if [[ -e "$CONFIG_DIR" || -e "$DATA_DIR" || -e "$LOG_DIR" ]]; then
      die "cannot determine the Agent tmux socket without $CONFIG_FILE; purge refused"
    fi
    return
  fi

  local agent_id socket_name output
  agent_id="$(agent_id_from_config "$CONFIG_FILE")" || die "cannot safely parse agent.id; purge refused"
  socket_name="rcch-$agent_id"
  local sockets=()
  shopt -s nullglob
  sockets=("$DATA_DIR"/tmux/tmux-*/"$socket_name" /tmp/tmux-*/"$socket_name")
  shopt -u nullglob
  ((${#sockets[@]} > 0)) || return
  command -v tmux >/dev/null 2>&1 || die "tmux sockets exist but tmux is unavailable; purge refused"

  local socket
  for socket in "${sockets[@]}"; do
    [[ -S "$socket" ]] || continue
    if output="$(LC_ALL=C tmux -S "$socket" list-sessions -F '#{session_name}' 2>&1)"; then
      [[ -z "$output" ]] || die "Agent tmux sessions still exist on $socket; stop them before purge"
    else
      case "$output" in
        *"no server running"*|*"No such file or directory"*|*"Connection refused"*)
          ;;
        *)
          die "cannot verify Agent tmux socket $socket; purge refused: $output"
          ;;
      esac
    fi
  done
}

purge=0
if (($# > 1)); then
  usage
  exit 2
elif (($# == 1)); then
  case "$1" in
    --purge) purge=1 ;;
    -h|--help) usage; exit 0 ;;
    *) usage; exit 2 ;;
  esac
fi
((EUID == 0)) || die "run as root"
command -v systemctl >/dev/null 2>&1 || die "required command not found: systemctl"

if ((purge == 1)); then
  verify_no_agent_tmux_sessions
fi

unit_known=0
if [[ -e "$UNIT_TARGET" ]] || systemctl cat "$SERVICE_NAME" >/dev/null 2>&1; then
  unit_known=1
fi
if ((unit_known == 1)); then
  systemctl stop "$SERVICE_NAME"
  systemctl disable "$SERVICE_NAME"
fi

rm -f -- "$UNIT_TARGET" "$BINARY_TARGET"
systemctl daemon-reload

if ((purge == 1)); then
  if systemctl is-active --quiet "$SERVICE_NAME"; then
    die "service is still active; purge refused"
  fi
  verify_no_agent_tmux_sessions
  rm -rf -- "$CONFIG_DIR" "$DATA_DIR" "$LOG_DIR"
  printf 'info: agent, configuration, data, and logs removed; user, group, workspaces, and Claude history preserved\n'
else
  printf 'info: agent unit and binary removed; configuration, data, logs, tmux, workspaces, and Claude history preserved\n'
fi
