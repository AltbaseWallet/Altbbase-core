// Copyright 2015 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// The go-ethereum library is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with the go-ethereum library. If not, see <http://www.gnu.org/licenses/>.

package altbase

import (
	"context"
	"errors"
	"math/big"

	lru "github.com/hashicorp/golang-lru/v2"

	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/common/hexutil"
	"altbase.io/go-altbase/consensus"
	"altbase.io/go-altbase/core"
	"altbase.io/go-altbase/core/bloombits"
	"altbase.io/go-altbase/core/rawdb"
	"altbase.io/go-altbase/core/state"
	"altbase.io/go-altbase/core/types"
	"altbase.io/go-altbase/core/vm"
	"altbase.io/go-altbase/ethdb"
	"altbase.io/go-altbase/event"
	"altbase.io/go-altbase/log"
	"altbase.io/go-altbase/params"
	"altbase.io/go-altbase/rpc"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
)

const (
	// Cache size for UncleWorkShareClassification results
	uncleWorkShareClassificationCacheSize = 100000
)

// AltbaseAPIBackend implements altbaseapi.Backend for full nodes
type AltbaseAPIBackend struct {
	extRPCEnabled                     bool
	altbase                           *Altbase
	uncleWorkShareClassificationCache *lru.Cache[common.Hash, types.WorkShareValidity]
}

func (b *AltbaseAPIBackend) RpcVersion() string {
	return b.altbase.rpcVersion
}

// ChainConfig returns the active chain configuration.
func (b *AltbaseAPIBackend) ChainConfig() *params.ChainConfig {
	return b.altbase.core.Config()
}

func (b *AltbaseAPIBackend) TxPool() *core.TxPool {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil
	}
	return b.altbase.core.TxPool()
}

func (b *AltbaseAPIBackend) NodeLocation() common.Location {
	return b.altbase.core.NodeLocation()
}

func (b *AltbaseAPIBackend) NodeCtx() int {
	return b.altbase.core.NodeCtx()
}

func (b *AltbaseAPIBackend) CurrentBlock() *types.WorkObject {
	return b.altbase.core.CurrentBlock()
}

// CurrentLogEntropy returns the logarithm of the total entropy reduction since genesis for our current head block
func (b *AltbaseAPIBackend) CurrentLogEntropy() *big.Int {
	return b.altbase.core.CurrentLogEntropy()
}

// TotalLogEntropy returns the total entropy reduction if the chain since genesis to the given header
func (b *AltbaseAPIBackend) TotalLogEntropy(header *types.WorkObject) *big.Int {
	return b.altbase.core.TotalLogEntropy(header)
}

// CalcOrder returns the order of the block within the hierarchy of chains
func (b *AltbaseAPIBackend) CalcOrder(header *types.WorkObject) (*big.Int, int, error) {
	return b.altbase.core.CalcOrder(header)
}

func (b *AltbaseAPIBackend) HeaderByNumber(ctx context.Context, number rpc.BlockNumber) (*types.WorkObject, error) {
	// Pending block is only known by the miner
	if number == rpc.PendingBlockNumber {
		block := b.altbase.core.PendingBlock()
		return block, nil
	}
	// Otherwise resolve and return the block
	if number == rpc.LatestBlockNumber {
		return b.altbase.core.CurrentBlock(), nil
	}
	return b.altbase.core.GetHeaderByNumber(uint64(number)), nil
}

func (b *AltbaseAPIBackend) HeaderByNumberOrHash(ctx context.Context, blockNrOrHash rpc.BlockNumberOrHash) (*types.WorkObject, error) {
	if blockNr, ok := blockNrOrHash.Number(); ok {
		return b.HeaderByNumber(ctx, blockNr)
	}
	if hash, ok := blockNrOrHash.Hash(); ok {
		header := b.altbase.core.GetHeaderByHash(hash)
		if header == nil {
			return nil, errors.New("header for hash not found")
		}
		if blockNrOrHash.RequireCanonical && b.altbase.core.GetCanonicalHash(header.NumberU64(b.NodeCtx())) != hash {
			return nil, errors.New("hash is not currently canonical")
		}
		return header, nil
	}
	return nil, errors.New("invalid arguments; neither block nor hash specified")
}

func (b *AltbaseAPIBackend) HeaderByHash(ctx context.Context, hash common.Hash) (*types.WorkObject, error) {
	return b.altbase.core.GetHeaderByHash(hash), nil
}

func (b *AltbaseAPIBackend) BlockByNumber(ctx context.Context, number rpc.BlockNumber) (*types.WorkObject, error) {
	// Pending block is only known by the miner
	if number == rpc.PendingBlockNumber {
		block := b.altbase.core.PendingBlock()
		return block, nil
	}
	// Otherwise resolve and return the block
	if number == rpc.LatestBlockNumber {
		number = rpc.BlockNumber(b.altbase.core.CurrentHeader().NumberU64(b.NodeCtx()))
	}
	return b.altbase.core.GetBlockByNumber(uint64(number)), nil
}

