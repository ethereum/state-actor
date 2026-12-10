package templates

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"

	"github.com/ethereum/state-actor/internal/spec"
)

func init() {
	Register(&sequentialPkeyCodeTemplate{})
}

// sequentialPkeyCodeTemplate handles
// `kind: contract, template: sequential_pkey_code`. One entity expands
// into `count` accounts that hold code under a known key: account #i has
// private key (start_pkey + i), the same derivation as
// sequential_pkey_eoas, and the code given by a literal `code:` (shared)
// or a `code_pattern:` (per address).
//
// Backs the execution-specs EIP-8151 ecrecover benchmarks, which sign
// with EOA(key=start_pkey + i) so that ecrecover recovers an account
// whose code the account code check rejects. The code is written
// straight into state, so code no transaction could deploy, such as code
// starting with 0xEF (EIP-3541), is planted as given.
type sequentialPkeyCodeTemplate struct{}

// TemplateNameSequentialPkeyCode is the registry key for this template.
const TemplateNameSequentialPkeyCode = "sequential_pkey_code"

func (sequentialPkeyCodeTemplate) Name() string      { return TemplateNameSequentialPkeyCode }
func (sequentialPkeyCodeTemplate) UserVisible() bool { return true }

func (sequentialPkeyCodeTemplate) HonoredEntityFields() EntityFieldSet {
	return EntityFieldSet{
		Balance:              EntityFieldSupport{Alternative: "parameters.balance"},
		Nonce:                EntityFieldSupport{}, // planted accounts are always nonce 1
		Code:                 EntityFieldSupport{Alternative: "parameters.code"},
		ApproximateSizeBytes: EntityFieldSupport{Alternative: "parameters.count"},
	}
}

// sequentialPkeyCodeParams is the typed result of the parse boundary.
type sequentialPkeyCodeParams struct {
	startPkey   *big.Int     // 32-byte scalar in [1, secp256k1Order)
	count       uint64       // in [1, 2^32]
	balance     *uint256.Int // never nil; defaults to 0
	code        []byte       // literal code, nil when patternName is set
	patternName string       // code_pattern, "" when code is set
	codeSize    uint64       // code_size of a size-adjustable pattern
}

// parseSequentialPkeyCodeParams is the single validation+parse boundary;
// ValidateParameters and Expand both call it.
func parseSequentialPkeyCodeParams(params map[string]any) (sequentialPkeyCodeParams, error) {
	var pp sequentialPkeyCodeParams
	if err := RejectUnknownKeys(params, TemplateNameSequentialPkeyCode, []string{
		"start_pkey", "count", "balance", "code", "code_pattern", "code_size",
	}); err != nil {
		return pp, err
	}
	for _, required := range []string{"start_pkey", "count"} {
		if _, ok := params[required]; !ok {
			return pp, fmt.Errorf("sequential_pkey_code: missing required parameter %q", required)
		}
	}

	pkeyBytes, err := ParseHexBytesParam(params["start_pkey"], "start_pkey")
	if err != nil {
		return pp, fmt.Errorf("sequential_pkey_code: %w", err)
	}
	if len(pkeyBytes) != 32 {
		return pp, fmt.Errorf("sequential_pkey_code: start_pkey must be exactly 32 bytes (got %d)", len(pkeyBytes))
	}
	startInt := new(big.Int).SetBytes(pkeyBytes)
	if startInt.Sign() == 0 {
		return pp, fmt.Errorf("sequential_pkey_code: start_pkey must be a non-zero secp256k1 scalar")
	}
	if startInt.Cmp(secp256k1Order) >= 0 {
		return pp, fmt.Errorf("sequential_pkey_code: start_pkey >= secp256k1 curve order")
	}
	pp.startPkey = startInt

	count, err := ParseUint64Param(params["count"], "count")
	if err != nil {
		return pp, fmt.Errorf("sequential_pkey_code: %w", err)
	}
	if count == 0 {
		return pp, fmt.Errorf("sequential_pkey_code: count must be >= 1 (count=0 emits nothing; delete the entity instead)")
	}
	if count > practicalFanoutLimit {
		return pp, fmt.Errorf("sequential_pkey_code: count=%d exceeds practical limit (2^32)", count)
	}
	pp.count = count

	// An account holding code is not empty, so a zero balance survives
	// EIP-161 pruning.
	pp.balance = uint256.NewInt(0)
	if v, has := params["balance"]; has {
		b, err := ParseUint256Param(v, "balance")
		if err != nil {
			return pp, fmt.Errorf("sequential_pkey_code: %w", err)
		}
		pp.balance = b
	}

	// Code: literal code XOR code_pattern (exactly one).
	_, hasCode := params["code"]
	pattern, hasPattern := params["code_pattern"]
	switch {
	case hasCode && hasPattern:
		return pp, fmt.Errorf("sequential_pkey_code: set exactly one of `code` or `code_pattern`, not both")
	case hasPattern:
		name, ok := pattern.(string)
		if !ok {
			return pp, fmt.Errorf("sequential_pkey_code: code_pattern must be a string (got %T)", pattern)
		}
		if !IsKnownCodePattern(name) {
			return pp, fmt.Errorf("sequential_pkey_code: unknown code_pattern %q (known: %s)",
				name, strings.Join(knownCodePatterns, ", "))
		}
		codeSize, err := parseCodePatternCodeSize(params, name)
		if err != nil {
			return pp, fmt.Errorf("sequential_pkey_code: %w", err)
		}
		pp.patternName, pp.codeSize = name, codeSize
	case hasCode:
		if _, has := params["code_size"]; has {
			return pp, fmt.Errorf("sequential_pkey_code: `code_size` is only valid together with `code_pattern:`")
		}
		code, err := ParseHexBytesParam(params["code"], "code")
		if err != nil {
			return pp, fmt.Errorf("sequential_pkey_code: %w", err)
		}
		if len(code) == 0 {
			return pp, fmt.Errorf("sequential_pkey_code: code must be non-empty (use sequential_pkey_eoas for accounts without code)")
		}
		pp.code = code
	default:
		return pp, fmt.Errorf("sequential_pkey_code: missing code — set `code` or `code_pattern`")
	}
	return pp, nil
}

