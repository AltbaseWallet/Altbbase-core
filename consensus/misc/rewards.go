package misc

import (
	"math/big"

	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/common/math"
	"altbase.io/go-altbase/core/types"
	"altbase.io/go-altbase/params"
)

func CalculateReward(header *types.WorkObjectHeader, difficulty *big.Int, exchangeRate *big.Int) *big.Int {
	var reward *big.Int
	if header.PrimaryCoinbase().IsInAltbaseCashLedgerScope() {
		reward = new(big.Int).Set(CalculateAltbaseCashReward(header, difficulty))
	} else {
		reward = new(big.Int).Set(CalculateAltbaseReward(header, difficulty, exchangeRate))
	}

	return reward
}

// CalculateAltbaseRewardWithFees returns the new Altbase reward with its full lagged
// fee signal. AvgTxFees stores the EMA of half the capped fees, so it is doubled
// here. Fork selection belongs to the conversion and reward-pool selectors.
func CalculateAltbaseRewardWithFees(block *types.WorkObject, exchangeRate *big.Int, difficulty *big.Int) *big.Int {
	reward := CalculateAltbaseReward(block.WorkObjectHeader(), difficulty, exchangeRate)
	return reward.Add(reward, new(big.Int).Mul(block.AvgTxFees(), common.Big2))
}

// CalculateAltbaseRewardPool selects the reward pool used for blocks and
// workshares. Before the fork it preserves the existing immediate-half plus
// capacitor payout. After the fork all fees are paid from the lagged signal.
func CalculateAltbaseRewardPool(block *types.WorkObject, exchangeRate *big.Int, difficulty *big.Int) *big.Int {
	return CalculateMiningAltbaseRewardPool(nil, block, exchangeRate, difficulty)
}

// CalculateMiningSubsidy scales the newly issued part of Altbase mining payouts.
func CalculateMiningSubsidy(config *params.ChainConfig, subsidy *big.Int) *big.Int {
	if !config.IsAltbase() {
		return subsidy
	}
	return new(big.Int).Quo(new(big.Int).Mul(subsidy, big.NewInt(95)), big.NewInt(100))
}

// CalculateMiningAltbaseRewardPool combines the network's subsidy with the fees
// payable under the active fork rules.
func CalculateMiningAltbaseRewardPool(config *params.ChainConfig, block *types.WorkObject, exchangeRate, difficulty *big.Int) *big.Int {
	reward := CalculateMiningSubsidy(config, CalculateAltbaseReward(block.WorkObjectHeader(), difficulty, exchangeRate))
	if block.PrimeTerminusNumber().Uint64() >= params.ConversionLockChangeForkBlock {
		return reward.Add(reward, new(big.Int).Mul(block.AvgTxFees(), common.Big2))
	}
	reward.Add(reward, block.AvgTxFees())
	reward.Add(reward, new(big.Int).Div(block.TotalFees(), common.Big2))
	return reward
}

// CapFeeFeedbackSignal limits the real Altbase-equivalent fees that may enter
// AvgTxFees to the configured multiple of the fee-free Altbase reward.
func CapFeeFeedbackSignal(feeFreeReward, totalFees *big.Int) *big.Int {
	if totalFees == nil {
		return new(big.Int)
	}
	cap := new(big.Int).Mul(feeFreeReward, new(big.Int).SetUint64(params.FeeFeedbackMaxRewardMultipleBasisPoints))
	cap.Div(cap, new(big.Int).SetUint64(params.FeeFeedbackBasisPoints))
	if totalFees.Cmp(cap) > 0 {
		return cap
	}
	return new(big.Int).Set(totalFees)
}

