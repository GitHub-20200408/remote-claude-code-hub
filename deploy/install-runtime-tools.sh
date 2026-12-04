#!/usr/bin/env bash
set -euo pipefail

if [[ "$(uname -s)" != "Linux" ]]; then
  printf 'error: this installer supports Linux only\n' >&2
  exit 1
fi

install_root="$HOME/.local"
bin_dir="$install_root/bin"
skip_system_packages="${RCCH_SKIP_SYSTEM_PACKAGES:-0}"
mkdir -p "$bin_dir"
export PATH="$bin_dir:$PATH"

temporary_dir="$(mktemp -d)"
trap 'rm -rf "$temporary_dir"' EXIT

run_as_root() {
  if [[ "$(id -u)" -eq 0 ]]; then
    "$@"
  elif command -v sudo >/dev/null 2>&1; then
    sudo "$@"
  else
    printf 'error: root privileges are required; install sudo or run as root\n' >&2
    exit 1
  fi
}

install_system_packages() {
  if [[ "$skip_system_packages" == "1" ]]; then
    printf 'info: skipping tmux, stty, Git, and CA package installation\n'
    return
  fi
  if command -v apt-get >/dev/null 2>&1; then
    run_as_root apt-get update
    run_as_root env DEBIAN_FRONTEND=noninteractive apt-get install -y tmux coreutils git curl ca-certificates
  elif command -v dnf >/dev/null 2>&1; then
    run_as_root dnf install -y tmux coreutils git curl ca-certificates
  elif command -v yum >/dev/null 2>&1; then
    run_as_root yum install -y tmux coreutils git curl ca-certificates
  else
    printf 'error: supported package managers are apt-get, dnf, and yum\n' >&2
    exit 1
  fi
}

resolve_go_version() {
  if [[ -n "${GO_VERSION:-}" ]]; then
    if [[ "$GO_VERSION" != go* ]]; then
      GO_VERSION="go$GO_VERSION"
    fi
  else
    local response
    response="$(curl -fsSL https://go.dev/VERSION?m=text)"
    GO_VERSION="${response%%$'\n'*}"
  fi
  if [[ ! "$GO_VERSION" =~ ^go[0-9]+\.[0-9]+(\.[0-9]+)?$ ]]; then
    printf 'error: invalid GO_VERSION %q\n' "$GO_VERSION" >&2
    exit 1
  fi
}

install_go() {
  resolve_go_version
  local architecture
  case "$(uname -m)" in
    x86_64 | amd64) architecture=amd64 ;;
    aarch64 | arm64) architecture=arm64 ;;
    *)
      printf 'error: unsupported Go architecture %s\n' "$(uname -m)" >&2
      exit 1
      ;;
  esac

  local go_dir="$install_root/$GO_VERSION"
  if [[ ! -x "$go_dir/bin/go" ]]; then
    printf 'info: installing %s linux-%s into %s\n' "$GO_VERSION" "$architecture" "$go_dir"
    curl -fsSL "https://go.dev/dl/$GO_VERSION.linux-$architecture.tar.gz" -o "$temporary_dir/go.tar.gz"
    rm -rf "$temporary_dir/go"
    tar -C "$temporary_dir" -xzf "$temporary_dir/go.tar.gz"
    rm -rf "$go_dir"
    mv "$temporary_dir/go" "$go_dir"
  else
    printf 'info: %s is already installed\n' "$GO_VERSION"
  fi
  ln -sfn "$go_dir/bin/go" "$bin_dir/go"
  ln -sfn "$go_dir/bin/gofmt" "$bin_dir/gofmt"
}

install_claude_code() {
  if command -v claude >/dev/null 2>&1; then
    printf 'info: Claude Code is already installed at %s\n' "$(command -v claude)"
    return
  fi
  printf 'info: installing Claude Code with the official installer\n'
  curl -fsSL https://claude.ai/install.sh -o "$temporary_dir/claude-install.sh"
  bash "$temporary_dir/claude-install.sh"
}

configure_path() {
  local profile="$HOME/.profile"
  local marker='# Remote Claude Code Hub runtime tools'
  touch "$profile"
  if ! grep -Fq "$marker" "$profile"; then
    printf '\n%s\nexport PATH="$HOME/.local/bin:$PATH"\n' "$marker" >> "$profile"
  fi
}

verify_installation() {
  printf '\nInstalled runtime tools:\n'
  go version
  go env GOROOT
  if command -v tmux >/dev/null 2>&1; then
    tmux -V
  elif [[ "$skip_system_packages" == "1" ]]; then
    printf 'warning: tmux remains uninstalled because RCCH_SKIP_SYSTEM_PACKAGES=1\n'
  else
    printf 'error: tmux verification failed\n' >&2
    exit 1
  fi
  if command -v stty >/dev/null 2>&1; then
    stty --version
  elif [[ "$skip_system_packages" == "1" ]]; then
    printf 'warning: stty remains uninstalled because RCCH_SKIP_SYSTEM_PACKAGES=1\n'
  else
    printf 'error: stty verification failed\n' >&2
    exit 1
  fi
  claude --version
}

install_system_packages
install_go
install_claude_code
configure_path
verify_installation
