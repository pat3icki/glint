# Live local testing

`tests/` contains the local infrastructure and the reusable Go clients for
live integration testing.

- `Dockerfile` starts **PostgreSQL** and **Anvil** (Foundry) in one container.
  Credentials, ports, chain ID and mnemonic are declared once as `ENV` here.
- `docker-entrypoint.sh` waits for both servers before handing control to
  Postgres.
- Go tests run **on the host** and import
  `github.com/pat3icki/glint/tests` to obtain clients. `config.go` reads the
  `ENV` values from `Dockerfile` (host environment variables override them),
  so changing e.g. `POSTGRES_PASSWORD` in `Dockerfile` is the only change
  needed.

## Running

```sh
make live-up      # build and start PostgreSQL (:5432) + Anvil (:8545)
make live-test    # GLINT_LIVE=1 go test -count=1 -v ./tests/...
make live-down    # stop and remove the container
```

Other packages' tests can use the same services without passing any config:

```go
ctx := context.Background()
eth, err := tests.GetEthClient(ctx)
store, err := tests.GetPostgresClient(ctx)
```

## Exported helpers

All helpers take only `context.Context`; all connection details live in this
package.

| Function | Purpose |
|---|---|
| `GetEthClient(ctx)` | `*ethclient.Client` connected to Anvil |
| `GetPostgresClient(ctx)` | `*storage.Store` connected to Postgres, migrations applied |
| `GetClients(ctx)` | both clients as `*Clients` with `Close()` |
| `GetTransactor(ctx)` | Anvil account transactor derived from `ANVIL_MNEMONIC` |
| `GenerateWallet(ctx)` | new random `Wallet` (`PrivateKey`, `Address`), with `Transactor(ctx)`; **no ETH** until funded |
| `GenerateWallets(ctx)` | `ANVIL_WALLETS` random wallets (default 10, declared in `Dockerfile`); **no ETH** until funded |
| `GenerateWalletFromMnemonic(ctx)` | wallet at `ANVIL_ACCOUNT_INDEX` derived from `ANVIL_MNEMONIC` (`m/44'/60'/0'/0/<index>`); **pre-funded** on Anvil |
| `GenerateWalletsFromMnemonic(ctx)` | `ANVIL_WALLETS` wallets derived from `ANVIL_MNEMONIC`; **all pre-funded** (10,000 ETH each by default on Anvil) |
| `DeployFixture(ctx)` | fresh DB + CollateralToken + GlintDough deployment, collateral/voucher, mint, flavour and contract rows |
| `ResetDatabase(ctx)` | drop live-test schema for isolation |

`Wallet.Transactor(ctx)` builds a `*bind.TransactOpts` signer for any `Wallet`
using the live Anvil chain ID. Random wallets from `GenerateWallet(s)` start
with zero balance; mnemonic-derived wallets match Anvil's dev accounts created
with `--accounts "${ANVIL_WALLETS}"` and are funded automatically.

The `live_test.go` suite runs only when `GLINT_LIVE` is set, so
`go test ./...` stays green without Docker.
