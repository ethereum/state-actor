package main

import (
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"

	"github.com/ethereum/state-actor/internal/e2e_testing"
	"github.com/ethereum/state-actor/internal/entitygen"
)

type anchor struct {
	Name          string       `json:"name"`
	Artifact      string       `json:"artifact"`
	BlockHash     *common.Hash `json:"blockHash"`
	ConfigDigest  *common.Hash `json:"configDigest"`
	RequireAnchor bool         `json:"requireAnchor"`
	Valid         bool         `json:"valid"`
	Anchored      bool         `json:"anchored"`
	Imported      bool         `json:"imported"`
}

func anchors(b built) []anchor {
	e := b.expected()
	block, digest, other := e.BlockHash, e.ConfigDigest, common.Hash{1}
	var out []anchor
	for _, row := range []struct {
		name          string
		block, digest *common.Hash
	}{
		{"no-value", nil, nil},
		{"block-hash", &block, nil},
		{"config-digest", nil, &digest},
		{"both", &block, &digest},
		{"other-block-hash", &other, nil},
		{"other-config-digest", nil, &other},
		{"block-hash-and-other-config-digest", &block, &other},
		{"other-block-hash-and-config-digest", &other, &digest},
		{"both-other", &other, &other},
	} {
		valid := row.block != &other && row.digest != &other
		anchored := valid && row.block != nil && row.digest != nil
		for _, required := range []bool{false, true} {
			name := row.name
			if required {
				name += "-required"
			}
			out = append(out, anchor{
				Name: name, Artifact: b.name, BlockHash: row.block, ConfigDigest: row.digest, RequireAnchor: required,
				Valid: valid, Anchored: anchored, Imported: valid && (anchored || !required),
			})
		}
	}
	return out
}

type producer struct {
	Name         string         `json:"name"`
	Header       map[string]any `json:"header"`
	HeaderRLP    hexutil.Bytes  `json:"headerRlp"`
	StateRoot    common.Hash    `json:"stateRoot"`
	BlockHash    common.Hash    `json:"blockHash"`
	ConfigDigest common.Hash    `json:"configDigest"`
}

func members(h *types.Header) map[string]any {
	m := object(must(h.MarshalJSON()))
	for name, v := range m {
		if v == nil {
			delete(m, name)
		}
	}
	return m
}

func producers() []producer {
	var out []producer
	for _, golden := range []struct {
		name string
		root common.Hash
	}{
		{"golden", entitygen.CanonicalOsakaMPTRoot},
		{"golden-giant", e2e_testing.GoldenGiantRoot},
	} {
		h := defaultHeader()
		h.Root = golden.root
		if h.Hash() == (common.Hash{}) {
			panic(fmt.Sprintf("%s: no header hash", golden.name))
		}
		out = append(out, producer{
			Name:         golden.name,
			Header:       members(h),
			HeaderRLP:    must(rlp.EncodeToBytes(h)),
			StateRoot:    golden.root,
			BlockHash:    h.Hash(),
			ConfigDigest: crypto.Keccak256Hash(canonical(pragueConfig())),
		})
	}
	return out
}
