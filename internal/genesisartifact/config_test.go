package genesisartifact_test

import (
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/params"
	"github.com/stretchr/testify/require"

	"github.com/ethereum/state-actor/genesis"
	ga "github.com/ethereum/state-actor/internal/genesisartifact"
)

const (
	deposit       = "0x00000000219ab540356cbb839cbe05303d7705fa"
	pragueVector  = `{"berlinBlock":0,"blobSchedule":{"cancun":{"baseFeeUpdateFraction":3338477,"max":6,"target":3},"prague":{"baseFeeUpdateFraction":5007716,"max":9,"target":6}},"byzantiumBlock":0,"cancunTime":0,"chainId":1337,"constantinopleBlock":0,"depositContractAddress":"0x00000000219ab540356cbb839cbe05303d7705fa","eip150Block":0,"eip155Block":0,"eip158Block":0,"homesteadBlock":0,"istanbulBlock":0,"londonBlock":0,"petersburgBlock":0,"pragueTime":0,"shanghaiTime":0,"terminalTotalDifficulty":0}`
	pragueDigest  = "0xc9f920d3411bef6aad44cb9c0fd319322a6b0a604f13e149ec734ba08c83ab5d"
	minimalDigest = "0xd8e91311706520fa11c8b9d42e2f0c88bcf6cdfccc2e740cba9c8f46a4453069"
)

func object(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var m map[string]any
	require.NoError(t, dec.Decode(&m))
	return m
}

func chain(t *testing.T, fork string) *params.ChainConfig {
	t.Helper()
	c, err := genesis.BuildChainConfigForFork(fork, big.NewInt(1337))
	require.NoError(t, err)
	blobs := *c.BlobScheduleConfig
	c.BlobScheduleConfig = &blobs
	return c
}

func TestDigestVectors(t *testing.T) {
	minimal := ga.Config(object(t, []byte(` { "terminalTotalDifficulty" : 0, "chainId" : 1337 } `)))
	require.Equal(t, common.HexToHash(minimalDigest), minimal.Digest())

	parsed := ga.Config(object(t, []byte(pragueVector)))
	require.Equal(t, common.HexToHash(pragueDigest), parsed.Digest())

	built, err := ga.ConfigFromChain(chain(t, "prague"), common.HexToAddress(deposit))
	require.NoError(t, err)
	require.Equal(t, parsed, built)
	require.Equal(t, common.HexToHash(pragueDigest), built.Digest())
}

func TestConfigFromChain(t *testing.T) {
	address := common.HexToAddress(deposit)
	for _, fork := range []string{"prague", "osaka", "amsterdam"} {
		t.Run(fork, func(t *testing.T) {
			c := chain(t, fork)
			got, err := ga.ConfigFromChain(c, address)
			require.NoError(t, err)
			require.Equal(t, deposit, got["depositContractAddress"])
			for _, dropped := range []string{"arrowGlacierBlock", "grayGlacierBlock", "mergeNetsplitBlock"} {
				require.NotContains(t, got, dropped)
			}
		})
	}

	c := chain(t, "prague")
	c.DepositContractAddress = address
	c.ArrowGlacierBlock, c.GrayGlacierBlock, c.MergeNetsplitBlock = nil, nil, nil
	got, err := ga.ConfigFromChain(c, address)
	require.NoError(t, err)
	require.Equal(t, common.HexToHash(pragueDigest), got.Digest())

	bpo := chain(t, "osaka")
	bpo.BPO1Time = new(uint64)
	bpo.BlobScheduleConfig.BPO1 = params.DefaultBPO1BlobConfig
	got, err = ga.ConfigFromChain(bpo, address)
	require.NoError(t, err)
	require.Contains(t, got["blobSchedule"], "bpo1")
}

