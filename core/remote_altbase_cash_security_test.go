package core

import (
	"math/big"
	"strings"
	"testing"

	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/core/rawdb"
	"altbase.io/go-altbase/core/types"
	"altbase.io/go-altbase/crypto"
	"altbase.io/go-altbase/log"
	"altbase.io/go-altbase/params"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	lru "github.com/hashicorp/golang-lru/v2"
)

type securityAltbaseCashChain struct {
	blockChain
	current *types.WorkObject
}

func (c securityAltbaseCashChain) CurrentBlock() *types.WorkObject { return c.current }

func TestRemoteAltbaseCashBatchReturnsOneErrorPerTransaction(t *testing.T) {
	current := types.NewWorkObject(&types.WorkObjectHeader{}, types.EmptyWorkObjectBody(), nil)
	current.WorkObjectHeader().SetLocation(common.Location{0, 0})
	pool := &TxPool{
		chain:       securityAltbaseCashChain{current: current},
		db:          rawdb.NewMemoryDatabase(log.Global),
		chainconfig: params.TestChainConfig,
		signer:      types.NewSigner(params.TestChainConfig.ChainID, common.Location{0, 0}),
		all:         newTxLookup(),
		logger:      log.Global,
	}
	pool.altbaseCashPool, _ = lru.New[common.Hash, *types.TxWithMinerFee](10)
	private, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	badDestination := make([]byte, 20)
	badDestination[0] = 0xff
	altbaseCash := types.NewTx(&types.AltbaseCashTx{
		ChainID: new(big.Int).Set(params.TestChainConfig.ChainID),
		TxIn: types.TxIns{{PreviousOutPoint: types.OutPoint{
			TxHash: common.Hash{1}, Index: 1,
		}, PubKey: crypto.FromECDSAPub(&private.PublicKey)}},
		TxOut:     types.TxOuts{*types.NewTxOut(0, badDestination, big.NewInt(0))},
		Signature: new(schnorr.Signature),
	})
	if _, err := altbaseCash.ProtoEncode(); err != nil {
		t.Fatalf("test transaction is not serializable as a workshare: %v", err)
	}
	errs := pool.addTxs([]*types.Transaction{altbaseCash}, false, false)
	if len(errs) != 1 || errs[0] == nil || !strings.Contains(errs[0].Error(), "inactive chain") {
		t.Fatalf("got %v, want one inactive-chain error", errs)
	}
}
