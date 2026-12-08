# Consensus and blocks

What each mining algorithm produces and how the network adjusts difficulty.

## Roles of the three mining algorithms

| Algorithm | Result in Altbase | Hardware |
| --- | --- | --- |
| KawPoW | Full blocks and network workshares | GPU. CPUs were used for testing and launch. |
| SHA-256d | AuxPoW network workshares | SHA-256 ASIC |
| Scrypt | AuxPoW network workshares | Scrypt ASIC |

All three algorithms are active from the first mined block. KawPoW adds blocks to the canonical chain. SHA-256d and Scrypt workshares can earn a reward when included in such a block. Inclusion rules limit both the eligible depth and the number of workshares per block.

## Blocks, network workshares, and pool shares

- **A block** meets the KawPoW threshold for a new zone block. Once the chain accepts it, its hash becomes canonical at that height.
- **A network workshare** meets its algorithm’s protocol threshold. A node can include it in the next eligible block. Rewards follow the inclusion and payout rules.
- **A pool share** meets the worker’s Stratum difficulty. The pool uses these results to estimate hashrate. The protocol threshold determines whether the share qualifies for a reward.

Different proofs can target the same block height. The canonical zone chain has one block at each height. Pool share history and canonical block history show different stages of mining.

## Difficulty and block interval

KawPoW targets one zone block every 5 seconds. The protocol recalculates difficulty at each block from the gap between the preceding block timestamps. The factor of 720 in the formula smooths each adjustment. Blocks arrive at variable intervals depending on hashrate and chance.

SHA-256d and Scrypt each have their own network workshare threshold. The next block computes these thresholds from the workshares included in the previous block. The initial target is roughly three workshares per algorithm per block. The launch rules allow up to eight SHA-256d and eight Scrypt workshares per block, subject to a total limit of 16 workshares. At launch, workshare counts are averaged over a 1,000-block window. Difficulty is still adjusted at each block.

Connecting a SHA-256d or Scrypt ASIC adds work for its algorithm. KawPoW hashrate determines the zone’s block production rate. Adjustment takes a variable number of blocks because each step depends on the work the network observes.

## AuxPoW templates and chain selection

AuxPoW binds proof of work to the Altbase job through the parent template’s coinbase. A valid template requires a MuSig2 signature from two of the three participants. Genesis commits to the public key set, which a regular node uses to verify signatures.

Altbase inherits PoEM chain selection, which weighs proof-of-work results. Confirmations accumulate as additional blocks are added. Block interval and reward maturity are separate parameters.
