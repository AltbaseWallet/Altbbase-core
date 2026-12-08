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

package core

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr/musig2"
	lru "github.com/hashicorp/golang-lru/v2"

	"altbase.io/go-altbase/common"
	bigMath "altbase.io/go-altbase/common/math"
	"altbase.io/go-altbase/common/prque"
	"altbase.io/go-altbase/consensus"
	"altbase.io/go-altbase/consensus/misc"
	"altbase.io/go-altbase/core/rawdb"
	"altbase.io/go-altbase/core/state"
	"altbase.io/go-altbase/core/state/snapshot"
	"altbase.io/go-altbase/core/types"
	"altbase.io/go-altbase/core/vm"
	"altbase.io/go-altbase/crypto"
	"altbase.io/go-altbase/crypto/multiset"
	"altbase.io/go-altbase/ethdb"
	"altbase.io/go-altbase/event"
	"altbase.io/go-altbase/log"
	"altbase.io/go-altbase/params"
	"altbase.io/go-altbase/trie"
)

const (
	receiptsCacheLimit = 32
	txLookupCacheLimit = 1024
	TriesInMemory      = 128

	// BlockChainVersion ensures that an incompatible database forces a resync from scratch.
	//
	// Changelog:
	//
	// - Version 4
	//   The following incompatible database changes were added:
	//   * the `BlockNumber`, `TxHash`, `TxIndex`, `BlockHash` and `Index` fields of log are deleted
	//   * the `Bloom` field of receipt is deleted
	//   * the `BlockIndex` and `TxIndex` fields of txlookup are deleted
	// - Version 5
	//  The following incompatible database changes were added:
	//    * the `TxHash`, `GasCost`, and `ContractAddress` fields are no longer stored for a receipt
	//    * the `TxHash`, `GasCost`, and `ContractAddress` fields are computed by looking up the
	//      receipts' corresponding block
	// - Version 6
	//  The following incompatible database changes were added:
	//    * Transaction lookup information stores the corresponding block number instead of block hash
	// - Version 7
	//  The following incompatible database changes were added:
	//    * Use freezer as the ancient database to maintain all ancient data
	// - Version 8
	//  The following incompatible database changes were added:
	//    * New scheme for contract code in order to separate the codes and trie nodes
	BlockChainVersion uint64 = 8
)

// CacheConfig contains the configuration values for the trie caching/pruning
// that's resident in a blockchain.
type CacheConfig struct {
	TrieCleanLimit      int    // Memory allowance (MB) to use for caching trie nodes in memory
	TrieCleanJournal    string // Disk journal for saving clean cache entries.
	ETXTrieCleanJournal string
	TrieCleanRejournal  time.Duration // Time interval to dump clean cache to disk periodically
	TrieCleanNoPrefetch bool          // Whether to disable heuristic state prefetching for followup blocks
	TrieDirtyLimit      int           // Memory limit (MB) at which to start flushing dirty trie nodes to disk
	TrieTimeLimit       time.Duration // Time limit after which to flush the current in-memory trie to disk
	SnapshotLimit       int           // Memory allowance (MB) to use for caching snapshot entries in memory
	Preimages           bool          // Whether to store preimage of trie key to the disk
}

// defaultCacheConfig are the default caching values if none are specified by the
// user (also used during testing).
var defaultCacheConfig = &CacheConfig{
	TrieCleanLimit: 256,
	TrieDirtyLimit: 256,
	TrieTimeLimit:  5 * time.Minute,
	SnapshotLimit:  256,
}

// StateProcessor is a basic Processor, which takes care of transitioning
// state from one point to another.
//
// StateProcessor implements Processor.
type StateProcessor struct {
	config                              *params.ChainConfig // Chain configuration options
	hc                                  *HeaderChain        // Canonical block chain
	engine                              []consensus.Engine  // Consensus engines used for block rewards
	logsFeed                            event.Feed
	rmLogsFeed                          event.Feed
	cacheConfig                         *CacheConfig                            // CacheConfig for StateProcessor
	stateCache                          state.Database                          // State database to reuse between imports (contains state cache)
	etxCache                            state.Database                          // ETX database to reuse between imports (contains ETX cache)
	receiptsCache                       *lru.Cache[common.Hash, types.Receipts] // Cache for the most recent receipts per block
	txLookupCache                       *lru.Cache[common.Hash, rawdb.LegacyTxLookupEntry]
	validator                           Validator // Block and state validator interface
	prefetcher                          Prefetcher
	vmConfig                            vm.Config
	minFee, maxFee, avgFee, numElements *big.Int

	scope         event.SubscriptionScope
	wg            sync.WaitGroup // chain processing wait group for shutting down
	quit          chan struct{}  // state processor quit channel
	txLookupLimit uint64

	snaps  *snapshot.Tree
	triegc *prque.Prque  // Priority queue mapping block numbers to tries to gc
	gcproc time.Duration // Accumulates canonical block processing for trie dumping
	logger *log.Logger
}

// NewStateProcessor initialises a new StateProcessor.
func NewStateProcessor(config *params.ChainConfig, hc *HeaderChain, engine []consensus.Engine, vmConfig vm.Config, cacheConfig *CacheConfig, txLookupLimit *uint64) *StateProcessor {

	if cacheConfig == nil {
		cacheConfig = defaultCacheConfig
	}

	sp := &StateProcessor{
		config:      config,
		hc:          hc,
		vmConfig:    vmConfig,
		cacheConfig: cacheConfig,
		stateCache: state.NewDatabaseWithConfig(hc.headerDb, &trie.Config{
			Cache:     cacheConfig.TrieCleanLimit,
			Journal:   cacheConfig.TrieCleanJournal,
			Preimages: cacheConfig.Preimages,
		}),
		etxCache: state.NewDatabaseWithConfig(hc.headerDb, &trie.Config{
			Cache:     cacheConfig.TrieCleanLimit,
			Journal:   cacheConfig.ETXTrieCleanJournal,
			Preimages: cacheConfig.Preimages,
		}),
		engine: engine,
		triegc: prque.New(nil),
		quit:   make(chan struct{}),
		logger: hc.logger,
	}
	sp.validator = NewBlockValidator(config, hc, engine)

	receiptsCache, _ := lru.New[common.Hash, types.Receipts](receiptsCacheLimit)
	sp.receiptsCache = receiptsCache

	txLookupCache, _ := lru.New[common.Hash, rawdb.LegacyTxLookupEntry](txLookupCacheLimit)
	sp.txLookupCache = txLookupCache

	// Load any existing snapshot, regenerating it if loading failed
	if sp.cacheConfig.SnapshotLimit > 0 {
		// TODO: If the state is not available, enable snapshot recovery
		head := hc.CurrentHeader()
		sp.snaps, _ = snapshot.New(hc.headerDb, sp.stateCache.TrieDB(), sp.cacheConfig.SnapshotLimit, head.EVMRoot(), true, false, sp.logger)
	}
	if txLookupLimit != nil {
		sp.txLookupLimit = *txLookupLimit
	}
	// If periodic cache journal is required, spin it up.
	if sp.cacheConfig.TrieCleanRejournal > 0 {
		if sp.cacheConfig.TrieCleanRejournal < time.Minute {
			sp.logger.WithFields(log.Fields{
				"provided": sp.cacheConfig.TrieCleanRejournal,
				"updated":  time.Minute,
			}).Warn("Sanitizing invalid trie cache journal time")
			sp.cacheConfig.TrieCleanRejournal = time.Minute
		}
		triedb := sp.stateCache.TrieDB()
		etxTrieDb := sp.etxCache.TrieDB()
		sp.wg.Add(1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					hc.logger.WithFields(log.Fields{
						"error":      r,
						"stacktrace": string(debug.Stack()),
					}).Error("Go-Altbase Panicked")
				}
			}()
			defer sp.wg.Done()
			triedb.SaveCachePeriodically(sp.cacheConfig.TrieCleanJournal, sp.cacheConfig.TrieCleanRejournal, sp.quit)
			etxTrieDb.SaveCachePeriodically(sp.cacheConfig.ETXTrieCleanJournal, sp.cacheConfig.TrieCleanRejournal, sp.quit)
		}()
	}
	return sp
}

type UtxosCreatedDeleted struct {
	UtxosCreatedKeys            [][]byte
	UtxosCreatedHashes          []common.Hash
	UtxosDeleted                []*types.SpentUtxoEntry
	UtxosDeletedHashes          []common.Hash
	CoinbaseLockupsCreatedKeys  [][]byte
	CoinbaseLockupsDeleted      []rawdb.DeletedCoinbaseLockup
	AddressOutpointsToAddMap    map[[20]byte][]*types.OutpointAndDenomination
	AddressOutpointsToRemoveMap map[[20]byte][]*types.OutPoint
}