func (b *AltbaseAPIBackend) BlockByHash(ctx context.Context, hash common.Hash) (*types.WorkObject, error) {
	return b.altbase.core.GetBlockByHash(hash), nil
}

func (b *AltbaseAPIBackend) BlockOrCandidateByHash(hash common.Hash) *types.WorkObject {
	return b.altbase.core.GetBlockOrCandidateByHash(hash)
}

func (b *AltbaseAPIBackend) BlockByNumberOrHash(ctx context.Context, blockNrOrHash rpc.BlockNumberOrHash) (*types.WorkObject, error) {
	if blockNr, ok := blockNrOrHash.Number(); ok {
		return b.BlockByNumber(ctx, blockNr)
	}
	if hash, ok := blockNrOrHash.Hash(); ok {
		header := b.altbase.core.GetHeaderByHash(hash)
		if header == nil {
			return nil, errors.New("header for hash not found")
		}
		if blockNrOrHash.RequireCanonical && b.altbase.core.GetCanonicalHash(header.NumberU64(b.NodeCtx())) != hash {
			return nil, errors.New("hash is not currently canonical")
		}
		block := b.altbase.core.GetBlock(hash, header.NumberU64(b.NodeCtx()))
		if block == nil {
			return nil, errors.New("header found, but block body is missing")
		}
		return block, nil
	}
	return nil, errors.New("invalid arguments; neither block nor hash specified")
}

func (b *AltbaseAPIBackend) PendingBlockAndReceipts() (*types.WorkObject, types.Receipts) {
	return b.altbase.core.PendingBlockAndReceipts()
}

func (b *AltbaseAPIBackend) StateAndHeaderByNumber(ctx context.Context, number rpc.BlockNumber) (*state.StateDB, *types.WorkObject, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, nil, errors.New("stateAndHeaderByNumber can only be called in zone chain")
	}
	// Pending state is only known by the miner
	if number == rpc.PendingBlockNumber {
		block := b.altbase.core.Pending()
		return &state.StateDB{}, block, nil
	}
	// Otherwise resolve the block number and return its state
	header, err := b.HeaderByNumber(ctx, number)
	if err != nil {
		return nil, nil, err
	}
	if header == nil {
		return nil, nil, errors.New("header not found")
	}
	stateDb, err := b.altbase.Core().StateAt(header.EVMRoot(), header.EtxSetRoot(), header.AltbaseStateSize())
	return stateDb, header, err
}

func (b *AltbaseAPIBackend) StateAndHeaderByNumberOrHash(ctx context.Context, blockNrOrHash rpc.BlockNumberOrHash) (*state.StateDB, *types.WorkObject, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, nil, errors.New("stateAndHeaderByNumberOrHash can only be called in zone chain")
	}
	if blockNr, ok := blockNrOrHash.Number(); ok {
		return b.StateAndHeaderByNumber(ctx, blockNr)
	}
	if hash, ok := blockNrOrHash.Hash(); ok {
		header, err := b.HeaderByHash(ctx, hash)
		if err != nil {
			return nil, nil, err
		}
		if header == nil {
			return nil, nil, errors.New("header for hash not found")
		}
		if blockNrOrHash.RequireCanonical && b.altbase.core.GetCanonicalHash(header.NumberU64(b.NodeCtx())) != hash {
			return nil, nil, errors.New("hash is not currently canonical")
		}
		stateDb, err := b.altbase.Core().StateAt(header.EVMRoot(), header.EtxSetRoot(), header.AltbaseStateSize())
		return stateDb, header, err
	}
	return nil, nil, errors.New("invalid arguments; neither block nor hash specified")
}

func (b *AltbaseAPIBackend) GetOutpointsByAddressAndRange(ctx context.Context, address common.Address, start, end uint32) ([]*types.OutpointAndDenomination, error) {
	return b.altbase.core.GetOutpointsByAddressAndRange(address, start, end)
}

func (b *AltbaseAPIBackend) AddressOutpoints(ctx context.Context, address common.Address) ([]*types.OutpointAndDenomination, error) {
	return rawdb.ReadAddressUTXOs(b.altbase.core.Database(), address.Bytes20())
}

func (b *AltbaseAPIBackend) UTXOsByAddress(ctx context.Context, address common.Address) ([]*types.UtxoEntry, error) {
	return b.altbase.core.GetUTXOsByAddress(address)
}

func (b *AltbaseAPIBackend) WriteAddressOutpoints(outpoints map[[20]byte][]*types.OutpointAndDenomination) error {
	return b.altbase.core.WriteAddressOutpoints(outpoints)
}

func (b *AltbaseAPIBackend) GetReceipts(ctx context.Context, hash common.Hash) (types.Receipts, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, errors.New("getReceipts can only be called in zone chain")
	}
	return b.altbase.core.GetReceiptsByHash(hash), nil
}

func (b *AltbaseAPIBackend) GetPrimeBlock(blockHash common.Hash) *types.WorkObject {
	return b.altbase.core.GetPrimeBlock(blockHash)
}