// CalculateAltbaseConversionReward returns the Altbase side of the conversion rate.
// Existing conversion pricing is preserved before the fork. At and after the
// fork, the rate includes the same fee pool as a Altbase-denominated block reward.
func CalculateAltbaseConversionReward(block *types.WorkObject, exchangeRate *big.Int, difficulty *big.Int) *big.Int {
	if block.PrimeTerminusNumber().Uint64() < params.ConversionLockChangeForkBlock {
		return CalculateAltbaseReward(block.WorkObjectHeader(), difficulty, exchangeRate)
	}
	return CalculateAltbaseRewardWithFees(block, exchangeRate, difficulty)
}

// CalculateWorkShareRewardBase returns one expected reward slot. After the
// conversion-lock fork, AltbaseCash slots are paid directly from the hash-proportional
// AltbaseCash reward and do not receive any part of the Altbase fee pool.
func CalculateWorkShareRewardBase(block *types.WorkObject, exchangeRate *big.Int, payInAltbaseCash bool) *big.Int {
	return CalculateMiningWorkShareRewardBase(nil, block, exchangeRate, payInAltbaseCash)
}

func CalculateMiningWorkShareRewardBase(config *params.ChainConfig, block *types.WorkObject, exchangeRate *big.Int, payInAltbaseCash bool) *big.Int {
	divisor := big.NewInt(int64(params.ExpectedWorksharesPerBlock + 1))
	if block.PrimeTerminusNumber().Uint64() >= params.ConversionLockChangeForkBlock && payInAltbaseCash {
		reward := CalculateMiningSubsidy(config, CalculateAltbaseCashReward(block.WorkObjectHeader(), block.Difficulty()))
		return reward.Div(reward, divisor)
	}
	reward := CalculateMiningAltbaseRewardPool(config, block, exchangeRate, block.Difficulty())
	return reward.Div(reward, divisor)
}

// AltbaseCashToAltbase returns the fork-aware conversion quote for AltbaseCash in cashUnits to Altbase in
// its. At and after the conversion-lock fork, the Altbase reward side includes
// the block's fee reward pool.
func AltbaseCashToAltbase(block *types.WorkObject, exchangeRate *big.Int, difficulty *big.Int, altbaseCashAmt *big.Int) *big.Int {
	altbaseByAltbaseCash := new(big.Int).Mul(CalculateAltbaseConversionReward(block, exchangeRate, difficulty), altbaseCashAmt)
	return new(big.Int).Quo(altbaseByAltbaseCash, CalculateAltbaseCashReward(block.WorkObjectHeader(), difficulty))
}

// AltbaseToAltbaseCash returns the inverse fork-aware quote for Altbase in its to AltbaseCash in cashUnits.
func AltbaseToAltbaseCash(block *types.WorkObject, exchangeRate *big.Int, difficulty *big.Int, altbaseAmt *big.Int) *big.Int {
	altbaseCashByAltbase := new(big.Int).Mul(CalculateAltbaseCashReward(block.WorkObjectHeader(), difficulty), altbaseAmt)
	return new(big.Int).Quo(altbaseCashByAltbase, CalculateAltbaseConversionReward(block, exchangeRate, difficulty))
}

// ComputeConversionAmountInAltbase computes the amount of conversion volume in
// altbase for the given set of newInboundEtxs using the values from the header
func ComputeConversionAmountInAltbase(header *types.WorkObject, newInboundEtxs types.Transactions) *big.Int {
	conversionAmountInAltbase := big.NewInt(0)
	for _, etx := range newInboundEtxs {
		// If the etx is conversion
		if types.IsConversionTx(etx) {
			value := etx.Value()
			if value.Cmp(common.Big0) == 0 {
				continue
			}
			// If to is in AltbaseCash, convert the value into AltbaseCash
			if etx.To().IsInAltbaseCashLedgerScope() {
				conversionAmountInAltbase = new(big.Int).Add(conversionAmountInAltbase, value)
			}
			// If To is in Altbase, convert the value into Altbase
			if etx.To().IsInAltbaseLedgerScope() {
				value = AltbaseCashToAltbase(header, header.ExchangeRate(), header.MinerDifficulty(), value)
				conversionAmountInAltbase = new(big.Int).Add(conversionAmountInAltbase, value)
			}
		}
	}
	return conversionAmountInAltbase
}