// Process processes the state changes according to the Altbase rules by running
// the transaction messages using the statedb and applying any rewards to both
// the processor (coinbase) and any included uncles.
//
// Process returns the receipts and logs accumulated during the process and
// returns the amount of gas that was used in the process. If any of the
// transactions failed to execute due to insufficient gas it will return an error.
func (p *StateProcessor) Process(block *types.WorkObject, batch ethdb.Batch) (types.Receipts, []*types.Transaction, []*types.Log, *state.StateDB, uint64, uint64, uint64, *multiset.MultiSet, []common.Unlock, error) {
	var (
		receipts                 types.Receipts
		usedGas                  = new(uint64)
		usedState                = new(uint64)
		header                   = types.CopyWorkObject(block)
		blockHash                = block.Hash()
		nodeLocation             = p.hc.NodeLocation()
		nodeCtx                  = p.hc.NodeCtx()
		blockNumber              = block.Number(nodeCtx)
		allLogs                  []*types.Log
		gp                       = new(types.GasPool).AddGas(block.GasLimit())
		numTxsProcessed          = big.NewInt(0)
		newLockedAltbase         = make(map[common.InternalAddress]*big.Int)
		blockMinFee, blockMaxFee *big.Int
	)
	start := time.Now()
	parent := p.hc.GetBlock(block.ParentHash(nodeCtx), block.NumberU64(nodeCtx)-1)
	if parent == nil {
		return types.Receipts{}, []*types.Transaction{}, []*types.Log{}, nil, 0, 0, 0, nil, nil, errors.New("parent block is nil for the block given to process")
	}
	time1 := common.PrettyDuration(time.Since(start))
	// enable the batch pending cache
	batch.SetPending(true)

	parentEvmRoot := parent.Header().EVMRoot()
	parentEtxSetRoot := parent.Header().EtxSetRoot()
	parentAltbaseStateSize := parent.AltbaseStateSize()
	parentUtxoSetSize := rawdb.ReadUTXOSetSize(p.hc.bc.db, header.ParentHash(nodeCtx))
	if p.hc.IsGenesisHash(parent.Hash()) {
		parentEvmRoot = types.EmptyRootHash
		parentEtxSetRoot = types.EmptyRootHash
		parentAltbaseStateSize = big.NewInt(0)
		parentUtxoSetSize = 0
	}
	altbaseCashScalingFactor := math.Log(float64(parentUtxoSetSize))
	// Initialize a statedb
	statedb, err := state.New(parentEvmRoot, parentEtxSetRoot, parentAltbaseStateSize, p.stateCache, p.etxCache, p.snaps, nodeLocation, p.logger)
	if err != nil {
		return types.Receipts{}, []*types.Transaction{}, []*types.Log{}, nil, 0, 0, 0, nil, nil, err
	}
	supplyAddedAltbaseCash, supplyRemovedAltbaseCash := big.NewInt(0), big.NewInt(0)
	utxosCreatedDeleted := new(UtxosCreatedDeleted) // utxos created and deleted in this block
	if p.config.IndexAddressUtxos {
		utxosCreatedDeleted.AddressOutpointsToAddMap = make(map[[20]byte][]*types.OutpointAndDenomination)
		utxosCreatedDeleted.AddressOutpointsToRemoveMap = make(map[[20]byte][]*types.OutPoint)
	}
	// Apply the previous inbound ETXs to the ETX set state
	prevInboundEtxs := rawdb.ReadInboundEtxs(p.hc.bc.db, header.ParentHash(nodeCtx))
	if len(prevInboundEtxs) > 0 {
		if err := statedb.PushETXs(prevInboundEtxs); err != nil {
			return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not push prev inbound etxs: %w", err)
		}
	}
	time2 := common.PrettyDuration(time.Since(start))

	coinbaseLockupEpoch := uint32((blockNumber.Uint64() / params.CoinbaseEpochBlocks) + 1) // zero epoch is an invalid state

	gasUsedForCoinbase := params.TxGas
	if parent.NumberU64(common.ZONE_CTX) < params.TimeToStartTx {
		gasUsedForCoinbase = uint64(0)
	}

	var timeSign, timePrepare, timeAltbaseCashToAltbase, timeAltbaseToAltbaseCash, timeCoinbase, timeEtx, timeTx time.Duration
	startTimeSenders := time.Now()
	senders := make(map[common.Hash]*common.InternalAddress) // temporary cache for senders of internal txs
	numInternalTxs := 0
	p.hc.pool.SendersMu.RLock()               // Prevent the txpool from grabbing the lock during the entire block tx lookup
	for _, tx := range block.Transactions() { // get all senders of internal txs from cache
		if tx.Type() == types.AltbaseTxType {
			numInternalTxs++
			if sender, ok := p.hc.pool.PeekSenderNoLock(tx.Hash()); ok {
				senders[tx.Hash()] = &sender // This pointer must never be modified
			} else {
				// TODO: calcuate the sender and add it to the pool senders cache in case of reorg (not necessary for now)
			}
		} else if tx.Type() == types.AltbaseCashTxType {
			numInternalTxs++
			if _, ok := p.hc.pool.PeekSenderNoLock(tx.Hash()); ok {
				senders[tx.Hash()] = &common.InternalAddress{}
			}
		}
	}
	p.hc.pool.SendersMu.RUnlock()
	timeSenders := time.Since(startTimeSenders)

	blockContext, err := NewEVMBlockContext(header, parent, p.hc, nil)
	if err != nil {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
	}
	vmenv := vm.NewEVM(blockContext, vm.TxContext{}, statedb, p.config, p.vmConfig, batch)
	time3 := common.PrettyDuration(time.Since(start))

	// Iterate over and process the individual transactions.
	etxRLimit := (uint64(len(parent.Transactions())) * params.TxGas) / params.ETXRegionMaxFraction
	if etxRLimit < params.ETXRLimitMin {
		etxRLimit = params.ETXRLimitMin
	}
	etxPLimit := (uint64(len(parent.Transactions())) * params.TxGas) / params.ETXPrimeMaxFraction
	if etxPLimit < params.ETXPLimitMin {
		etxPLimit = params.ETXPLimitMin
	}
	minimumEtxCount := params.MinEtxCount
	maximumEtxCount := params.MaxEtxCount
	etxCount := 0
	minimumEtxGas := header.GasLimit() / params.MinimumEtxGasDivisor // 20% of the block gas limit
	maximumEtxGas := minimumEtxGas * params.MaximumEtxGasMultiplier  // 40% of the block gas limit
	totalEtxGas := uint64(0)
	altbaseFees := big.NewInt(0)
	altbaseCashFees := big.NewInt(0)
	emittedEtxs := make([]*types.Transaction, 0)
	var totalAltbaseCashTime time.Duration
	var totalEtxAppendTime time.Duration
	var totalEtxCoinbaseTime time.Duration
	totalAltbaseCashProcessTimes := make(map[string]time.Duration)
	firstAltbaseCashTx := true

	prevNonEtxGasPrice := big.NewInt(0)
	// Calculate the min base fee from the parent
	minBaseFee := block.BaseFee()

	primeTerminus := p.hc.GetHeaderByHash(header.PrimeTerminusHash())
	if primeTerminus == nil {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not find prime terminus header %032x", header.PrimeTerminusHash())
	}

	// Redeem all Altbase for the different lock up periods
	unlocks, err := RedeemLockedAltbase(p.hc, header, parent, statedb, vmenv)
	if err != nil {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("error redeeming locked altbase: %w", err)
	}

	for i, tx := range block.Transactions() {
		startProcess := time.Now()

		if tx.Type() == types.AltbaseCashTxType {
			altbaseCashTimeBefore := time.Now()
			checkSig := true
			if _, ok := senders[tx.Hash()]; ok {
				checkSig = false
			}
			altbaseCashTxFee, etxs, receipt, err, timing := ProcessAltbaseCashTx(tx, p.hc, checkSig, firstAltbaseCashTx, header, batch, p.hc.headerDb, gp, usedGas, p.hc.pool.signer, p.hc.NodeLocation(), *p.config.ChainID, altbaseCashScalingFactor, &etxRLimit, &etxPLimit, utxosCreatedDeleted, supplyAddedAltbaseCash, supplyRemovedAltbaseCash, p.config.IndexAddressUtxos)
			if err != nil {
				return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not apply tx %d [%v]: %w", i, tx.Hash().Hex(), err)
			}
			firstAltbaseCashTx = false
			startEtxAppend := time.Now()
			for _, etx := range etxs {
				emittedEtxs = append(emittedEtxs, types.NewTx(etx))
			}
			// The ETXs in ProcessAltbaseCashTx are of the wrong type, and we only have the correct type in emittedEtxs
			receipt.OutboundEtxs = emittedEtxs[len(emittedEtxs)-len(etxs):]
			receipts = append(receipts, receipt)
			totalEtxAppendTime += time.Since(startEtxAppend)
			startEtxCoinbase := time.Now()

			altbaseCashFees.Add(altbaseCashFees, altbaseCashTxFee)

			exchangeRate := primeTerminus.ExchangeRate()
			// convert the fee to altbase
			altbaseCashTxFeeInAltbase := misc.AltbaseCashToAltbase(block, exchangeRate, block.Difficulty(), altbaseCashTxFee)
			// get the gas price by dividing the fee by altbaseCashTxGas
			altbaseCashGasPrice := new(big.Int).Div(altbaseCashTxFeeInAltbase, big.NewInt(int64(types.CalculateBlockAltbaseCashTxGas(tx, altbaseCashScalingFactor, p.hc.NodeLocation()))))

			if altbaseCashGasPrice.Cmp(minBaseFee) < 0 {
				return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("altbaseCash tx has base fee less than min base fee not apply tx %d [%v]", i, tx.Hash().Hex())
			}

			// If the previous transaction is non etx type and has less gas
			// price than the current transaction, reject the block
			if i > 0 && block.Transactions()[i-1].Type() != types.ExternalTxType {
				if altbaseCashGasPrice.Cmp(prevNonEtxGasPrice) > 0 {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("tx has gas price less then previous transaction not apply tx %d [%v]", i, tx.Hash().Hex())
				}
			}
			// Set the prevNonEtxGasPrice after the check
			prevNonEtxGasPrice = new(big.Int).Set(altbaseCashGasPrice)

			blockMinFee, blockMaxFee = calcTxStats(blockMinFee, blockMaxFee, altbaseCashTxFeeInAltbase, numTxsProcessed)

			totalEtxCoinbaseTime += time.Since(startEtxCoinbase)
			totalAltbaseCashTime += time.Since(altbaseCashTimeBefore)
			totalAltbaseCashProcessTimes["Sanity Checks"] += timing["Sanity Checks"]
			totalAltbaseCashProcessTimes["Input Processing"] += timing["Input Processing"]
			totalAltbaseCashProcessTimes["Output Processing"] += timing["Output Processing"]
			totalAltbaseCashProcessTimes["Fee Verification"] += timing["Fee Verification"]
			totalAltbaseCashProcessTimes["Signature Check"] += timing["Signature Check"]

			continue
		}

		msg, err := tx.AsMessageWithSender(types.MakeSigner(p.config, header.Number(nodeCtx)), header.BaseFee(), senders[tx.Hash()])
		if err != nil {
			return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not apply tx %d [%v]: %w", i, tx.Hash().Hex(), err)
		}
		timeSignDelta := time.Since(startProcess)
		timeSign += timeSignDelta

		startTimePrepare := time.Now()
		statedb.Prepare(tx.Hash(), i)
		timePrepareDelta := time.Since(startTimePrepare)
		timePrepare += timePrepareDelta

		var receipt *types.Receipt

		if tx.Type() == types.ExternalTxType {
			etxCount++
			startTimeEtx := time.Now()
			// ETXs MUST be included in order, so popping the first from the queue must equal the first in the block
			etx, err := statedb.PopETX()
			if err != nil {
				return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not pop etx from statedb: %w", err)
			}
			if etx == nil {
				return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("etx %x is nil", tx.Hash())
			}
			if etx.Hash() != tx.Hash() {
				return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("invalid external transaction: etx %x is not in order or not found in unspent etx set", tx.Hash())
			}

			if etx.EtxType() == types.CoinbaseLockupType || etx.EtxType() == types.UnwrapAltbaseCashType {
				// This is either an unlocked AltbaseCash coinbase that was redeemed or Wrapped AltbaseCash
				// An unlocked/redeemed Altbase coinbase ETX is processed below as a standard Altbase ETX
				if tx.To().IsInAltbaseCashLedgerScope() {
					txGas := tx.Gas()
					denominations := misc.FindMinDenominations(etx.Value())
					total := big.NewInt(0)
					outputIndex := uint16(0)
					success := true
					// Iterate over the denominations in descending order
					for denomination := types.MaxDenomination; denomination >= 0; denomination-- {
						// If the denomination count is zero, skip it
						if denominations[uint8(denomination)] == 0 {
							continue
						}

						if etx.EtxType() == types.UnwrapAltbaseCashType && denomination <= types.MaxTrimDenomination {
							break
						}

						for j := uint64(0); j < denominations[uint8(denomination)]; j++ {
							if txGas < params.CallValueTransferGas || outputIndex >= types.MaxOutputIndex {
								// No more gas, the rest of the denominations are lost but the tx is still valid
								success = false
								break
							}
							txGas -= params.CallValueTransferGas
							if err := gp.SubGas(params.CallValueTransferGas); err != nil {
								return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
							}
							*usedGas += params.CallValueTransferGas    // In the future we may want to determine what a fair gas cost is
							totalEtxGas += params.CallValueTransferGas // In the future we may want to determine what a fair gas cost is
							lock := big.NewInt(0)
							if etx.EtxType() == types.UnwrapAltbaseCashType {
								unwrapPeriod := params.UnwrapAltbaseCashLockPeriodAt(block.PrimeTerminusNumber().Uint64())
								lock = new(big.Int).Add(block.Number(nodeCtx), new(big.Int).SetUint64(unwrapPeriod))
							}
							utxo := types.NewUtxoEntry(types.NewTxOut(uint8(denomination), etx.To().Bytes(), lock))
							// the ETX hash is guaranteed to be unique
							if err := rawdb.CreateUTXO(batch, etx.Hash(), outputIndex, utxo); err != nil {
								return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
							}
							supplyAddedAltbaseCash.Add(supplyAddedAltbaseCash, types.Denominations[uint8(denomination)])

							utxosCreatedDeleted.UtxosCreatedHashes = append(utxosCreatedDeleted.UtxosCreatedHashes, types.UTXOHash(etx.Hash(), outputIndex, utxo))
							utxosCreatedDeleted.UtxosCreatedKeys = append(utxosCreatedDeleted.UtxosCreatedKeys, rawdb.UtxoKeyWithDenomination(etx.Hash(), outputIndex, utxo.Denomination))
							if p.config.IndexAddressUtxos {
								address := etx.To().Bytes20()
								// add the utxo to the address outpoints index
								utxosCreatedDeleted.AddressOutpointsToAddMap[address] = append(utxosCreatedDeleted.AddressOutpointsToAddMap[address], &types.OutpointAndDenomination{
									TxHash:       etx.Hash(),
									Index:        outputIndex,
									Denomination: utxo.Denomination,
									Lock:         utxo.Lock,
								})
							}
							p.logger.Debugf("Emitting AltbaseCash for coinbase lockup tx %032x with denomination %d index %d lock %d\n", tx.Hash(), denomination, outputIndex, 0)
							total.Add(total, types.Denominations[uint8(denomination)])
							outputIndex++
						}
					}
					receipt := &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusSuccessful, GasUsed: etx.Gas() - txGas, TxHash: tx.Hash(),
						Logs: []*types.Log{{
							Address: *etx.To(),
							Topics:  []common.Hash{types.AltbaseToAltbaseCashConversionTopic},
							Data:    total.Bytes(),
						}},
					}

					if !success {
						receipt.Status = types.ReceiptStatusFailed
						receipt.GasUsed = etx.Gas()
					}
					receipts = append(receipts, receipt)
					allLogs = append(allLogs, receipt.Logs...)
					continue
				}
			} else if etx.EtxType() == types.WrappingAltbaseCashType {
				if len(etx.Data()) != common.AddressLength {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("wrapping AltbaseCash ETX %x has invalid data length", etx.Hash())
				}
				if etx.To() == nil {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("wrapping AltbaseCash ETX %x has no recipient", etx.Hash())
				}
				ownerContractAddr := common.BytesToAddress(etx.Data(), nodeLocation)
				if err := vm.WrapAltbaseCash(statedb, ownerContractAddr, *etx.To(), common.OneInternal(nodeLocation), etx.Value(), nodeLocation); err != nil {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not wrap AltbaseCash: %v", err)
				}
				if err := gp.SubGas(params.AltbaseCashToAltbaseConversionGas); err != nil {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
				}
				receipt := &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusSuccessful, GasUsed: params.AltbaseCashToAltbaseConversionGas, TxHash: tx.Hash()}
				receipts = append(receipts, receipt)
				*usedGas += params.AltbaseCashToAltbaseConversionGas
				totalEtxGas += params.AltbaseCashToAltbaseConversionGas
				continue
			}

			// check if the tx is a coinbase tx
			// coinbase tx
			// 1) is a external tx type
			// 2) do not consume any gas
			// 3) do not produce any receipts/logs
			// 4) etx emit threshold numbers
			if types.IsCoinBaseTx(tx) {
				if tx.To() == nil {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase tx %x has no recipient", tx.Hash())
				}
				if len(tx.Data()) == 0 {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase tx %x has no lockup byte", tx.Hash())
				}
				if _, err := tx.To().InternalAddress(); err != nil {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase tx %x has invalid recipient: %w", tx.Hash(), err)
				}
				lockupByte := tx.Data()[0]
				coinbaseDepths := p.config.CoinbaseLockupDepths()
				if int(lockupByte) >= len(coinbaseDepths) {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase lockup byte %d is out of range", lockupByte)
				}
				if tx.To().IsInAltbaseCashLedgerScope() { // AltbaseCash coinbase
					if block.PrimeTerminusNumber().Uint64() < p.config.AltbaseCashMiningActivation() {
						p.logger.Errorf("ALTCS coinbase tx %x is not allowed before block %d", tx.Hash(), p.config.AltbaseCashMiningActivation())
						receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusFailed, GasUsed: gasUsedForCoinbase, TxHash: tx.Hash()}
						receipts = append(receipts, receipt)
						allLogs = append(allLogs, receipt.Logs...)
						continue
					}
					_, err := tx.To().InternalAndAltbaseCashAddress()
					if err != nil {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase tx %x has invalid recipient: %w", tx.Hash(), err)
					}
					total := big.NewInt(0)
					lockup := new(big.Int).SetUint64(coinbaseDepths[lockupByte])
					if lockup.Uint64() < coinbaseDepths[params.DefaultCoinbaseLockup] {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase lockup period is less than the minimum lockup period of %d blocks", coinbaseDepths[params.DefaultCoinbaseLockup])
					}
					lockup.Add(lockup, blockNumber)
					value := params.CalculateCoinbaseValueWithLockup(tx.Value(), lockupByte, block.NumberU64(common.ZONE_CTX))
					if len(tx.Data()) == 1+common.HashLength {
						// Coinbase has no extra data or hash workshare hash as extra data
						// Coinbase is valid
						denominations := misc.FindMinDenominations(value)
						outputIndex := uint16(0)
						// Iterate over the denominations in descending order
						for denomination := types.MaxDenomination; denomination >= 0; denomination-- {
							// If the denomination count is zero, skip it
							if denominations[uint8(denomination)] == 0 {
								continue
							}
							for j := uint64(0); j < denominations[uint8(denomination)]; j++ {
								if outputIndex >= types.MaxOutputIndex {
									// No more gas, the rest of the denominations are lost but the tx is still valid
									break
								}
								utxo := types.NewUtxoEntry(types.NewTxOut(uint8(denomination), etx.To().Bytes(), lockup))
								// the ETX hash is guaranteed to be unique
								if err := rawdb.CreateUTXO(batch, etx.Hash(), outputIndex, utxo); err != nil {
									return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
								}
								supplyAddedAltbaseCash.Add(supplyAddedAltbaseCash, types.Denominations[uint8(denomination)])

								utxosCreatedDeleted.UtxosCreatedHashes = append(utxosCreatedDeleted.UtxosCreatedHashes, types.UTXOHash(etx.Hash(), outputIndex, utxo))
								utxosCreatedDeleted.UtxosCreatedKeys = append(utxosCreatedDeleted.UtxosCreatedKeys, rawdb.UtxoKeyWithDenomination(etx.Hash(), outputIndex, utxo.Denomination))
								if p.config.IndexAddressUtxos {
									address := etx.To().Bytes20()
									// add the utxo to the address outpoints index
									utxosCreatedDeleted.AddressOutpointsToAddMap[address] = append(utxosCreatedDeleted.AddressOutpointsToAddMap[address], &types.OutpointAndDenomination{
										TxHash:       etx.Hash(),
										Index:        outputIndex,
										Denomination: utxo.Denomination,
										Lock:         utxo.Lock,
									})
								}
								p.logger.Debugf("Creating UTXO for coinbase %032x with denomination %d index %d\n", tx.Hash(), denomination, outputIndex)
								total.Add(total, types.Denominations[uint8(denomination)])
								outputIndex++
							}
						}
						receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusLocked, GasUsed: gasUsedForCoinbase, TxHash: tx.Hash()}
					} else if len(tx.Data()) == 1+common.AddressLength+common.HashLength || len(tx.Data()) == 1+common.AddressLength+common.AddressLength+common.HashLength { // 1 byte for lockup, 20 bytes for recipient, 20 bytes for delegate (optional), 32 bytes for workshare hash
						contractAddr := common.BytesToAddress(tx.Data()[1:common.AddressLength+1], nodeLocation)
						internal, err := contractAddr.InternalAndAltbaseAddress()
						if err != nil {
							return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase tx %x has invalid contract: %w", tx.Hash(), err)
						}
						if statedb.GetCode(internal) == nil || block.NumberU64(common.ZONE_CTX) < params.CoinbaseLockupPrecompileKickInHeight {
							// No code at contract address
							// Coinbase reward is lost
							// Justification: We should not store a coinbase lockup that can never be claimed
							p.logger.Errorf("Coinbase tx %x has no code at contract address %x", tx.Hash(), contractAddr)
							receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusFailed, GasUsed: gasUsedForCoinbase, TxHash: tx.Hash()}
						} else {
							var delegate common.Address
							if len(tx.Data()) == common.AddressLength+common.AddressLength+common.HashLength+1 {
								delegate = common.BytesToAddress(tx.Data()[common.AddressLength+1:common.AddressLength+common.AddressLength+1], nodeLocation)
							} else {
								delegate = common.Zero
							}
							delete, oldLockupData, coinbaseLockupKey, oldCoinbaseLockupHash, newCoinbaseLockupHash, err := vm.AddNewLock(statedb, batch, contractAddr, *etx.To(), delegate, common.OneInternal(nodeLocation), lockupByte, lockup.Uint64(), coinbaseLockupEpoch, value, p.config, p.logger, block.ParentHash(common.ZONE_CTX), true)
							if err != nil || newCoinbaseLockupHash == (common.Hash{}) {
								return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not add new lock: %w", err)
							}
							// Store the new lockup key every time
							utxosCreatedDeleted.UtxosCreatedHashes = append(utxosCreatedDeleted.UtxosCreatedHashes, newCoinbaseLockupHash)

							if delete {
								utxosCreatedDeleted.UtxosDeletedHashes = append(utxosCreatedDeleted.UtxosDeletedHashes, oldCoinbaseLockupHash)
								utxosCreatedDeleted.CoinbaseLockupsDeleted = append(utxosCreatedDeleted.CoinbaseLockupsDeleted, rawdb.DeletedCoinbaseLockup{Key: coinbaseLockupKey, Value: oldLockupData})
							} else {
								// We didn't delete a previous state, therefore we are creating a new state and must store it
								utxosCreatedDeleted.CoinbaseLockupsCreatedKeys = append(utxosCreatedDeleted.CoinbaseLockupsCreatedKeys, coinbaseLockupKey)
							}
							receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusLocked, GasUsed: gasUsedForCoinbase, TxHash: tx.Hash()} // todo: consider adding the reward to the receipt in a log
						}
					} else {
						// Coinbase data is either too long or too small
						// Coinbase reward is lost
						p.logger.Errorf("Coinbase tx %x has invalid data length %d", tx.Hash(), len(tx.Data()))
						receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusFailed, GasUsed: gasUsedForCoinbase, TxHash: tx.Hash()}
					}
					receipts = append(receipts, receipt)
					allLogs = append(allLogs, receipt.Logs...)
				} else if tx.To().IsInAltbaseLedgerScope() { // Altbase coinbase
					_, err := tx.To().InternalAndAltbaseAddress()
					if err != nil {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase tx %x has invalid recipient: %w", tx.Hash(), err)
					}
					if len(tx.Data()) == 1+common.HashLength {
						// Coinbase is valid, no gas used
						if internal, err := tx.To().InternalAddress(); err == nil && p.config.IndexAddressUtxos {
							reward := params.CalculateCoinbaseValueWithLockup(tx.Value(), lockupByte, block.NumberU64(common.ZONE_CTX))
							if balance, exists := newLockedAltbase[internal]; exists {
								newLockedAltbase[internal] = balance.Add(balance, reward)
							} else {
								newLockedAltbase[internal] = new(big.Int).Set(reward)
							}
						}
						receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusLocked, GasUsed: gasUsedForCoinbase, TxHash: tx.Hash()}
					} else if len(tx.Data()) == 1+common.AddressLength+common.HashLength || len(tx.Data()) == 1+common.AddressLength+common.AddressLength+common.HashLength { // Altbase coinbase lockup contract
						// Create params for uint256 lockup, uint256 balance, address recipient
						lockup := new(big.Int).SetUint64(coinbaseDepths[lockupByte])
						if lockup.Uint64() < coinbaseDepths[params.DefaultCoinbaseLockup] {
							return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase lockup period is less than the minimum lockup period of %d blocks", coinbaseDepths[params.DefaultCoinbaseLockup])
						}
						lockup.Add(lockup, blockNumber)

						contractAddr := common.BytesToAddress(tx.Data()[1:common.AddressLength+1], nodeLocation)
						internal, err := contractAddr.InternalAndAltbaseAddress()
						if err != nil {
							return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("coinbase tx %x has invalid recipient: %w", tx.Hash(), err)
						}
						if statedb.GetCode(internal) == nil || block.NumberU64(common.ZONE_CTX) < params.CoinbaseLockupPrecompileKickInHeight {
							// No code at contract address
							// Coinbase reward is lost
							// Justification: We should not store a coinbase lockup that can never be claimed
							p.logger.Errorf("Coinbase tx %x has no code at contract address %x", tx.Hash(), contractAddr)
							receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusFailed, GasUsed: gasUsedForCoinbase, TxHash: tx.Hash()}
						} else {
							var delegate common.Address
							if len(tx.Data()) == common.AddressLength+common.AddressLength+common.HashLength+1 {
								delegate = common.BytesToAddress(tx.Data()[common.AddressLength+1:common.AddressLength+common.AddressLength+1], nodeLocation)
							} else {
								delegate = common.Zero
							}
							reward := params.CalculateCoinbaseValueWithLockup(tx.Value(), lockupByte, block.NumberU64(common.ZONE_CTX))
							// Add the lockup owned by the smart contract with the miner as beneficiary
							delete, oldLockupData, coinbaseLockupKey, oldCoinbaseLockupHash, newCoinbaseLockupHash, err := vm.AddNewLock(statedb, batch, contractAddr, *etx.To(), delegate, common.OneInternal(nodeLocation), lockupByte, lockup.Uint64(), coinbaseLockupEpoch, reward, p.config, p.logger, block.ParentHash(common.ZONE_CTX), true)
							if err != nil || newCoinbaseLockupHash == (common.Hash{}) {
								return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not add new lock: %w", err)
							}
							// Store the new lockup key every time
							utxosCreatedDeleted.UtxosCreatedHashes = append(utxosCreatedDeleted.UtxosCreatedHashes, newCoinbaseLockupHash)

							if delete {
								utxosCreatedDeleted.UtxosDeletedHashes = append(utxosCreatedDeleted.UtxosDeletedHashes, oldCoinbaseLockupHash)
								utxosCreatedDeleted.CoinbaseLockupsDeleted = append(utxosCreatedDeleted.CoinbaseLockupsDeleted, rawdb.DeletedCoinbaseLockup{Key: coinbaseLockupKey, Value: oldLockupData})
							} else {
								// We didn't delete a previous state, therefore we are creating a new state and must store it
								utxosCreatedDeleted.CoinbaseLockupsCreatedKeys = append(utxosCreatedDeleted.CoinbaseLockupsCreatedKeys, coinbaseLockupKey)
							}
							receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusLocked, GasUsed: gasUsedForCoinbase, TxHash: tx.Hash()}
							if block.NumberU64(common.ZONE_CTX) > params.TimeToStartTx {
								receipt.GasUsed = params.TxGas
							}
						}
					} else {
						// Coinbase data is either too long or too small
						// Coinbase reward is lost
						p.logger.Errorf("Coinbase tx %x has invalid data length %d", tx.Hash(), len(tx.Data()))
						receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusFailed, GasUsed: gasUsedForCoinbase, TxHash: tx.Hash()}
					}
					receipts = append(receipts, receipt)
					allLogs = append(allLogs, receipt.Logs...)
				}
				if block.NumberU64(common.ZONE_CTX) > params.TimeToStartTx {
					// subtract the minimum tx gas from the gas pool
					if err := gp.SubGas(receipt.GasUsed); err != nil {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
					}
					*usedGas += receipt.GasUsed
					totalEtxGas += receipt.GasUsed
				}
				timeDelta := time.Since(startTimeEtx)
				timeCoinbase += timeDelta
				continue
			} else if etx.EtxType() == types.ConversionRevertType {
				// checking to make sure that the conversions that have to be
				// refunded and processed before processing etxs from other
				// zones
				to := tx.To()
				var sender common.Address
				if to.IsInAltbaseLedgerScope() {
					sender = common.BytesToAddress(tx.Data()[2:22], p.hc.NodeLocation())
				} else {
					sender = tx.ETXSender()
				}

				// If the sender is in Altbase ledger scope and to is in AltbaseCash,
				// the reverted transaction should add the balance back to
				// the original sender (Altbase ledger)
				if sender.IsInAltbaseLedgerScope() && to.IsInAltbaseCashLedgerScope() {
					senderInternal, err := sender.InternalAddress()
					if err != nil {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
					}
					statedb.AddBalance(senderInternal, etx.Value())
					if err := gp.SubGas(params.AltbaseCashToAltbaseConversionGas); err != nil {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
					}
					*usedGas += params.AltbaseCashToAltbaseConversionGas
					totalEtxGas += params.AltbaseCashToAltbaseConversionGas
					receipt := &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusSuccessful, GasUsed: params.AltbaseCashToAltbaseConversionGas, TxHash: tx.Hash()}
					receipts = append(receipts, receipt)
					continue
				}
				if sender.IsInAltbaseCashLedgerScope() && to.IsInAltbaseLedgerScope() {
					value := etx.Value()
					// Lock the refund for ConversionLockPeriod
					lock := new(big.Int).Set(new(big.Int).Add(block.Number(nodeCtx), big.NewInt(int64(params.ConversionLockPeriod))))
					txGas := etx.Gas()
					denominations := misc.FindMinDenominations(value)
					outputIndex := uint16(0)
					total := big.NewInt(0)
					// Iterate over the denominations in descending order
					for denomination := types.MaxDenomination; denomination > types.MaxTrimDenomination; denomination-- {

						for j := uint64(0); j < denominations[uint8(denomination)]; j++ {
							if txGas < params.CallValueTransferGas || outputIndex >= types.MaxOutputIndex {
								break
							}
							if err := gp.SubGas(params.CallValueTransferGas); err != nil {
								return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
							}
							txGas -= params.CallValueTransferGas
							*usedGas += params.CallValueTransferGas    // In the future we may want to determine what a fair gas cost is
							totalEtxGas += params.CallValueTransferGas // In the future we may want to determine what a fair gas cost is
							utxo := types.NewUtxoEntry(types.NewTxOut(uint8(denomination), sender.Bytes(), lock))
							// the ETX hash is guaranteed to be unique
							if err := rawdb.CreateUTXO(batch, etx.Hash(), outputIndex, utxo); err != nil {
								return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
							}
							supplyAddedAltbaseCash.Add(supplyAddedAltbaseCash, types.Denominations[uint8(denomination)])

							utxosCreatedDeleted.UtxosCreatedHashes = append(utxosCreatedDeleted.UtxosCreatedHashes, types.UTXOHash(etx.Hash(), outputIndex, utxo))
							utxosCreatedDeleted.UtxosCreatedKeys = append(utxosCreatedDeleted.UtxosCreatedKeys, rawdb.UtxoKeyWithDenomination(etx.Hash(), outputIndex, utxo.Denomination))
							if p.config.IndexAddressUtxos {
								address := sender.Bytes20()
								// add the utxo to the address outpoints index
								utxosCreatedDeleted.AddressOutpointsToAddMap[address] = append(utxosCreatedDeleted.AddressOutpointsToAddMap[address], &types.OutpointAndDenomination{
									TxHash:       etx.Hash(),
									Index:        outputIndex,
									Denomination: utxo.Denomination,
									Lock:         utxo.Lock,
								})
							}
							p.logger.Debugf("Reverting a AltbaseCash to Altbase Conversionh %032x with denomination %d index %d lock %d\n", tx.Hash(), denomination, outputIndex, lock)
							total.Add(total, types.Denominations[uint8(denomination)])
							outputIndex++
						}
					}
					receipt := &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusSuccessful, GasUsed: etx.Gas() - txGas, TxHash: tx.Hash(),
						Logs: []*types.Log{{
							Address: *etx.To(),
							Topics:  []common.Hash{types.AltbaseCashToAltbaseRevertTopic},
							Data:    total.Bytes(),
						}},
					}
					receipts = append(receipts, receipt)
					allLogs = append(allLogs, receipt.Logs...)
					continue
				}
			} else if !types.IsCoinBaseTx(tx) && etx.To().IsInAltbaseCashLedgerScope() {
				if etx.ETXSender().Location().Equal(*etx.To().Location()) { // Altbase->AltbaseCash Conversion
					if block.PrimeTerminusNumber().Uint64() < params.ControllerKickInBlock {
						receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusFailed, GasUsed: 0, TxHash: tx.Hash()}
						receipts = append(receipts, receipt)
						allLogs = append(allLogs, receipt.Logs...)
						continue
					}
					var lockup *big.Int
					lockup = new(big.Int).SetUint64(params.ConversionLockPeriod)
					lock := new(big.Int).Add(block.Number(nodeCtx), lockup)
					value := etx.Value()
					txGas := etx.Gas()
					if txGas < params.TxGas {
						if err := gp.SubGas(txGas); err != nil {
							return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
						}
						*usedGas += txGas
						receipt = &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusFailed, GasUsed: txGas, TxHash: tx.Hash()}
						receipts = append(receipts, receipt)
						continue
					}
					txGas -= params.TxGas
					if err := gp.SubGas(params.TxGas); err != nil {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
					}
					*usedGas += params.TxGas
					totalEtxGas += params.TxGas
					denominations := misc.FindMinDenominations(value)
					outputIndex := uint16(0)
					total := big.NewInt(0)
					success := true
					// Iterate over the denominations in descending order
					for denomination := types.MaxDenomination; denomination >= 0; denomination-- {
						// If the denomination count is zero, skip it
						if denominations[uint8(denomination)] == 0 {
							continue
						}

						for j := uint64(0); j < denominations[uint8(denomination)]; j++ {
							if txGas < params.CallValueTransferGas || outputIndex >= types.MaxOutputIndex {
								// No more gas, the rest of the denominations are lost but the tx is still valid
								success = false
								break
							}
							txGas -= params.CallValueTransferGas
							if err := gp.SubGas(params.CallValueTransferGas); err != nil {
								return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
							}
							*usedGas += params.CallValueTransferGas    // In the future we may want to determine what a fair gas cost is
							totalEtxGas += params.CallValueTransferGas // In the future we may want to determine what a fair gas cost is
							utxo := types.NewUtxoEntry(types.NewTxOut(uint8(denomination), etx.To().Bytes(), lock))
							// the ETX hash is guaranteed to be unique
							if err := rawdb.CreateUTXO(batch, etx.Hash(), outputIndex, utxo); err != nil {
								return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
							}
							supplyAddedAltbaseCash.Add(supplyAddedAltbaseCash, types.Denominations[uint8(denomination)])

							utxosCreatedDeleted.UtxosCreatedHashes = append(utxosCreatedDeleted.UtxosCreatedHashes, types.UTXOHash(etx.Hash(), outputIndex, utxo))
							utxosCreatedDeleted.UtxosCreatedKeys = append(utxosCreatedDeleted.UtxosCreatedKeys, rawdb.UtxoKeyWithDenomination(etx.Hash(), outputIndex, utxo.Denomination))
							if p.config.IndexAddressUtxos {
								address := etx.To().Bytes20()
								// add the utxo to the address outpoints index
								utxosCreatedDeleted.AddressOutpointsToAddMap[address] = append(utxosCreatedDeleted.AddressOutpointsToAddMap[address], &types.OutpointAndDenomination{
									TxHash:       etx.Hash(),
									Index:        outputIndex,
									Denomination: utxo.Denomination,
									Lock:         utxo.Lock,
								})
							}
							p.logger.Debugf("Converting Altbase to AltbaseCash %032x with denomination %d index %d lock %d\n", tx.Hash(), denomination, outputIndex, lock)
							total.Add(total, types.Denominations[uint8(denomination)])
							outputIndex++
						}
					}
					receipt := &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusLocked, GasUsed: etx.Gas() - txGas, TxHash: tx.Hash(),
						Logs: []*types.Log{{
							Address: *etx.To(),
							Topics:  []common.Hash{types.AltbaseToAltbaseCashConversionTopic},
							Data:    total.Bytes(),
						}},
					}
					if !success {
						receipt.Status = types.ReceiptStatusFailed
						receipt.GasUsed = etx.Gas()
					}
					receipts = append(receipts, receipt)
					allLogs = append(allLogs, receipt.Logs...)
				} else if !types.IsCoinBaseTx(tx) && !etx.ETXSender().Location().Equal(*etx.To().Location()) && etx.To().IsInAltbaseCashLedgerScope() { // Regular AltbaseCash ETX
					denomination := uint8(etx.Value().Uint64())
					if block.PrimeTerminusNumber().Uint64() >= params.SecurityHardeningForkBlock {
						var err error
						denomination, err = regularAltbaseCashETXDenomination(etx.Value())
						if err != nil {
							return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
						}
					}
					utxo := types.NewUtxoEntry(types.NewTxOut(denomination, etx.To().Bytes(), big.NewInt(0)))
					// There are no more checks to be made as the ETX is worked so add it to the set
					if err := rawdb.CreateUTXO(batch, etx.OriginatingTxHash(), etx.ETXIndex(), utxo); err != nil {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
					}
					supplyAddedAltbaseCash.Add(supplyAddedAltbaseCash, types.Denominations[utxo.Denomination])

					utxosCreatedDeleted.UtxosCreatedHashes = append(utxosCreatedDeleted.UtxosCreatedHashes, types.UTXOHash(etx.OriginatingTxHash(), etx.ETXIndex(), utxo))
					utxosCreatedDeleted.UtxosCreatedKeys = append(utxosCreatedDeleted.UtxosCreatedKeys, rawdb.UtxoKeyWithDenomination(etx.OriginatingTxHash(), etx.ETXIndex(), utxo.Denomination))
					if p.config.IndexAddressUtxos {
						address := etx.To().Bytes20()
						// add the utxo to the address outpoints index
						utxosCreatedDeleted.AddressOutpointsToAddMap[address] = append(utxosCreatedDeleted.AddressOutpointsToAddMap[address], &types.OutpointAndDenomination{
							TxHash:       etx.OriginatingTxHash(),
							Index:        etx.ETXIndex(),
							Denomination: utxo.Denomination,
							Lock:         utxo.Lock,
						})
					}
					// This AltbaseCash ETX should cost more gas
					if err := gp.SubGas(params.CallValueTransferGas); err != nil {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
					}
					receipt := &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusSuccessful, GasUsed: params.CallValueTransferGas, TxHash: tx.Hash()}
					receipts = append(receipts, receipt)
					*usedGas += params.CallValueTransferGas    // In the future we may want to determine what a fair gas cost is
					totalEtxGas += params.CallValueTransferGas // In the future we may want to determine what a fair gas cost is
				}
				timeDelta := time.Since(startTimeEtx)
				timeAltbaseToAltbaseCash += timeDelta
				continue
			} else {
				if types.IsConversionTx(etx) && etx.To().IsInAltbaseLedgerScope() { // AltbaseCash->Altbase Conversion
					// subtract the minimum tx gas from the gas pool
					if err := gp.SubGas(params.AltbaseCashToAltbaseConversionGas); err != nil {
						return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
					}
					if internal, err := tx.To().InternalAddress(); err == nil && p.config.IndexAddressUtxos {
						if balance, exists := newLockedAltbase[internal]; exists {
							newLockedAltbase[internal] = balance.Add(balance, tx.Value())
						} else {
							newLockedAltbase[internal] = new(big.Int).Set(tx.Value())
						}
					}
					*usedGas += params.AltbaseCashToAltbaseConversionGas
					totalEtxGas += params.AltbaseCashToAltbaseConversionGas
					receipt := &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusLocked, GasUsed: params.AltbaseCashToAltbaseConversionGas, TxHash: tx.Hash()}
					receipts = append(receipts, receipt)
					continue // locked and redeemed later
				}

				// Apply ETX to Altbase state
				// This could also be an unlocked Altbase coinbase redemption ETX, the process is the same
				fees := big.NewInt(0)
				prevZeroBal := prepareApplyETX(statedb, msg.Value(), nodeLocation)
				receipt, fees, err = applyTransaction(msg, parent, p.config, p.hc, gp, statedb, blockNumber, blockHash, etx, usedGas, usedState, vmenv, &etxRLimit, &etxPLimit, p.logger)
				statedb.SetBalance(common.ZeroInternal(nodeLocation), prevZeroBal) // Reset the balance to what it previously was. Residual balance will be lost
				if err != nil {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not apply tx %d [%v]: %w", i, tx.Hash().Hex(), err)
				}

				altbaseFees.Add(altbaseFees, fees)

				totalEtxGas += receipt.GasUsed
				timeDelta := time.Since(startTimeEtx)
				timeAltbaseCashToAltbase += timeDelta
				if receipt.Status == types.ReceiptStatusSuccessful {
					for _, etx := range receipt.OutboundEtxs {
						emittedEtxs = append(emittedEtxs, etx)
					}
					for _, hash := range receipt.CoinbaseLockupDeletedHashes {
						utxosCreatedDeleted.UtxosDeletedHashes = append(utxosCreatedDeleted.UtxosDeletedHashes, *hash)
					}
					for key, lockup := range receipt.CoinbaseLockupsDeleted {
						utxosCreatedDeleted.CoinbaseLockupsDeleted = append(utxosCreatedDeleted.CoinbaseLockupsDeleted, rawdb.DeletedCoinbaseLockup{Key: key[:], Value: lockup})
					}
				}
				receipts = append(receipts, receipt)
				allLogs = append(allLogs, receipt.Logs...)
			}
		} else if tx.Type() == types.AltbaseTxType { // Regular Altbase tx
			startTimeTx := time.Now()

			fees := big.NewInt(0)
			receipt, fees, err = applyTransaction(msg, parent, p.config, p.hc, gp, statedb, blockNumber, blockHash, tx, usedGas, usedState, vmenv, &etxRLimit, &etxPLimit, p.logger)
			if err != nil {
				return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not apply tx %d [%v]: %w", i, tx.Hash().Hex(), err)
			}
			timeTxDelta := time.Since(startTimeTx)
			timeTx += timeTxDelta

			altbaseFees.Add(altbaseFees, fees)

			gasPrice := tx.GasPrice()

			if gasPrice.Cmp(minBaseFee) < 0 {
				return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("altbase tx has gas price less than min base fee not apply tx %d [%v]", i, tx.Hash().Hex())
			}

			// If the previous transaction is non etx type and has less gas
			// price than the current transaction, reject the block
			if i > 0 && block.Transactions()[i-1].Type() != types.ExternalTxType {
				if gasPrice.Cmp(prevNonEtxGasPrice) > 0 {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("tx has gas price less then previous transaction not apply tx %d [%v]", i, tx.Hash().Hex())
				}
			}
			// Set the prevNonEtxGasPrice after the check
			prevNonEtxGasPrice = new(big.Int).Set(gasPrice)

			blockMinFee, blockMaxFee = calcTxStats(blockMinFee, blockMaxFee, fees, numTxsProcessed)
			if receipt.Status == types.ReceiptStatusSuccessful {
				for _, etx := range receipt.OutboundEtxs {
					emittedEtxs = append(emittedEtxs, etx)
				}
				for _, hash := range receipt.CoinbaseLockupDeletedHashes {
					utxosCreatedDeleted.UtxosDeletedHashes = append(utxosCreatedDeleted.UtxosDeletedHashes, *hash)
				}
				for key, lockup := range receipt.CoinbaseLockupsDeleted {
					utxosCreatedDeleted.CoinbaseLockupsDeleted = append(utxosCreatedDeleted.CoinbaseLockupsDeleted, rawdb.DeletedCoinbaseLockup{Key: key[:], Value: lockup})
				}
			}
			receipts = append(receipts, receipt)
			allLogs = append(allLogs, receipt.Logs...)
		} else {
			return nil, nil, nil, nil, 0, 0, 0, nil, nil, ErrTxTypeNotSupported
		}
	}

	etxAvailable := false
	oldestIndex, err := statedb.GetOldestIndex()
	if err != nil {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not get oldest index: %w", err)
	}
	// Check if there is at least one ETX in the set
	etx, err := statedb.ReadETX(oldestIndex)
	if err != nil {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("could not read etx: %w", err)
	}
	if etx != nil {
		etxAvailable = true
	}

	if block.NumberU64(common.ZONE_CTX) <= params.TimeToStartTx && (etxAvailable && etxCount < minimumEtxCount || etxCount > maximumEtxCount) {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("total number of ETXs %d is not within the range %d to %d", etxCount, minimumEtxCount, maximumEtxCount)
	}
	etxHash := "<nil>"
	if etx != nil {
		etxHash = etx.Hash().Hex()
	}
	if block.NumberU64(common.ZONE_CTX) > params.TimeToStartTx &&
		((etxAvailable && totalEtxGas < minimumEtxGas) || totalEtxGas > maximumEtxGas) {
		p.logger.Errorf("prevInboundEtxs: %d, oldestIndex: %d, etxHash: %s", len(prevInboundEtxs), oldestIndex.Int64(), etxHash)
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("total gas used by ETXs %d is not within the range %d to %d", totalEtxGas, minimumEtxGas, maximumEtxGas)
	}

	// Since the exchange rates are only calculated on prime blocks, the
	// prime terminus exchange rate is used
	exchangeRate := primeTerminus.ExchangeRate()

	var currentHalfFeesInAltbase *big.Int
	if block.PrimeTerminusNumber().Uint64() < params.ConversionLockChangeForkBlock {
		halfAltbaseFees := new(big.Int).Div(altbaseFees, common.Big2)
		halfAltbaseCashFees := new(big.Int).Div(altbaseCashFees, common.Big2)
		halfAltbaseCashFeesInAltbase := misc.AltbaseCashToAltbase(block, exchangeRate, block.Difficulty(), halfAltbaseCashFees)
		currentHalfFeesInAltbase = new(big.Int).Add(halfAltbaseFees, halfAltbaseCashFeesInAltbase)
	}
	var feeFreeReward *big.Int
	if block.PrimeTerminusNumber().Uint64() >= params.ConversionLockChangeForkBlock {
		feeFreeReward = misc.CalculateAltbaseReward(block.WorkObjectHeader(), block.Difficulty(), exchangeRate)
	}
	expectedAvgFees := p.hc.ComputeAverageTxFees(block, parent, currentHalfFeesInAltbase, feeFreeReward)
	if expectedAvgFees.Cmp(block.AvgTxFees()) != 0 {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("invalid avgTxFees used (remote: %d local: %d)", block.AvgTxFees(), expectedAvgFees)
	}

	totalAltbaseCashFeesInAltbase := misc.AltbaseCashToAltbase(block, exchangeRate, block.Difficulty(), altbaseCashFees)
	actualTotalFees := new(big.Int).Add(altbaseFees, totalAltbaseCashFeesInAltbase)
	if actualTotalFees.Cmp(block.TotalFees()) != 0 {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("invalid totalFees used (remote: %d local: %d)", block.TotalFees(), actualTotalFees)
	}
	// The fees from transactions in the block is given, in the block itself
	// go through the last WorkSharesInclusionDepth of blocks
	if block.NumberU64(common.ZONE_CTX) > uint64(params.WorkSharesInclusionDepth) {

		workshareInclusionDepth := params.WorkSharesInclusionDepth
		if block.PrimeTerminusNumber().Uint64() >= params.InclusionDepthChangeBlock {
			workshareInclusionDepth = params.NewWorkSharesInclusionDepth
		}
		targetBlockNumber := block.NumberU64(common.ZONE_CTX) - uint64(workshareInclusionDepth)

		targetBlocks := make([]*types.WorkObject, 0, workshareInclusionDepth)
		blockCopy := block
		for i := 0; i < workshareInclusionDepth; i++ {
			targetBlock := p.hc.GetBlockByHash(blockCopy.ParentHash(nodeCtx))
			if targetBlock == nil {
				return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("cannot find target block %s", block.ParentHash(nodeCtx).Hex())
			}
			targetBlocks = append(targetBlocks, targetBlock)
			blockCopy = targetBlock
		}
		targetBlock := targetBlocks[workshareInclusionDepth-1]
		if targetBlock.NumberU64(common.ZONE_CTX) != targetBlockNumber {
			return nil, nil, nil, nil, 0, 0, 0, nil, nil, fmt.Errorf("target block number %d does not match the target block number %d", targetBlock.NumberU64(common.ZONE_CTX), targetBlockNumber)
		}
		totalEntropy := big.NewInt(0)
		engine := p.hc.GetEngineForHeader(targetBlock.WorkObjectHeader())
		powHash, err := engine.ComputePowHash(targetBlock.WorkObjectHeader())
		if err != nil {
			return nil, nil, nil, nil, 0, 0, 0, nil, nil, errors.New("cannot compute pow hash for the target block")
		}
		zoneThresholdEntropy := common.IntrinsicLogEntropy(powHash)
		totalEntropy = new(big.Int).Add(totalEntropy, zoneThresholdEntropy)

		// First step is to collect all the workshares and uncles at this targetBlockNumber depth, then
		// compute the total entropy of the block, uncles and workshares at this level
		// unclesAtTargetBlockDepth has all the uncles, workshares that is there at the block height
		var sharesAtTargetBlockDepth []*types.WorkObjectHeader
		var entropyOfSharesAtTargetBlockDepth []*big.Int

		sharesAtTargetBlockDepth = append(sharesAtTargetBlockDepth, targetBlock.WorkObjectHeader())
		entropyOfSharesAtTargetBlockDepth = append(entropyOfSharesAtTargetBlockDepth, zoneThresholdEntropy)

		for i := 0; i <= workshareInclusionDepth; i++ {

			var uncles []*types.WorkObjectHeader
			if i == workshareInclusionDepth {
				uncles = block.Uncles()
			} else {
				uncles = targetBlocks[i].Uncles()
			}

			for _, uncle := range uncles {
				var uncleEntropy *big.Int
				if uncle.NumberU64() == targetBlockNumber {
					if block.PrimeTerminusNumber().Uint64() < params.KawPowForkBlock {
						_, err := p.hc.VerifySeal(uncle)
						if err != nil {
							powHash, err := p.hc.ComputePowHash(uncle)
							if err != nil {
								return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
							}
							uncleEntropy = common.IntrinsicLogEntropy(powHash)
							totalEntropy = new(big.Int).Add(totalEntropy, uncleEntropy)
						} else {
							// Add the target weight into the uncles
							target := new(big.Int).Div(common.Big2e256, uncle.Difficulty())
							uncleEntropy = common.IntrinsicLogEntropy(common.BytesToHash(target.Bytes()))
							totalEntropy = new(big.Int).Add(totalEntropy, uncleEntropy)
						}
					}

					if block.PrimeTerminusNumber().Uint64() >= params.KawPowForkBlock {
						if _, err = uncle.PrimaryCoinbase().InternalAddress(); err != nil {
							continue
						}
					}

					sharesAtTargetBlockDepth = append(sharesAtTargetBlockDepth, uncle)
					entropyOfSharesAtTargetBlockDepth = append(entropyOfSharesAtTargetBlockDepth, uncleEntropy)
				}
			}
		}

		if totalEntropy.Cmp(common.Big0) == 0 {
			return nil, nil, nil, nil, 0, 0, 0, nil, nil, errors.New("total entropy of all the shares in the target level cannot be zero")
		}

		blockRewardAtTargetBlock := misc.CalculateMiningAltbaseRewardPool(p.config, targetBlock, exchangeRate, targetBlock.Difficulty())
		altbaseRewardPerShare := misc.CalculateMiningWorkShareRewardBase(p.config, targetBlock, exchangeRate, false)
		altbaseCashRewardPerShare := misc.CalculateMiningWorkShareRewardBase(p.config, targetBlock, exchangeRate, true)

		// Add an etx for each workshare for it to be rewarded
		for i, share := range sharesAtTargetBlockDepth {
			uncleCoinbase := share.PrimaryCoinbase()

			var shareReward *big.Int
			if block.PrimeTerminusNumber().Uint64() < params.KawPowForkBlock {
				shareReward = new(big.Int).Mul(blockRewardAtTargetBlock, entropyOfSharesAtTargetBlockDepth[i])
				shareReward = new(big.Int).Div(shareReward, totalEntropy)
				if shareReward.Cmp(blockRewardAtTargetBlock) > 0 {
					return nil, nil, nil, nil, 0, 0, 0, nil, nil, errors.New("share reward cannot be greater than the total block reward")
				}
			} else {

				if uncleCoinbase.IsInAltbaseCashLedgerScope() && targetBlock.PrimeTerminusNumber().Uint64() >= params.ConversionLockChangeForkBlock {
					shareReward = new(big.Int).Set(altbaseCashRewardPerShare)
				} else {
					shareReward = new(big.Int).Set(altbaseRewardPerShare)
				}

				if share.AuxPow() != nil {
					switch share.AuxPow().PowID() {
					case types.SHA_BCH, types.SHA_BTC:
						validCount := new(big.Int).Sub(block.ShaDiffAndCount().Count(), block.ShaDiffAndCount().Uncled())
						if validCount.Cmp(common.Big0) > 0 {
							if block.PrimeTerminusNumber().Uint64() >= params.KAltbaseResetAfterKawPowForkBlock {
								if block.ShaDiffAndCount().Uncled().Cmp(common.Big0) != 0 &&
									validCount.Cmp(params.MinValidCount) < 0 {
									validCount = new(big.Int).Set(params.MinValidCount)
								}
							}
							shareReward = new(big.Int).Mul(shareReward, block.ShaDiffAndCount().Count())
							shareReward = new(big.Int).Div(shareReward, validCount)
						}
					case types.Scrypt:
						validCount := new(big.Int).Sub(block.ScryptDiffAndCount().Count(), block.ScryptDiffAndCount().Uncled())
						if validCount.Cmp(common.Big0) > 0 {
							if block.PrimeTerminusNumber().Uint64() >= params.KAltbaseResetAfterKawPowForkBlock {
								if block.ScryptDiffAndCount().Uncled().Cmp(common.Big0) != 0 &&
									validCount.Cmp(params.MinValidCount) < 0 {
									validCount = new(big.Int).Set(params.MinValidCount)
								}
							}
							shareReward = new(big.Int).Mul(shareReward, block.ScryptDiffAndCount().Count())
							shareReward = new(big.Int).Div(shareReward, validCount)
						}
					}
				}

				// If mining progpow after the fork, 20% is deducted from the
				// expectation
				if share.AuxPow() == nil {
					shareReward = new(big.Int).Mul(shareReward, params.ProgpowPenalty)
					shareReward = new(big.Int).Div(shareReward, params.ShareRewardPenaltyDivisor)
				} else {
					// If the share hash unlively template, 10% is deducted from
					// the expectation
					scritSig := types.ExtractScriptSigFromCoinbaseTx(share.AuxPow().Transaction())
					signatureTime, err := types.ExtractSignatureTimeFromCoinbase(scritSig)
					if block.PrimeTerminusNumber().Uint64() < params.InclusionDepthChangeBlock {
						if err != nil || signatureTime+params.ShareLivenessTime < share.AuxPow().Header().Timestamp() {
							shareReward = new(big.Int).Mul(shareReward, params.UnlivelySharePenalty)
							shareReward = new(big.Int).Div(shareReward, params.ShareRewardPenaltyDivisor)
						}
					} else {
						if err != nil {
							p.logger.Warn("Error extracting signature time from share", err, share.Hash())
						}
						shareReward = p.hc.CalculateTimeDiscountedShareReward(share, shareReward, signatureTime)
					}
				}

			}

			var originHash common.Hash
			if uncleCoinbase.IsInAltbaseLedgerScope() {
				originHash = common.SetBlockHashForAltbase(parent.Hash(), p.hc.NodeLocation())
			} else {
				originHash = common.SetBlockHashForAltbaseCash(parent.Hash(), p.hc.NodeLocation())
				if targetBlock.PrimeTerminusNumber().Uint64() < params.ConversionLockChangeForkBlock {
					// Before the fork, convert the penalized Altbase share into AltbaseCash.
					shareReward = new(big.Int).Set(misc.AltbaseToAltbaseCash(targetBlock, exchangeRate, targetBlock.Difficulty(), shareReward))
				}
			}
			if shareReward.Cmp(common.Big0) == 0 {
				shareReward = big.NewInt(1)
			}
			emittedEtxs = append(emittedEtxs, types.NewTx(&types.ExternalTx{To: &uncleCoinbase, Gas: params.TxGas, Value: shareReward, EtxType: types.CoinbaseType, OriginatingTxHash: originHash, ETXIndex: uint16(len(emittedEtxs)), Sender: uncleCoinbase, Data: append(share.Data(), share.Hash().Bytes()...)}))
		}
	}

	time4 := common.PrettyDuration(time.Since(start))
	// Finalize the block, applying any consensus engine specific extras (e.g. block rewards)
	multiSet, utxoSetSize, trimmedUtxos, err := p.hc.Finalize(batch, block, statedb, false, parentUtxoSetSize, utxosCreatedDeleted.UtxosCreatedHashes, utxosCreatedDeleted.UtxosDeletedHashes, supplyRemovedAltbaseCash)
	if err != nil {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
	}
	time5 := common.PrettyDuration(time.Since(start))

	p.minFee, p.maxFee, p.avgFee, p.numElements = calcRollingFeeInfo(p.minFee, p.maxFee, p.avgFee, p.numElements, blockMinFee, blockMaxFee, altbaseFees, numTxsProcessed)

	if p.config.IndexAddressUtxos {
		rawdb.WriteBlockHashForWorkShareHash(batch, block)
	}

	p.logger.WithFields(log.Fields{
		"signing time":              common.PrettyDuration(timeSign),
		"prepare state time":        common.PrettyDuration(timePrepare),
		"altbaseCashToAltbase time": common.PrettyDuration(timeAltbaseCashToAltbase),
		"altbaseToAltbaseCash time": common.PrettyDuration(timeAltbaseToAltbaseCash),
		"coinbase time":             common.PrettyDuration(timeCoinbase),
		"etxTime":                   common.PrettyDuration(timeEtx),
		"txTime":                    common.PrettyDuration(timeTx),
		"totalAltbaseCashTime":      common.PrettyDuration(totalAltbaseCashTime),
	}).Info("Total AltbaseCash Tx Processing Time")

	p.logger.WithFields(log.Fields{
		"Input Processing":       common.PrettyDuration(totalAltbaseCashProcessTimes["Input Processing"]),
		"Output Processing":      common.PrettyDuration(totalAltbaseCashProcessTimes["Output Processing"]),
		"Fee Verification":       common.PrettyDuration(totalAltbaseCashProcessTimes["Fee Verification"]),
		"Signature Verification": common.PrettyDuration(totalAltbaseCashProcessTimes["Signature Check"]),
		"Sanity Checks":          common.PrettyDuration(totalAltbaseCashProcessTimes["Sanity Checks"]),
	}).Info("AltbaseCash Tx Processing Breakdown")

	p.logger.WithFields(log.Fields{
		"time1": time1,
		"time2": time2,
		"time3": time3,
		"time4": time4,
		"time5": time5,
	}).Info("Time taken in Process")

	p.logger.WithFields(log.Fields{
		"signing time":                common.PrettyDuration(timeSign),
		"senders cache time":          common.PrettyDuration(timeSenders),
		"percent cached internal txs": fmt.Sprintf("%.2f", float64(len(senders))/float64(numInternalTxs)*100),
		"prepare state time":          common.PrettyDuration(timePrepare),
		"etx time":                    common.PrettyDuration(timeEtx),
		"tx time":                     common.PrettyDuration(timeTx),
		"numTxs":                      len(block.Transactions()),
	}).Info("Total Tx Processing Time")
	if err := rawdb.WriteSpentUTXOs(batch, blockHash, utxosCreatedDeleted.UtxosDeleted); err != nil { // Could do this in Apply instead
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
	}
	if err := rawdb.WriteCreatedUTXOKeys(batch, blockHash, utxosCreatedDeleted.UtxosCreatedKeys); err != nil { // Could do this in Apply instead
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
	}
	if err := rawdb.WriteCreatedCoinbaseLockupKeys(batch, blockHash, utxosCreatedDeleted.CoinbaseLockupsCreatedKeys); err != nil {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
	}
	if err := rawdb.WriteDeletedCoinbaseLockups(batch, blockHash, utxosCreatedDeleted.CoinbaseLockupsDeleted); err != nil {
		return nil, nil, nil, nil, 0, 0, 0, nil, nil, err
	}
	if p.config.IndexAddressUtxos {
		for _, utxo := range trimmedUtxos {
			utxosCreatedDeleted.AddressOutpointsToRemoveMap[common.AddressBytes(utxo.Address)] = append(utxosCreatedDeleted.AddressOutpointsToRemoveMap[common.AddressBytes(utxo.Address)], &types.OutPoint{
				TxHash: utxo.TxHash,
				Index:  utxo.Index,
			})
		}
		if err := rawdb.WriteSupplyAnalyticsForBlock(batch, p.hc.headerDb, blockHash, block.ParentHash(nodeCtx), statedb.SupplyAdded, statedb.SupplyRemoved, supplyAddedAltbaseCash, supplyRemovedAltbaseCash); err != nil {
			p.logger.Errorf("failed to write supply analytics for block %x: %v", blockHash, err)
		}
		rawdb.WriteNewLockups(batch, p.hc.headerDb, blockHash, newLockedAltbase, unlocks)
		if err := rawdb.WriteAddressUTXOs(batch, p.hc.headerDb, utxosCreatedDeleted.AddressOutpointsToAddMap); err != nil {
			p.logger.Errorf("failed to write address utxos for block %x: %v", blockHash, err)
		}
		if err := rawdb.DeleteAddressUTXOsWithBatch(batch, p.hc.headerDb, utxosCreatedDeleted.AddressOutpointsToRemoveMap); err != nil {
			p.logger.Errorf("failed to delete address utxos for block %x: %v", blockHash, err)
		}
	}
	return receipts, emittedEtxs, allLogs, statedb, *usedGas, *usedState, utxoSetSize, multiSet, unlocks, nil
}

