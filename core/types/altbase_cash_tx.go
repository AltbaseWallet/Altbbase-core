package types

import (
	"math/big"

	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/params"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
)

type AltbaseCashTx struct {
	ChainID *big.Int // replay protection
	TxIn    TxIns    `json:"txIns"`
	TxOut   TxOuts   `json:"txOuts"`

	Signature *schnorr.Signature
	Data      []byte // Data is currently only used for wrapping AltbaseCash in the EVM

	// Work fields
	ParentHash *common.Hash
	MixHash    *common.Hash
	WorkNonce  *BlockNonce
}

type WireAltbaseCashTx struct {
	ChainID   *big.Int // replay protection
	TxIn      TxIns
	TxOut     TxOuts
	Signature []byte
	Data      []byte
}

// copy creates a deep copy of the transaction data and initializes all fields.
func (tx *AltbaseCashTx) copy() TxData {
	cpy := &AltbaseCashTx{
		ChainID:    new(big.Int),
		ParentHash: tx.ParentHash,
		MixHash:    tx.MixHash,
		WorkNonce:  tx.WorkNonce,
		Data:       common.CopyBytes(tx.Data),
	}
	if tx.ChainID != nil {
		cpy.ChainID.Set(tx.ChainID)
	}

	cpy.TxIn = make([]TxIn, len(tx.TxIn))
	cpy.TxOut = make([]TxOut, len(tx.TxOut))
	if tx.Signature != nil {
		cpy.Signature, _ = schnorr.ParseSignature(tx.Signature.Serialize()) // optional: fatal if error is not nil
	} else {
		cpy.Signature = new(schnorr.Signature)
	}
	copy(cpy.TxIn, tx.TxIn)
	copy(cpy.TxOut, tx.TxOut)
	return cpy
}

func (tx *AltbaseCashTx) copyToWire() *WireAltbaseCashTx {
	cpy := &WireAltbaseCashTx{
		ChainID:   new(big.Int),
		Signature: make([]byte, 64),
	}
	if tx.ChainID != nil {
		cpy.ChainID.Set(tx.ChainID)
	}

	cpy.TxIn = make([]TxIn, len(tx.TxIn))
	cpy.TxOut = make([]TxOut, len(tx.TxOut))
	cpy.Data = make([]byte, len(tx.Data))
	if tx.Signature != nil {
		copy(cpy.Signature, tx.Signature.Serialize())
	} else {
		copy(cpy.Signature, make([]byte, 64))
	}
	copy(cpy.TxIn, tx.TxIn)
	copy(cpy.TxOut, tx.TxOut)
	copy(cpy.Data, tx.Data)
	return cpy
}

func (tx *WireAltbaseCashTx) copyFromWire() *AltbaseCashTx {
	cpy := &AltbaseCashTx{
		ChainID: new(big.Int),
	}
	if tx.ChainID != nil {
		cpy.ChainID.Set(tx.ChainID)
	}

	cpy.TxIn = make([]TxIn, len(tx.TxIn))
	cpy.TxOut = make([]TxOut, len(tx.TxOut))
	cpy.Data = make([]byte, len(tx.Data))
	if tx.Signature != nil {
		cpy.Signature, _ = schnorr.ParseSignature(tx.Signature) // optional: fatal if error is not nil
	} else {
		cpy.Signature = new(schnorr.Signature)
	}
	copy(cpy.TxIn, tx.TxIn)
	copy(cpy.TxOut, tx.TxOut)
	copy(cpy.Data, tx.Data)
	return cpy
}

// accessors for innerTx.
func (tx *AltbaseCashTx) txType() byte                            { return AltbaseCashTxType }
func (tx *AltbaseCashTx) chainID() *big.Int                       { return tx.ChainID }
func (tx *AltbaseCashTx) txIn() TxIns                             { return tx.TxIn }
func (tx *AltbaseCashTx) txOut() TxOuts                           { return tx.TxOut }
func (tx *AltbaseCashTx) getSchnorrSignature() *schnorr.Signature { return tx.Signature }
func (tx *AltbaseCashTx) parentHash() *common.Hash                { return tx.ParentHash }
func (tx *AltbaseCashTx) mixHash() *common.Hash                   { return tx.MixHash }
func (tx *AltbaseCashTx) workNonce() *BlockNonce                  { return tx.WorkNonce }
func (tx *AltbaseCashTx) accessList() AccessList                  { panic("AltbaseCash TX does not have accessList") }
func (tx *AltbaseCashTx) data() []byte                            { return tx.Data }
func (tx *AltbaseCashTx) gas() uint64                             { panic("AltbaseCash TX does not have gas") }
func (tx *AltbaseCashTx) gasPrice() *big.Int                      { panic("AltbaseCash TX does not have gasPrice") }
func (tx *AltbaseCashTx) value() *big.Int                         { panic("AltbaseCash TX does not have value") }
func (tx *AltbaseCashTx) nonce() uint64                           { panic("AltbaseCash TX does not have nonce") }
func (tx *AltbaseCashTx) to() *common.Address                     { panic("AltbaseCash TX does not have to") }
func (tx *AltbaseCashTx) originatingTxHash() common.Hash {
	panic("AltbaseCash TX does not have originatingTxHash")
}
func (tx *AltbaseCashTx) etxIndex() uint16 { panic("AltbaseCash TX does not have etxIndex") }
func (tx *AltbaseCashTx) etxSender() common.Address {
	panic("AltbaseCash TX does not have etxSender")
}
func (tx *AltbaseCashTx) etxType() uint64 { panic("AltbaseCash TX does not have etxType") }

