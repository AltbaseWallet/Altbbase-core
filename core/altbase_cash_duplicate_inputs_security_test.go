package core

import (
	"strings"
	"testing"

	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/core/types"
)

func TestValidateAltbaseCashTxInputsRejectsDuplicateBeforeUTXORead(t *testing.T) {
	outpoint := types.OutPoint{TxHash: common.Hash{1}, Index: 2}
	tx := types.NewTx(&types.AltbaseCashTx{TxIn: types.TxIns{
		{PreviousOutPoint: outpoint},
		{PreviousOutPoint: outpoint},
	}})
	_, err := ValidateAltbaseCashTxInputs(tx, nil, nil, nil, nil, common.Location{0, 0}, *tx.ChainId())
	if err == nil || !strings.Contains(err.Error(), "duplicate AltbaseCash input") {
		t.Fatalf("got %v, want duplicate AltbaseCash input", err)
	}
}