func (p *StateProcessor) GetKAltbaseAndUpdateBit(parent *types.WorkObject) (*big.Int, uint8, error) {
	return new(big.Int).Set(params.ExchangeRate), 1, nil

	evmRoot := parent.EVMRoot()
	etxRoot := parent.EtxSetRoot()
	altbaseStateSize := parent.AltbaseStateSize()
	if p.hc.IsGenesisHash(parent.Hash()) {
		evmRoot = types.EmptyRootHash
		etxRoot = types.EmptyRootHash
		altbaseStateSize = big.NewInt(0)
	}
	state, err := p.StateAt(evmRoot, etxRoot, altbaseStateSize)
	if err != nil {
		p.logger.WithFields(log.Fields{"Hash": parent.Hash(), "err": err}).Info("State is not available for Hash")
		return nil, 0, ErrSubNotSyncedToDom
	}

	kAltbase, err := state.GetKAltbase()
	if err != nil {
		return nil, 0, err
	}

	updateBit, err := state.GetUpdateBit()
	if err != nil {
		return nil, 0, err
	}

	return kAltbase, updateBit, nil
}

// RedeemLockedAltbase redeems any locked Altbase for coinbase addresses at specific block depths.
// It processes blocks based on predefined lockup periods and checks for unlockable Altbase.
// This function is intended to be run as part of the block processing.
// Returns the list of unlocked coinbases
func RedeemLockedAltbase(hc *HeaderChain, header *types.WorkObject, parent *types.WorkObject, statedb *state.StateDB, vmenv *vm.EVM) ([]common.Unlock, error) {
	currentBlockHeight := header.Number(hc.NodeCtx()).Uint64()

	coinbaseDepths := hc.Config().CoinbaseLockupDepths()
	blockDepths := coinbaseDepths[:]
	if !slices.Contains(blockDepths, params.ConversionLockPeriod) {
		blockDepths = append(blockDepths, params.ConversionLockPeriod)
	}
	// Array of specific block depths for which we will redeem the Altbase

	unlocks := []common.Unlock{}

	// Loop through the predefined block depths
	for _, blockDepth := range blockDepths {

		// Ensure we can look back far enough
		if currentBlockHeight <= blockDepth {
			// Skip this depth if the current block height is less than or equal to the block depth
			continue
		}

		// Calculate the target block height by subtracting the blockDepth from the current height
		targetBlockHeight := currentBlockHeight - blockDepth

		// Fetch the block at the calculated target height
		targetBlock := hc.GetBlockByNumber(targetBlockHeight)
		if targetBlock == nil {
			return nil, fmt.Errorf("block at height %d not found", targetBlockHeight)
		}

		for _, etx := range targetBlock.Body().ExternalTransactions() {
			// Check if the transaction is a coinbase transaction
			if types.IsCoinBaseTx(etx) && etx.To().IsInAltbaseLedgerScope() {

				if len(etx.Data()) == 1+common.HashLength {
					// Redeem all unlocked Altbase for the coinbase address
					internal, err := etx.To().InternalAddress()
					if err != nil {
						return nil, fmt.Errorf("error converting address to internal address: %v", err)
					}

					lockupByte := etx.Data()[0]
					lockup := coinbaseDepths[lockupByte]
					if lockup == blockDepth {
						balance := params.CalculateCoinbaseValueWithLockup(etx.Value(), lockupByte, header.NumberU64(common.ZONE_CTX))

						if !statedb.Exist(internal) {
							newAccountCreationGas := params.CallNewAccountGas(parent.AltbaseStateSize())
							newAccountCreationFee := new(big.Int).Mul(new(big.Int).SetUint64(newAccountCreationGas), big.NewInt(params.InitialBaseFee))
							// Check if balance is greater than or equal to newAccountCreationFee
							if balance.Cmp(newAccountCreationFee) >= 0 {
								// If balance >= newAccountCreationFee, proceed with subtraction
								balance.Sub(balance, newAccountCreationFee)
							} else {
								// Continue processing, user has not mined enough to pay for state fee
								continue
							}
						}
						hc.logger.Debugf("Redeeming %s locked Altbase for %s at block depth %d", balance.String(), internal.Hex(), blockDepth)
						statedb.AddBalance(internal, balance)
						unlocks = append(unlocks, common.Unlock{
							Addr: internal,
							Amt:  balance,
						})
					}
				} else if len(etx.Data()) == 1+common.AddressLength+common.HashLength || len(etx.Data()) == 1+common.AddressLength+common.AddressLength+common.HashLength {
					// This coinbase is owned by a smart contract and must be unlocked manually
					continue
				} else {
					// Strange data length, log an error and skip
					hc.logger.Errorf("Invalid data length for coinbase ETX %s: %d", etx.Hash().String(), len(etx.Data()))
					continue
				}
			}

			conversionPeriodValid := blockDepth == params.ConversionLockPeriod
			if types.IsConversionTx(etx) && etx.To().IsInAltbaseLedgerScope() && conversionPeriodValid {
				internal, err := etx.To().InternalAddress()
				if err != nil {
					return nil, fmt.Errorf("Error converting address to internal address: %v", err)
				}
				balance := etx.Value()
				if !statedb.Exist(internal) {
					newAccountCreationGas := params.CallNewAccountGas(parent.AltbaseStateSize())
					newAccountCreationFee := new(big.Int).Mul(new(big.Int).SetUint64(newAccountCreationGas), big.NewInt(params.InitialBaseFee))
					// Check if balance is greater than or equal to newAccountCreationFee
					if balance.Cmp(newAccountCreationFee) >= 0 {
						// If balance >= newAccountCreationFee, proceed with subtraction
						balance.Sub(balance, newAccountCreationFee)
					} else {
						// Continue processing, user has not mined enough to pay for state fee
						continue
					}
				}
				hc.logger.Debugf("Redeeming %s converted Altbase for %s at block depth %d", balance.String(), internal.Hex(), blockDepth)
				statedb.AddBalance(internal, balance)
				unlocks = append(unlocks, common.Unlock{
					Addr: internal,
					Amt:  balance,
				})
			}
		}
	}
	return unlocks, nil
}

