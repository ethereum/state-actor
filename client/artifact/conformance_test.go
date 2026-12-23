package artifact_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"

	"github.com/ethereum/state-actor/generator"
	"github.com/ethereum/state-actor/internal/e2e_testing"
	"github.com/ethereum/state-actor/internal/syscontracts"
)

func TestProducerMatchesFixture(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "genesisartifact", "testdata", "conformance", "producer.json"))
	require.NoError(t, err)
	var cases []struct {
		Name         string
		Header       map[string]any
		HeaderRLP    hexutil.Bytes
		StateRoot    common.Hash
		BlockHash    common.Hash
		ConfigDigest common.Hash
	}
	require.NoError(t, json.Unmarshal(raw, &cases))
	configs := map[string]func(string) generator.Config{
		"golden":       e2e_testing.GoldenStateRootCfg,
		"golden-giant": e2e_testing.GoldenGiantRootCfg,
	}
	require.Len(t, cases, len(configs))
	for _, want := range cases {
		t.Run(want.Name, func(t *testing.T) {
			require.Contains(t, configs, want.Name)
			cfg := configs[want.Name](target(t))
			syscontracts.AddCanonicalSystemContracts(&cfg)
			stats := run(t, cfg)

			m := decoded(t, cfg.DBPath)
			require.Equal(t, want.Header, m["header"])
			require.Equal(t, want.ConfigDigest.Hex(), m["configDigest"])
			require.Equal(t, want.StateRoot, stats.StateRoot)
			require.Equal(t, want.StateRoot.Hex(), want.Header["stateRoot"])
			require.Equal(t, want.BlockHash.Hex(), want.Header["hash"])
			require.Equal(t, want.BlockHash, crypto.Keccak256Hash(want.HeaderRLP))
		})
	}
}