// GetBloom returns the bloom for the given block hash
func (b *AltbaseAPIBackend) GetBloom(hash common.Hash) (*types.Bloom, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, errors.New("getBloom can only be called in zone chain")
	}
	return b.altbase.core.Slice().HeaderChain().GetBloom(hash)
}

// GetBlock returns the Block for the given block hash
func (b *AltbaseAPIBackend) GetBlock(hash common.Hash, number uint64) (*types.WorkObject, error) {
	return b.altbase.core.Slice().HeaderChain().GetBlock(hash, number), nil
}

func (b *AltbaseAPIBackend) GetLogs(ctx context.Context, hash common.Hash) ([][]*types.Log, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, errors.New("getLogs can only be called in zone chain")
	}
	receipts := b.altbase.core.GetReceiptsByHash(hash)
	if receipts == nil {
		return nil, nil
	}
	logs := make([][]*types.Log, len(receipts))
	for i, receipt := range receipts {
		logs[i] = receipt.Logs
	}
	return logs, nil
}

func (b *AltbaseAPIBackend) GetEVM(ctx context.Context, msg core.Message, state *state.StateDB, header *types.WorkObject, parent *types.WorkObject, vmConfig *vm.Config) (*vm.EVM, func() error, error) {
	vmError := func() error { return nil }
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, vmError, errors.New("getEvm can only be called in zone chain")
	}
	if parent == nil {
		return nil, nil, errors.New("parent block not found, parenthash: " + header.ParentHash(b.NodeCtx()).String())
	}
	if vmConfig == nil {
		vmConfig = b.altbase.core.GetVMConfig()
	}
	txContext := core.NewEVMTxContext(msg)
	context, err := core.NewEVMBlockContext(header, parent, b.altbase.Core(), nil)
	if err != nil {
		return nil, vmError, err
	}
	return vm.NewEVM(context, txContext, state, b.altbase.core.Config(), *vmConfig, nil), vmError, nil
}

func (b *AltbaseAPIBackend) SubscribeRemovedLogsEvent(ch chan<- core.RemovedLogsEvent) event.Subscription {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil
	}
	return b.altbase.Core().SubscribeRemovedLogsEvent(ch)
}

func (b *AltbaseAPIBackend) SubscribePendingLogsEvent(ch chan<- []*types.Log) event.Subscription {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil
	}
	return b.altbase.core.SubscribePendingLogs(ch)
}

func (b *AltbaseAPIBackend) SubscribeUnlocksEvent(ch chan<- core.UnlocksEvent) event.Subscription {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil
	}
	return b.altbase.core.SubscribeUnlocks(ch)
}

func (b *AltbaseAPIBackend) SubscribeChainEvent(ch chan<- core.ChainEvent) event.Subscription {
	return b.altbase.Core().SubscribeChainEvent(ch)
}

func (b *AltbaseAPIBackend) SubscribeChainEventForHC(ch chan<- core.ChainEvent) event.Subscription {
	return b.altbase.Core().SubscribeChainEventForHC(ch)
}

func (b *AltbaseAPIBackend) SubscribeChainHeadEvent(ch chan<- core.ChainHeadEvent) event.Subscription {
	return b.altbase.Core().SubscribeChainHeadEvent(ch)
}

func (b *AltbaseAPIBackend) SubscribeChainSideEvent(ch chan<- core.ChainSideEvent) event.Subscription {
	return b.altbase.Core().SubscribeChainSideEvent(ch)
}

func (b *AltbaseAPIBackend) SubscribeNewWorkshareEvent(ch chan<- core.NewWorkshareEvent) event.Subscription {
	return b.altbase.Core().SubscribeNewWorkshareEvent(ch)
}

func (b *AltbaseAPIBackend) SendNewWorkshareEvent(workshare *types.WorkObject) {
	b.altbase.Core().SendNewWorkshareEvent(workshare)
}

func (b *AltbaseAPIBackend) SubscribeLogsEvent(ch chan<- []*types.Log) event.Subscription {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil
	}
	return b.altbase.Core().SubscribeLogsEvent(ch)
}

func (b *AltbaseAPIBackend) SendTx(ctx context.Context, signedTx *types.Transaction) error {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return errors.New("sendTx can only be called in zone chain")
	}
	return b.altbase.Core().AddLocal(signedTx)
}

func (b *AltbaseAPIBackend) SendRemoteTx(remoteTx *types.Transaction) error {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return errors.New("sendTx can only be called in zone chain")
	}
	b.altbase.Core().AddRemote(remoteTx)
	return nil
}

func (b *AltbaseAPIBackend) SendRemoteTxs(remoteTxs types.Transactions) []error {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return []error{errors.New("SendRemoteTxs can only be called in zone chain")}
	}
	b.altbase.Core().AddRemotes(remoteTxs)
	return nil
}