// ApplyCubicDiscount applies the slippage based on the historical
// average converted amounts and apply a cubic discount
// discountedValue := (1- (value/10*average)^3) * value
// Mininum of 20 basis point is applied to every transaction as well
func ApplyCubicDiscount(valueInt, meanInt *big.Int) *big.Float {
	value := new(big.Float).SetInt(valueInt)
	mean := new(big.Float).SetInt(meanInt)
	tenTimesAverage := new(big.Float).Mul(mean, new(big.Float).SetInt64(10))

	// Every transaction takes a 20 basis point slip
	minimumDiscount := new(big.Float).Mul(value, new(big.Float).Sub(new(big.Float).SetUint64(params.MinCubicDiscountDivisor), new(big.Float).SetUint64(params.MinCubicDiscountBasisPoint)))
	minimumDiscount = new(big.Float).Quo(minimumDiscount, new(big.Float).SetUint64(params.MinCubicDiscountDivisor))

	if value.Cmp(mean) <= 0 {
		return new(big.Float).Set(minimumDiscount)
	} else if value.Cmp(tenTimesAverage) > 0 {
		return new(big.Float).SetInt64(0)
	} else {
		normalizedValue := new(big.Float).Quo(value, tenTimesAverage)
		normalizedValueSquare := new(big.Float).Mul(normalizedValue, normalizedValue)
		normalizedValueCube := new(big.Float).Mul(normalizedValueSquare, normalizedValue)
		// always add 10 basis point discount to make the function continous
		tenBasisDiscount := new(big.Float).Quo(new(big.Float).SetInt64(1), new(big.Float).SetInt64(1000))
		normalizedValueCube = new(big.Float).Add(normalizedValueCube, tenBasisDiscount)
		discountedValue := new(big.Float).Sub(new(big.Float).SetInt64(1), normalizedValueCube)
		// Return the actual discounted amount by multiplying the value
		discountedValue = new(big.Float).Mul(discountedValue, new(big.Float).SetInt(valueInt))
		// Make sure that discounted value is greater than zero as a sanity check
		if discountedValue.Cmp(new(big.Float).SetInt(common.Big0)) < 0 {
			return new(big.Float).SetInt(common.Big0)
		} else {
			return discountedValue
		}
	}
}

// CalculateAltbaseReward calculates the altbase that can be recieved for mining a block and returns value in its
// k_altbase = state["K Altbase"]
// alpha = params["Controller Alpha Parameter"]
// D = spaces[0]["Block Difficulty"]
// D = sum(D) / len(D)
// d1 = D
// d2 = log(D, params["Altbase Reward Base Parameter"])
// x_d = d1 / d2
// x_b_star = -spaces[1]["Beta"][0] / spaces[1]["Beta"][1]
// k_altbase += alpha * (x_b_star / x_d - 1) * k_altbase
// spaces = [{"K AltbaseCash": state["K AltbaseCash"], "K Altbase": k_altbase}, spaces[1]]
// return spaces
func CalculateKAltbase(parentExchangeRate *big.Int, minerDifficulty *big.Int, blockNumber uint64, xbStar *big.Int) *big.Int {
	// Set kAltbase to the exchange rate from the header
	kAltbase := new(big.Int).Set(parentExchangeRate) // in Its

	// Calculate log of the difficulty
	d1 := new(big.Int).Mul(common.Big2e64, minerDifficulty)
	d2 := common.LogBig(minerDifficulty)

	// k_altbase += alpha * (x_b_star / x_d - 1) * k_altbase
	// k_altbase = k_altbase + alpha * (x_b_star / x_d - 1) * k_altbase
	// k_altbase = (k_altbase * d1 + k_altbase * alpha * (x_b_star * log(d1) - d1))/d1

	// To keep the maximum amount of precision,
	// denum = d1 * 1/alpha
	// adder = k_altbase * denum
	// num = (adder + k_altbase * (xbStar * log(d1) - d1))
	// There is a 2^64 element here on all the terms to keep the decimals from
	// the log

	// Multiply beta1 and the difficulty
	// Multiply params.OneOverAlpha by 2^64
	denum := new(big.Int).Mul(d1, params.OneOverAlpha)
	adder := new(big.Int).Mul(kAltbase, denum)

	var kAltbaseIncrease bool
	// Multiply beta0 and d2
	num := new(big.Int).Mul(xbStar, d2)
	// Subtract the d1
	num = new(big.Int).Sub(num, d1)
	// If the num is greater than zero, then kAltbase will be increased
	kAltbaseIncrease = num.Cmp(common.Big0) > 0

	// If kAltbaseIncrease is true, slow down the increase in kAltbase by reducing the adjustment
	if blockNumber > params.KAltbaseChangeBlock && kAltbaseIncrease {
		// Remove 1/3 of the increase to slow down the increase in kAltbase after
		// the kawpow fork
		if blockNumber < params.KawPowForkBlock {
			num = new(big.Int).Div(num, common.Big3)
		}
	}

	// Multiply by kAltbase
	num = new(big.Int).Mul(num, kAltbase)
	// Add the previous kAltbase with the denum multiplied(adder)
	num = new(big.Int).Add(num, adder)

	// Divide bykAltbase by divisor to get the final result
	final := new(big.Int).Quo(num, denum)

	return final
}

