# Mining

Stratum endpoints, mining software, hashrate, and direct rewards.

## Ports and hardware

| Algorithm | Stratum endpoint | Hardware or software |
| --- | --- | --- |
| KawPoW | `stratum+tcp://altbase01-srv-dev.altbase.io:3333` | GPU. [T-Rex](https://github.com/trexminer/T-Rex/releases) for NVIDIA or [kawpowminer](https://github.com/RavenCommunity/kawpowminer/releases) for compatible GPUs. |
| SHA-256d | `stratum+tcp://altbase01-srv-dev.altbase.io:3335` | SHA-256 ASIC, such as the Antminer S21 hardware class. |
| Scrypt | `stratum+tcp://altbase01-srv-dev.altbase.io:3334` | Scrypt ASIC, such as the Antminer L9 hardware class. |

Use `YOUR_ALTB_ADDRESS.rig-01` as the worker name and `x` as the Stratum password. Use an ALTB address you control in zone `[0,0]`. The password is a pool parameter. Keep your private key in your wallet.

## Configure a miner

For NVIDIA, select the `kawpow` algorithm. Replace `YOUR_ALTB_ADDRESS` with your address.

```
t-rex -a kawpow -o stratum+tcp://altbase01-srv-dev.altbase.io:3333 -u YOUR_ALTB_ADDRESS.rig-01 -p x
```

For an ASIC, enter the full Stratum endpoint for your algorithm in Pool URL. Fill in Worker and Password as shown above. Save the settings and verify that the miner receives jobs. The S21 and L9 are examples based on algorithm and hashrate. Pool verification with physical units of these models is pending.

[View current pool settings](https://mining.altbase.io/#connect)

## Statistics and Stratum difficulty

An online worker is connected. The pool estimates hashrate after receiving accepted shares and uses the time between them. The SHA-256d and Scrypt connectivity tests used cpuminer-opt. At the current ASIC-oriented thresholds, a CPU worker can stay online with a reported hashrate of zero for a long time.

With the default password `x`, the pool uses variable difficulty and targets approximately one share every 30 seconds. The starting values for SHA-256d and Scrypt are 230,000 and 500,000, with minimum settings of 10,000 and 200,000 respectively. Protocol difficulty and Stratum difficulty are calculated separately.

## Rewards to your address

The pool uses direct coinbase crediting and advertises a 0% fee. Worker statistics show connections and shares, and the block section shows pool blocks. A standard reward becomes spendable 500 zone blocks after it was credited. [Maturity and lock options](rewards.md).
