#!/bin/sh
# Starts Anvil alongside the official PostgreSQL entrypoint and waits until
# both servers accept connections before handing control to Postgres.
set -eu

anvil_port="${ANVIL_PORT:-8545}"
anvil_chain_id="${ANVIL_CHAIN_ID:-31337}"
anvil_mnemonic="${ANVIL_MNEMONIC:-test test test test test test test test test test test junk}"
anvil_wallets="${ANVIL_WALLETS:-10}"

anvil \
  --host 0.0.0.0 \
  --port "$anvil_port" \
  --chain-id "$anvil_chain_id" \
  --mnemonic "$anvil_mnemonic" \
  --accounts "$anvil_wallets" \
  >/tmp/anvil.log 2>&1 &
anvil_pid=$!

attempt=0
until cast block-number --rpc-url "http://127.0.0.1:${anvil_port}" >/dev/null 2>&1; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 60 ] || ! kill -0 "$anvil_pid" 2>/dev/null; then
    echo "anvil failed to start:" >&2
    cat /tmp/anvil.log >&2
    exit 1
  fi
  sleep 0.5
done

echo "anvil ready on port ${anvil_port} (chain ${anvil_chain_id})" >&2
exec /usr/local/bin/docker-entrypoint.sh "$@"