func applyTransaction(msg types.Message, parent *types.WorkObject, config *params.ChainConfig, bc ChainContext, gp *types.GasPool, statedb *state.StateDB, blockNumber *big.Int, blockHash common.Hash, tx *types.Transaction, usedGas *uint64, usedState *uint64, evm *vm.EVM, etxRLimit, etxPLimit *uint64, logger *log.Logger) (*types.Receipt, *big.Int, error) {
	nodeLocation := config.Location
	// Create a new context to be used in the EVM environment.
	txContext := NewEVMTxContext(msg)
	evm.Reset(txContext, statedb)

	// Apply the transaction to the current state (included in the env).
	result, err := ApplyMessage(evm, msg, gp)
	if err != nil {
		evm.UndoCoinbasesDeleted()
		return nil, nil, err
	}

	var ETXRGas uint64
	var ETXPGas uint64
	for _, tx := range result.Etxs {
		// Count which ETXs are cross-region
		if tx.To().Location().CommonDom(nodeLocation).Context() == common.REGION_CTX {
			ETXRGas += tx.Gas()
		}
		// Count which ETXs are cross-prime
		if tx.To().Location().CommonDom(nodeLocation).Context() == common.PRIME_CTX {
			ETXPGas += tx.Gas()
		}
	}
	if ETXRGas > *etxRLimit {
		evm.UndoCoinbasesDeleted()
		return nil, nil, fmt.Errorf("tx %032x emits too many cross-region ETXs for block. gas emitted: %d, gas limit: %d", tx.Hash(), ETXRGas, *etxRLimit)
	}
	if ETXPGas > *etxPLimit {
		evm.UndoCoinbasesDeleted()
		return nil, nil, fmt.Errorf("tx %032x emits too many cross-prime ETXs for block. gas emitted: %d, gas limit: %d", tx.Hash(), ETXPGas, *etxPLimit)
	}
	*etxRLimit -= ETXRGas
	*etxPLimit -= ETXPGas

	// Update the state with pending changes.
	var root []byte
	statedb.Finalize(true)

	*usedGas += result.UsedGas
	*usedState += result.UsedState

	// Create a new receipt for the transaction, storing the intermediate root and gas used
	// by the tx.
	receipt := &types.Receipt{Type: tx.Type(), PostState: root, CumulativeGasUsed: *usedGas}
	if result.Failed() {
		receipt.Status = types.ReceiptStatusFailed
		evm.UndoCoinbasesDeleted()
		logger.WithField("err", result.Err).Debug("Transaction failed")
	} else {
		receipt.Status = types.ReceiptStatusSuccessful
		// If the transaction created a contract, store the creation address in the receipt.
		if result.ContractAddr != nil {
			receipt.ContractAddress = *result.ContractAddr
		}
		receipt.OutboundEtxs = result.Etxs
		receipt.CoinbaseLockupDeletedHashes = evm.CoinbaseDeletedHashes
		receipt.CoinbaseLockupsDeleted = evm.CoinbasesDeleted
	}
	receipt.TxHash = tx.Hash()
	receipt.GasUsed = result.UsedGas

	// Set the receipt logs and create the bloom filter.
	receipt.Logs = statedb.GetLogs(tx.Hash(), blockHash)
	receipt.Bloom = types.CreateBloom(types.Receipts{receipt})
	receipt.BlockHash = blockHash
	receipt.BlockNumber = blockNumber
	receipt.TransactionIndex = uint(statedb.TxIndex())
	return receipt, result.AltbaseFees, err
}