func (b *AltbaseAPIBackend) GetPoolTransactions() (types.Transactions, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, errors.New("getPoolTransactions can only be called in zone chain")
	}
	pending, err := b.altbase.core.TxPoolPending()
	if err != nil {
		return nil, err
	}
	var txs types.Transactions
	for _, batch := range pending {
		txs = append(txs, batch...)
	}
	return txs, nil
}

func (b *AltbaseAPIBackend) GetPoolTransaction(hash common.Hash) *types.Transaction {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil
	}
	return b.altbase.core.Get(hash)
}

func (b *AltbaseAPIBackend) GetTransaction(ctx context.Context, txHash common.Hash) (*types.Transaction, common.Hash, uint64, uint64, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, common.Hash{}, 0, 0, errors.New("getTransaction can only be called in zone chain")
	}
	tx, blockHash, blockNumber, index := rawdb.ReadTransaction(b.altbase.ChainDb(), txHash)
	if tx == nil {
		return nil, common.Hash{}, 0, 0, errors.New("transaction not found")
	}
	return tx, blockHash, blockNumber, index, nil
}

func (b *AltbaseAPIBackend) GetPoolNonce(ctx context.Context, addr common.Address) (uint64, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return 0, errors.New("getPoolNonce can only be called in zone chain")
	}
	return b.altbase.core.Nonce(addr), nil
}

func (b *AltbaseAPIBackend) SendTxToSharingClients(tx *types.Transaction) error {
	return b.altbase.core.SendTxToSharingClients(tx)
}

func (b *AltbaseAPIBackend) GetRollingFeeInfo() (min, max, avg *big.Int) {
	return b.altbase.core.GetRollingFeeInfo()
}

func (b *AltbaseAPIBackend) GetPoolGasPrice() *big.Int {
	return b.altbase.core.GetPoolGasPrice()
}

func (b *AltbaseAPIBackend) Stats() (pending int, queued int, altbaseCash int) {
	return b.altbase.core.Stats()
}

func (b *AltbaseAPIBackend) TxPoolContent() (map[common.InternalAddress]types.Transactions, map[common.InternalAddress]types.Transactions) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, nil
	}
	return b.altbase.core.Content()
}

func (b *AltbaseAPIBackend) TxPoolContentFrom(addr common.Address) (types.Transactions, types.Transactions) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, nil
	}
	return b.altbase.core.ContentFrom(addr)
}

func (b *AltbaseAPIBackend) SuggestFinalityDepth(ctx context.Context, altbaseCashValue *big.Int, correlatedRisk *big.Int) (*big.Int, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return common.Big0, errors.New("suggestFinalityDepth can only be called in zone chain")
	}
	return b.altbase.core.SuggestFinalityDepth(altbaseCashValue, correlatedRisk), nil
}

func (b *AltbaseAPIBackend) ChainDb() ethdb.Database {
	return b.altbase.ChainDb()
}

func (b *AltbaseAPIBackend) EventMux() *event.TypeMux {
	return b.altbase.EventMux()
}

func (b *AltbaseAPIBackend) ExtRPCEnabled() bool {
	return b.extRPCEnabled
}

func (b *AltbaseAPIBackend) RPCGasCap() uint64 {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return 0
	}
	return b.altbase.config.RPCGasCap
}

func (b *AltbaseAPIBackend) RPCTxFeeCap() float64 {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return 0
	}
	return b.altbase.config.RPCTxFeeCap
}

func (b *AltbaseAPIBackend) BloomStatus() (uint64, uint64) {
	sections, _, _ := b.altbase.bloomIndexer.Sections()
	return params.BloomBitsBlocks, sections
}

func (b *AltbaseAPIBackend) ServiceFilter(ctx context.Context, session *bloombits.MatcherSession) {
	for i := 0; i < bloomFilterThreads; i++ {
		go session.Multiplex(bloomRetrievalBatch, bloomRetrievalWait, b.altbase.bloomRequests)
	}
}

func (b *AltbaseAPIBackend) Engine(header *types.WorkObjectHeader) consensus.Engine {
	return b.altbase.Engine(header)
}

func (b *AltbaseAPIBackend) CurrentHeader() *types.WorkObject {
	return b.altbase.core.CurrentHeader()
}

func (b *AltbaseAPIBackend) StateAtBlock(ctx context.Context, block *types.WorkObject, reexec uint64, base *state.StateDB, checkLive bool) (*state.StateDB, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, errors.New("stateAtBlock can only be called in zone chain")
	}
	return b.altbase.core.StateAtBlock(block, reexec, base, checkLive)
}

func (b *AltbaseAPIBackend) StateAtTransaction(ctx context.Context, block *types.WorkObject, txIndex int, reexec uint64) (core.Message, vm.BlockContext, *state.StateDB, error) {
	nodeCtx := b.altbase.core.NodeCtx()
	if nodeCtx != common.ZONE_CTX {
		return nil, vm.BlockContext{}, nil, errors.New("stateAtTransaction can only be called in zone chain")
	}
	return b.altbase.core.StateAtTransaction(block, txIndex, reexec)
}

