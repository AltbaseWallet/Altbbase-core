# Altbase Core

Altbase Core is the Go node implementation for Altbase Network. It is based on [go-quai v0.57.1](https://github.com/dominant-strategies/go-quai/tree/v0.57.1). The network has two native assets, Altbase (ALTB) on the EVM account ledger and Altbase Cash (ALTCS) on the UTXO ledger.

| Mainnet parameter | Value |
| --- | --- |
| Chain ID and Network ID | 746202601 (0x2c7a25e9) |
| Zone genesis | 0xacd80518e16fcc3fc155540b840f07aea20291cdd8d4619b9eba186560dd48f3 |
| Active zone at launch | [0,0] |
| Assets | ALTB (18 decimals), ALTCS (3 decimals) |
| Consensus | KawPoW blocks, with SHA-256d and Scrypt AuxPoW workshares |

## Documentation

- [Network parameters](docs/network.md), [consensus](docs/consensus.md), and [native assets](docs/assets.md)
- [Run a node](docs/node.md), [mining](docs/mining.md), and [rewards and unlocks](docs/rewards.md)
- [JSON-RPC](docs/rpc.md), [transactions](docs/transactions.md), and [smart contracts](docs/contracts.md)
- [Conversions](docs/conversion.md), [burning](docs/burn.md), and [testing and sources](docs/verification.md)

Check the current chain ID, genesis, and node height through the [public network status API](https://api.altbase.io/api/v1/altbase/network).

## Downloads

The [v0.0.1 release](https://github.com/AltbaseWallet/Altbbase-core/releases/tag/v0.0.1) includes the Linux x86-64 node (glibc 2.34 or later) and Altbase Wallet 0.1.16 for Windows, Linux, and macOS. Check each download against the release's SHA-256 manifest.

## Build and run

Build from the checkout with Go 1.24 or newer and a C compiler for CGO.

```sh
go build -p 1 -o go-altbase ./cmd/go-altbase
./go-altbase --help
```

Start a mainnet node in zone [0,0] using the network's three public AuxPoW template signer keys. The genesis commits to this key set. Two signers must authorize a template.

```sh
AUX_TEMPLATE_PUBLIC_KEYS='029accbae153bab508ccd5e96b07a97c68b8fb0bde14567ced260bfaf7056c4d59,03b6586451cc897f27419f780bfaf30cf8d2be68c154df60d003b38318ec906615,0228dfa9d4e3f27549d4364b7abe076da32e1653115df0b9c2b4ee8590ab303ea7'
./go-altbase start --node.environment altbase --node.slices '[0 0]' \
  --node.aux-template-pubkeys "$AUX_TEMPLATE_PUBLIC_KEYS"
```

Default peer discovery uses the DNS records for altbase01-srv-dev.altbase.io and altrsrv.altbase.io. See the [node guide](docs/node.md) for additional options and the [mining guide](docs/mining.md) for payout setup. Native JSON-RPC methods use the altbase_ namespace.

## License

See [LICENSE](LICENSE) for GPL-3.0 and the license notices in the source files for upstream components.
