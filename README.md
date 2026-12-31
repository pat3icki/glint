<p align="center">
  <img src="assets/glint-logo.png" alt="Glint" width="360">
</p>

<h1 align="center">Glint Protocol</h1>

<p align="center"><strong>The surest way to redeem your Web3 rewards.</strong></p>

<p align="center">
  <img alt="Version" src="https://img.shields.io/badge/version-0.96.8--beta-orange">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white">
  <img alt="Solidity" src="https://img.shields.io/badge/Solidity-0.8.24-363636?logo=solidity">
  <img alt="License" src="https://img.shields.io/badge/license-MIT-blue">
</p>

Glint is a Web3 rewards vaulting system. An organisation locks the reward asset — ERC-20 tokens or NFTs — and in turn mints a **Voucher**. A voucher can be a short off-chain code or an on-chain NFT, depending on the flavour.

Every voucher is fully collateralised before it reaches a recipient. There is no promise of a reward: the asset is already locked in a smart contract, and the voucher is the claim on it.

---

## Table of contents

- [Overview](#overview)
- [How it works](#how-it-works)
- [Architecture](#architecture)
- [Implementation status](#implementation-status)
- [Repository layout](#repository-layout)
- [GlintDough](#glintdough)
- [Backend](#backend)
- [HTTP API](#http-api)
- [Voucher formats](#voucher-formats)
- [Getting started](#getting-started)
- [Extending Glint](#extending-glint)
- [Documentation](#documentation)
- [Status and license](#status-and-license)

---

## Overview

Glint provides a secure, decentralised bridge between project treasuries and user reward distributions. By leveraging locked vault smart contracts, Glint ensures that reward campaigns are fully backed by assets before vouchers are distributed — eliminating trust assumptions for end users and streamlining campaign management for Web3 organisations.

The protocol is built around three ideas:

- **Backed, not promised.** Vouchers only exist after the underlying asset has been locked.
- **Redeemable by anyone.** Holders verify and claim rewards directly from the vault.
- **Extensible by flavour.** New reward mechanics are added as self-contained plugins, not as changes to the core database or API.

---

## How it works

```mermaid
flowchart LR
    O[Organisation] -->|mints vouchers| V[Vault contract]
    V -->|locks collateral| L[(Locked assets)]
    V -->|issues voucher| R[Recipient]
    R -->|redeems| V
    V -->|releases collateral| R
```

### For organisations (campaign creators)

1. **Create a vault.** Configure a campaign vault or deploy a flavour contract, select the asset type and specify total reward amounts.
2. **Register reward types.** Add the collateral asset and the voucher denominations the campaign will issue.
3. **Mint vouchers.** Choose between string vouchers or NFT vouchers based on the distribution strategy. Minting pulls the backing collateral into the vault.
4. **Distribute.** Share vouchers with community members or campaign participants.

### For voucher recipients

1. **Access the portal.** Open the Glint Redemption Portal and connect a Web3 wallet.
2. **Present the voucher.** Enter a voucher code or present an NFT voucher.
3. **Redeem.** Confirm the claim transaction. The vault burns the voucher and transfers the underlying reward directly to the wallet.

---

## Architecture

Glint's architecture is built around three layers:

| Layer | Responsibility |
|---|---|
| **Vault layer** | Smart contracts that securely hold ERC-20 tokens and ERC-721/1155 NFTs during a campaign lifecycle, and mint or burn claim vouchers. |
| **Voucher engine** | Generates and validates vouchers, decodes on-chain events, maintains derived state, and enforces schema and expiry constraints. |
| **Redemption portal** | A streamlined interface for users to verify voucher integrity and execute on-chain claim transactions. |

The Go backend exposes the vault and voucher engine through a plugin-based EVM indexing framework and a small HTTP API. The contract side ships with **GlintDough**, a reference flavour for collateral-backed ERC-1155 gift cards.

---

## Implementation status

Glint is pre-1.0 and under active development. The current tree implements the contract, indexing and read-API foundations; the string-voucher and portal layers are still planned.

| Capability | Status |
|---|---|
| `GlintDough` ERC-1155 collateral-backed voucher contract | ✅ Implemented |
| `GiftCardPaymaster` ERC-4337 verifying paymaster | ✅ Implemented |
| Plugin-based EVM event indexing | ✅ Implemented |
| PostgreSQL store and derived entity state | ✅ Implemented |
| JSON Schema generation from ABIs | ✅ Implemented |
| HTTP flavour lookup and read-only contract calls | ✅ Implemented |
| 21-character string vouchers | 🚧 Planned |
| Redemption portal UI | 🚧 Planned |
| NFT-collateral vault flavours | 🚧 Planned |

---

## Repository layout

```
glint/
├── contract/                  Solidity contracts and Hardhat tooling
│   ├── src/glint/dough.sol    GlintDough — ERC-1155 collateral-backed vouchers
│   ├── src/paymaster/         GiftCardPaymaster — ERC-4337 sponsorship
│   └── out/                   ABI, bytecode and generated Go bindings
├── flavours/
│   └── glintdough/            Reference blockchain.Plugin implementation
├── models/                    Shared voucher and organisation models
├── pkg/
│   ├── abischema/             ABI → JSON Schema generator
│   └── blockchain/            Plugin framework, schema and ingest pipeline
├── server/                    Gin HTTP API
├── storage/                   Public Store API, PostgreSQL migrations, cache and sqlc queries
├── technicals/                Internal design notes (not tracked)
├── VERSION                    Current protocol version
└── go.mod                     Go 1.25 module
```

---

## GlintDough

`GlintDough` is the reference vault flavour. It is an ERC-1155 multi-token contract that issues crypto gift cards:

- **Voucher type = ERC-1155 token ID.** Each type records its collateral token, denomination, creation fee and active status.
- **1:1 collateral.** Minting pulls `denomination × quantity` of the registered ERC-20 into the contract; the contract holds it until redemption.
- **Role-based control.** `DEFAULT_ADMIN_ROLE` manages collateral tokens, voucher types, fees, pausing and roles. `MINTER_ROLE` can mint.
- **Safe redemption.** Holders call `redeem` or `redeemTo`; the voucher is burned and the collateral is released with `SafeERC20`.
- **Operational safety.** `Pausable`, `ReentrancyGuard` and `SafeERC20` are inherited throughout.
- **Physical cards.** Card serial hashes and checksums can be registered on-chain via `PhysicalCardRegistered`.

### Core functions

| Area | Functions |
|---|---|
| Collateral registry | `addCollateralToken`, `activateCollateralToken`, `deactivateCollateralToken`, `getToken`, `getTokenByAddress`, `exists`, `existsByAddress` |
| Voucher types | `addVoucher`, `toggleVoucher`, `vouchers`, `nextTokenId` |
| Minting | `mint`, `mintBatch` |
| Redemption | `redeem`, `redeemTo` |
| Administration | `setFeesAddress`, `pause`, `unpause`, `grantMinterRole` |

### Minting via `Deployer`

`flavours/glintdough.Deployer` implements `simulated.Flavour` and drives the full on-chain flow:

1. `Depolyed` deploys the contract with `DeployConstructor` (metadata URI and fees address, defaulting to the transactor's address) and returns the plugin and deployment transaction.
2. `AddCollateralToken(key, addr, symbol, decimals)` idempotently registers the ERC-20 collateral (`addCollateralToken`) and creates a voucher type (`addVoucher`) backed by it, with denomination `100 × 10^decimals` and creation fees `1 × 10^decimals`; the new token ID is recorded in `Deployer.TokenID`.
3. `Mint(quantity, recipients)` grants `MINTER_ROLE`, approves the collateral ERC-20 for `(denomination + creationFees) × quantity × len(recipients)`, and calls `mint` once per recipient (`mintBatch` accepts only one `to`). Set `Commit` (or call `SetCommit`) to `backend.Commit` when using a simulated backend so dependent transactions are mined before the next call reads state.

```go
d := &glintdough.Deployer{
	Transact:    auth,
	Client:      client,
	Constructor: glintdough.DeployConstructor{URI: "ipfs://glintdough"},
	Commit:      func() error { backend.Commit(); return nil },
}
_, deployTx, err := d.Depolyed()
// mine deployTx, then:
err = d.AddCollateralToken("USDC", usdc, "USDC", 6)
err = d.Mint(big.NewInt(2), []common.Address{recipient1, recipient2})
```

The contract emits 18 events covering collateral registration, voucher creation and toggling, minting, redemption, transfers, role changes, pausing and metadata URIs. The plugin projects these into eight derived entity types, including `voucher`, `voucher_balance`, `collateral_token` and `role_assignment`.

See [`pkg/blockchain/README.md`](pkg/blockchain/README.md) for the full event and entity catalogue.

### GiftCardPaymaster

`GiftCardPaymaster` is an ERC-4337 verifying paymaster that sponsors gift-card operations. The backend signer authorises a `UserOperation` with time-bound signatures (`validUntil` / `validAfter`), so recipients can redeem without holding gas.

---

## Backend

The Go backend is a plugin framework for indexing EVM contracts into PostgreSQL. Each contract family is a self-contained `blockchain.Plugin`; the framework owns the RPC client, schema validation, storage and ingest pipeline.

### Plugin framework

A plugin supplies its flavour name, display metadata, ABI, event and entity catalogues, JSON Schemas, event decoding, entity projection, and calldata encoding. Plugins are registered explicitly — importing a plugin package has no side effects.

```go
registry := blockchain.NewRegistry(client)

p := glintdough.New()
p.SetAddress(common.HexToAddress("0xabc..."))
registry.Register(p)
```

### Indexing pipeline

For every EVM log, the indexer runs:

1. **Decode** — `plugin.DecodeEvent` turns the raw log into a `DecodedEvent`.
2. **Project** — `plugin.Project` derives zero or more entity mutations.
3. **Save** — `store.Ingest.SaveEvent` stores the event idempotently by `(contract_id, tx_hash, log_index)` and upserts its entity rows atomically.
4. **Advance** — the ingestion cursor moves forward after the batch commits.

Malformed logs are logged and skipped; already-ingested logs are ignored. This makes replay and backfill safe.

### Database

PostgreSQL is the only supported database, accessed through `storage.Store` using `pgx/v5` and sqlc-generated queries. Versioned migrations under `storage/migrations` are applied with `golang-migrate` via `Store.Migrate` (safe to call on startup). The schema is flavour-agnostic:

- `blockchain.glint_flavours`, `blockchain.flavour_event_types`, `blockchain.flavour_entity_types` — the registry that describes each flavour.
- `blockchain.flavour_abi_schemas` — generated ABI JSON Schemas keyed by flavour, type (`event`, `function`, `error`) and name, with `call_kind` (`none`/`caller`/`transact`) and `state_mutability` (`none`/`pure`/`view`/`nonpayable`/`payable`) for function schemas.
- `blockchain.contracts` — deployed contract instances and their configuration.
- `blockchain.contract_events` — immutable, decoded on-chain history.
- `blockchain.contract_entities` — mutable state derived from events.
- `blockchain.event_ingestion_cursors` — indexer progress and reorg checkpoints.
- `issuers`, `blockchain.tokens` — platform and reference data.

Adding a new contract family, event or entity does not require DDL — only registry rows and a plugin.

```go
s, err := storage.New(ctx, storage.Config{
    DSN:   os.Getenv("GLINT_DATABASE_URL"),
    Cache: storage.NewMemoryStore(),
})
if err != nil { return err }
defer s.Close()

if err := s.Migrate(ctx, true); err != nil { return err }

// Idempotent metadata registration and ABI schema upsert.
err = s.Flavour.Register(ctx, plugin)
err = s.Flavour.UpdateABISchemas(ctx, schemas)
```

---

## HTTP API

The `server` package exposes the registry over Gin. All routes are under `/v1`.

| Method | Route | Purpose |
|---|---|---|
| `GET` | `/v1/healthz` | Liveness check (`204 No Content`) |
| `GET` | `/v1/flavours` | List registered flavours |
| `POST` | `/v1/flavours/{flavour}/call/{method}` | Execute a read-only `eth_call` |

The call body is either a JSON array of positional ABI parameters or an object keyed by ABI input name. An empty body means a zero-argument call. Parameters are validated against the plugin's generated JSON Schema before encoding.

```sh
# List flavours
curl -s http://localhost:8080/v1/flavours

# Read a voucher balance: balanceOf(address,uint256)
curl -s -X POST http://localhost:8080/v1/flavours/glintdough/call/balanceOf \
  -H 'content-type: application/json' \
  -d '["0x1234...holder", "1"]'
```

```json
{ "result": "0x0000000000000000000000000000000000000000000000000000000000000005" }
```

The result is raw ABI-encoded data; decode it with the contract ABI. Runtime errors map to `404` for unknown flavours or methods, `422` for invalid arguments, `504` for upstream timeouts and `502` for failed RPC calls.

---

## Voucher formats

| Format | Distribution | Redemption | Status |
|---|---|---|---|
| **NFT voucher** (ERC-1155) | Minted or transferred to the recipient | Burned on-chain via `redeem` / `redeemTo` | ✅ Implemented |
| **Physical card** | Printed serial and checksum registered on-chain | Scan or resolve the card, then redeem its voucher | Registration indexed; resolver planned |
| **String voucher** (21 characters) | Email, Discord, direct message | Portal verifies the voucher and triggers a claim | 🚧 Planned |

NFT vouchers are tradeable claim tickets: whoever holds the ERC-1155 token can redeem the underlying collateral. String vouchers are designed for off-chain distribution and will be redeemable through signature verification.

---

## Getting started

### Prerequisites

- [Go](https://go.dev/) 1.25 or newer
- PostgreSQL 16 or newer
- [Node.js](https://nodejs.org/) and npm
- [sqlc](https://sqlc.dev/) (only when changing SQL queries)
- An EVM RPC endpoint (for contract calls and indexing)

### Contracts

```sh
cd contract
make init      # install dependencies and stage contract sources
make compile   # compile Solidity and regenerate ABI/bindings
make test      # run the Hardhat test suite
```

Compiled ABIs, bytecode and Go bindings are written to `contract/out/`.

### Go packages

```sh
make test      # go test ./...
make vet       # go vet ./...
make generate  # regenerate storage/internal/queries with sqlc
```

`storage` integration tests run when `GLINT_TEST_DATABASE_URL` points at a disposable PostgreSQL database; otherwise they are skipped.

```sh
GLINT_TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/glint_test?sslmode=disable' \
  go test ./storage
```

> **Note:** Glint is pre-1.0. The Go service is still being assembled, so package interfaces and the HTTP wiring may change between beta releases.

### A minimal registry

```go
client, err := ethclient.DialContext(ctx, rpcURL)
if err != nil {
    return err
}
defer client.Close()

registry := blockchain.NewRegistry(client)

p := glintdough.New()
p.SetAddress(common.HexToAddress("0xabc..."))
registry.Register(p)

out, err := registry.Call(ctx, "glintdough", "balanceOf", []any{
    "0x1234...holder",
    "1",
})
if err != nil {
    return err
}
values, err := out.Slice()
```

---

## Extending Glint

A new reward mechanism is a new flavour, not a fork of the core:

1. Create a contract family and compile its ABI.
2. Implement `blockchain.Plugin` in a new package — never import an existing flavour.
3. Generate event and function schemas from the ABI with `pkg/abischema`.
4. Project decoded events into entity mutations.
5. Register the plugin in `server` and persist its metadata with `Store.Flavour.Register`.

See [`pkg/blockchain/README.md`](pkg/blockchain/README.md) for the plugin contract, sentinel errors, import rules and a worked example.

---

## Documentation

- [`pkg/blockchain/README.md`](pkg/blockchain/README.md) — plugin framework, registry, calls, ingest pipeline and the GlintDough reference plugin.
- [`storage/docs/schema-technical-note.md`](storage/docs/schema-technical-note.md) — database schema, entity model and dynamic registry design.
- [`contract/src/glint/dough.sol`](contract/src/glint/dough.sol) — GlintDough contract with NatSpec documentation.
- [`contract/src/paymaster/paymaster.sol`](contract/src/paymaster/paymaster.sol) — ERC-4337 verifying paymaster.

---

## Status and license

**Version:** `0.96.8-beta`

Glint is pre-1.0 software. Contract addresses, APIs, schemas and package layout are subject to change.

Released under the MIT License. See the SPDX headers in the source files for details.