func (b *AltbaseAPIBackend) Append(header *types.WorkObject, manifest types.BlockManifest, domTerminus common.Hash, domOrigin bool, newInboundEtxs types.Transactions) (types.Transactions, error) {
	return b.altbase.core.Append(header, manifest, domTerminus, domOrigin, newInboundEtxs)
}

func (b *AltbaseAPIBackend) DownloadBlocksInManifest(hash common.Hash, manifest types.BlockManifest, entropy *big.Int) {
	b.altbase.core.DownloadBlocksInManifest(hash, manifest, entropy)
}

func (b *AltbaseAPIBackend) ConstructLocalMinedBlock(header *types.WorkObject) (*types.WorkObject, error) {
	return b.altbase.core.ConstructLocalMinedBlock(header)
}

func (b *AltbaseAPIBackend) ReceiveWorkShare(workShare *types.WorkObjectHeader) error {
	// Evaluate the validity of the share and add it to the chain.
	shareView, isBlock, isWorkShare, err := b.altbase.core.ReceiveWorkShare(workShare)
	if err != nil && !isBlock && !isWorkShare {
		// An error was returned and this isn't a block or regular share indicating the object is not even a valid p2p share.
		return err
	}
	// this is the case of a p2p share with no transactions
	if shareView == nil && err == nil {
		return nil
	}
	if isBlock {
		return nil
	}

	return b.BroadcastWorkShare(shareView, b.NodeLocation())
}

func (b *AltbaseAPIBackend) GetPendingBlockBody(powId types.PowID, sealHash common.Hash) *types.WorkObject {
	return b.altbase.core.GetPendingBlockBody(powId, sealHash)
}

func (b *AltbaseAPIBackend) AddPendingAuxPow(powId types.PowID, sealHash common.Hash, auxpow *types.AuxPow) {
	b.altbase.core.AddPendingAuxPow(powId, sealHash, auxpow)
}

func (b *AltbaseAPIBackend) GetAltbaseHeaderForDonorHash(donorHash common.Hash) *types.WorkObjectHeader {
	return b.altbase.core.GetAltbaseHeaderForDonorHash(donorHash)
}

func (b *AltbaseAPIBackend) GetBlockForWorkShareHash(workshareHash common.Hash) *types.WorkObject {
	return b.altbase.core.GetBlockForWorkShareHash(workshareHash)
}

func (b *AltbaseAPIBackend) SubmitBlock(raw hexutil.Bytes, powId types.PowID) (common.Hash, uint64, types.WorkShareValidity, error) {
	wo, err := b.altbase.core.SubmitBlock(raw, powId)
	if err != nil {
		return common.Hash{}, 0, types.Invalid, err
	}

	validity := b.altbase.core.UncleWorkShareClassification(wo.WorkObjectHeader())
	if validity == types.Invalid {
		return common.Hash{}, 0, validity, errors.New("invalid proof of work")
	}

	return wo.Hash(), wo.NumberU64(common.ZONE_CTX), validity, b.ReceiveMinedHeader(wo)
}

func (b *AltbaseAPIBackend) ReceiveMinedHeader(wo *types.WorkObject) error {

	if b.NodeCtx() == common.ZONE_CTX {
		// Once the sealhash and the nonce is recieved, the workshare is constructed
		workShare, isBlock, isWorkShare, err := b.altbase.core.ReceiveWorkShare(wo.WorkObjectHeader())
		if err == nil && !isBlock && isWorkShare {
			if workShare != nil {
				// Only if the workshare had transactions should it be broadcasted.
				// Broadcast the share to P2P backend.
				err = b.BroadcastWorkShare(workShare, b.NodeLocation())
				if err != nil {
					b.Logger().WithField("err", err).Error("Error broadcasting block")
				}
			}
			return nil
		} else if err != nil {
			return err
		}
	}

	block, err := b.altbase.core.ReceiveMinedHeader(wo)
	if err != nil {
		return err
	}

	// Broadcast the block and announce chain insertion event
	if block.Header() != nil {
		err := b.BroadcastBlock(block, b.NodeLocation())
		if err != nil {
			b.Logger().WithField("err", err).Error("Error broadcasting block")
		}
		if b.NodeLocation().Context() == common.ZONE_CTX {
			err = b.BroadcastHeader(block, b.NodeLocation())
			if err != nil {
				b.Logger().WithField("err", err).Error("Error broadcasting header")
			}
		}
	}

	return nil
}

func (b *AltbaseAPIBackend) GetTxsFromBroadcastSet(hash common.Hash) (types.Transactions, error) {
	return b.altbase.core.GetTxsFromBroadcastSet(hash)
}

func (b *AltbaseAPIBackend) InsertBlock(ctx context.Context, block *types.WorkObject) (int, error) {
	return b.altbase.core.InsertChain([]*types.WorkObject{block})
}

func (b *AltbaseAPIBackend) WriteBlock(block *types.WorkObject) {
	b.altbase.core.WriteBlock(block)
}

func (b *AltbaseAPIBackend) PendingBlock() *types.WorkObject {
	return b.altbase.core.PendingBlock()
}

