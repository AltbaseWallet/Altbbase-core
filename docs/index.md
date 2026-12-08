# Altbase Network

A Proof-of-Work network with two native assets, Altbase (ALTB) and Altbase Cash (ALTCS). Find the mainnet rules, mining instructions, and guides for nodes and applications.

## Mainnet rules

Profile **altbase**, network ID **746202601**, and execution zone **[0,0]**.

[Connection parameters](network.md)

Prime
Region [0]
Zone [0,0]

**5 seconds**Target zone block interval

**500 blocks**Standard reward maturity

**First block**All three mining algorithms active

## How the network works

Altbase executes transfers on its zone chain. Prime and Region coordinate the network hierarchy. KawPoW produces full blocks. SHA-256d and Scrypt produce network workshares that can be included in blocks and earn rewards.

**ALTB** is held in accounts and pays for EVM gas. **ALTCS** is held as individual UTXOs and is designed for payments. The protocol supports conversions in both directions once the feature activates.

## Get started

[**Reward maturity**When mining rewards and conversion proceeds become spendable.](rewards.md)
[**Connect a miner**Stratum ports and settings for each algorithm.](mining.md)
[**Run a node**Build the client, discover peers, and use local RPC.](node.md)

## Project origins

The `go-altbase` v0.0.1 client is based on `go-quai` v0.57.1. Altbase has its own genesis, network ID, template-signing keys, and launch parameters. The genesis distribution was empty at launch.

For live chain ID, genesis and node height, see the [public network status API](https://api.altbase.io/api/v1/altbase/network).