func (sequentialPkeyCodeTemplate) ValidateParameters(params map[string]any) error {
	_, err := parseSequentialPkeyCodeParams(params)
	return err
}

func (sequentialPkeyCodeTemplate) Expand(ctx Context, e spec.Entity) ([]PreAllocEntity, error) {
	pp, err := parseSequentialPkeyCodeParams(e.Parameters)
	if err != nil {
		return nil, err
	}
	var build func(common.Address) []byte
	if pp.patternName != "" {
		if build, err = codePatternRuntimeBuilder(pp.patternName, pp.codeSize); err != nil {
			return nil, fmt.Errorf("sequential_pkey_code: %w", err)
		}
	}
	literalHash := crypto.Keccak256Hash(pp.code)

	out := make([]PreAllocEntity, 0, pp.count)
	cur := new(big.Int).Set(pp.startPkey)
	one := big.NewInt(1)
	seen := make(map[common.Address]struct{}, pp.count)
	for i := uint64(0); i < pp.count; i++ {
		if cur.Sign() == 0 || cur.Cmp(secp256k1Order) >= 0 {
			return nil, fmt.Errorf(
				"sequential_pkey_code: derived pkey #%d falls outside [1, secp256k1_order); pick a smaller count or different start_pkey",
				i)
		}
		priv, err := derivePrivateKey(cur)
		if err != nil {
			return nil, fmt.Errorf("sequential_pkey_code: derive pkey #%d: %w", i, err)
		}
		addr := crypto.PubkeyToAddress(priv.PublicKey)
		if _, dup := seen[addr]; dup {
			return nil, fmt.Errorf("sequential_pkey_code: duplicate address %s at pkey #%d", addr.Hex(), i)
		}
		seen[addr] = struct{}{}

		code, lazy, codeHash := pp.code, (*LazyCode)(nil), literalHash
		if build != nil {
			code, lazy, codeHash = codePatternCode(build, pp.patternName, pp.codeSize, addr)
		}
		out = append(out, PreAllocEntity{
			Address: addr,
			Account: &types.StateAccount{
				Nonce:    1,
				Balance:  new(uint256.Int).Set(pp.balance),
				Root:     types.EmptyRootHash,
				CodeHash: codeHash.Bytes(),
			},
			Code:     code,
			LazyCode: lazy,
		})
		cur.Add(cur, one)
	}
	return out, nil
}