func (b *AltbaseAPIBackend) RequestDomToAppendOrFetch(hash common.Hash, entropy *big.Int, order int) {
	b.altbase.core.RequestDomToAppendOrFetch(hash, entropy, order)
}

func (b *AltbaseAPIBackend) ProcessingState() bool {
	return b.altbase.core.ProcessingState()
}

func (b *AltbaseAPIBackend) NewGenesisPendingHeader(pendingHeader *types.WorkObject, domTerminus common.Hash, genesisHash common.Hash) error {
	return b.altbase.core.NewGenesisPendigHeader(pendingHeader, domTerminus, genesisHash)
}

func (b *AltbaseAPIBackend) SetCurrentExpansionNumber(expansionNumber uint8) {
	b.altbase.core.SetCurrentExpansionNumber(expansionNumber)
}

func (b *AltbaseAPIBackend) GetExpansionNumber() uint8 {
	return b.altbase.core.GetExpansionNumber()
}

func (b *AltbaseAPIBackend) WriteGenesisBlock(block *types.WorkObject, location common.Location) {
	b.altbase.core.WriteGenesisBlock(block, location)
}

func (b *AltbaseAPIBackend) GetPendingHeader(powID types.PowID, coinbase common.Address, extraData []byte, lock uint8) (*types.WorkObject, error) {
	return b.altbase.core.GetPendingHeader(powID, coinbase, extraData, lock)
}

func (b *AltbaseAPIBackend) WorkShareLogEntropy(wo *types.WorkObject) (*big.Int, error) {
	return b.altbase.core.WorkShareLogEntropy(wo)
}

func (b *AltbaseAPIBackend) GetManifest(blockHash common.Hash) (types.BlockManifest, error) {
	return b.altbase.core.GetManifest(blockHash)
}

func (b *AltbaseAPIBackend) GetSubManifest(slice common.Location, blockHash common.Hash) (types.BlockManifest, error) {
	return b.altbase.core.GetSubManifest(slice, blockHash)
}

func (b *AltbaseAPIBackend) AddPendingEtxs(pEtxs types.PendingEtxs) error {
	return b.altbase.core.AddPendingEtxs(pEtxs)
}

func (b *AltbaseAPIBackend) AddPendingEtxsRollup(pEtxsRollup types.PendingEtxsRollup) error {
	return b.altbase.core.AddPendingEtxsRollup(pEtxsRollup)
}

func (b *AltbaseAPIBackend) SubscribePendingHeaderEvent(ch chan<- *types.WorkObject) event.Subscription {
	return b.altbase.core.SubscribePendingHeader(ch)
}

func (b *AltbaseAPIBackend) GenerateRecoveryPendingHeader(pendingHeader *types.WorkObject, checkpointHashes types.Termini) error {
	return b.altbase.core.GenerateRecoveryPendingHeader(pendingHeader, checkpointHashes)
}

func (b *AltbaseAPIBackend) GetPendingEtxsRollupFromSub(hash common.Hash, location common.Location) (types.PendingEtxsRollup, error) {
	return b.altbase.core.GetPendingEtxsRollupFromSub(hash, location)
}

func (b *AltbaseAPIBackend) GetPendingEtxsFromSub(hash common.Hash, location common.Location) (types.PendingEtxs, error) {
	return b.altbase.core.GetPendingEtxsFromSub(hash, location)
}

func (b *AltbaseAPIBackend) Logger() *log.Logger {
	return b.altbase.logger
}

func (b *AltbaseAPIBackend) GetSlicesRunning() []common.Location {
	return b.altbase.core.GetSlicesRunning()
}

func (b *AltbaseAPIBackend) SetSubInterface(subInterface core.CoreBackend, location common.Location) {
	b.altbase.core.SetSubInterface(subInterface, location)
}

func (b *AltbaseAPIBackend) AddGenesisPendingEtxs(block *types.WorkObject) {
	b.altbase.core.AddGenesisPendingEtxs(block)
}

func (b *AltbaseAPIBackend) GetWorkShareP2PThreshold() int {
	return b.altbase.config.WorkShareP2PThreshold
}

func (b *AltbaseAPIBackend) SetWorkShareP2PThreshold(threshold int) {
	b.altbase.SetWorkShareP2PThreshold(threshold)
}

func (b *AltbaseAPIBackend) SubscribeExpansionEvent(ch chan<- core.ExpansionEvent) event.Subscription {
	return b.altbase.core.SubscribeExpansionEvent(ch)
}

func (b *AltbaseAPIBackend) SendWorkShare(workShare *types.WorkObjectHeader) error {
	return b.altbase.core.SendWorkShare(workShare)
}

func (b *AltbaseAPIBackend) CheckIfValidWorkShare(workShare *types.WorkObjectHeader) types.WorkShareValidity {
	return b.altbase.core.CheckIfValidWorkShare(workShare)
}