func TestConfigFromChainRefusals(t *testing.T) {
	zero, one := new(uint64), big.NewInt(1)
	tests := []struct {
		name string
		edit func(c *params.ChainConfig)
		want string
	}{
		{"muir glacier", func(c *params.ChainConfig) { c.MuirGlacierBlock = new(big.Int) }, "config.muirGlacierBlock: unknown member with value 0"},
		{"dao block", func(c *params.ChainConfig) { c.DAOForkBlock = new(big.Int) }, "config.daoForkBlock: unknown member"},
		{"dao support", func(c *params.ChainConfig) { c.DAOForkSupport = true }, "config.daoForkSupport: unknown member with value true"},
		{"ubt at genesis", func(c *params.ChainConfig) { c.EnableUBTAtGenesis = true }, "config.enableUBTAtGenesis: unknown member"},
		{"ubt time", func(c *params.ChainConfig) { c.UBTTime = zero }, "config.ubtTime: unknown member"},
		{"bogota", func(c *params.ChainConfig) { c.BogotaTime = zero }, "config.bogotaTime: unknown member"},
		{"ethash", func(c *params.ChainConfig) { c.Ethash = new(params.EthashConfig) }, "config.ethash: unknown member"},
		{"clique", func(c *params.ChainConfig) { c.Clique = new(params.CliqueConfig) }, "config.clique: unknown member"},
		{"arrow glacier at 1", func(c *params.ChainConfig) { c.ArrowGlacierBlock = one }, "config.arrowGlacierBlock: unknown member with value 1"},
		{"gray glacier at 1", func(c *params.ChainConfig) { c.GrayGlacierBlock = one }, "config.grayGlacierBlock: unknown member with value 1"},
		{"netsplit at 1", func(c *params.ChainConfig) { c.MergeNetsplitBlock = one }, "config.mergeNetsplitBlock: unknown member with value 1"},
		{"other deposit contract", func(c *params.ChainConfig) { c.DepositContractAddress = common.Address{19: 1} },
			`config.depositContractAddress: "0x0000000000000000000000000000000000000001" is neither zero nor ` + deposit},
		{"no chain id", func(c *params.ChainConfig) { c.ChainID = nil }, "config.chainId: null is not a non-negative integer"},
		{"chain id 0", func(c *params.ChainConfig) { c.ChainID = new(big.Int) }, "config.chainId: 0 is below 1"},
		{"negative chain id", func(c *params.ChainConfig) { c.ChainID = big.NewInt(-1) }, "config.chainId: -1 is not a non-negative integer"},
		{"london at 1", func(c *params.ChainConfig) { c.LondonBlock = one }, "config.londonBlock: 1 is not the fixed value 0"},
		{"no london", func(c *params.ChainConfig) { c.LondonBlock = nil }, "config.londonBlock: missing"},
		{"no difficulty", func(c *params.ChainConfig) { c.TerminalTotalDifficulty = nil }, "config.terminalTotalDifficulty: missing"},
		{"no prague", func(c *params.ChainConfig) { c.PragueTime = nil }, "config.pragueTime: missing"},
		{"no schedule", func(c *params.ChainConfig) { c.BlobScheduleConfig = nil }, "config.blobSchedule: missing"},
		{"no prague entry", func(c *params.ChainConfig) { c.BlobScheduleConfig.Prague = nil }, "config.blobSchedule.prague: missing"},
		{"bpo entry without time", func(c *params.ChainConfig) { c.BlobScheduleConfig.BPO1 = params.DefaultBPO1BlobConfig },
			"config.blobSchedule.bpo1: unknown member"},
		{"bpo time without entry", func(c *params.ChainConfig) { c.BPO1Time = zero }, "config.blobSchedule.bpo1: missing"},
		{"negative target", func(c *params.ChainConfig) {
			c.BlobScheduleConfig.Prague = &params.BlobConfig{Target: -1, Max: 9, UpdateFraction: 1}
		}, "config.blobSchedule.prague.target: -1 is not a non-negative integer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := chain(t, "osaka")
			tt.edit(c)
			got, err := ga.ConfigFromChain(c, common.HexToAddress(deposit))
			require.ErrorContains(t, err, tt.want)
			require.Nil(t, got)
		})
	}
}
