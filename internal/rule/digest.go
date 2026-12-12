package rule

import (
	"crypto/sha256"
	"encoding/hex"
	"math"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
)

// sha256(s) is the lower-case hex SHA-256 of the bytes of s, what Helm's
// sha256sum writes, so a rule can hold a checksum annotation to the
// document it hashes. It reads a string of any length, unlike the helpers
// held to MaxArgument: a ConfigMap's data is often longer.
//
// A call costs 1 and a tenth for each byte it hashes (digestPrice), as CEL
// charges a read of a string. CEL charges a call only once it returns, so
// a call that would cost more than CostLimit is refused before it hashes:
// a long value hashed in a comprehension then stops at the first call,
// before it reads the string, and never after it has hashed every member.

// digestOverload is sha256's overload id, which its cost tracker names.
const digestOverload = "errata_sha256_string"

// digestHelpers declares sha256.
func digestHelpers() []cel.EnvOption {
	return []cel.EnvOption{
		cel.Function("sha256",
			cel.Overload(digestOverload, []*cel.Type{cel.StringType}, cel.StringType,
				cel.UnaryBinding(digest))),
	}
}

// digest is sha256's binding.
func digest(arg ref.Val) ref.Val {
	s, ok := arg.(types.String)
	if !ok {
		return types.MaybeNoSuchOverloadErr(arg)
	}
	if price := digestPrice(len(s)); price > CostLimit {
		return overLimit("sha256", price)
	}
	sum := sha256.Sum256([]byte(s))
	return types.String(hex.EncodeToString(sum[:]))
}

// digestPrice is what hashing n bytes costs: 1, and a tenth for each byte.
func digestPrice(n int) uint64 {
	return 1 + tenths(uint64(n)) //nolint:gosec // a length, never below 0
}

// digestCosts charges sha256 its digestPrice, a refused call too: the
// refusal's price is over the limit, so the evaluation stops on it.
func digestCosts() []cost.TrackerOption {
	return []cost.TrackerOption{
		cost.OverloadTracker(digestOverload, func(args []ref.Val, _ ref.Val) *uint64 {
			n := uint64(1)
			if s, ok := args[0].(types.String); ok {
				n = digestPrice(len(s))
			}
			return &n
		}),
	}
}

// overLimit is the refusal of a call of the helper name whose price is more
// than CostLimit. The call's cost tracker charges the same price, so the
// evaluation stops on the cost limit as the call returns, and the refusal
// is the work the call never did.
func overLimit(name string, price uint64) ref.Val {
	return types.NewErr("%s: the call would cost %d, more than the cost limit of %d", name, price, CostLimit)
}

// saturating is a + b*c, or math.MaxUint64 where that overflows, for a price
// whose terms a list can make as large as it holds members.
func saturating(a, b, c uint64) uint64 {
	if c != 0 && b > (math.MaxUint64-a)/c {
		return math.MaxUint64
	}
	return a + b*c
}
