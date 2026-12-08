# Rewards and unlocks

How rewards are credited, when they mature, and which activation heights apply.

## Activation heights

| Operation | Mainnet condition | What becomes available |
| --- | --- | --- |
| Mining | First mined block | KawPoW, SHA-256d, and Scrypt. ALTB and ALTCS rewards. |
| Regular transactions | Zone block 500 | Transfers, manual burns, and regular EVM operations. |
| Conversion | Prime block 1,400 | Conversions between ALTB and ALTCS. Proceeds are credited under a lock. |
| Payout to a contract | Zone block 100,000 | Mining payouts through the smart-contract coinbase mechanism. |

## When rewards become spendable

A standard reward matures **500 zone blocks after the credit block**. A reward credited at block 8 can be transferred from block 508. Regular transactions activate separately at zone height 500. Conversion proceeds mature **1,400 zone blocks after crediting**.

**Lock periods are measured in blocks**

At an average interval of 5 seconds, 500 blocks take about 41 minutes and 40 seconds, and 1,400 blocks take about 1 hour and 57 minutes. The actual wait depends on the network’s block production rate.

## Coinbase lock options

A miner can select lock option 0 through 3. The pool uses the standard short lock by default.

| Code | Zone blocks | Initial bonus after activation |
| --- | --- | --- |
| 0 · standard | 500 | 0% |
| 1 | 1,555,200 | 3.5% |
| 2 | 3,110,400 | 10% |
| 3 | 6,307,200 | 25% |

Bonuses for longer locks take effect at zone height **1,036,800** and gradually decrease after the first year defined by the schedule. Code 0 uses a 500-block lock with a 0% bonus.

## How the pool pays

The pool uses direct coinbase crediting and lists a **0%** pool fee. When the protocol issues a reward for a block or an eligible included network workshare, it credits the designated address directly. This payout method has no pool wallet threshold or separate payment schedule. Rewards are spendable after the network maturity period.

A credited status means the reward was recorded. To see whether it can be transferred, check the available and locked balances through [RPC](rpc.md#available-and-locked-balances) or a compatible wallet.