func ValidateAltbaseCashTxInputs(tx *types.Transaction, chain ChainContext, db ethdb.Reader, currentHeader *types.WorkObject, signer types.Signer, location common.Location, chainId big.Int) (*big.Int, error) {
	if tx.Type() != types.AltbaseCashTxType {
		return nil, fmt.Errorf("tx %032x is not a AltbaseCashTx", tx.Hash())
	}
	if len(tx.TxIn()) == 0 {
		return nil, errors.New("AltbaseCashTx must have at least one input")
	}
	seenOutpoints := make(map[types.OutPoint]struct{}, len(tx.TxIn()))
	for _, txIn := range tx.TxIn() {
		if _, exists := seenOutpoints[txIn.PreviousOutPoint]; exists {
			return nil, fmt.Errorf("duplicate AltbaseCash input %s:%d", txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index)
		}
		seenOutpoints[txIn.PreviousOutPoint] = struct{}{}
	}
	if tx.ChainId().Cmp(signer.ChainID()) != 0 {
		return nil, fmt.Errorf("tx %032x has wrong chain ID", tx.Hash())
	}
	if len(tx.Data()) != 0 && (len(tx.Data()) != params.MaxAltbaseCashTxDataLength && len(tx.Data()) != common.AddressLength) {
		return nil, fmt.Errorf("tx %v emits UTXO with data %d not equal to either address length or MaxAltbaseCashTxDataLength %d", tx.Hash().Hex(), len(tx.Data()), params.MaxAltbaseCashTxDataLength)
	}

	// Wrap AltbaseCash Transaction
	if len(tx.Data()) == common.AddressLength && !common.BytesToAddress(tx.Data()[:], currentHeader.Location()).IsInAltbaseLedgerScope() {
		return nil, fmt.Errorf("tx %v emits UTXO with contract that is not in altbase ledger scope", tx.Hash().Hex())
	}

	// AltbaseCash To Altbase Conversion
	if len(tx.Data()) == params.MaxAltbaseCashTxDataLength && !common.BytesToAddress(tx.Data()[2:22], currentHeader.Location()).IsInAltbaseCashLedgerScope() {
		return nil, fmt.Errorf("tx %v emits UTXO with data refund address not in AltbaseCash ledger scope", tx.Hash().Hex())
	}

	totalCashUnitIn := big.NewInt(0)
	addresses := make(map[common.AddressBytes]struct{})
	inputs := make(map[uint]uint64)
	for _, txIn := range tx.TxIn() {
		utxo := rawdb.GetUTXO(db, txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index)
		if utxo == nil {
			return nil, fmt.Errorf("tx %032x spends non-existent UTXO %032x:%d", tx.Hash(), txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index)
		}
		if utxo.Lock != nil && utxo.Lock.Cmp(currentHeader.Number(location.Context())) > 0 {
			return nil, fmt.Errorf("tx %032x spends locked UTXO %032x:%d locked until %s", tx.Hash(), txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index, utxo.Lock.String())
		}
		address := crypto.PubkeyBytesToAddress(txIn.PubKey, location)
		if !address.IsInAltbaseCashLedgerScope() {
			return nil, fmt.Errorf("UTXO is owned by Altbase address: %s", address.String())
		}
		entryAddr := common.BytesToAddress(utxo.Address, location)
		if !address.Equal(entryAddr) {
			return nil, fmt.Errorf("tx %032x spends UTXO %032x:%d with invalid pubkey, have %s want %s", tx.Hash(), txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index, address.String(), entryAddr.String())
		}
		addresses[common.AddressBytes(utxo.Address)] = struct{}{}

		// Perform some spend processing logic
		denomination := utxo.Denomination
		if denomination > types.MaxDenomination {
			str := fmt.Sprintf("transaction output value of %v is "+
				"higher than max allowed value of %v",
				denomination,
				types.MaxDenomination)
			return nil, errors.New(str)
		}
		totalCashUnitIn.Add(totalCashUnitIn, types.Denominations[denomination])
		inputs[uint(denomination)]++
	}
	outputs := make(map[uint]uint64)
	for _, txOut := range tx.TxOut() {
		if txOut.Denomination > types.MaxDenomination {
			str := fmt.Sprintf("transaction output value of %v is "+
				"higher than max allowed value of %v",
				txOut.Denomination,
				types.MaxDenomination)
			return nil, errors.New(str)
		}
		if txOut.Lock != nil && txOut.Lock.Sign() != 0 {
			return nil, errors.New("AltbaseCashTx output has non-zero lock")
		}
		outputs[uint(txOut.Denomination)]++
		if common.IsConversionOutput(txOut.Address, location) { // AltbaseCash->Altbase conversion
			outputs[uint(txOut.Denomination)] -= 1 // This output no longer exists because it has been aggregated
		}
	}
	return totalCashUnitIn, nil

}

func altbaseCashWrappingSkipsLocalUTXO(header *types.WorkObject) bool {
	return header.PrimeTerminusNumber().Uint64() >= params.AltbaseCashWrappingChangeBlock
}

