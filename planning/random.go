package planning

// SeedLimit is the largest seed plus one: seeds are unsigned 32-bit integers.
const SeedLimit = 1 << 32

// newSeededRandom is mulberry32, bit for bit as shared/utils/seededRandom.ts computes it: numbers in [0, 1), the same
// sequence for the same seed. Not for anything secret.
func newSeededRandom(seed uint32) func() float64 {
	state := seed

	return func() float64 {
		state += 0x6d2b79f5
		mixed := state
		mixed = (mixed ^ (mixed >> 15)) * (mixed | 1)
		mixed ^= mixed + (mixed^(mixed>>7))*(mixed|61)

		return float64(mixed^(mixed>>14)) / SeedLimit
	}
}

// pickWeighted picks one item with probability proportional to its weight. Items with no positive weight are never
// picked; false when none has one.
func pickWeighted[T any](items []T, weightOf func(T) float64, random func() float64) (T, bool) {
	var none T
	weights := make([]float64, len(items))
	total := 0.0
	for index, item := range items {
		weights[index] = max(0, weightOf(item))
		total += weights[index]
	}
	if total <= 0 {
		return none, false
	}

	remaining := random() * total
	for index, item := range items {
		remaining -= weights[index]
		if remaining < 0 && weights[index] > 0 {
			return item, true
		}
	}

	// Rounding can leave a sliver at the very end: it belongs to the last item that has a weight...
	for index := len(items) - 1; index >= 0; index-- {
		if weights[index] > 0 {
			return items[index], true
		}
	}

	return none, false
}
