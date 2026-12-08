package core

import (
	"errors"
	"math/big"
	"strings"
	"testing"

	"altbase.io/go-altbase/core/types"
	"altbase.io/go-altbase/crypto"
	"altbase.io/go-altbase/params"
)

func TestFailedContractAddressSearchConsumesNonceOnce(t *testing.T) {
	evm, statedb, sender, recipient := newEOASelfDestructTestEnv(t, params.SecurityHardeningForkBlock+1)
	evm.ChainConfig().ChainID = big.NewInt(params.AltbaseChainID)
	evm.Context.PrimaryCoinbase = recipient
	evm.Context.CanTransfer = CanTransfer
	evm.Context.Transfer = Transfer
	from, _ := sender.InternalAndAltbaseAddress()
	destination, _ := recipient.InternalAndAltbaseAddress()

	var initCode []byte
	for code := range 256 {
		candidate := []byte{byte(code)}
		address := crypto.CreateAddress(sender, 0, candidate, evm.ChainConfig().Location)
		if _, err := address.InternalAndAltbaseAddress(); err != nil {
			initCode = candidate
			break
		}
	}
	if initCode == nil {
		t.Fatal("could not find init code that requires an address search")
	}
	intrinsicGas, err := IntrinsicGas(initCode, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	gasLimit := intrinsicGas + 1
	gasPrice := big.NewInt(2)
	message := types.NewMessage(sender, nil, 0, new(big.Int), gasLimit, gasPrice, initCode, nil, false)
	gasPool := new(types.GasPool).AddGas(1_000_000)
	initialBalance := new(big.Int).Set(statedb.GetBalance(from))
	result, err := ApplyMessage(evm, message, gasPool)
	if err != nil {
		t.Fatal(err)
	}
	if result.Err == nil || !strings.Contains(result.Err.Error(), "out of gas grinding contract address") {
		t.Fatalf("expected a failed address search, got %v", result.Err)
	}

	statedb.Finalize(true)
	if got := statedb.GetNonce(from); got != 1 {
		t.Fatalf("nonce after failed creation is %d, want 1", got)
	}
	fee := new(big.Int).Mul(new(big.Int).SetUint64(gasLimit), gasPrice)
	if result.UsedGas != gasLimit || result.AltbaseFees.Cmp(fee) != 0 {
		t.Fatalf("expected %d gas and %v in fees, got %d and %v", gasLimit, fee, result.UsedGas, result.AltbaseFees)
	}
	wantBalance := new(big.Int).Sub(initialBalance, fee)
	if got := statedb.GetBalance(from); got.Cmp(wantBalance) != 0 {
		t.Fatalf("balance after failed creation is %v, want %v", got, wantBalance)
	}
	if _, err := ApplyMessage(evm, message, gasPool); !errors.Is(err, ErrNonceTooLow) {
		t.Fatalf("expected repeated creation to be rejected as nonce too low, got %v", err)
	}
	if got := statedb.GetBalance(from); got.Cmp(wantBalance) != 0 {
		t.Fatalf("balance after replay rejection is %v, want %v", got, wantBalance)
	}
	value := big.NewInt(1)
	next := types.NewMessage(sender, &recipient, 1, value, 80_000, gasPrice, nil, nil, false)
	result, err = ApplyMessage(evm, next, gasPool)
	if err != nil || result.Failed() {
		t.Fatalf("next nonce rejected: result=%+v error=%v", result, err)
	}
	if got := statedb.GetBalance(destination); got.Cmp(value) != 0 {
		t.Fatalf("receiver balance is %v, want %v", got, value)
	}
}
