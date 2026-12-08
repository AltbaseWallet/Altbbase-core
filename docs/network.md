# Network parameters

Mainnet chain ID, genesis, Zone [0,0], bootstrap nodes, and services.

## Mainnet identifiers

| Parameter | Value |
| --- | --- |
| Client and version | `go-altbase` v0.0.1 |
| Profile | `altbase` |
| Chain ID and Network ID | `746202601` · `0x2c7a25e9` |
| Zone genesis | `0xacd80518e16fcc3fc155540b840f07aea20291cdd8d4619b9eba186560dd48f3` |
| Initial block difficulty | 320 in Altbase protocol units |
| Minimum block difficulty | 160 in Altbase protocol units |
| Target zone block interval | 5 seconds, roughly 12 blocks per minute at target |
| Genesis gas limit | 12,000,000, with a protocol target ceiling of 50,000,000 |
| Active zone at launch | `[0,0]` |
| P2P | libp2p · TCP `4002` · `/altbase` namespace |

When configuring a node, verify the hash of block `0` and the chain ID. Together they identify the chain your node is using. [Genesis record in the explorer API](https://explorer.altbase.io/api/explorer/blocks/0).

## Prime, Region, and Zone

**Prime** is the top layer of the network. **Region** connects it to the execution chains. A **Zone** stores state and executes transactions. The explorer shows the zone chain. The path `[0,0]` means zone 0 in region 0.

Prime height and zone height refer to different chains. Use zone height for transfers and reward maturity, and Prime height for conversion activation.

## Services and nodes

- The [explorer](https://explorer.altbase.io/) shows zone blocks, transfers, addresses, and coin supply.
- The [pool](https://mining.altbase.io/) shows workers, hashrate, blocks found, and rewards credited.
- [Altbase.io](https://altbase.io/) provides information about the project and wallet.

A node discovers the network through `/dnsaddr/altbase01-srv-dev.altbase.io` and `/dnsaddr/altrsrv.altbase.io`. See the [node guide](node.md) for startup and DNS checks.

## Later activation heights in the code

The v0.0.1 source includes rule branches that activate at higher block heights. The table describes this client version’s behavior at those heights. The launch sections document the rules in effect before these thresholds.

| Condition in the code | Change |
| --- | --- |
| Zone block 1,036,800 | Bonuses begin to apply to optional longer coinbase lockups. |
| Prime 1,330,000 | The permitted inclusion depth for network workshares increases. |
| Prime 1,530,500 | The limits on network workshares per block change. |
| Prime 1,755,000 | Reward calculations switch to the branch that uses SHA-equivalent difficulty. The transition includes a conversion pause. |
| Prime 1,872,600 | The workshare difficulty adjustment factor and averaging window change. |
| Prime 2,237,000 | The controller coefficient stays at its parent value. The special ALTCS unwrapping operation uses a 10-block lock. Ordinary conversions use 1,400 blocks. |

`params/protocol_params.go` and the consensus source define these limits and rule branches. Altbase began with an empty genesis distribution, so these transitions concern protocol rules.
