# Smart contracts

EVM execution, deployment, and mining rewards paid to contracts.

## EVM on Altbase

The ALTB ledger supports smart contracts. Deploy a contract with a regular contract-creation transaction. Deployment and call transactions are available after regular transactions activate at zone height 500.

1. Compile bytecode for an EVM target supported by the node and test it on an isolated network.
2. Connect your tool to the zone RPC and verify the chain ID and ALTB balance available for gas.
3. Estimate gas, sign the transaction, and check its receipt after inclusion.
4. Verify the contract address and deployed code, and test a method call with `altbase_call`.

Method names and network parameters can differ from the standard Ethereum profile in third-party tools. Check your tool’s configuration and use the [native Altbase RPC](rpc.md).

## Mining payouts to contracts

The dedicated smart-contract coinbase mechanism is available from **zone block 100,000**. It applies to mining rewards sent to a contract address. Regular deployment and calls follow the ordinary transaction rules.

## Deployment errors

A constructor failure can produce an included transaction with status `0x0`. It still consumes gas. In the regression test for the fixed client, the failed transaction was included and charged exactly once. [Verification details](verification.md#regtest-coverage).
