package core

import (
	"math/big"
	"testing"

	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/consensus/misc"
	"altbase.io/go-altbase/core/rawdb"
	"altbase.io/go-altbase/core/types"
	"altbase.io/go-altbase/log"
	"altbase.io/go-altbase/params"
	"github.com/stretchr/testify/require"
)

func TestAltbaseGenesisIsIndependentAndPersistent(t *testing.T) {
	genesis := DefaultAltbaseGenesisBlock()
	genesisHash := genesis.ToBlock(0).Hash()
	require.NotEqual(t, params.ProgpowColosseumGenesisHash, genesisHash)
	for _, location := range []common.Location{{}, {0}, {0, 0}} {
		genesis := DefaultAltbaseGenesisBlock()
		genesis.Config.Location = location
		require.Equal(t, genesisHash, genesis.ToBlock(0).Hash())
		db := rawdb.NewMemoryDatabase(log.Global)
		config, hash, err := SetupGenesisBlock(db, genesis, 0, nil, location, log.Global)
		require.NoError(t, err)
		require.Equal(t, genesisHash, hash)
		require.True(t, config.IsAltbase())
		require.Equal(t, params.AltbaseNetworkName, config.NetworkName())
		require.Equal(t, [2]params.NativeAsset{
			{Name: "Altbase", Symbol: "ALTB", Decimals: 18, Ledger: "account"},
			{Name: "Altbase Cash", Symbol: "ALTCS", Decimals: 3, Ledger: "utxo"},
		}, config.NativeAssets())
		config, hash, err = SetupGenesisBlock(db, nil, 0, nil, location, log.Global)
		require.NoError(t, err)
		require.True(t, config.IsAltbase())
		require.Equal(t, genesisHash, hash)
		require.NoError(t, db.Close())
	}
}

func TestAltbaseTransactionStartAtBlock500(t *testing.T) {
	previous := params.TimeToStartTx
	t.Cleanup(func() { params.TimeToStartTx = previous })
	params.TimeToStartTx = params.AltbaseTransactionStart - 1

	parent := types.EmptyWorkObject(common.ZONE_CTX)
	parent.SetNumber(big.NewInt(498), common.ZONE_CTX)
	require.Zero(t, CalcGasLimit(parent, params.GasCeil))
	require.Zero(t, misc.CalcStateLimit(parent, params.GasCeil))

	parent.SetNumber(big.NewInt(499), common.ZONE_CTX)
	require.Positive(t, CalcGasLimit(parent, params.GasCeil))
	require.Positive(t, misc.CalcStateLimit(parent, params.GasCeil))
}