func CalculateAltbaseReward(header *types.WorkObjectHeader, difficulty *big.Int, exchangeRate *big.Int) *big.Int {
	if header.PrimeTerminusNumber().Uint64() >= params.KawPowForkBlock {
		difficulty = ForkAwareKawPowEquivalentDifficulty(header, difficulty)
	}
	logDiff := common.LogBig(difficulty)
	if header.PrimeTerminusNumber().Uint64() >= params.KAltbaseResetAfterKawPowForkBlock {
		logDiff = new(big.Int).Sub(logDiff, common.LogBig(new(big.Int).SetUint64(params.KAltbaseDifficultyDivisor)))
	}

	numerator := new(big.Int).Mul(exchangeRate, logDiff)
	reward := new(big.Int).Quo(numerator, common.Big2e64)
	if reward.Cmp(common.Big0) == 0 {
		reward = big.NewInt(1)
	}
	return reward
}

// CalculateAltbaseCashReward caculates the altbaseCash that can be received for mining a block and returns value in cashUnits
func CalculateAltbaseCashReward(header *types.WorkObjectHeader, difficulty *big.Int) *big.Int {
	var altbaseCashReward *big.Int
	if header.PrimeTerminusNumber().Uint64() >= params.KawPowForkBlock {
		difficulty = ForkAwareKawPowEquivalentDifficulty(header, difficulty)
	}
	altbaseCashReward = new(big.Int).Quo(difficulty, params.OneOverKAltbaseCash(header.NumberU64()))
	if altbaseCashReward.Cmp(common.Big0) == 0 {
		altbaseCashReward = big.NewInt(1)
	}
	return altbaseCashReward
}

