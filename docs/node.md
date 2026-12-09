# Run a node

Build go-altbase, start a mainnet node, and check synchronization.

## Build go-altbase

You need the Altbase Core source, Go 1.24 or newer, and a C compiler for CGO. If you use the prebuilt archive, extract it and run `go-altbase` from the directory containing `VERSION`. Run these commands from the Altbase source root.

```sh
mkdir -p build/bin
CGO_ENABLED=1 go build -o build/bin/go-altbase ./cmd/go-altbase
./build/bin/go-altbase --help
```

A node keeps a copy of the chain and verifies proofs of work. Use a dedicated data directory. Back up your P2P identity key if you run a permanent public node. Disk usage grows with chain height and depends on state and storage configuration.

## Start a node and verify the network

This command is for Linux or another POSIX shell. The node uses the mainnet public keys to verify AuxPoW templates. Nodes using the same key set derive the same genesis.

```sh
AUX_KEYS='029accbae153bab508ccd5e96b07a97c68b8fb0bde14567ced260bfaf7056c4d59,03b6586451cc897f27419f780bfaf30cf8d2be68c154df60d003b38318ec906615,0228dfa9d4e3f27549d4364b7abe076da32e1653115df0b9c2b4ee8590ab303ea7'

./build/bin/go-altbase start \
  --global.data-dir "$PWD/altbase-mainnet-data" \
  --node.environment altbase \
  --node.slices '[0 0]' \
  --node.aux-template-pubkeys "$AUX_KEYS" \
  --node.port 4002 \
  --rpc.http-addr 127.0.0.1 \
  --rpc.http-port 9001 \
  --rpc.http-api altbase,net,web3 \
  --rpc.ws=false
```

First query `altbase_getNetworkInfo` and block `0x0` through [local RPC](rpc.md). Compare the ID and genesis hash with the [mainnet parameters](network.md#mainnet-identifiers). Then check `net_peerCount` and watch `altbase_blockNumber` increase. Compare the height with the explorer.

## Peers and DNS

The built-in discovery addresses point to `altbase01-srv-dev.altbase.io` and `altrsrv.altbase.io`. Their `_dnsaddr` records publish libp2p addresses with a TCP port and peer ID.

```
dig +short TXT _dnsaddr.altbase01-srv-dev.altbase.io
dig +short TXT _dnsaddr.altrsrv.altbase.io
```

Set `--node.bootpeers` to replace the list. For your own public bootstrap node, publish its actual peer ID and TCP-reachable address in the TXT record. Use `--node.solo` for isolated testing. Keep test network data in a separate directory.

## Operations

Monitor peer count, block height, free disk space, and log size. Configure log rotation and a retention limit on the server. Monitoring can use local RPC with a limited set of namespaces. P2P, Stratum, and RPC use separate ports.
