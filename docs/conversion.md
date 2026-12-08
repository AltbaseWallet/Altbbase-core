# ALTB ↔ ALTCS conversion

How on-chain conversion works, how quotes are calculated, and how to check the unlock.

## When conversions are available

Protocol conversions between ALTB and ALTCS open at **Prime height 1,400**. If the explorer already displays height 1,400 in Zone [0,0], check the corresponding Prime height separately. Conversion proceeds are locked for **1,400 zone blocks from crediting**.

## Two directions

| Direction | Inputs and proceeds |
| --- | --- |
| ALTB → ALTCS | Spend ALTB from an account and provide an ALTCS address. The result is created as outputs. For a standard conversion transfer, the minimum input amount is 10 ALTB. |
| ALTCS → ALTB | Provide ALTCS inputs and an ALTB account address. The protocol accounts for the amount, fee, quote, and conditions of the corresponding UTXO transaction. |

Select a direction in your wallet or node integration. Call `altbase_calculateConversionAmount` with the transaction parameters. The quote depends on network state, the input amount, and conversion rules. Display the expected output and fee before signing.

## Check crediting and maturity

1. Find the original transaction and its associated credit transaction.
2. Check the credit height on the receiving side. Add 1,400 zone blocks.
3. Check the recipient’s locked and available balances. For ALTCS, you can also check the output status.

The native credit receipt records `0x2` when the result is credited with a lock. The receipt preserves this historical status. The balance or list of outputs shows whether the proceeds are currently available. Both directions were tested across a node restart. [Verification results](verification.md#regtest-coverage).

**Example**

Proceeds credited at zone block 2,000 mature at block 3,400. The wait in hours depends on the block production rate.