// Find the KawPow equivalent difficulty by adjusting for various algos in the hash shares
func KawPowEquivalentDifficulty(header *types.WorkObjectHeader, difficulty *big.Int) *big.Int {
	// Need to adjust the difficulty based on the current average reported sha and scrypt shares
	scryptShares := header.ScryptDiffAndCount().Count() //This is in 2^32 units
	shaShares := header.ShaDiffAndCount().Count()

	// Difficulty Adjustment formula base 10:
	// Where:
	// expectedShares = 2^WorkSharesThresholdDiff + 1
	// Diff_adjusted = (Diff_original * expectedShares / (expectedShares - Min(scryptShares + shaShares, expectedShares - 1))
	//
	// Difficulty adjustment formula: Diff_adjusted = (Diff_original * (2^32 * 2^WorkSharesThresholdDiff)) / (2^32 * 2^WorkShareThresholdDiff - Min(scryptShares + shaShares, 2^32*2^WorkSharesThresholdDiff - 2^32))
	expectedTotalShares := new(big.Int).Mul(big.NewInt(int64(params.ExpectedWorksharesPerBlock+1)), common.Big2e32)                       // Expected total shares in 2^32 units
	totalMultiAlgoShares := math.BigMin(new(big.Int).Add(scryptShares, shaShares), new(big.Int).Sub(expectedTotalShares, common.Big2e32)) // Make sure we don't exceed expected shares
	numerator := new(big.Int).Mul(difficulty, expectedTotalShares)
	denominator := new(big.Int).Sub(expectedTotalShares, totalMultiAlgoShares)
	adjustedDifficulty := new(big.Int).Div(numerator, denominator)
	return adjustedDifficulty
}

// ShaAnchoredEquivalentDifficulty converts the realized SHA share signal back
// into a Altbase-equivalent block difficulty and applies the KawPow equivalent
// difficulty adjustment to it
func ShaAnchoredEquivalentDifficulty(header *types.WorkObjectHeader) *big.Int {
	shaSignal := header.ShaDiffAndCount()
	shaDifficultyPerShare := new(big.Int).Set(shaSignal.Difficulty())
	// Normalize the sha difficulty per share by dividing it by the initial sha
	// diff multiple to get the equivalent difficulty in terms of the kawpow
	// difficulty
	shaDifficultyNormalized := new(big.Int).Div(shaDifficultyPerShare, params.InitialShaDiffMultiple)

	// If the normalized SHA difficulty is below the minimum threshold, set it
	// to the minimum kawpow difficulty
	if shaDifficultyNormalized.Cmp(params.MinDifficultyForShaEquivalentDifficulty) < 0 {
		shaDifficultyNormalized = new(big.Int).Set(params.MinDifficultyForShaEquivalentDifficulty)
	}
	return KawPowEquivalentDifficulty(header, shaDifficultyNormalized)
}

// ForkAwareKawPowEquivalentDifficulty applies the SHA-anchored equivalent
// difficulty after the dedicated fork block and falls back to the legacy
// combined-share adjustment when the SHA signal is too weak.
func ForkAwareKawPowEquivalentDifficulty(header *types.WorkObjectHeader, difficulty *big.Int) *big.Int {
	if header.PrimeTerminusNumber().Uint64() < params.ShaEquivalentDifficultyForkBlock {
		return KawPowEquivalentDifficulty(header, params.AltbaseRewardDifficulty(difficulty))
	}
	return ShaAnchoredEquivalentDifficulty(header)
}

// FindMinDenominations finds the minimum number of denominations to make up the reward
func FindMinDenominations(reward *big.Int) map[uint8]uint64 {
	// Store the count of each denomination used (map denomination to count)
	denominationCount := make(map[uint8]uint64)
	amount := new(big.Int).Set(reward)

	// Iterate over the denominations in descending order (by key)
	for i := types.MaxDenomination; i >= 0; i-- {
		denom := types.Denominations[uint8(i)]

		// Calculate the number of times the denomination fits into the remaining amount
		count := new(big.Int).Div(amount, denom)
		if count.Cmp(big.NewInt(0)) == 0 {
			continue
		}
		// Ensure that the amount never goes below zero
		totalValue := new(big.Int).Mul(count, denom)
		newAmount := new(big.Int).Sub(amount, totalValue)
		if newAmount.Cmp(big.NewInt(0)) > 0 { // If the amount is still greater than zero, check the next denomination
			denominationCount[uint8(i)] = count.Uint64()
			amount = newAmount
		} else if newAmount.Cmp(big.NewInt(0)) == 0 { // If the amount is zero, add the denom and we are done
			denominationCount[uint8(i)] = count.Uint64()
			break
		} else { // If the amount is negative, ignore the denom and we are done
			break
		}
	}
	return denominationCount
}