func ValidateAltbaseCashTxOutputsAndSignature(tx *types.Transaction, chain ChainContext, totalCashUnitIn *big.Int, currentHeader *types.WorkObject, signer types.Signer, location common.Location, chainId big.Int, altbaseCashScalingFactor float64, etxRLimit, etxPLimit uint64) (*big.Int, error) {

	intrinsicGas := types.CalculateIntrinsicAltbaseCashTxGas(tx, altbaseCashScalingFactor)
	usedGas := intrinsicGas

	primeTerminusHash := currentHeader.PrimeTerminusHash()
	primeTerminusHeader := chain.GetHeaderByHash(primeTerminusHash)
	if primeTerminusHeader == nil {
		return nil, fmt.Errorf("could not find prime terminus header %032x", primeTerminusHash)
	}

	var ETXRGas uint64
	var ETXPGas uint64
	numEtxs := uint64(0)
	totalCashUnitOut := big.NewInt(0)
	totalConvertCashUnitOut := big.NewInt(0)
	conversion := false
	wrapping := false
	pubKeys := make([]*btcec.PublicKey, 0, len(tx.TxIn()))
	addresses := make(map[common.AddressBytes]struct{})
	for _, txIn := range tx.TxIn() {
		pubKey, err := btcec.ParsePubKey(txIn.PubKey)
		if err != nil {
			return nil, err
		}
		pubKeys = append(pubKeys, pubKey)
		addresses[crypto.PubkeyBytesToAddress(txIn.PubKey, location).Bytes20()] = struct{}{}
	}
	for txOutIdx, txOut := range tx.TxOut() {
		// It would be impossible for a tx to have this many outputs based on block gas limit, but cap it here anyways
		if txOutIdx > types.MaxOutputIndex {
			return nil, fmt.Errorf("tx [%v] exceeds max output index of %d", tx.Hash().Hex(), types.MaxOutputIndex)
		}
		// Only accept 20 byte output addresses into the pool. Other lengths are
		// padded or cropped differently by the address helpers
		if len(txOut.Address) != common.AddressLength {
			return nil, fmt.Errorf("tx [%v] output %d has address length %d, want %d", tx.Hash().Hex(), txOutIdx, len(txOut.Address), common.AddressLength)
		}
		if txOut.Lock != nil && txOut.Lock.Sign() != 0 {
			return nil, errors.New("AltbaseCashTx output has non-zero lock")
		}
		if txOut.Denomination > types.MaxDenomination {
			str := fmt.Sprintf("transaction output value of %v is "+
				"higher than max allowed value of %v",
				txOut.Denomination,
				types.MaxDenomination)
			return nil, errors.New(str)
		}
		totalCashUnitOut.Add(totalCashUnitOut, types.Denominations[txOut.Denomination])

		toAddr := common.BytesToAddress(txOut.Address, location)

		// Enforce no address reuse
		if _, exists := addresses[toAddr.Bytes20()]; exists {
			return nil, errors.New("Duplicate address in AltbaseCashTx outputs: " + toAddr.String())
		}
		addresses[toAddr.Bytes20()] = struct{}{}

		if toAddr.Location().Equal(location) && toAddr.IsInAltbaseLedgerScope() && len(tx.Data()) == params.MaxAltbaseCashTxDataLength { // AltbaseCash->Altbase conversion
			conversion = true
			totalConvertCashUnitOut.Add(totalConvertCashUnitOut, types.Denominations[txOut.Denomination]) // Add to total conversion output for aggregation
			delete(addresses, toAddr.Bytes20())
			continue
		} else if toAddr.Location().Equal(location) && toAddr.IsInAltbaseLedgerScope() && len(tx.Data()) == common.AddressLength { // AltbaseCash wrapping
			ownerContract := common.BytesToAddress(tx.Data(), location)
			if _, err := ownerContract.InternalAndAltbaseAddress(); err != nil {
				return nil, err
			}
			wrapping = true
			totalConvertCashUnitOut.Add(totalConvertCashUnitOut, types.Denominations[txOut.Denomination]) // Uses the same path as conversion but takes priority
			delete(addresses, toAddr.Bytes20())
			if altbaseCashWrappingSkipsLocalUTXO(currentHeader) {
				continue
			}
		} else if toAddr.IsInAltbaseLedgerScope() {
			return nil, fmt.Errorf("tx [%v] emits UTXO with To address not in the AltbaseCash ledger scope", tx.Hash().Hex())
		}

		if !toAddr.Location().Equal(location) { // This output creates an ETX
			// Cross-region?
			if toAddr.Location().CommonDom(location).Context() == common.REGION_CTX {
				ETXRGas += params.TxGas
			}
			// Cross-prime?
			if toAddr.Location().CommonDom(location).Context() == common.PRIME_CTX {
				ETXPGas += params.TxGas
			}
			if ETXRGas > etxRLimit {
				return nil, fmt.Errorf("tx [%v] emits too many cross-region ETXs for block. gas emitted: %d, gas limit: %d", tx.Hash().Hex(), ETXRGas, etxRLimit)
			}
			if ETXPGas > etxPLimit {
				return nil, fmt.Errorf("tx [%v] emits too many cross-prime ETXs for block. gas emitted: %d, gas limit: %d", tx.Hash().Hex(), ETXPGas, etxPLimit)
			}
			primeTerminusHash := currentHeader.PrimeTerminusHash()
			primeTerminusHeader := chain.GetHeaderByHash(primeTerminusHash)
			if primeTerminusHeader == nil {
				return nil, fmt.Errorf("could not find prime terminus header %032x", primeTerminusHash)
			}
			if !toAddr.IsInAltbaseCashLedgerScope() {
				return nil, fmt.Errorf("tx [%v] emits UTXO with To address not in the AltbaseCash ledger scope", tx.Hash().Hex())
			}
			if !chain.CheckIfEtxIsEligible(primeTerminusHeader.EtxEligibleSlices(), *toAddr.Location()) {
				return nil, fmt.Errorf("etx emitted by tx [%v] going to a slice that is not eligible to receive etx %v", tx.Hash().Hex(), *toAddr.Location())
			}

			// We should require some kind of extra fee here
			usedGas += params.ETXGas
			numEtxs++
		}
	}
	// Ensure the transaction does not spend more than its inputs.
	if totalCashUnitOut.Cmp(totalCashUnitIn) == 1 {
		str := fmt.Sprintf("total value of all transaction inputs for "+
			"transaction %v is %v which is less than the amount "+
			"spent of %v", tx.Hash(), totalCashUnitIn, totalCashUnitOut)
		return nil, errors.New(str)
	}

	// the fee to pay the basefee/miner is the difference between inputs and outputs
	txFeeInCashUnit := new(big.Int).Sub(totalCashUnitIn, totalCashUnitOut)
	txFee := new(big.Int).Set(txFeeInCashUnit)
	// Check tx against required base fee and gas
	requiredGas := intrinsicGas + (numEtxs * (params.TxGas + params.ETXGas)) // Each ETX costs extra gas that is paid in the origin
	if requiredGas < intrinsicGas {
		// Overflow
		return nil, fmt.Errorf("tx %032x has too many ETXs to calculate required gas", tx.Hash())
	}
	minimumFeeInAltbase := new(big.Int).Mul(big.NewInt(int64(requiredGas)), currentHeader.BaseFee())
	exchangeRate := primeTerminusHeader.ExchangeRate()
	txFeeInAltbase := misc.AltbaseCashToAltbase(currentHeader, exchangeRate, currentHeader.Difficulty(), txFeeInCashUnit)
	if txFeeInAltbase.Cmp(minimumFeeInAltbase) < 0 {
		return nil, fmt.Errorf("tx %032x has insufficient fee for base fee, have %d want %d", tx.Hash(), txFeeInAltbase.Uint64(), minimumFeeInAltbase.Uint64())
	}
	if conversion {
		if err := params.ValidateConversionHeight(currentHeader.PrimeTerminusNumber().Uint64(), false); err != nil {
			return nil, fmt.Errorf("tx %032x: %w", tx.Hash(), err)
		}
	}
	if conversion || wrapping {
		if conversion && wrapping {
			return nil, fmt.Errorf("tx %032x emits both a conversion and a wrapping UTXO", tx.Hash())
		}

		// Since this transaction contains a conversion, check if the required conversion gas is paid
		// The user must pay this to the miner now, but it is only added to the block gas limit when the ETX is played in the destination
		requiredGas += params.AltbaseCashToAltbaseConversionGas
		minimumFeeInAltbase = new(big.Int).Mul(new(big.Int).SetUint64(requiredGas), currentHeader.BaseFee())
		if txFeeInAltbase.Cmp(minimumFeeInAltbase) < 0 {
			return nil, fmt.Errorf("tx %032x has insufficient fee for base fee * gas, have %d want %d", tx.Hash(), txFeeInCashUnit.Uint64(), minimumFeeInAltbase.Uint64())
		}
		ETXPGas += params.AltbaseCashToAltbaseConversionGas
		if ETXPGas > etxPLimit {
			return nil, fmt.Errorf("tx [%v] emits too many cross-prime ETXs for block. gas emitted: %d, gas limit: %d", tx.Hash().Hex(), ETXPGas, etxPLimit)
		}
		usedGas += params.ETXGas

	}

	if usedGas > currentHeader.GasLimit() {
		return nil, fmt.Errorf("tx %032x uses too much gas, have used %d out of %d", tx.Hash(), usedGas, currentHeader.GasLimit())
	}

	// Ensure the transaction signature is valid
	var finalKey *btcec.PublicKey
	if len(tx.TxIn()) > 1 {
		aggKey, _, _, err := musig2.AggregateKeys(
			pubKeys, false,
		)
		if err != nil {
			return nil, err
		}
		finalKey = aggKey.FinalKey
	} else {
		finalKey = pubKeys[0]
	}

	txDigestHash, err := signer.Hash(tx)
	if err != nil {
		return nil, err
	}
	if !tx.GetSchnorrSignature().Verify(txDigestHash[:], finalKey) {
		return nil, fmt.Errorf("invalid signature for tx %032x digest hash %032x", tx.Hash(), txDigestHash)
	}

	return txFee, nil
}

