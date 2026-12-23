package artifact

import (
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"

	"github.com/ethereum/state-actor/internal/genesisartifact"
)

const (
	inline byte = iota
	fromPreAlloc
	fromGiant
)

const slotBytes = 3 * common.HashLength

type slot struct{ hash, key, value common.Hash }

type record struct {
	address common.Address
	nonce   uint64
	balance uint256.Int
	code    genesisartifact.CodeRef
	root    common.Hash
	source  byte
	index   uint64
	slots   []slot
}

func sortSlots(slots []slot) ([]slot, error) {
	for i := range slots {
		slots[i].hash = crypto.Keccak256Hash(slots[i].key[:])
	}
	slices.SortFunc(slots, func(a, b slot) int { return a.hash.Cmp(b.hash) })
	for i := 1; i < len(slots); i++ {
		if slots[i].hash == slots[i-1].hash {
			return nil, fmt.Errorf("storage key %s repeats", slots[i].key)
		}
	}
	return slices.DeleteFunc(slots, func(s slot) bool { return s.value == common.Hash{} }), nil
}

func (r *record) encode() []byte {
	b := append([]byte(nil), r.address[:]...)
	b = binary.AppendUvarint(b, r.nonce)
	balance := r.balance.Bytes()
	b = append(append(b, byte(len(balance))), balance...)
	b = append(b, r.code.Kind)
	switch r.code.Kind {
	case genesisartifact.KindHash:
		b = binary.AppendUvarint(append(b, r.code.Hash[:]...), uint64(r.code.Size))
	case genesisartifact.KindDelegation:
		b = append(b, r.code.Target[:]...)
	}
	if r.root == (common.Hash{}) {
		b = append(b, 0)
	} else {
		b = append(append(b, 1), r.root[:]...)
	}
	b = append(b, r.source)
	if r.source != inline {
		return binary.AppendUvarint(b, r.index)
	}
	b = slices.Grow(b, slotBytes*len(r.slots))
	for _, s := range r.slots {
		b = append(append(append(b, s.hash[:]...), s.key[:]...), s.value[:]...)
	}
	return b
}

func decodeRecord(b []byte) (r record) {
	take := func(n int) []byte {
		v := b[:n]
		b = b[n:]
		return v
	}
	uvarint := func() uint64 {
		v, n := binary.Uvarint(b)
		b = b[n:]
		return v
	}
	r.address = common.Address(take(common.AddressLength))
	r.nonce = uvarint()
	r.balance.SetBytes(take(int(take(1)[0])))
	r.code.Kind = take(1)[0]
	switch r.code.Kind {
	case genesisartifact.KindHash:
		r.code.Hash = common.Hash(take(common.HashLength))
		r.code.Size = uint32(uvarint())
	case genesisartifact.KindDelegation:
		r.code.Target = common.Address(take(common.AddressLength))
	}
	if take(1)[0] == 1 {
		r.root = common.Hash(take(common.HashLength))
	}
	r.source = take(1)[0]
	if r.source != inline {
		r.index = uvarint()
		return r
	}
	r.slots = make([]slot, len(b)/slotBytes)
	for i := range r.slots {
		r.slots[i] = slot{common.Hash(take(common.HashLength)), common.Hash(take(common.HashLength)), common.Hash(take(common.HashLength))}
	}
	return r
}
