# Manual burning

The burn address, how to verify a burn, and how the network reports circulating supply.

## ALTB manual burn address

```
0x0050AF0000000000000000000000000000000000
```

To burn ALTB manually, send a regular ALTB transaction to this address in zone `[0,0]`. Manual burning is available when regular transactions activate at zone height 500. Network supply analytics count the address balance as burned ALTB and subtract it from circulating supply.

**Check the asset, amount, and address**

The amount you send to the burn address leaves circulation. The usual ALTB transaction fee applies. This address is for ALTB.

## Verify a burn

1. Enter the burn address and the ALTB amount in your wallet.
2. Review the fee estimate, sign the transaction, and submit it.
3. Use the transaction hash to confirm successful inclusion. Then check the burn address balance and Burned ALTB metric.

[Burn address in the explorer](https://explorer.altbase.io/#/addresses/0x0050AF0000000000000000000000000000000000)

## Altbase burn policy

Mainnet uses manual burns. Coin holders initiate each burn transaction. The policy provides for manual burns rather than SOAP buybacks or a percentage burned on each transfer. Use `altbase_getSupplyAnalyticsForBlock` to review issuance, conversions, and burns.
