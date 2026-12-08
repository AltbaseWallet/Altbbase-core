package params

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"sort"

	"github.com/btcsuite/btcd/btcec/v2"
)

const (
	AltbaseEnvironment                = "altbase"
	AltbaseNetworkName                = "Altbase Network"
	AltbaseChainID                    = 746_202_601
	AltbaseCoinName                   = "Altbase"
	AltbaseCoinSymbol                 = "ALTB"
	AltbaseCashName                   = "Altbase Cash"
	AltbaseCashSymbol                 = "ALTCS"
	AltbaseMiningStartBlock    uint64 = 0
	AltbaseInitialDifficulty   int64  = 320
	AltbaseCoinbaseLockPeriod  uint64 = 500
	AltbaseTransactionStart    uint64 = 500
	AltbaseConversionStart     uint64 = 1_400
	AltbaseConversionLock      uint64 = 1_400
	AltbaseContractMiningStart uint64 = 100_000
)

var altbaseAuxSignerCommitment []byte

// ConfigureAltbaseMining installs the launch rules before any chain work starts.
// A process runs a single network and must use the same signer set for every slice.
func ConfigureAltbaseMining(publicKeys []string) error {
	if len(publicKeys) != 3 {
		return fmt.Errorf("expected three compressed secp256k1 public keys for Altbase AuxPoW")
	}
	signers := make([]string, len(publicKeys))
	seen := make(map[string]bool, len(publicKeys))
	for i, key := range publicKeys {
		raw, err := hex.DecodeString(key)
		if err != nil || len(raw) != btcec.PubKeyBytesLenCompressed {
			return fmt.Errorf("AuxPoW public key %d must be 33 bytes in hex", i+1)
		}
		parsed, err := btcec.ParsePubKey(raw)
		if err != nil {
			return fmt.Errorf("invalid AuxPoW public key %d: %w", i+1, err)
		}
		canonical := hex.EncodeToString(parsed.SerializeCompressed())
		if seen[canonical] {
			return fmt.Errorf("AuxPoW public keys must be distinct")
		}
		seen[canonical] = true
		signers[i] = canonical
	}
	sort.Strings(signers)
	digest := sha256.New()
	for _, signer := range signers {
		digest.Write([]byte(signer))
	}
	altbaseAuxSignerCommitment = digest.Sum(nil)
	MuSig2PublicKeys = signers
	KawPowForkBlock = AltbaseMiningStartBlock
	KawPowTransitionPeriod = 0
	KAltbaseResetAfterKawPowForkBlock = AltbaseMiningStartBlock
	// Transaction eligibility is checked against the parent of the candidate block.
	TimeToStartTx = AltbaseTransactionStart - 1
	ControllerKickInBlock = AltbaseConversionStart
	ConversionLockPeriod = AltbaseConversionLock
	CoinbaseLockupPrecompileKickInHeight = AltbaseContractMiningStart
	return nil
}

// AltbaseGenesisExtraData commits to the launch rules and public signer set.
func AltbaseGenesisExtraData() []byte {
	launch := fmt.Appendf(nil, "Altbase Network v3 coinbase=%d tx=%d conversion=%d lock=%d contract-mining=%d",
		AltbaseCoinbaseLockPeriod, AltbaseTransactionStart, AltbaseConversionStart, AltbaseConversionLock, AltbaseContractMiningStart)
	return append(launch, altbaseAuxSignerCommitment...)
}

// ValidateConversionHeight checks the Prime activation and upgrade hold periods.
func ValidateConversionHeight(primeHeight uint64, fromAltbase bool) error {
	altbaseLaunch := len(altbaseAuxSignerCommitment) != 0
	if (fromAltbase || altbaseLaunch) && primeHeight < ControllerKickInBlock {
		return fmt.Errorf("conversion is available from Prime block %d", ControllerKickInBlock)
	}
	// The launch enables KawPoW in the genesis block. Its startup conversion
	// restriction is the launch activation above, with no transition to wait out.
	if !altbaseLaunch && primeHeight >= KawPowForkBlock && primeHeight < KawPowForkBlock+KAltbaseChangeHoldInterval {
		return fmt.Errorf("conversion is paused until Prime block %d", KawPowForkBlock+KAltbaseChangeHoldInterval)
	}
	if primeHeight >= ShaEquivalentDifficultyForkBlock && primeHeight < ShaEquivalentDifficultyForkBlock+KAltbaseChangeHoldInterval {
		return fmt.Errorf("conversion is paused until Prime block %d", ShaEquivalentDifficultyForkBlock+KAltbaseChangeHoldInterval)
	}
	return nil
}

// CoinbaseLockupDepths returns the maturity periods for the four reward options.
func (c *ChainConfig) CoinbaseLockupDepths() [4]uint64 {
	depths := LockupByteToBlockDepth
	if c.IsAltbase() {
		depths[DefaultCoinbaseLockup] = AltbaseCoinbaseLockPeriod
	}
	return depths
}

// AltbaseRewardDifficulty keeps the launch subsidy and conversion math on the
// existing difficulty scale while proof of work uses the new genesis difficulty.
func AltbaseRewardDifficulty(difficulty *big.Int) *big.Int {
	if len(altbaseAuxSignerCommitment) == 0 {
		return difficulty
	}
	scaled := new(big.Int).Mul(difficulty, big.NewInt(1_500_000_000_000))
	return scaled.Quo(scaled, big.NewInt(AltbaseInitialDifficulty))
}

// AltbaseCashMiningActivation returns the first Prime height for coinbase rewards in ALTCS.
func (c *ChainConfig) AltbaseCashMiningActivation() uint64 {
	if c.IsAltbase() {
		return AltbaseMiningStartBlock
	}
	return ControllerKickInBlock
}

type NativeAsset struct {
	Name     string `json:"name"`
	Symbol   string `json:"symbol"`
	Decimals uint8  `json:"decimals"`
	Ledger   string `json:"ledger"`
}

func (c *ChainConfig) IsAltbase() bool {
	return c != nil && c.ChainID != nil && c.ChainID.IsUint64() && c.ChainID.Uint64() == AltbaseChainID
}

func (c *ChainConfig) NetworkName() string {
	if c.IsAltbase() {
		return AltbaseNetworkName
	}
	return "Quai Network"
}

func (c *ChainConfig) NativeAssets() [2]NativeAsset {
	account := NativeAsset{Name: "Quai", Symbol: "QUAI", Decimals: 18, Ledger: "account"}
	utxo := NativeAsset{Name: "Qi", Symbol: "QI", Decimals: 3, Ledger: "utxo"}
	if c.IsAltbase() {
		account.Name, account.Symbol = AltbaseCoinName, AltbaseCoinSymbol
		utxo.Name, utxo.Symbol = AltbaseCashName, AltbaseCashSymbol
	}
	return [2]NativeAsset{account, utxo}
}