func ProcessAltbaseCashTx(tx *types.Transaction, chain ChainContext, checkSig bool, isFirstAltbaseCashTx bool, currentHeader *types.WorkObject, batch ethdb.Batch, db ethdb.Reader, gp *types.GasPool, usedGas *uint64, signer types.Signer, location common.Location, chainId big.Int, altbaseCashScalingFactor float64, etxRLimit, etxPLimit *uint64, utxosCreatedDeleted *UtxosCreatedDeleted, supplyAddedAltbaseCash, supplyRemovedAltbaseCash *big.Int, indexAddressUtxos bool) (*big.Int, []*types.ExternalTx, *types.Receipt, error, map[string]time.Duration) {
	var elapsedTime time.Duration
	stepTimings := make(map[string]time.Duration)
	prevUsedGas := *usedGas
	// Start timing for sanity checks
	stepStart := time.Now()
	// Sanity checks
	if tx == nil || tx.Type() != types.AltbaseCashTxType {
		return nil, nil, nil, fmt.Errorf("tx %032x is not a AltbaseCashTx", tx.Hash()), nil
	}
	if len(tx.TxIn()) == 0 {
		return nil, nil, nil, errors.New("AltbaseCashTx must have at least one input"), nil
	}
	if tx.ChainId().Cmp(&chainId) != 0 {
		return nil, nil, nil, fmt.Errorf("tx %032x has invalid chain ID", tx.Hash()), nil
	}
	if currentHeader == nil || batch == nil || gp == nil || usedGas == nil || signer == nil || etxRLimit == nil || etxPLimit == nil {
		return nil, nil, nil, errors.New("one of the parameters is nil"), nil
	}

	if len(tx.Data()) != 0 && (len(tx.Data()) != params.MaxAltbaseCashTxDataLength && len(tx.Data()) != common.AddressLength) {
		return nil, nil, nil, fmt.Errorf("tx %v emits UTXO with data %d not equal to either address length or MaxAltbaseCashTxDataLength %d", tx.Hash().Hex(), len(tx.Data()), params.MaxAltbaseCashTxDataLength), nil
	}

	// Wrap AltbaseCash Transaction
	if len(tx.Data()) == common.AddressLength && !common.BytesToAddress(tx.Data()[:], currentHeader.Location()).IsInAltbaseLedgerScope() {
		return nil, nil, nil, fmt.Errorf("tx %v emits UTXO with contract that is not in altbase ledger scope", tx.Hash().Hex()), nil
	}

	// AltbaseCash To Altbase Conversion
	if len(tx.Data()) == params.MaxAltbaseCashTxDataLength && !common.BytesToAddress(tx.Data()[2:22], currentHeader.Location()).IsInAltbaseCashLedgerScope() {
		return nil, nil, nil, fmt.Errorf("tx %v emits UTXO with data refund address not in AltbaseCash ledger scope", tx.Hash().Hex()), nil
	}

	intrinsicGas := types.CalculateIntrinsicAltbaseCashTxGas(tx, altbaseCashScalingFactor)
	*usedGas += intrinsicGas
	if err := gp.SubGas(intrinsicGas); err != nil {
		return nil, nil, nil, err, nil
	}
	if *usedGas > currentHeader.GasLimit() {
		return nil, nil, nil, fmt.Errorf("tx %032x uses too much gas, have used %d out of %d", tx.Hash(), *usedGas, currentHeader.GasLimit()), nil
	}
	elapsedTime = time.Since(stepStart)
	stepTimings["Sanity Checks"] = elapsedTime

	// Start timing for input processing
	stepStart = time.Now()
	addresses := make(map[common.AddressBytes]struct{})
	inputs := make(map[uint]uint64)
	totalCashUnitIn := big.NewInt(0)
	pubKeys := make([]*btcec.PublicKey, 0)
	for _, txIn := range tx.TxIn() {
		utxo := rawdb.GetUTXOWithBatch(db, batch, txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index)
		if utxo == nil {
			return nil, nil, nil, fmt.Errorf("tx %032x spends non-existent UTXO %032x:%d", tx.Hash(), txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index), nil
		}
		if utxo.Lock != nil && utxo.Lock.Cmp(currentHeader.Number(location.Context())) > 0 {
			return nil, nil, nil, fmt.Errorf("tx %032x spends locked UTXO %032x:%d locked until %s", tx.Hash(), txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index, utxo.Lock.String()), nil
		}
		// Verify the pubkey
		address := crypto.PubkeyBytesToAddress(txIn.PubKey, location)
		if !address.IsInAltbaseCashLedgerScope() {
			return nil, nil, nil, fmt.Errorf("UTXO is owned by Altbase address: %s", address.String()), nil
		}
		entryAddr := common.BytesToAddress(utxo.Address, location)
		if !address.Equal(entryAddr) {
			return nil, nil, nil, fmt.Errorf("tx %032x spends UTXO %032x:%d with invalid pubkey, have %s want %s", tx.Hash(), txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index, address.String(), entryAddr.String()), nil
		}
		if checkSig {
			pubKey, err := btcec.ParsePubKey(txIn.PubKey)
			if err != nil {
				return nil, nil, nil, err, nil
			}
			pubKeys = append(pubKeys, pubKey)
		}
		addresses[common.AddressBytes(utxo.Address)] = struct{}{}

		// Perform some spend processing logic
		denomination := utxo.Denomination
		if denomination > types.MaxDenomination {
			str := fmt.Sprintf("transaction output value of %v is "+
				"higher than max allowed value of %v",
				denomination,
				types.MaxDenomination)
			return nil, nil, nil, errors.New(str), nil
		}
		totalCashUnitIn.Add(totalCashUnitIn, types.Denominations[denomination])
		inputs[uint(denomination)]++

		rawdb.DeleteUTXO(batch, txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index)
		supplyRemovedAltbaseCash.Add(supplyRemovedAltbaseCash, types.Denominations[denomination])

		utxosCreatedDeleted.UtxosDeletedHashes = append(utxosCreatedDeleted.UtxosDeletedHashes, types.UTXOHash(txIn.PreviousOutPoint.TxHash, txIn.PreviousOutPoint.Index, utxo))
		utxosCreatedDeleted.UtxosDeleted = append(utxosCreatedDeleted.UtxosDeleted, &types.SpentUtxoEntry{OutPoint: txIn.PreviousOutPoint, UtxoEntry: utxo})
		if indexAddressUtxos {
			utxosCreatedDeleted.AddressOutpointsToRemoveMap[common.AddressBytes(utxo.Address)] = append(utxosCreatedDeleted.AddressOutpointsToRemoveMap[common.AddressBytes(utxo.Address)], &txIn.PreviousOutPoint)
		}

	}
	elapsedTime = time.Since(stepStart)
	stepTimings["Input Processing"] = elapsedTime

	primeTerminusHash := currentHeader.PrimeTerminusHash()
	primeTerminusHeader := chain.GetHeaderByHash(primeTerminusHash)
	if primeTerminusHeader == nil {
		return nil, nil, nil, fmt.Errorf("could not find prime terminus header %032x", primeTerminusHash), nil
	}

	// Start timing for output processing
	stepStart = time.Now()
	var ETXRGas uint64
	var ETXPGas uint64 // Gas used for cross-region and cross-prime ETXs
	etxs := make([]*types.ExternalTx, 0)
	outputs := make(map[uint]uint64)
	totalCashUnitOut := big.NewInt(0)
	totalConvertCashUnitOut := big.NewInt(0)
	conversion := false
	wrapping := false
	var convertAddress common.Address
	for txOutIdx, txOut := range tx.TxOut() {
		// It would be impossible for a tx to have this many outputs based on block gas limit, but cap it here anyways
		if txOutIdx > types.MaxOutputIndex {
			return nil, nil, nil, fmt.Errorf("tx [%v] exceeds max output index of %d", tx.Hash().Hex(), types.MaxOutputIndex), nil
		}
		// Short addresses panic the [20]byte AltbaseCash gas conversion. From the
		// consensus fix fork, reject long addresses too: address helpers crop
		// them differently and a local UTXO retains all of their bytes.
		addressLength := len(txOut.Address)
		if addressLength < common.AddressLength ||
			(currentHeader.PrimeTerminusNumber().Uint64() >= params.PolarisForkBlock && addressLength != common.AddressLength) {
			return nil, nil, nil, fmt.Errorf("tx [%v] output %d has address length %d, want %d", tx.Hash().Hex(), txOutIdx, addressLength, common.AddressLength), nil
		}

		if txOut.Denomination > types.MaxDenomination {
			str := fmt.Sprintf("transaction output value of %v is "+
				"higher than max allowed value of %v",
				txOut.Denomination,
				types.MaxDenomination)
			return nil, nil, nil, errors.New(str), nil
		}
		if txOut.Lock != nil && txOut.Lock.Sign() != 0 {
			return nil, nil, nil, errors.New("AltbaseCashTx output has non-zero lock"), nil
		}
		totalCashUnitOut.Add(totalCashUnitOut, types.Denominations[txOut.Denomination])

		toAddr := common.BytesToAddress(txOut.Address, location)

		// Enforce no address reuse
		if _, exists := addresses[toAddr.Bytes20()]; exists {
			return nil, nil, nil, errors.New("Duplicate address in AltbaseCashTx outputs: " + toAddr.String()), nil
		}
		addresses[toAddr.Bytes20()] = struct{}{}
		outputs[uint(txOut.Denomination)]++

		if toAddr.Location().Equal(location) && toAddr.IsInAltbaseLedgerScope() && len(tx.Data()) == params.MaxAltbaseCashTxDataLength { // AltbaseCash->Altbase conversion
			if conversion && !toAddr.Equal(convertAddress) { // All convert outputs must have the same To address for aggregation
				return nil, nil, nil, fmt.Errorf("tx %032x emits multiple convert UTXOs with different To addresses", tx.Hash()), nil
			}
			conversion = true
			convertAddress = toAddr
			totalConvertCashUnitOut.Add(totalConvertCashUnitOut, types.Denominations[txOut.Denomination]) // Add to total conversion output for aggregation
			outputs[uint(txOut.Denomination)] -= 1                                                        // This output no longer exists because it has been aggregated
			delete(addresses, toAddr.Bytes20())
			continue
		} else if toAddr.Location().Equal(location) && toAddr.IsInAltbaseLedgerScope() && len(tx.Data()) == common.AddressLength { // Wrapped AltbaseCash transaction
			ownerContract := common.BytesToAddress(tx.Data(), location)
			if _, err := ownerContract.InternalAndAltbaseAddress(); err != nil {
				return nil, nil, nil, err, nil
			}
			wrapping = true
			convertAddress = toAddr
			totalConvertCashUnitOut.Add(totalConvertCashUnitOut, types.Denominations[txOut.Denomination]) // Uses the same path as conversion but takes priority
			outputs[uint(txOut.Denomination)] -= 1                                                        // This output no longer exists because it has been aggregated
			delete(addresses, toAddr.Bytes20())
			if altbaseCashWrappingSkipsLocalUTXO(currentHeader) {
				continue
			}
		} else if toAddr.IsInAltbaseLedgerScope() {
			return nil, nil, nil, fmt.Errorf("tx %v emits UTXO with To address not in the AltbaseCash ledger scope", tx.Hash().Hex()), nil
		}

		if !toAddr.Location().Equal(location) { // This output creates an ETX
			// Cross-region?
			if toAddr.Location().CommonDom(location).Context() == common.REGION_CTX {
				ETXRGas += params.TxGas
			}
			// Cross-prime?
			if toAddr.Location().CommonDom(location).Context() == common.PRIME_CTX {
				ETXPGas += params.TxGas
			}
			if ETXRGas > *etxRLimit {
				return nil, nil, nil, fmt.Errorf("tx [%v] emits too many cross-region ETXs for block. gas emitted: %d, gas limit: %d", tx.Hash().Hex(), ETXRGas, etxRLimit), nil
			}
			if ETXPGas > *etxPLimit {
				return nil, nil, nil, fmt.Errorf("tx [%v] emits too many cross-prime ETXs for block. gas emitted: %d, gas limit: %d", tx.Hash().Hex(), ETXPGas, etxPLimit), nil
			}
			if !toAddr.IsInAltbaseCashLedgerScope() {
				return nil, nil, nil, fmt.Errorf("tx [%v] emits UTXO with To address not in the AltbaseCash ledger scope", tx.Hash().Hex()), nil
			}
			if !chain.CheckIfEtxIsEligible(primeTerminusHeader.EtxEligibleSlices(), *toAddr.Location()) {
				return nil, nil, nil, fmt.Errorf("etx emitted by tx [%v] going to a slice that is not eligible to receive etx %v", tx.Hash().Hex(), *toAddr.Location()), nil
			}

			// We should require some kind of extra fee here
			etxInner := types.ExternalTx{Value: big.NewInt(int64(txOut.Denomination)), To: &toAddr, Sender: common.ZeroAddress(location), EtxType: types.DefaultType, OriginatingTxHash: tx.Hash(), ETXIndex: uint16(txOutIdx), Gas: params.TxGas}
			*usedGas += params.ETXGas
			if err := gp.SubGas(params.ETXGas); err != nil {
				return nil, nil, nil, err, nil
			}
			etxs = append(etxs, &etxInner)
		} else {
			// This output creates a normal UTXO
			utxo := types.NewUtxoEntry(&txOut)
			if err := rawdb.CreateUTXO(batch, tx.Hash(), uint16(txOutIdx), utxo); err != nil {
				return nil, nil, nil, err, nil
			}
			supplyAddedAltbaseCash.Add(supplyAddedAltbaseCash, types.Denominations[utxo.Denomination])

			utxosCreatedDeleted.UtxosCreatedHashes = append(utxosCreatedDeleted.UtxosCreatedHashes, types.UTXOHash(tx.Hash(), uint16(txOutIdx), utxo))
			utxosCreatedDeleted.UtxosCreatedKeys = append(utxosCreatedDeleted.UtxosCreatedKeys, rawdb.UtxoKeyWithDenomination(tx.Hash(), uint16(txOutIdx), utxo.Denomination))
			if indexAddressUtxos {
				utxosCreatedDeleted.AddressOutpointsToAddMap[common.AddressBytes(utxo.Address)] = append(utxosCreatedDeleted.AddressOutpointsToAddMap[common.AddressBytes(utxo.Address)], &types.OutpointAndDenomination{
					TxHash:       tx.Hash(),
					Index:        uint16(txOutIdx),
					Denomination: utxo.Denomination,
					Lock:         utxo.Lock,
				})
			}
		}
	}
	elapsedTime = time.Since(stepStart)
	stepTimings["Output Processing"] = elapsedTime

	// Start timing for fee verification
	stepStart = time.Now()
	// Ensure the transaction does not spend more than its inputs.
	if totalCashUnitOut.Cmp(totalCashUnitIn) == 1 {
		str := fmt.Sprintf("total value of all transaction inputs for "+
			"transaction %v is %v which is less than the amount "+
			"spent of %v", tx.Hash(), totalCashUnitIn, totalCashUnitOut)
		return nil, nil, nil, errors.New(str), nil
	}

	// the fee to pay the basefee/miner is the difference between inputs and outputs
	txFeeInCashUnit := new(big.Int).Sub(totalCashUnitIn, totalCashUnitOut)
	// Check tx against required base fee and gas
	requiredGas := intrinsicGas + (uint64(len(etxs)) * (params.TxGas + params.ETXGas)) // Each ETX costs extra gas that is paid in the origin
	if requiredGas < intrinsicGas {
		// Overflow
		return nil, nil, nil, fmt.Errorf("tx %032x has too many ETXs to calculate required gas", tx.Hash()), nil
	}
	minimumFeeInAltbase := new(big.Int).Mul(big.NewInt(int64(requiredGas)), currentHeader.BaseFee())

	exchangeRate := primeTerminusHeader.ExchangeRate()

	txFeeInAltbase := misc.AltbaseCashToAltbase(currentHeader, exchangeRate, currentHeader.Difficulty(), txFeeInCashUnit)
	if txFeeInAltbase.Cmp(minimumFeeInAltbase) < 0 {
		return nil, nil, nil, fmt.Errorf("tx %032x has insufficient fee for base fee, have %d want %d", tx.Hash(), txFeeInAltbase.Uint64(), minimumFeeInAltbase.Uint64()), nil
	}
	if conversion {
		if err := params.ValidateConversionHeight(currentHeader.PrimeTerminusNumber().Uint64(), false); err != nil {
			return nil, nil, nil, fmt.Errorf("tx %032x: %w", tx.Hash(), err), nil
		}
	}
	if conversion || wrapping {
		if conversion && wrapping {
			return nil, nil, nil, fmt.Errorf("tx %032x emits both a conversion and a wrapping UTXO", tx.Hash()), nil
		}
		etxType := types.ConversionType
		data := tx.Data()
		if wrapping {
			etxType = types.WrappingAltbaseCashType
		}
		// Since this transaction contains a conversion, check if the required conversion gas is paid
		// The user must pay this to the miner now, but it is only added to the block gas limit when the ETX is played in the destination
		requiredGas += params.AltbaseCashToAltbaseConversionGas
		minimumFeeInAltbase = new(big.Int).Mul(new(big.Int).SetUint64(requiredGas), currentHeader.BaseFee())
		if txFeeInAltbase.Cmp(minimumFeeInAltbase) < 0 {
			return nil, nil, nil, fmt.Errorf("tx %032x has insufficient fee for base fee * gas: %d, have %d want %d", tx.Hash(), requiredGas, txFeeInCashUnit.Uint64(), minimumFeeInAltbase.Uint64()), nil
		}
		ETXPGas += params.AltbaseCashToAltbaseConversionGas // Conversion/wrapping ETXs technically go through Prime
		if ETXPGas > *etxPLimit {
			return nil, nil, nil, fmt.Errorf("tx [%v] emits too many cross-prime ETXs for block. gas emitted: %d, gas limit: %d", tx.Hash().Hex(), ETXPGas, etxPLimit), nil
		}
		// gas left
		gasLeft := new(big.Int).Sub(txFeeInAltbase, minimumFeeInAltbase)
		gasLeft = new(big.Int).Div(gasLeft, currentHeader.BaseFee())

		etxInner := types.ExternalTx{Value: totalConvertCashUnitOut, To: &convertAddress, Sender: common.ZeroAddress(location), EtxType: uint64(etxType), OriginatingTxHash: tx.Hash(), Gas: gasLeft.Uint64(), Data: data} // Value is in CashUnits not Denomination
		*usedGas += params.ETXGas
		if err := gp.SubGas(params.ETXGas); err != nil {
			return nil, nil, nil, err, nil
		}
		etxs = append(etxs, &etxInner)
	}
	elapsedTime = time.Since(stepStart)
	stepTimings["Fee Verification"] = elapsedTime

	// Start timing for signature check
	stepStart = time.Now()
	if !isFirstAltbaseCashTx {
		if err := CheckDenominations(inputs, outputs); err != nil {
			return nil, nil, nil, err, nil
		}
	}
	// Ensure the transaction signature is valid
	if checkSig {
		var finalKey *btcec.PublicKey
		if len(tx.TxIn()) > 1 {
			aggKey, _, _, err := musig2.AggregateKeys(
				pubKeys, false,
			)
			if err != nil {
				return nil, nil, nil, err, nil
			}
			finalKey = aggKey.FinalKey
		} else {
			finalKey = pubKeys[0]
		}

		txDigestHash, err := signer.Hash(tx)
		if err != nil {
			return nil, nil, nil, err, nil
		}
		if !tx.GetSchnorrSignature().Verify(txDigestHash[:], finalKey) {
			return nil, nil, nil, errors.New("invalid signature for digest hash " + txDigestHash.String()), nil
		}
	}

	*etxRLimit -= ETXRGas
	*etxPLimit -= ETXPGas
	elapsedTime = time.Since(stepStart)
	stepTimings["Signature Check"] = elapsedTime
	receipt := &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusSuccessful, GasUsed: *usedGas - prevUsedGas, TxHash: tx.Hash()}
	return txFeeInCashUnit, etxs, receipt, nil, stepTimings
}

// Go through all denominations largest to smallest, check if the input exists as the output, if not, convert it to the respective number of bills for the next smallest denomination, then repeat the check. Subtract the 'carry' when the outputs match the carry for that denomination.
func CheckDenominations(inputs, outputs map[uint]uint64) error {
	carries := make(map[uint]uint64)
	for i := types.MaxDenomination; i >= 1; i-- {
		// Calculate total inputs including carry from the previous denomination
		totalInputs := inputs[uint(i)] + carries[uint(i)]

		// Check if the total inputs are sufficient to cover the outputs
		if outputs[uint(i)] <= totalInputs {
			// Calculate the difference (excess input) and carry it to the next smaller denomination
			diff := new(big.Int).SetUint64(totalInputs - outputs[uint(i)])
			carries[uint(i-1)] += diff.Mul(diff, new(big.Int).Div(types.Denominations[uint8(i)], types.Denominations[uint8(i-1)])).Uint64()
		} else {
			return fmt.Errorf("tx attempts to combine smaller denominations into larger one for denomination %d", i)
		}
	}

	return nil
}

// Apply State
func (p *StateProcessor) Apply(batch ethdb.Batch, block *types.WorkObject) ([]*types.Log, []common.Unlock, error) {
	nodeCtx := p.hc.NodeCtx()
	start := time.Now()
	blockHash := block.Hash()

	parentHash := block.ParentHash(nodeCtx)
	if p.hc.IsGenesisHash(block.ParentHash(nodeCtx)) {
		parent := p.hc.GetHeaderByHash(parentHash)
		if parent == nil {
			return nil, nil, errors.New("failed to load parent block")
		}
	}
	time1 := common.PrettyDuration(time.Since(start))
	time2 := common.PrettyDuration(time.Since(start))
	// Process our block
	receipts, etxs, logs, statedb, usedGas, usedState, utxoSetSize, multiSet, unlocks, err := p.Process(block, batch)
	if err != nil {
		return nil, nil, err
	}
	if block.Hash() != blockHash {
		err := errors.New("block hash changed after processing the block")
		p.logger.WithFields(log.Fields{
			"oldHash": blockHash,
			"newHash": block.Hash(),
		}).Error(err)
		return nil, nil, err
	}
	time3 := common.PrettyDuration(time.Since(start))
	err = p.validator.ValidateState(block, statedb, receipts, etxs, multiSet, usedGas, usedState)
	if err != nil {
		return nil, nil, err
	}
	time4 := common.PrettyDuration(time.Since(start))
	rawdb.WriteReceipts(batch, block.Hash(), block.NumberU64(nodeCtx), receipts)
	time4_5 := common.PrettyDuration(time.Since(start))
	// Create bloom filter and write it to cache/db
	bloom := types.CreateBloom(receipts)
	p.hc.AddBloom(bloom, block.Hash())
	time5 := common.PrettyDuration(time.Since(start))
	rawdb.WritePreimages(batch, statedb.Preimages())
	time6 := common.PrettyDuration(time.Since(start))
	// Commit all cached state changes into underlying memory database.
	root, err := statedb.Commit(true)
	if err != nil {
		return nil, nil, err
	}
	etxRoot, err := statedb.CommitEtxs()
	if err != nil {
		return nil, nil, err
	}

	time7 := common.PrettyDuration(time.Since(start))
	var time8 common.PrettyDuration
	if err := p.stateCache.TrieDB().Commit(root, false, nil); err != nil {
		return nil, nil, err
	}
	if err := p.etxCache.TrieDB().Commit(etxRoot, false, nil); err != nil {
		return nil, nil, err
	}
	time8 = common.PrettyDuration(time.Since(start))

	p.logger.WithFields(log.Fields{
		"t1":   time1,
		"t2":   time2,
		"t3":   time3,
		"t4":   time4,
		"t4.5": time4_5,
		"t5":   time5,
		"t6":   time6,
		"t7":   time7,
		"t8":   time8,
	}).Info("times during state processor apply")
	rawdb.WriteMultiSet(batch, block.Hash(), multiSet)
	rawdb.WriteUTXOSetSize(batch, block.Hash(), utxoSetSize)
	// Indicate that we have processed the state of the block
	rawdb.WriteProcessedState(batch, block.Hash())
	return logs, unlocks, nil
}

// ApplyTransaction attempts to apply a transaction to the given state database
// and uses the input parameters for its environment. It returns the receipt
// for the transaction, gas used and an error if the transaction failed,
// indicating the block was invalid.
func ApplyTransaction(config *params.ChainConfig, parent *types.WorkObject, parentOrder int, bc ChainContext, author *common.Address, gp *types.GasPool, statedb *state.StateDB, header *types.WorkObject, tx *types.Transaction, usedGas *uint64, usedState *uint64, cfg vm.Config, etxRLimit, etxPLimit *uint64, batch ethdb.Batch, logger *log.Logger) (*types.Receipt, *big.Int, error) {
	nodeCtx := config.Location.Context()
	msg, err := tx.AsMessage(types.MakeSigner(config, header.Number(nodeCtx)), header.BaseFee())
	if err != nil {
		return nil, nil, err
	}
	// Create a new context to be used in the EVM environment
	blockContext, err := NewEVMBlockContext(header, parent, bc, author)
	if err != nil {
		return nil, nil, err
	}
	vmenv := vm.NewEVM(blockContext, vm.TxContext{}, statedb, config, cfg, batch)
	if tx.Type() == types.ExternalTxType {
		prevZeroBal := prepareApplyETX(statedb, msg.Value(), config.Location)
		receipt, altbaseFees, err := applyTransaction(msg, parent, config, bc, gp, statedb, header.Number(nodeCtx), header.Hash(), tx, usedGas, usedState, vmenv, etxRLimit, etxPLimit, logger)
		statedb.SetBalance(common.ZeroInternal(config.Location), prevZeroBal) // Reset the balance to what it previously was (currently a failed external transaction removes all the sent coins from the supply and any residual balance is gone as well)
		return receipt, altbaseFees, err
	}
	return applyTransaction(msg, parent, config, bc, gp, statedb, header.Number(nodeCtx), header.Hash(), tx, usedGas, usedState, vmenv, etxRLimit, etxPLimit, logger)
}