func (b *AltbaseAPIBackend) SetDomInterface(domInterface core.CoreBackend) {
	b.altbase.core.SetDomInterface(domInterface)
}

func (b *AltbaseAPIBackend) GetMaxTxInWorkShare() uint64 {
	return b.altbase.core.GetMaxTxInWorkShare()
}

func (b *AltbaseAPIBackend) TxMiningEnabled() bool {
	return b.altbase.core.TxMiningEnabled()
}

func (b *AltbaseAPIBackend) GetWorkShareThreshold() int {
	return b.altbase.core.GetWorkShareThreshold()
}

func (b *AltbaseAPIBackend) GetPendingWorkShares() []*types.WorkObjectHeader {
	return b.altbase.core.GetPendingWorkShares()
}

func (b *AltbaseAPIBackend) GetWorkshareLRUDump(limit int) map[string]interface{} {
	return b.altbase.core.GetWorkshareLRUDump(limit)
}

func (b *AltbaseAPIBackend) GetMinerEndpoints() []string {
	return b.altbase.core.GetMinerEndpoints()
}

func (b *AltbaseAPIBackend) BadHashExistsInChain() bool {
	return b.altbase.core.BadHashExistsInChain()
}

func (b *AltbaseAPIBackend) IsBlockHashABadHash(hash common.Hash) bool {
	return b.altbase.core.IsBlockHashABadHash(hash)
}

func (b *AltbaseAPIBackend) ComputeEfficiencyScore(header *types.WorkObject) (uint16, error) {
	return b.altbase.core.ComputeEfficiencyScore(header)
}

func (b *AltbaseAPIBackend) ComputeExpansionNumber(parent *types.WorkObject) (uint8, error) {
	return b.altbase.core.ComputeExpansionNumber(parent)
}

func (b *AltbaseAPIBackend) Config() *params.ChainConfig {
	return b.altbase.core.Config()
}

func (b *AltbaseAPIBackend) GenesisAllocs() []params.GenesisAccount {
	return b.altbase.config.GenesisAllocs
}

func (b *AltbaseAPIBackend) ForfeitureAddresses() map[common.AddressBytes]bool {
	return b.altbase.config.ForfeitureAddresses
}

func (b *AltbaseAPIBackend) FounderForfeitureAddresses() map[common.AddressBytes]bool {
	return b.altbase.config.FounderForfeitureAddresses
}

func (b *AltbaseAPIBackend) GetBlockByHash(hash common.Hash) *types.WorkObject {
	return b.altbase.core.GetBlockByHash(hash)
}

func (b *AltbaseAPIBackend) GetHeaderByHash(hash common.Hash) *types.WorkObject {
	return b.altbase.core.GetHeaderByHash(hash)
}

func (b *AltbaseAPIBackend) GetHeaderByNumber(number uint64) *types.WorkObject {
	return b.altbase.core.GetHeaderByNumber(number)
}

func (b *AltbaseAPIBackend) GetTerminiByHash(hash common.Hash) *types.Termini {
	return b.altbase.core.GetTerminiByHash(hash)
}

func (b *AltbaseAPIBackend) IsGenesisHash(hash common.Hash) bool {
	return b.altbase.core.IsGenesisHash(hash)
}

func (b *AltbaseAPIBackend) UpdateEtxEligibleSlices(header *types.WorkObject, location common.Location) common.Hash {
	return b.altbase.core.UpdateEtxEligibleSlices(header, location)
}

func (b *AltbaseAPIBackend) SanityCheckWorkObjectBlockViewBody(wo *types.WorkObject) error {
	return b.altbase.core.SanityCheckWorkObjectBlockViewBody(wo)
}

func (b *AltbaseAPIBackend) SanityCheckWorkObjectHeaderViewBody(wo *types.WorkObject) error {
	return b.altbase.core.SanityCheckWorkObjectHeaderViewBody(wo)
}

func (b *AltbaseAPIBackend) SanityCheckWorkObjectShareViewBody(wo *types.WorkObject) error {
	return b.altbase.core.SanityCheckWorkObjectShareViewBody(wo)
}

func (b *AltbaseAPIBackend) CheckInCalcOrderCache(hash common.Hash) (*big.Int, int, bool) {
	return b.altbase.core.CheckInCalcOrderCache(hash)
}

func (b *AltbaseAPIBackend) AddToCalcOrderCache(hash common.Hash, order int, intrinsicS *big.Int) {
	b.altbase.core.AddToCalcOrderCache(hash, order, intrinsicS)
}

func (b *AltbaseAPIBackend) ApplyPoWFilter(wo *types.WorkObject) pubsub.ValidationResult {
	return b.altbase.core.ApplyPoWFilter(wo)
}

func (b *AltbaseAPIBackend) WorkShareDistance(wo *types.WorkObject, ws *types.WorkObjectHeader) (*big.Int, error) {
	return b.altbase.core.WorkShareDistance(wo, ws)
}

func (b *AltbaseAPIBackend) Database() ethdb.Database {
	return b.altbase.ChainDb()
}

