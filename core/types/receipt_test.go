package types

import (
	"bytes"
	"testing"

	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/params"
	"altbase.io/go-altbase/rlp"
	"github.com/stretchr/testify/require"
)

func TestReceiptStoragePreservesStatus(t *testing.T) {
	for _, test := range []struct {
		name      string
		status    uint64
		postState []byte
	}{
		{name: "failed", status: ReceiptStatusFailed},
		{name: "successful", status: ReceiptStatusSuccessful},
		{name: "locked", status: ReceiptStatusLocked},
		{name: "legacy post state", postState: bytes.Repeat([]byte{0x42}, common.HashLength)},
	} {
		t.Run(test.name, func(t *testing.T) {
			stored := &ReceiptForStorage{Status: test.status, PostState: test.postState}
			protoReceipt, err := stored.ProtoEncode()
			require.NoError(t, err)
			var decoded ReceiptForStorage
			require.NoError(t, decoded.ProtoDecode(protoReceipt, common.Location{0, 0}))
			require.Equal(t, test.status, decoded.Status)
			require.Equal(t, test.postState, decoded.PostState)

			encoded, err := rlp.EncodeToBytes(stored)
			require.NoError(t, err)
			decoded = ReceiptForStorage{}
			require.NoError(t, rlp.DecodeBytes(encoded, &decoded))
			require.Equal(t, test.status, decoded.Status)
			require.Equal(t, test.postState, decoded.PostState)
		})
	}
}

func TestLockedReceiptKeepsConsensusEncoding(t *testing.T) {
	success := &Receipt{Type: ExternalTxType, Status: ReceiptStatusSuccessful}
	locked := &Receipt{Type: ExternalTxType, Status: ReceiptStatusLocked}
	want, err := rlp.EncodeToBytes(success)
	require.NoError(t, err)
	got, err := rlp.EncodeToBytes(locked)
	require.NoError(t, err)
	require.Equal(t, want, got)

	var successLeaf, lockedLeaf bytes.Buffer
	Receipts{success}.EncodeIndex(0, &successLeaf)
	Receipts{locked}.EncodeIndex(0, &lockedLeaf)
	require.Equal(t, successLeaf.Bytes(), lockedLeaf.Bytes())
}

func TestLegacyReceiptRestoresLockStatus(t *testing.T) {
	zone := common.Location{0, 0}
	altb := common.HexToAddress("0x0000000000000000000000000000000000000001", zone)
	altcs := common.HexToAddress("0x0080000000000000000000000000000000000001", zone)
	otherZone := common.HexToAddress("0x0100000000000000000000000000000000000001", zone)
	for _, test := range []struct {
		name         string
		etxType      uint64
		from, to     common.Address
		stored, want uint64
	}{
		{"ALTB to ALTCS", ConversionType, altb, altcs, ReceiptStatusSuccessful, ReceiptStatusLocked},
		{"ALTCS to ALTB", ConversionType, altcs, altb, ReceiptStatusSuccessful, ReceiptStatusLocked},
		{"coinbase", CoinbaseType, altb, altcs, ReceiptStatusSuccessful, ReceiptStatusLocked},
		{"failed conversion", ConversionType, altb, altcs, ReceiptStatusFailed, ReceiptStatusFailed},
		{"refund", ConversionRevertType, altb, altcs, ReceiptStatusSuccessful, ReceiptStatusSuccessful},
		{"cross-zone ALTCS output", ConversionType, otherZone, altcs, ReceiptStatusSuccessful, ReceiptStatusSuccessful},
		{"ordinary transfer", DefaultType, altb, altb, ReceiptStatusSuccessful, ReceiptStatusSuccessful},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx := NewTx(&ExternalTx{EtxType: test.etxType, Sender: test.from, To: &test.to})
			receipts := Receipts{{Status: test.stored}}
			require.NoError(t, receipts.DeriveFields(params.TestChainConfig, common.Hash{}, 1, Transactions{tx}))
			require.Equal(t, test.want, receipts[0].Status)
		})
	}
}
