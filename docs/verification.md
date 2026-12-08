# Testing and sources

These results are retained from the network documentation and describe the builds and conditions used in those tests.

Regtest results, protocol sources, and frequently asked questions.

## Regtest coverage

| Test | Results and conditions |
| --- | --- |
| 10,000 blocks | Earlier isolated run with KawPoW blocks and SHA-256d and Scrypt workshares. Tested pool integration, the explorer, and network data. This run used a build from before launch with the final lock periods. |
| 5,000 blocks after the fix | The failed contract creation was included once. The test verified one fee debit and no repeat inclusion. |
| 2,000 blocks with the lock rules | Tested KawPoW blocks, SHA-256d and Scrypt workshares, ALTB and ALTCS reward locks, transfers, fees, manual burning, both conversion directions, state reload, and status persistence. |
| Fees at the initial base fee | A separate run held the calculated initial base fee constant to demonstrate a 2 ALTB transfer. [Calculation](transactions.md#fee-calculation-example). |

The 2,000-block run used a separate chain ID `746202602`, reduced initial difficulty, and early conversion activation at Prime 80. The test kept the actual lock periods of 500 and 1,400 blocks. A separate parameter test confirmed the mainnet threshold of Prime 1,400.

Mining payouts to contracts at height 100,000 and testing with physical ASICs are outside the coverage of these runs. The accelerated runs verify feature behavior. The explorer publishes mainnet statistics.

## Frequently asked questions

### Why is a reward visible but unavailable to transfer?

The reward was credited under a lock. For the standard option, count 500 zone blocks from the credit block. Check the available balance after maturity.

### Why is my ASIC online with no hashrate yet?

The pool needs accepted shares to estimate speed. Check your algorithm, port, worker name, and miner log for accepted shares. Hashrate updates as valid results arrive.

### Why can one height show multiple hashes in pool work history?

Miners can find different candidate results for the same height. The canonical block list shows the hash of the block that the network accepted.

### What activates at block 100,000?

Mining payouts to a smart-contract address through coinbase. Contract deployment follows regular transaction rules and is available when transfers activate.

## Parameter sources

- `params/altbase.go` and `params/altbase_test.go` define network identity, launch rules, lock periods, and activation conditions.
- `params/protocol_params.go`, `core/headerchain.go`, and `core/headerchain_validation.go` cover consensus, algorithms, difficulty parameters, and lock options.
- `consensus/misc/rewards.go` relates difficulty, `kAltbase`, the subsidy, and the conversion quote.
- `core/vm/evm.go`, `core/state_processor.go`, and `internal/altbaseapi/altbase_api.go` cover conversion, fees, burning, balances, and receipts.
- `stratum/server.go`, the [pool connection API](https://mining.altbase.io/api/pool/v1/connection), and the [genesis record in the explorer](https://explorer.altbase.io/api/explorer/blocks/0) provide connection settings and observed network data.

The [Quai Network documentation](https://docs.qu.ai/learn/introduction) served as a reference for the protocol structure and original terminology. Altbase parameters were checked against the v0.0.1 client and test logs.
