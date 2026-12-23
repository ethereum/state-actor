package genesisartifact

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
)

var headerRules = []rule{
	{name: "parentHash", kind: ruleData, width: 32, fixed: make([]byte, 32)},
	{name: "sha3Uncles", kind: ruleData, width: 32, fixed: types.EmptyUncleHash[:]},
	{name: "miner", kind: ruleData, width: 20},
	{name: "stateRoot", kind: ruleData, width: 32},
	{name: "transactionsRoot", kind: ruleData, width: 32, fixed: types.EmptyTxsHash[:]},
	{name: "receiptsRoot", kind: ruleData, width: 32, fixed: types.EmptyReceiptsHash[:]},
	{name: "logsBloom", kind: ruleData, width: 256, fixed: make([]byte, 256)},
	{name: "difficulty", kind: ruleQuantity, fixed: []byte{}},
	{name: "number", kind: ruleQuantity, fixed: []byte{}},
	{name: "gasLimit", kind: ruleQuantity, width: 63, min: 5000},
	{name: "gasUsed", kind: ruleQuantity, fixed: []byte{}},
	{name: "timestamp", kind: ruleQuantity, width: 64},
	{name: "extraData", kind: ruleBounded, width: 32},
	{name: "mixHash", kind: ruleData, width: 32},
	{name: "nonce", kind: ruleData, width: 8, fixed: make([]byte, 8)},
	{name: "baseFeePerGas", kind: ruleQuantity, width: 256},
	{name: "withdrawalsRoot", kind: ruleData, width: 32, fixed: types.EmptyWithdrawalsHash[:]},
	{name: "blobGasUsed", kind: ruleQuantity, fixed: []byte{}},
	{name: "excessBlobGas", kind: ruleQuantity, width: 64},
	{name: "parentBeaconBlockRoot", kind: ruleData, width: 32, fixed: make([]byte, 32)},
	{name: "requestsHash", kind: ruleData, width: 32, fixed: types.EmptyRequestsHash[:]},
	{name: "blockAccessListHash", kind: ruleData, width: 32, fixed: types.EmptyBlockAccessListHash[:], optional: true},
	{name: "slotNumber", kind: ruleQuantity, width: 64, optional: true},
}

var hashRule = rule{name: "hash", kind: ruleData, width: 32, optional: true}

type Header struct {
	Hash   *common.Hash
	fields map[string][]byte
}

func HeaderFrom(h *types.Header) (Header, error) {
	m, err := jsonObject(h)
	if err != nil {
		return Header{}, err
	}
	delete(m, "hash")
	maps.DeleteFunc(m, func(_ string, v any) bool { return v == nil })
	return parseHeader(m)
}

func (h Header) BlockHash(stateRoot common.Hash) common.Hash {
	var list [][]byte
	for _, r := range headerRules {
		v, ok := h.fields[r.name]
		if !ok {
			continue
		}
		if r.name == "stateRoot" && h.stateRoot() == (common.Hash{}) {
			v = stateRoot[:]
		}
		list = append(list, v)
	}
	enc, _ := rlp.EncodeToBytes(list)
	return crypto.Keccak256Hash(enc)
}

func (h Header) MarshalJSON() ([]byte, error) {
	var members []string
	for _, r := range headerRules {
		v, ok := h.fields[r.name]
		if !ok {
			continue
		}
		s := hexutil.Encode(v)
		if r.kind == ruleQuantity {
			s = hexutil.EncodeBig(new(big.Int).SetBytes(v))
		}
		members = append(members, fmt.Sprintf("%q:%q", r.name, s))
	}
	if h.Hash != nil {
		members = append(members, fmt.Sprintf("%q:%q", hashRule.name, h.Hash.Hex()))
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(m)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func (h Header) stateRoot() common.Hash {
	return common.BytesToHash(h.fields["stateRoot"])
}

func parseHeader(v any) (Header, error) {
	obj, err := object("header", v, append(slices.Clip(headerRules), hashRule))
	if err != nil {
		return Header{}, err
	}
	h := Header{fields: map[string][]byte{}}
	for _, r := range headerRules {
		v, ok := obj[r.name]
		if !ok {
			continue
		}
		b, err := r.decode(v)
		if err != nil {
			return Header{}, fmt.Errorf("header.%s: %w", r.name, err)
		}
		h.fields[r.name] = b
	}
	_, list := h.fields["blockAccessListHash"]
	if _, slot := h.fields["slotNumber"]; slot != list {
		return Header{}, errors.New("header: blockAccessListHash and slotNumber are present only together")
	}
	if v, ok := obj[hashRule.name]; ok {
		b, err := hashRule.decode(v)
		if err != nil {
			return Header{}, fmt.Errorf("header.hash: %w", err)
		}
		if h.stateRoot() == (common.Hash{}) {
			return Header{}, errors.New("header.hash: present while stateRoot is zero")
		}
		hash := common.BytesToHash(b)
		h.Hash = &hash
	}
	return h, nil
}
