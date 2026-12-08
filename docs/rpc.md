# JSON-RPC

Local Altbase RPC calls and public explorer data.

## Local RPC addresses

| Layer | HTTP with base port 9001 | Purpose |
| --- | --- | --- |
| Prime | `http://127.0.0.1:9001` | Prime height and top-level data |
| Region [0] | `http://127.0.0.1:9002` | Region data |
| Zone [0,0] | `http://127.0.0.1:9200` | Blocks, account state, UTXOs, and transactions |

Native method names use the `altbase_` prefix. The examples below use a node running on your computer. Read public chain data through the [explorer API](#public-explorer-api).

## Check the network and blocks

```sh
curl -sS http://127.0.0.1:9200 \
  -H 'Content-Type: application/json' \
  --data '{"jsonrpc":"2.0","id":1,"method":"altbase_getNetworkInfo","params":[]}'
```

Replace `method` and `params` to request other data.

| Method | Parameters |
| --- | --- |
| `altbase_chainId` | `[]` |
| `altbase_blockNumber` | `[]` |
| `altbase_nodeLocation` | `[]` |
| `altbase_getBlockByNumber` | `["0x0", false]` for genesis |
| `altbase_getTransactionReceipt` | `["TRANSACTION_HASH"]` |
| `altbase_getSupplyAnalyticsForBlock` | `["HEX_BLOCK_NUMBER"]` |
| `altbase_getMiningInfo` | `[true]` for decimal data |
| `net_peerCount` | `[]` |

## Available and locked balances

| Zone method | Parameters and response |
| --- | --- |
| `altbase_getBalance` | `["ADDRESS", "latest"]` · available balance in smallest units |
| `altbase_getLockedBalance` | `["ADDRESS"]` · locked amount |
| `altbase_getOutpointsByAddress` | `["ALTCS_ADDRESS"]` · outputs for an ALTCS address |

Divide the result in smallest units by 1018 for ALTB and by 103 for ALTCS. For ALTCS balance queries, use the current `latest` snapshot. Check the balance, outputs, and zone height to confirm maturity.

## Submitting transactions and calls

Common methods include `altbase_gasPrice`, `altbase_estimateGas`, `altbase_call`, and `altbase_sendRawTransaction`. The last one accepts already signed data. Requests and responses often use hexadecimal values with the `0x` prefix. The key holder signs locally.

## Public explorer API

The HTTP indexer provides read access, including an [overview with recent blocks](https://explorer.altbase.io/api/explorer/overview?limit=48) and the [genesis record](https://explorer.altbase.io/api/explorer/blocks/0). The response reflects the indexed height. Use node RPC or a supported wallet integration to sign or submit transactions.
