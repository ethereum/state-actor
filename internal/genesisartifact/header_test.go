package genesisartifact_test

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/ethereum/state-actor/genesis"
	ga "github.com/ethereum/state-actor/internal/genesisartifact"
	"github.com/ethereum/state-actor/internal/genesisheader"
)

func synthetic(t *testing.T, fork string) *genesis.Genesis {
	t.Helper()
	g, err := genesis.BuildSynthetic(fork, big.NewInt(1337), 60_000_000, 1_700_000_000, []byte{0xde, 0xad, 0xbe, 0xef})
	require.NoError(t, err)
	return g
}

func built(t *testing.T, fork string, root common.Hash) *types.Header {
	t.Helper()
	return genesisheader.Build(synthetic(t, fork), 0, common.Hash{}, root)
}

func TestBlockHash(t *testing.T) {
	root := common.HexToHash("0x3984d1a30151e9613ac82d7148fcdf0c1d2a52de443333ef12fe93acebdd0b37")
	pinned := map[string]common.Hash{
		"prague":    common.HexToHash("0xcb47a1d8b28059a38b6a6d1bc93fa9e53e3f3534571339fe6c63205a1d97cf7f"),
		"osaka":     common.HexToHash("0xcb47a1d8b28059a38b6a6d1bc93fa9e53e3f3534571339fe6c63205a1d97cf7f"),
		"amsterdam": common.HexToHash("0xf2ca3be956811381db0b48028135ddde3053f592125d041acd67d19f832b9645"),
	}
	for fork, want := range pinned {
		t.Run(fork, func(t *testing.T) {
			h, err := ga.HeaderFrom(built(t, fork, types.EmptyRootHash))
			require.NoError(t, err)
			require.Equal(t, want, h.BlockHash(common.Hash{}))
			require.Equal(t, want, h.BlockHash(root), "a claimed state root wins over the argument")

			claimed, err := ga.HeaderFrom(built(t, fork, root))
			require.NoError(t, err)
			require.Equal(t, built(t, fork, root).Hash(), claimed.BlockHash(common.Hash{}))

			unclaimed, err := ga.HeaderFrom(built(t, fork, common.Hash{}))
			require.NoError(t, err)
			require.Equal(t, built(t, fork, root).Hash(), unclaimed.BlockHash(root))
		})
	}
}

func TestBlockHashFreeMembers(t *testing.T) {
	max256 := new(uint256.Int).SetAllOne().ToBig()
	excess, slot := uint64(1<<64-1), uint64(7)
	for name, edit := range map[string]func(h *types.Header){
		"zero base fee": func(h *types.Header) { h.BaseFee = new(big.Int) },
		"largest values": func(h *types.Header) {
			h.BaseFee, h.GasLimit, h.Time = max256, 1<<63-1, 1<<64-1
			h.ExcessBlobGas, h.SlotNumber = &excess, &excess
			h.Extra = make([]byte, 32)
		},
		"small values": func(h *types.Header) {
			h.Coinbase, h.MixDigest = common.Address{19: 1}, common.Hash{31: 2}
			h.GasLimit, h.Time, h.Extra, h.SlotNumber = 5000, 0, nil, &slot
		},
	} {
		t.Run(name, func(t *testing.T) {
			src := built(t, "amsterdam", types.EmptyRootHash)
			edit(src)
			h, err := ga.HeaderFrom(src)
			require.NoError(t, err)
			require.Equal(t, src.Hash(), h.BlockHash(common.Hash{}))
		})
	}
}

func TestHeaderFromRefusals(t *testing.T) {
	bad, one := common.Hash{31: 1}, uint64(1)
	tests := []struct {
		name string
		edit func(h *types.Header)
		want string
	}{
		{"parent", func(h *types.Header) { h.ParentHash = bad }, "header.parentHash: "},
		{"number", func(h *types.Header) { h.Number = big.NewInt(1) }, "header.number: 1 is not the fixed value 0"},
		{"no difficulty", func(h *types.Header) { h.Difficulty = nil }, "header.difficulty: missing"},
		{"gas limit low", func(h *types.Header) { h.GasLimit = 4999 }, "header.gasLimit: 4999 is below 5000"},
		{"gas limit high", func(h *types.Header) { h.GasLimit = 1 << 63 }, "header.gasLimit: 9223372036854775808 does not fit 63 bits"},
		{"long extra data", func(h *types.Header) { h.Extra = make([]byte, 33) }, "is above 32 bytes"},
		{"no base fee", func(h *types.Header) { h.BaseFee = nil }, "header.baseFeePerGas: missing"},
		{"negative base fee", func(h *types.Header) { h.BaseFee = big.NewInt(-1) }, "header.baseFeePerGas: "},
		{"wide base fee", func(h *types.Header) { h.BaseFee = new(big.Int).Lsh(big.NewInt(1), 256) }, "header.baseFeePerGas: "},
		{"slot number alone", func(h *types.Header) { h.SlotNumber = &one }, "present only together"},
		{"access list alone", func(h *types.Header) { h.BlockAccessListHash = &types.EmptyBlockAccessListHash }, "present only together"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := built(t, "osaka", types.EmptyRootHash)
			tt.edit(src)
			_, err := ga.HeaderFrom(src)
			require.ErrorContains(t, err, tt.want)
		})
	}
}
