#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
E2E_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"
COMPOSE_FILE="$E2E_DIR/docker-compose.yml"
CA_CERT="$E2E_DIR/.generated/certs/ca.crt"
LOGS_OUT="$E2E_DIR/.generated/compose-logs.txt"

if ! command -v node >/dev/null 2>&1 || ! command -v pnpm >/dev/null 2>&1; then
  nvm_root="${NVM_DIR:-$HOME/.nvm}"
  for nvm_bin in "$nvm_root"/versions/node/v24*/bin "$nvm_root"/versions/node/*/bin; do
    if [[ -x "$nvm_bin/node" && -x "$nvm_bin/pnpm" ]]; then
      export PATH="$nvm_bin:$PATH"
      break
    fi
  done
fi

compose() {
  docker compose -f "$COMPOSE_FILE" "$@"
}

dump_logs() {
  mkdir -p "$E2E_DIR/.generated"
  compose logs --no-color > "$LOGS_OUT" 2>&1 || true
  echo "Wrote compose logs to $LOGS_OUT" >&2
}

mode="full"
case "${1:-}" in
  --up-only)
    mode="up-only"
    shift
    ;;
  --down-only)
    mode="down-only"
    shift
    ;;
esac

if [[ "$mode" != "full" && "$#" -gt 0 ]]; then
  echo "Unexpected arguments for --${mode}: $*" >&2
  exit 2
fi

if [[ "$mode" == "down-only" ]]; then
  compose down -v --remove-orphans
  exit 0
fi

cleanup() {
  local exit_code=$?
  trap - EXIT INT TERM
  if [[ "$exit_code" -ne 0 ]]; then
    dump_logs
  fi
  compose down -v --remove-orphans || true
  exit "$exit_code"
}

if [[ "$mode" == "full" ]]; then
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
fi

wait_for_stack() {
  local deadline=$((SECONDS + 90))
  local endpoints=(
    "http://127.0.0.1:19999/healthz"
    "https://auth.who.localhost:18443/api/health"
    "https://auth.who.localhost:18443/.well-known/openid-configuration"
    "https://app.who.localhost:18443/healthz"
  )

  for url in "${endpoints[@]}"; do
    while true; do
      if [[ "$url" == https://* ]]; then
        if curl -fsS --cacert "$CA_CERT" \
          --resolve "app.who.localhost:18443:127.0.0.1" \
          --resolve "auth.who.localhost:18443:127.0.0.1" \
          --max-time 5 "$url" >/dev/null 2>&1; then
          break
        fi
      else
        if curl -fsS --max-time 5 "$url" >/dev/null 2>&1; then
          break
        fi
      fi

      if (( SECONDS >= deadline )); then
        echo "Timed out after 90s waiting for $url" >&2
        if [[ "$mode" == "up-only" ]]; then
          dump_logs
        fi
        return 1
      fi
      sleep 1
    done
  done
}

node "$E2E_DIR/scripts/prepare.mjs"
rm -f "$LOGS_OUT"
compose up -d --build
wait_for_stack

if [[ "$mode" == "up-only" ]]; then
  echo "E2E stack is ready."
  exit 0
fi

if [[ ! -d "$E2E_DIR/node_modules" ]]; then
  pnpm --dir "$E2E_DIR" install --frozen-lockfile
fi

export NODE_EXTRA_CA_CERTS="$CA_CERT"
pnpm --dir "$E2E_DIR" exec playwright test "$@"
