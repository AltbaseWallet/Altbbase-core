# Transfers and fees

Fees, receipts, and confirmations for ALTB and ALTCS.

## Send ALTB

1. Select Altbase Network and verify chain ID `746202601`.
2. Enter the recipient’s ALTB address and the amount. The network must reach zone block 500 before regular transactions are available.
3. Estimate gas with `altbase_estimateGas` or a compatible wallet. Check the current gas price and your available balance.
4. Sign the transaction locally, submit the signed data, and look up its hash in the explorer.

The fee equals actual gas used multiplied by the gas price in the receipt. The protocol determines the base fee for the block, and estimation methods help set transaction parameters before submission. The gas limit caps gas consumption. Transfers and contract calls can use different amounts of gas.

## Send ALTCS

The wallet selects unspent outputs as inputs and creates new outputs for the recipient and for change. For an ordinary UTXO transaction, the fee is the difference between the sum of the inputs and the sum of the outputs. Account for locked outputs and the current zone rules when selecting inputs and denominations.

## Fee calculation example

In an isolated regtest with the calculated initial mainnet base fee held constant, a transfer of **2 ALTB** used **22,250 gas** at a price of **1,425,842,407** smallest ALTB units per gas.

```
22,250 × 1,425,842,407 = 31,724,993,555,750 smallest units
Fee = 0.000031724993555750 ALTB
Debited from sender = 2.000031724993555750 ALTB
Credited to recipient = 2 ALTB
```

These figures describe that test. For a live transfer, check your transaction’s gas estimate and then its receipt. Transaction fees and mining pool fees are separate.

## Receipts and confirmations

After inclusion, call `altbase_getTransactionReceipt`. For an ordinary operation, `0x1` indicates successful execution and `0x0` indicates failed execution. The sender pays for gas used even when execution fails. Check `gasUsed`, the gas price, and the block hash.

For operations between ledgers, a receipt can reference a derived transaction. Check its status and the current locked balance separately. [Conversion status](conversion.md#check-crediting-and-maturity).
