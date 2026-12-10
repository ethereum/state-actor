package templates

import (
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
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
// call instead of passing a signature per call.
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
	msgHash common.Hash
	v       byte // recovery id, 0 or 1
	r       []byte
	startS  *big.Int
	count   uint64
	balance *uint256.Int
	code    plantedCode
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

	code, err := parsePlantedCode(params)
	if err != nil {
		return pp, fmt.Errorf("%s: %w", name, err)
	}
	pp.code = code

	// An account without code must hold a balance to survive EIP-161.
	pp.balance = uint256.NewInt(0)
	if code.isEmpty() {
		pp.balance = uint256.NewInt(1)
	}
	if v, has := params["balance"]; has {
		b, err := ParseUint256Param(v, "balance")
		if err != nil {
			return pp, fmt.Errorf("%s: %w", name, err)
		}
		if b.IsZero() && code.isEmpty() {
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
	account, err := pp.code.accountMaker()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	out := make([]PreAllocEntity, 0, pp.count)
	s := new(big.Int).Set(pp.startS)
	one := big.NewInt(1)
	sig := make([]byte, 65)
	copy(sig[:32], pp.r)
	sig[64] = pp.v
	for i := uint64(0); i < pp.count; i++ {
		s.FillBytes(sig[32:64])
		pub, err := crypto.SigToPub(pp.msgHash[:], sig)
		if err != nil {
			return nil, fmt.Errorf("%s: signature #%d does not recover: %w", name, i, err)
		}
		out = append(out, account(crypto.PubkeyToAddress(*pub), pp.balance))
		s.Add(s, one)
	}
	return out, nil
}