func (b *AltbaseAPIBackend) GeneratePendingHeader(block *types.WorkObject, fill bool) (*types.WorkObject, error) {
	return b.altbase.core.GeneratePendingHeader(block, fill)
}

func (b *AltbaseAPIBackend) MakeFullPendingHeader(primePh, regionPh, zonePh *types.WorkObject) *types.WorkObject {
	return b.altbase.core.MakeFullPendingHeader(primePh, regionPh, zonePh)
}

func (b *AltbaseAPIBackend) CalcBaseFee(wo *types.WorkObject) *big.Int {
	return b.altbase.core.CalcBaseFee(wo)
}

func (b *AltbaseAPIBackend) GetKAltbaseAndUpdateBit(blockHash common.Hash) (*big.Int, uint8, error) {
	return b.altbase.core.GetKAltbaseAndUpdateBit(blockHash)
}

func (b *AltbaseAPIBackend) ComputeMinerDifficulty(parent *types.WorkObject) *big.Int {
	return b.altbase.core.ComputeMinerDifficulty(parent)
}

func (b *AltbaseAPIBackend) CheckPowIdValidity(header *types.WorkObjectHeader) error {
	return b.altbase.core.CheckPowIdValidity(header)
}

func (b *AltbaseAPIBackend) CheckPowIdValidityForWorkshare(header *types.WorkObjectHeader) error {
	return b.altbase.core.CheckPowIdValidityForWorkshare(header)
}

func (b *AltbaseAPIBackend) CalculatePowDiffAndCount(parent *types.WorkObject, header *types.WorkObjectHeader, powId types.PowID) (*big.Int, *big.Int, *big.Int) {
	return b.altbase.core.CalculatePowDiffAndCount(parent, header, powId)
}

func (b *AltbaseAPIBackend) CalculateShareTarget(parent, wo *types.WorkObject) *big.Int {
	return b.altbase.core.CalculateShareTarget(parent, wo)
}

func (b *AltbaseAPIBackend) CountWorkSharesByAlgo(wo *types.WorkObject) (int, int, int, int, int) {
	return b.altbase.core.CountWorkSharesByAlgo(wo)
}

func (b *AltbaseAPIBackend) SendAuxPowTemplate(auxTemplate *types.AuxTemplate) error {
	return b.altbase.core.SendAuxPowTemplate(auxTemplate)
}

func (b *AltbaseAPIBackend) GetBestAuxTemplate(powId types.PowID) *types.AuxTemplate {
	return b.altbase.core.GetBestAuxTemplate(powId)
}

func (b *AltbaseAPIBackend) UncleWorkShareClassification(workshare *types.WorkObjectHeader) types.WorkShareValidity {
	hash := workshare.Hash()
	if validity, ok := b.uncleWorkShareClassificationCache.Get(hash); ok {
		return validity
	}
	validity := b.altbase.core.UncleWorkShareClassification(workshare)
	b.uncleWorkShareClassificationCache.Add(hash, validity)
	return validity
}

func (b *AltbaseAPIBackend) ComputePowHash(header *types.WorkObjectHeader) (common.Hash, error) {
	return b.altbase.core.ComputePowHash(header)
}

func (b *AltbaseAPIBackend) VerifySeal(header *types.WorkObjectHeader) (common.Hash, error) {
	return b.altbase.core.VerifySeal(header)
}

func (b *AltbaseAPIBackend) CheckWorkThreshold(header *types.WorkObjectHeader, threshold int) bool {
	return b.altbase.core.CheckWorkThreshold(header, threshold)
}

// ///////////////////////////
// /////// P2P ///////////////
// ///////////////////////////
func (b *AltbaseAPIBackend) PeerCount() uint {
	if b.altbase.p2p == nil {
		return 0
	}
	return b.altbase.p2p.PeerCount()
}

func (b *AltbaseAPIBackend) PeerCountByDirection() (uint, uint) {
	if b.altbase.p2p == nil {
		return 0, 0
	}
	return b.altbase.p2p.PeerCountByDirection()
}

func (b *AltbaseAPIBackend) BroadcastBlock(block *types.WorkObject, location common.Location) error {
	return b.altbase.p2p.Broadcast(location, block.ConvertToBlockView())
}

func (b *AltbaseAPIBackend) BroadcastHeader(header *types.WorkObject, location common.Location) error {
	return b.altbase.p2p.Broadcast(location, header.ConvertToHeaderView())
}

func (b *AltbaseAPIBackend) BroadcastAuxTemplate(auxTemplate *types.AuxTemplate, location common.Location) error {
	b.altbase.logger.WithFields(map[string]interface{}{
		"powID":  auxTemplate.PowID(),
		"height": auxTemplate.Height(),
	}).Info("Broadcasting AuxTemplate to network")

	return b.altbase.p2p.Broadcast(location, auxTemplate)
}

func (b *AltbaseAPIBackend) BroadcastWorkShare(workShare *types.WorkObjectShareView, location common.Location) error {
	return b.altbase.p2p.Broadcast(location, workShare)
}