func (tx *AltbaseCashTx) getEcdsaSignatureValues() (v, r, s *big.Int) {
	panic("AltbaseCash TX does not have ECDSA signature values")
}

func (tx *AltbaseCashTx) setEcdsaSignatureValues(chainID, v, r, s *big.Int) {
	panic("AltbaseCash TX does not have ECDSA signature values")
}

func (tx *AltbaseCashTx) isCoinbase() bool {
	panic("altbaseCash TX does not have isCoinbase field")
}

// CalculateAltbaseCashTxGas calculates the total amount of gas a AltbaseCash tx uses (for fee calculation)
func CalculateAltbaseCashTxGas(transaction *Transaction, altbaseCashScalingFactor float64, location common.Location) uint64 {
	if transaction.Type() != AltbaseCashTxType {
		panic("CalculateAltbaseCashTxGas called on a transaction that is not a AltbaseCash transaction")
	}
	txGas := CalculateIntrinsicAltbaseCashTxGas(transaction, altbaseCashScalingFactor)
	for _, output := range transaction.TxOut() {
		toAddr := common.AddressBytes(output.Address)
		if !location.Equal(*toAddr.Location()) {
			// This output creates an ETX
			txGas += params.ETXGas + params.TxGas
		} else if location.Equal(*toAddr.Location()) && toAddr.IsInAltbaseLedgerScope() {
			// This output creates a conversion
			txGas += params.ETXGas + params.TxGas + params.ColdSloadCost(common.Big1, big.NewInt(0)) + params.ColdSloadCost(common.Big1, big.NewInt(0)) + params.SstoreSetGas(common.Big1, big.NewInt(0)) + params.SstoreSetGas(common.Big1, big.NewInt(0))
		}
	}
	return txGas
}

// CalculateBlockAltbaseCashTxGas calculates the amount of gas a AltbaseCash tx uses in a block (for block gas limit calculation)
func CalculateBlockAltbaseCashTxGas(transaction *Transaction, altbaseCashScalingFactor float64, location common.Location) uint64 {
	if transaction.Type() != AltbaseCashTxType {
		panic("CalculateAltbaseCashTxGas called on a transaction that is not a AltbaseCash transaction")
	}
	txGas := CalculateIntrinsicAltbaseCashTxGas(transaction, altbaseCashScalingFactor)
	for _, output := range transaction.TxOut() {
		toAddr := common.AddressBytes(output.Address)
		if !location.Equal(*toAddr.Location()) {
			// This output creates an ETX
			txGas += params.ETXGas
		} else if location.Equal(*toAddr.Location()) && toAddr.IsInAltbaseLedgerScope() {
			// This output creates a conversion
			txGas += params.ETXGas
		}
	}
	return txGas
}

// CalculateIntrinsicAltbaseCashTxGas calculates the intrinsic gas for a AltbaseCash tx without ETXs
func CalculateIntrinsicAltbaseCashTxGas(transaction *Transaction, scalingFactor float64) uint64 {
	if transaction.Type() != AltbaseCashTxType {
		panic("CalculateIntrinsicAltbaseCashTxGas called on a transaction that is not a AltbaseCash transaction")
	}
	baseRate := uint64(len(transaction.TxIn()))*params.SloadGas + uint64(len(transaction.TxOut()))*params.CallValueTransferGas + params.EcrecoverGas
	return params.CalculateAltbaseCashGasWithUTXOSetSizeScalingFactor(scalingFactor, baseRate)
}

func (tx *AltbaseCashTx) setTo(to common.Address) {
	panic("Cannot set To on a AltbaseCash transaction")
}

func (tx *AltbaseCashTx) setEtxType(typ uint64) {
	panic("Cannot set the etx type on a AltbaseCash transaction")
}

func (tx *AltbaseCashTx) setValue(value *big.Int) {
	panic("altbase TX does not have set value method")
}
