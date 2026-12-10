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
	Register(&sequentialRecoveredAccountsTemplate{})
}

// sequentialRecoveredAccountsTemplate handles
// `kind: contract, template: sequential_recovered_accounts`. One entity
// expands into `count` accounts at the addresses that the signatures
// (msg_hash, v, r, start_s + i) recover to (Nick's method): nobody holds
// their keys, yet each address is fixed by its signature.
//
// Each account holds the literal `code:` or the runtime of a
// `code_pattern:`, or no code at all, which plants a funded EOA. Backs the
// execution-specs EIP-8151 ecrecover benchmarks, which step `s` by one per
// call and so recover these accounts in order without call data.
type sequentialRecoveredAccountsTemplate struct{}

// TemplateNameSequentialRecoveredAccounts is the registry key.
const TemplateNameSequentialRecoveredAccounts = "sequential_recovered_accounts"

func (sequentialRecoveredAccountsTemplate) Name() string {
	return TemplateNameSequentialRecoveredAccounts
}
func (sequentialRecoveredAccountsTemplate) UserVisible() bool { return true }

func (sequentialRecoveredAccountsTemplate) HonoredEntityFields() EntityFieldSet {
	return EntityFieldSet{
		Balance:              EntityFieldSupport{Alternative: "parameters.balance"},
		Nonce:                EntityFieldSupport{},
		Code:                 EntityFieldSupport{Alternative: "parameters.code"},
		ApproximateSizeBytes: EntityFieldSupport{Alternative: "parameters.count"},
	}
}

type sequentialRecoveredAccountsParams struct {
	msgHash     common.Hash
	v           byte // recovery id, 0 or 1
	r           []byte
	startS      *big.Int
	count       uint64
	balance     *uint256.Int
	code        []byte
	patternName string
	codeSize    uint64
}

func parseSequentialRecoveredAccountsParams(params map[string]any) (sequentialRecoveredAccountsParams, error) {
	const name = TemplateNameSequentialRecoveredAccounts
	var pp sequentialRecoveredAccountsParams
	if err := RejectUnknownKeys(params, name, []string{
		"msg_hash", "v", "r", "start_s", "count", "balance", "code", "code_pattern", "code_size",
	}); err != nil {
		return pp, err
	}
	for _, required := range []string{"msg_hash", "v", "r", "start_s", "count"} {
		if _, ok := params[required]; !ok {
			return pp, fmt.Errorf("%s: missing required parameter %q", name, required)
		}
	}
	hash, err := ParseHexBytesParam(params["msg_hash"], "msg_hash")
	if err != nil {
		return pp, fmt.Errorf("%s: %w", name, err)
	}
	if len(hash) != 32 {
		return pp, fmt.Errorf("%s: msg_hash must be 32 bytes (got %d)", name, len(hash))
	}
	pp.msgHash = common.BytesToHash(hash)
	v, err := ParseUint64Param(params["v"], "v")
	if err != nil {
		return pp, fmt.Errorf("%s: %w", name, err)
	}
	if v != 27 && v != 28 {
		return pp, fmt.Errorf("%s: v must be 27 or 28 (got %d)", name, v)
	}
	pp.v = byte(v - 27)
	r, err := ParseHexBytesParam(params["r"], "r")
	if err != nil {
		return pp, fmt.Errorf("%s: %w", name, err)
	}
	if len(r) != 32 {
		return pp, fmt.Errorf("%s: r must be 32 bytes (got %d)", name, len(r))
	}
	pp.r = r
	startS, err := ParseUint64Param(params["start_s"], "start_s")
	if err != nil {
		return pp, fmt.Errorf("%s: %w", name, err)
	}
	if startS == 0 {
		return pp, fmt.Errorf("%s: start_s must be a positive integer", name)
	}
	pp.startS = new(big.Int).SetUint64(startS)
	count, err := ParseUint64Param(params["count"], "count")
	if err != nil {
		return pp, fmt.Errorf("%s: %w", name, err)
	}
	if count == 0 || count > practicalFanoutLimit {
		return pp, fmt.Errorf("%s: count must be in [1, 2^32] (got %d)", name, count)
	}
	pp.count = count

	_, hasCode := params["code"]
	pattern, hasPattern := params["code_pattern"]
	switch {
	case hasCode && hasPattern:
		return pp, fmt.Errorf("%s: set at most one of `code` or `code_pattern`", name)
	case hasPattern:
		patternName, ok := pattern.(string)
		if !ok {
			return pp, fmt.Errorf("%s: code_pattern must be a string (got %T)", name, pattern)
		}
		if !IsKnownCodePattern(patternName) {
			return pp, fmt.Errorf("%s: unknown code_pattern %q (known: %s)",
				name, patternName, strings.Join(knownCodePatterns, ", "))
		}
		codeSize, err := parseCodePatternCodeSize(params, patternName)
		if err != nil {
			return pp, fmt.Errorf("%s: %w", name, err)
		}
		pp.patternName, pp.codeSize = patternName, codeSize
	case hasCode:
		code, err := ParseHexBytesParam(params["code"], "code")
		if err != nil {
			return pp, fmt.Errorf("%s: %w", name, err)
		}
		if len(code) == 0 {
			return pp, fmt.Errorf("%s: code must be non-empty (omit it for accounts without code)", name)
		}
		pp.code = code
	}
	if _, has := params["code_size"]; has && !hasPattern {
		return pp, fmt.Errorf("%s: `code_size` is only valid together with `code_pattern:`", name)
	}

	// An account without code must hold a balance to survive EIP-161.
	pp.balance = uint256.NewInt(0)
	if pp.code == nil && pp.patternName == "" {
		pp.balance = uint256.NewInt(1)
	}
	if v, has := params["balance"]; has {
		b, err := ParseUint256Param(v, "balance")
		if err != nil {
			return pp, fmt.Errorf("%s: %w", name, err)
		}
		if b.IsZero() && pp.code == nil && pp.patternName == "" {
			return pp, fmt.Errorf("%s: an account without code needs a balance > 0", name)
		}
		pp.balance = b
	}
	return pp, nil
}

