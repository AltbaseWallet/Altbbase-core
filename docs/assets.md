# ALTB and ALTCS

Issuance, units, addresses, and the two native ledgers.

## Two ledger models

| Property | Altbase · ALTB | Altbase Cash · ALTCS |
| --- | --- | --- |
| Ledger | Accounts with balances, code, and EVM state | Unspent transaction outputs (UTXOs) |
| Precision | 18 decimal places | 3 decimal places |
| Smallest unit | 0.000000000000000001 ALTB | 0.001 ALTCS |
| Uses | Transfers, gas, EVM contracts and applications | Payments using input selection, change, and denominations |
| Mining rewards start | First mined block | First mined block |

Both assets are native to the network. ALTCS acts as digital cash on a separate ledger. The protocol supports [on-chain conversions](conversion.md) at a calculated quote. The market price of each asset depends on supply and demand.

## Issuance and supply

Mainnet launched with an empty genesis distribution. Issuance follows the mining subsidy formula without the proposed 2 billion cap. Altbase applies a factor of **0.95** to the inherited portion of new mining issuance for both coins. Transaction fees and conversion quotes follow separate rules.

The ALTB reward depends on difficulty and `kAltbase`. ALTCS calculations also use protocol state and difficulty. The amount therefore varies by block. Check block and address pages for the rewards actually credited.

Sending ALTB to the [burn address](burn.md) excludes its balance from circulating supply in network analytics. The sender burns ALTB in a separate transaction.

## Distinguish address types

An address contains 20 bytes. The first byte encodes the region and zone. It is `00` for addresses in zone `[0,0]`. The most significant bit of the second byte determines whether the address belongs to the ALTB account ledger or the ALTCS UTXO ledger.

For a new transfer, select the asset and verify the address type in a compatible wallet. For a conversion, use an address for the asset you want to receive. Private keys are used for local signing.
