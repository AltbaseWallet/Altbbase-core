package params

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"slices"
	"testing"

	"github.com/btcsuite/btcd/btcec/v2"
)

func TestAltbaseMiningLaunch(t *testing.T) {
	oldFork, oldTransition := KawPowForkBlock, KawPowTransitionPeriod
	oldReset, oldKeys, oldCommitment := KAltbaseResetAfterKawPowForkBlock, MuSig2PublicKeys, altbaseAuxSignerCommitment
	oldTxStart, oldControllerStart := TimeToStartTx, ControllerKickInBlock
	oldConversionLock, oldContractMiningStart := ConversionLockPeriod, CoinbaseLockupPrecompileKickInHeight
	t.Cleanup(func() {
		KawPowForkBlock, KawPowTransitionPeriod = oldFork, oldTransition
		KAltbaseResetAfterKawPowForkBlock, MuSig2PublicKeys, altbaseAuxSignerCommitment = oldReset, oldKeys, oldCommitment
		TimeToStartTx, ControllerKickInBlock = oldTxStart, oldControllerStart
		ConversionLockPeriod, CoinbaseLockupPrecompileKickInHeight = oldConversionLock, oldContractMiningStart
	})

	keys := make([]string, 4)
	for i := range keys {
		_, public := btcec.PrivKeyFromBytes([]byte{byte(i + 1)})
		keys[i] = hex.EncodeToString(public.SerializeCompressed())
	}
	if err := ConfigureAltbaseMining(keys[:2]); err == nil {
		t.Fatal("accepted an incomplete signer set")
	}
	if err := ConfigureAltbaseMining([]string{keys[0], keys[1], keys[1]}); err == nil {
		t.Fatal("accepted duplicate public keys")
	}
	if err := ConfigureAltbaseMining(keys[:3]); err != nil {
		t.Fatal(err)
	}
	if KawPowForkBlock != 0 || KawPowTransitionPeriod != 0 || KAltbaseResetAfterKawPowForkBlock != 0 {
		t.Fatal("mining rules do not start at genesis")
	}
	if TimeToStartTx+1 != 500 || ConversionLockPeriod != 1_400 || CoinbaseLockupPrecompileKickInHeight != 100_000 {
		t.Fatal("unexpected Altbase transaction, conversion or contract mining rules")
	}
	for _, fromAltbase := range []bool{false, true} {
		if ValidateConversionHeight(1_399, fromAltbase) == nil || ValidateConversionHeight(1_400, fromAltbase) != nil {
			t.Fatalf("conversion activated at the wrong height, fromAltbase=%t", fromAltbase)
		}
		if ValidateConversionHeight(ShaEquivalentDifficultyForkBlock, fromAltbase) == nil {
			t.Fatal("conversion ignored the later SHA difficulty upgrade hold period")
		}
	}
	launchDifficulty := big.NewInt(AltbaseInitialDifficulty)
	if got := AltbaseRewardDifficulty(launchDifficulty); got.Cmp(big.NewInt(1_500_000_000_000)) != 0 {
		t.Fatalf("launch reward difficulty = %s", got)
	}
	if launchDifficulty.Int64() != AltbaseInitialDifficulty {
		t.Fatal("reward scaling changed the proof-of-work difficulty")
	}
	altbase := &ChainConfig{ChainID: big.NewInt(AltbaseChainID)}
	if altbase.AltbaseCashMiningActivation() != 0 {
		t.Fatal("ALTCS mining payout does not start at genesis")
	}
	other := &ChainConfig{ChainID: big.NewInt(1)}
	if other.AltbaseCashMiningActivation() != ControllerKickInBlock {
		t.Fatal("unexpected ALTCS mining rules on an inherited network")
	}
	genesisExtra := AltbaseGenesisExtraData()
	orderedKeys := slices.Clone(MuSig2PublicKeys)
	if err := ConfigureAltbaseMining([]string{keys[2], keys[0], keys[1]}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(genesisExtra, AltbaseGenesisExtraData()) || !slices.Equal(orderedKeys, MuSig2PublicKeys) {
		t.Fatal("the order of configured keys changed the genesis data")
	}
	if err := ConfigureAltbaseMining(keys[1:]); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(genesisExtra, AltbaseGenesisExtraData()) {
		t.Fatal("a different signer set reused the genesis data")
	}
}

func TestAltbaseCoinbaseMaturitySeparatesConversions(t *testing.T) {
	altbase := &ChainConfig{ChainID: big.NewInt(AltbaseChainID)}
	depths := altbase.CoinbaseLockupDepths()
	if depths != [4]uint64{500, 3 * BlocksPerMonth, 6 * BlocksPerMonth, BlocksPerYear} {
		t.Fatalf("unexpected Altbase coinbase maturities: %v", depths)
	}
	if ConversionLockPeriod != 241_920 || UnwrapAltbaseCashLockPeriodAt(ConversionLockChangeForkBlock-1) != ConversionLockPeriod {
		t.Fatal("shorter coinbase maturity changed the conversion rules")
	}
	if legacy := (&ChainConfig{}).CoinbaseLockupDepths(); legacy != LockupByteToBlockDepth {
		t.Fatalf("unexpected inherited coinbase maturities: %v", legacy)
	}
}