func (sequentialRecoveredAccountsTemplate) ValidateParameters(params map[string]any) error {
	_, err := parseSequentialRecoveredAccountsParams(params)
	return err
}

func (sequentialRecoveredAccountsTemplate) Expand(ctx Context, e spec.Entity) ([]PreAllocEntity, error) {
	const name = TemplateNameSequentialRecoveredAccounts
	pp, err := parseSequentialRecoveredAccountsParams(e.Parameters)
	if err != nil {
		return nil, err
	}
	var build func(common.Address) []byte
	if pp.patternName != "" {
		if build, err = codePatternRuntimeBuilder(pp.patternName, pp.codeSize); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	literalHash := types.EmptyCodeHash
	if pp.code != nil {
		literalHash = crypto.Keccak256Hash(pp.code)
	}

	out := make([]PreAllocEntity, 0, pp.count)
	s := new(big.Int).Set(pp.startS)
	seen := make(map[common.Address]struct{}, pp.count)
	sig := make([]byte, 65)
	copy(sig[:32], pp.r)
	sig[64] = pp.v
	for i := uint64(0); i < pp.count; i++ {
		s.FillBytes(sig[32:64])
		pub, err := crypto.SigToPub(pp.msgHash[:], sig)
		if err != nil {
			return nil, fmt.Errorf("%s: signature #%d does not recover: %w", name, i, err)
		}
		addr := crypto.PubkeyToAddress(*pub)
		if _, dup := seen[addr]; dup {
			return nil, fmt.Errorf("%s: duplicate address %s at #%d", name, addr.Hex(), i)
		}
		seen[addr] = struct{}{}

		code, lazy, codeHash := pp.code, (*LazyCode)(nil), literalHash
		if build != nil {
			code, lazy, codeHash = codePatternCode(build, pp.patternName, pp.codeSize, addr)
		}
		var nonce uint64
		if code != nil || lazy != nil {
			nonce = 1
		}
		out = append(out, PreAllocEntity{
			Address: addr,
			Account: &types.StateAccount{
				Nonce:    nonce,
				Balance:  new(uint256.Int).Set(pp.balance),
				Root:     types.EmptyRootHash,
				CodeHash: codeHash.Bytes(),
			},
			Code:     code,
			LazyCode: lazy,
		})
		s.Add(s, big.NewInt(1))
	}
	return out, nil
}