// GetVMConfig returns the block chain VM config.
func (p *StateProcessor) GetVMConfig() *vm.Config {
	return &p.vmConfig
}

// State returns a new mutable state based on the current HEAD block.
func (p *StateProcessor) State() (*state.StateDB, error) {
	return p.StateAt(p.hc.CurrentHeader().EVMRoot(), p.hc.CurrentHeader().EtxSetRoot(), p.hc.CurrentHeader().AltbaseStateSize())
}

// StateAt returns a new mutable state based on a particular point in time.
func (p *StateProcessor) StateAt(root, etxRoot common.Hash, altbaseStateSize *big.Int) (*state.StateDB, error) {
	return state.New(root, etxRoot, altbaseStateSize, p.stateCache, p.etxCache, p.snaps, p.hc.NodeLocation(), p.logger)
}

// StateCache returns the caching database underpinning the blockchain instance.
func (p *StateProcessor) StateCache() state.Database {
	return p.stateCache
}

// HasState checks if state trie is fully present in the database or not.
func (p *StateProcessor) HasState(hash common.Hash) bool {
	_, err := p.stateCache.OpenTrie(hash)
	return err == nil
}

// HasBlockAndState checks if a block and associated state trie is fully present
// in the database or not, caching it if present.
func (p *StateProcessor) HasBlockAndState(hash common.Hash, number uint64) bool {
	// Check first that the block itself is known
	block := p.hc.GetBlock(hash, number)
	if block == nil {
		return false
	}
	return p.HasState(block.EVMRoot())
}

// GetReceiptsByHash retrieves the receipts for all transactions in a given block.
func (p *StateProcessor) GetReceiptsByHash(hash common.Hash) types.Receipts {
	if receipts, ok := p.receiptsCache.Get(hash); ok {
		return receipts
	}
	number := rawdb.ReadHeaderNumber(p.hc.headerDb, hash)
	if number == nil {
		return nil
	}
	receipts := rawdb.ReadReceipts(p.hc.headerDb, hash, *number, p.hc.config)
	if receipts == nil {
		return nil
	}
	p.receiptsCache.Add(hash, receipts)
	return receipts
}

// GetTransactionLookup retrieves the lookup associate with the given transaction
// hash from the cache or database.
func (p *StateProcessor) GetTransactionLookup(hash common.Hash) *rawdb.LegacyTxLookupEntry {
	// Short circuit if the txlookup already in the cache, retrieve otherwise
	if lookup, exist := p.txLookupCache.Get(hash); exist {
		return &lookup
	}
	tx, blockHash, blockNumber, txIndex := rawdb.ReadTransaction(p.hc.headerDb, hash)
	if tx == nil {
		return nil
	}
	lookup := &rawdb.LegacyTxLookupEntry{BlockHash: blockHash, BlockIndex: blockNumber, Index: txIndex}
	p.txLookupCache.Add(hash, *lookup)
	return lookup
}

// ContractCode retrieves a blob of data associated with a contract hash
// either from ephemeral in-memory cache, or from persistent storage.
func (p *StateProcessor) ContractCode(hash common.Hash) ([]byte, error) {
	return p.stateCache.ContractCode(common.Hash{}, hash)
}

// either from ephemeral in-memory cache, or from persistent storage.
func (p *StateProcessor) TrieNode(hash common.Hash) ([]byte, error) {
	return p.stateCache.TrieDB().Node(hash)
}

// ContractCodeWithPrefix retrieves a blob of data associated with a contract
// hash either from ephemeral in-memory cache, or from persistent storage.
//
// If the code doesn't exist in the in-memory cache, check the storage with
// new code scheme.
func (p *StateProcessor) ContractCodeWithPrefix(hash common.Hash) ([]byte, error) {
	type codeReader interface {
		ContractCodeWithPrefix(addrHash, codeHash common.Hash) ([]byte, error)
	}
	return p.stateCache.(codeReader).ContractCodeWithPrefix(common.Hash{}, hash)
}

// StateAtBlock retrieves the state database associated with a certain block.
// If no state is locally available for the given block, a number of blocks
// are attempted to be reexecuted to generate the desired state. The optional
// base layer statedb can be passed then it's regarded as the statedb of the
// parent block.
// Parameters:
//   - block: The block for which we want the state (== state at the evmRoot of the parent)
//   - reexec: The maximum number of blocks to reprocess trying to obtain the desired state
//   - base: If the caller is tracing multiple blocks, the caller can provide the parent state
//     continuously from the callsite.
//   - checklive: if true, then the live 'blockchain' state database is used. If the caller want to
//     perform Commit or other 'save-to-disk' changes, this should be set to false to avoid
//     storing trash persistently
func (p *StateProcessor) StateAtBlock(block *types.WorkObject, reexec uint64, base *state.StateDB, checkLive bool) (statedb *state.StateDB, err error) {
	var (
		current      *types.WorkObject
		database     state.Database
		etxDatabase  state.Database
		report       = true
		nodeLocation = p.hc.NodeLocation()
		nodeCtx      = p.hc.NodeCtx()
		origin       = block.NumberU64(nodeCtx)
		batch        = p.hc.headerDb.NewBatch()
	)
	// Check the live database first if we have the state fully available, use that.
	if checkLive {
		statedb, err = p.StateAt(block.EVMRoot(), block.EtxSetRoot(), block.AltbaseStateSize())
		if err == nil {
			return statedb, nil
		}
	}

	var newHeads []*types.WorkObject
	if base != nil {
		// The optional base statedb is given, mark the start point as parent block
		statedb, database, etxDatabase, report = base, base.Database(), base.ETXDatabase(), false
		current = p.hc.GetHeaderOrCandidateByHash(block.ParentHash(nodeCtx))
	} else {
		// Otherwise try to reexec blocks until we find a state or reach our limit
		current = types.CopyWorkObject(block)

		// Create an ephemeral trie.Database for isolating the live one. Otherwise
		// the internal junks created by tracing will be persisted into the disk.
		database = state.NewDatabaseWithConfig(p.hc.headerDb, &trie.Config{Cache: 16})
		// Create an ephemeral trie.Database for isolating the live one. Otherwise
		// the internal junks created by tracing will be persisted into the disk.
		etxDatabase = state.NewDatabaseWithConfig(p.hc.headerDb, &trie.Config{Cache: 16})

		// If we didn't check the dirty database, do check the clean one, otherwise
		// we would rewind past a persisted block (specific corner case is chain
		// tracing from the genesis).
		if !checkLive {
			statedb, err = state.New(current.EVMRoot(), current.EtxSetRoot(), current.AltbaseStateSize(), database, etxDatabase, nil, nodeLocation, p.logger)
			if err == nil {
				return statedb, nil
			}
		}
		newHeads = append(newHeads, current)
		// Database does not have the state for the given block, try to regenerate
		for i := uint64(0); i < reexec; i++ {
			if current.NumberU64(nodeCtx) == 0 {
				return nil, errors.New("genesis state is missing")
			}
			parent := p.hc.GetHeaderOrCandidateByHash(current.ParentHash(nodeCtx))
			if parent == nil {
				return nil, fmt.Errorf("missing block %v %d", current.ParentHash(nodeCtx), current.NumberU64(nodeCtx)-1)
			}
			current = types.CopyWorkObject(parent)

			statedb, err = state.New(current.EVMRoot(), current.EtxSetRoot(), current.AltbaseStateSize(), database, etxDatabase, nil, nodeLocation, p.logger)
			if err == nil {
				break
			}
			newHeads = append(newHeads, current)
		}
		if err != nil {
			switch err.(type) {
			case *trie.MissingNodeError:
				return nil, fmt.Errorf("required historical state unavailable (reexec=%d)", reexec)
			default:
				return nil, err
			}
		}
	}
	// State was available at historical point, regenerate
	var (
		start  = time.Now()
		logged time.Time
		parent common.Hash
	)
	for i := len(newHeads) - 1; i >= 0; i-- {
		current := newHeads[i]
		// Print progress logs if long enough time elapsed
		if time.Since(logged) > 8*time.Second && report {
			p.logger.WithFields(log.Fields{
				"block":     current.NumberU64(nodeCtx) + 1,
				"target":    origin,
				"remaining": origin - current.NumberU64(nodeCtx) - 1,
				"elapsed":   time.Since(start),
			}).Info("Regenerating historical state")
			logged = time.Now()
		}
		currentBlock := rawdb.ReadWorkObject(p.hc.bc.db, current.NumberU64(nodeCtx), current.Hash(), types.BlockObject)
		if currentBlock == nil {
			return nil, errors.New("detached block found trying to regenerate state")
		}
		_, _, _, _, _, _, _, _, _, err := p.Process(currentBlock, batch)
		if err != nil {
			return nil, fmt.Errorf("processing block %d failed: %v", current.NumberU64(nodeCtx), err)
		}
		// Finalize the state so any modifications are written to the trie
		root, err := statedb.Commit(true)
		if err != nil {
			return nil, fmt.Errorf("stateAtBlock commit failed, number %d root %v: %w",
				current.NumberU64(nodeCtx), current.EVMRoot().Hex(), err)
		}
		etxRoot, err := statedb.CommitEtxs()
		if err != nil {
			return nil, fmt.Errorf("stateAtBlock commit failed, number %d root %v: %w",
				current.NumberU64(nodeCtx), current.EVMRoot().Hex(), err)
		}
		statedb, err = state.New(root, etxRoot, currentBlock.AltbaseStateSize(), database, etxDatabase, nil, nodeLocation, p.logger)
		if err != nil {
			return nil, fmt.Errorf("state reset after block %d failed: %v", current.NumberU64(nodeCtx), err)
		}
		database.TrieDB().Reference(root, common.Hash{})
		if parent != (common.Hash{}) {
			database.TrieDB().Dereference(parent)
		}
		parent = root
	}
	if report {
		nodes, imgs := database.TrieDB().Size()
		p.logger.WithFields(log.Fields{
			"block":   current.NumberU64(nodeCtx),
			"elapsed": time.Since(start),
			"nodes":   nodes,
			"preimgs": imgs,
		}).Info("Historical state regenerated")
	}
	return statedb, nil
}

// stateAtTransaction returns the execution environment of a certain transaction.
func (p *StateProcessor) StateAtTransaction(block *types.WorkObject, txIndex int, reexec uint64) (Message, vm.BlockContext, *state.StateDB, error) {
	nodeCtx := p.hc.NodeCtx()
	// Short circuit if it's genesis block.
	if block.NumberU64(nodeCtx) == 0 {
		return nil, vm.BlockContext{}, nil, errors.New("no transaction in genesis")
	}
	// Create the parent state database
	parent := p.hc.GetBlock(block.ParentHash(nodeCtx), block.NumberU64(nodeCtx)-1)
	if parent == nil {
		return nil, vm.BlockContext{}, nil, fmt.Errorf("parent %#x not found", block.ParentHash(nodeCtx))
	}
	// Lookup the statedb of parent block from the live database,
	// otherwise regenerate it on the flight.
	statedb, err := p.StateAtBlock(parent, reexec, nil, true)
	if err != nil {
		return nil, vm.BlockContext{}, nil, err
	}
	if txIndex == 0 && len(block.Transactions()) == 0 {
		return nil, vm.BlockContext{}, statedb, nil
	}
	// Recompute transactions up to the target index.
	signer := types.MakeSigner(p.hc.Config(), block.Number(nodeCtx))
	for idx, tx := range block.Transactions() {
		// Assemble the transaction call message and return if the requested offset
		msg, _ := tx.AsMessage(signer, block.BaseFee())
		txContext := NewEVMTxContext(msg)
		context, err := NewEVMBlockContext(block, parent, p.hc, nil)
		if err != nil {
			return nil, vm.BlockContext{}, nil, err
		}
		if idx == txIndex {
			return msg, context, statedb, nil
		}
		// Not yet the searched for transaction, execute on top of the current state
		vmenv := vm.NewEVM(context, txContext, statedb, p.hc.Config(), vm.Config{}, nil)
		statedb.Prepare(tx.Hash(), idx)
		if _, err := ApplyMessage(vmenv, msg, new(types.GasPool).AddGas(tx.Gas())); err != nil {
			return nil, vm.BlockContext{}, nil, fmt.Errorf("transaction %#x failed: %v", tx.Hash(), err)
		}
		// Ensure any modifications are committed to the state
		statedb.Finalize(true)
	}
	return nil, vm.BlockContext{}, nil, fmt.Errorf("transaction index %d out of range for block %#x", txIndex, block.Hash())
}

func calcTxStats(blockMinFee, blockMaxFee, txFee, numTxsProcessed *big.Int) (newBlockMinFee, newBlockMaxFee *big.Int) {

	if numTxsProcessed.Cmp(common.Big0) == 0 {
		numTxsProcessed.Add(numTxsProcessed, common.Big1)
		blockMinFee = new(big.Int).Set(txFee)
		blockMaxFee = new(big.Int).Set(txFee)
		return blockMinFee, blockMaxFee
	}

	numTxsProcessed = numTxsProcessed.Add(numTxsProcessed, common.Big1)
	blockMinFee = bigMath.BigMin(txFee, blockMinFee)
	blockMaxFee = bigMath.BigMax(txFee, blockMaxFee)

	return blockMinFee, blockMaxFee
}

func calcRollingFeeInfo(rollingMinFee, rollingMaxFee, rollingAvgFee, rollingNumElements, blockMinFee, blockMaxFee, blockTotalFees, numTxsProcessed *big.Int) (min, max, avg, num *big.Int) {

	// Implement peak/envelope filter
	if numTxsProcessed.Cmp(common.Big0) == 0 {
		// Block values will be nil, so don't compare or update.
		return rollingMinFee, rollingMaxFee, rollingAvgFee, rollingNumElements
	}
	if rollingMinFee == nil || blockMinFee.Cmp(rollingMinFee) < 0 {
		// If the new minimum is less than the old minimum, overwrite it.
		rollingMinFee = new(big.Int).Set(blockMinFee)
	} else {
		// If not, increase the old minimum by 1%.
		rollingMinFee.Mul(rollingMinFee, common.Big101)
		rollingMinFee.Div(rollingMinFee, common.Big100)
	}

	if rollingMaxFee == nil || blockMaxFee.Cmp(rollingMaxFee) > 0 {
		rollingMaxFee = new(big.Int).Set(blockMaxFee)
	} else {
		// Decay the max fee by 1%.
		rollingMaxFee.Mul(rollingMaxFee, common.Big99)
		rollingMaxFee.Div(rollingMaxFee, common.Big100)
	}

	// Implement running average
	if rollingAvgFee == nil {
		rollingAvgFee = big.NewInt(1)
		rollingNumElements = big.NewInt(0)
	}

	if numTxsProcessed.Cmp(common.Big0) > 0 {
		blockAvgFee := blockTotalFees.Div(blockTotalFees, numTxsProcessed)
		intermediateVal := new(big.Int).Mul(rollingNumElements, rollingAvgFee)
		intermediateVal = intermediateVal.Add(intermediateVal, blockAvgFee)

		rollingNumElements.Add(rollingNumElements, common.Big1)
		rollingAvgFee = intermediateVal.Div(intermediateVal, rollingNumElements)
	}

	return rollingMinFee, rollingMaxFee, rollingAvgFee, rollingNumElements
}

func (p *StateProcessor) GetRollingFeeInfo() (min, max, avg *big.Int) {
	return p.minFee, p.maxFee, p.avgFee
}

func (p *StateProcessor) Stop() {
	// Ensure all live cached entries be saved into disk, so that we can skip
	// cache warmup when node restarts.
	if p.cacheConfig.TrieCleanJournal != "" {
		triedb := p.stateCache.TrieDB()
		triedb.SaveCache(p.cacheConfig.TrieCleanJournal)
	}
	if p.cacheConfig.ETXTrieCleanJournal != "" {
		etxTrieDB := p.etxCache.TrieDB()
		etxTrieDB.SaveCache(p.cacheConfig.ETXTrieCleanJournal)
	}
	close(p.quit)
	p.logger.Info("State Processor stopped")
}

func regularAltbaseCashETXDenomination(value *big.Int) (uint8, error) {
	if value == nil || value.Sign() < 0 || !value.IsUint64() || value.Uint64() > types.MaxDenomination {
		return 0, fmt.Errorf("invalid regular AltbaseCash ETX denomination %v", value)
	}
	return uint8(value.Uint64()), nil
}

func prepareApplyETX(statedb *state.StateDB, value *big.Int, nodeLocation common.Location) *big.Int {
	prevZeroBal := statedb.GetBalance(common.ZeroInternal(nodeLocation)) // Get current zero address balance
	statedb.SetBalance(common.ZeroInternal(nodeLocation), value)         // Use zero address at temp placeholder and set it to value
	return prevZeroBal
}
