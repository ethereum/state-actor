package artifact_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"iter"
	"math/big"
	mrand "math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/ethereum/state-actor/client/artifact"
	"github.com/ethereum/state-actor/client/geth"
	"github.com/ethereum/state-actor/generator"
	"github.com/ethereum/state-actor/genesis"
	"github.com/ethereum/state-actor/internal/autofill"
	"github.com/ethereum/state-actor/internal/e2e_testing"
	"github.com/ethereum/state-actor/internal/entitygen"
	ga "github.com/ethereum/state-actor/internal/genesisartifact"
	"github.com/ethereum/state-actor/internal/genesisheader"
	"github.com/ethereum/state-actor/internal/templates"
)

func populate(ctx context.Context, cfg generator.Config) (*generator.Stats, error) {
	return artifact.Populate(ctx, cfg, artifact.Options{Version: "test", Args: []string{"--db=" + cfg.DBPath}})
}

func target(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "artifact")
}

func run(t *testing.T, cfg generator.Config) *generator.Stats {
	t.Helper()
	stats, err := populate(context.Background(), cfg)
	require.NoError(t, err)
	onlyArtifact(t, cfg.DBPath)
	return stats
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names
}

func onlyArtifact(t *testing.T, dir string) {
	t.Helper()
	require.ElementsMatch(t, append(ga.DataNames(), ga.ManifestName), entries(t, dir))
}

func configDigest(fork string) common.Hash {
	var amsterdam, osaka string
	if fork == "amsterdam" {
		amsterdam = `"amsterdamTime":0,`
	}
	if fork != "prague" {
		osaka = `"osakaTime":0,`
	}
	return crypto.Keccak256Hash([]byte(`{` + amsterdam + `"berlinBlock":0,"blobSchedule":{"cancun":{"baseFeeUpdateFraction":3338477,"max":6,"target":3},"prague":{"baseFeeUpdateFraction":5007716,"max":9,"target":6}},"byzantiumBlock":0,"cancunTime":0,"chainId":1337,"constantinopleBlock":0,"depositContractAddress":"0x00000000219ab540356cbb839cbe05303d7705fa","eip150Block":0,"eip155Block":0,"eip158Block":0,"homesteadBlock":0,"istanbulBlock":0,"londonBlock":0,` + osaka + `"petersburgBlock":0,"pragueTime":0,"shanghaiTime":0,"terminalTotalDifficulty":0}`))
}

func verified(t *testing.T, cfg generator.Config, fork string, root common.Hash) *ga.Report {
	t.Helper()
	block := genesisheader.Build(genesis.OrDefault(cfg.Genesis), 0, common.Hash{}, root).Hash()
	digest := configDigest(fork)
	r, err := ga.Verify(context.Background(), cfg.DBPath, ga.VerifyOptions{BlockHash: &block, ConfigDigest: &digest, RequireAnchor: true})
	require.NoError(t, err)
	require.True(t, r.Anchored)
	require.False(t, r.Refused)
	require.Equal(t, root, r.StateRoot)
	return r
}

func golden(t *testing.T, cfg generator.Config, assert func(*testing.T, string, generator.Config, func(context.Context, generator.Config) (*generator.Stats, error)), root common.Hash) {
	t.Helper()
	var used generator.Config
	var stats *generator.Stats
	assert(t, "artifact", cfg, func(ctx context.Context, c generator.Config) (*generator.Stats, error) {
		used = c
		var err error
		stats, err = populate(ctx, c)
		return stats, err
	})
	onlyArtifact(t, used.DBPath)
	r := verified(t, used, "prague", root)
	require.Equal(t, uint64(stats.AccountsCreated+stats.ContractsCreated), r.Accounts)
	require.Equal(t, uint64(stats.StorageSlotsCreated), r.Slots)
}

func TestGoldenStateRoot(t *testing.T) {
	golden(t, e2e_testing.GoldenStateRootCfg(target(t)), e2e_testing.AssertGoldenStateRoot, entitygen.CanonicalOsakaMPTRoot)
}

func TestGoldenGiantRoot(t *testing.T) {
	golden(t, e2e_testing.GoldenGiantRootCfg(target(t)), e2e_testing.AssertGoldenGiantRoot, e2e_testing.GoldenGiantRoot)
}

type want struct {
	nonce   uint64
	balance *uint256.Int
	code    []byte
	storage map[common.Hash]common.Hash
}

func oracle(t *testing.T, leaves map[common.Hash][]byte) common.Hash {
	t.Helper()
	tr := trie.NewEmpty(triedb.NewDatabase(rawdb.NewMemoryDatabase(), nil))
	for key, value := range leaves {
		tr.MustUpdate(key[:], value)
	}
	return tr.Hash()
}

func leaf(t *testing.T, v any) []byte {
	t.Helper()
	b, err := rlp.EncodeToBytes(v)
	require.NoError(t, err)
	return b
}

func storageRoot(t *testing.T, storage map[common.Hash]common.Hash) common.Hash {
	t.Helper()
	leaves := map[common.Hash][]byte{}
	for k, v := range storage {
		if v != (common.Hash{}) {
			leaves[crypto.Keccak256Hash(k[:])] = leaf(t, common.TrimLeftZeroes(v[:]))
		}
	}
	return oracle(t, leaves)
}

func stateRoot(t *testing.T, accounts map[common.Address]want) common.Hash {
	t.Helper()
	leaves := map[common.Hash][]byte{}
	for addr, a := range accounts {
		balance := a.balance
		if balance == nil {
			balance = new(uint256.Int)
		}
		leaves[crypto.Keccak256Hash(addr[:])] = leaf(t, &types.StateAccount{
			Nonce: a.nonce, Balance: balance, Root: storageRoot(t, a.storage), CodeHash: crypto.Keccak256(a.code)})
	}
	return oracle(t, leaves)
}

func pairs(list ...[2]common.Hash) iter.Seq2[common.Hash, common.Hash] {
	return func(yield func(common.Hash, common.Hash) bool) {
		for _, p := range list {
			if !yield(p[0], p[1]) {
				return
			}
		}
	}
}

func word(n int) common.Hash { return common.BigToHash(big.NewInt(int64(n))) }

func numbered(n int) map[common.Hash]common.Hash {
	m := map[common.Hash]common.Hash{}
	for i := range n {
		m[word(i)] = word(i % 7)
	}
	return m
}

func sequence(m map[common.Hash]common.Hash) iter.Seq2[common.Hash, common.Hash] {
	return func(yield func(common.Hash, common.Hash) bool) {
		for k, v := range m {
			if !yield(k, v) {
				return
			}
		}
	}
}

func address(n byte) common.Address { return common.Address{19: n} }

func account(nonce uint64, balance *uint256.Int) *types.StateAccount {
	return &types.StateAccount{Nonce: nonce, Balance: balance}
}

func specConfig(t *testing.T, fork string) (generator.Config, map[common.Address]want) {
	t.Helper()
	g, err := genesis.BuildSynthetic(fork, big.NewInt(1337), 60_000_000, 1_700_000_000, nil)
	require.NoError(t, err)
	shared, lazy, genesisLazy := []byte{0x60, 0x01}, bytes.Repeat([]byte{0x5b}, 500), bytes.Repeat([]byte{0x5b}, 700)
	delegation := types.AddressToDelegation(address(9))
	streamed, mapped := numbered(3000), numbered(20)
	lazyStorage := map[common.Hash]common.Hash{word(1): word(2)}
	max256 := new(uint256.Int).SetAllOne()

	pe := func(n byte, code []byte, lazyCode *templates.LazyCode, storage iter.Seq2[common.Hash, common.Hash]) templates.PreAllocEntity {
		acc := account(uint64(n), uint256.NewInt(uint64(n)))
		full := code
		if lazyCode != nil {
			full = lazyCode.Make()
		}
		acc.Root, acc.CodeHash = types.EmptyRootHash, crypto.Keccak256(full)
		return templates.PreAllocEntity{Address: address(n), Account: acc, Code: code, LazyCode: lazyCode, Storage: storage}
	}
	cfg := generator.Config{
		DBPath:  target(t),
		Genesis: g,
		PreAlloc: []templates.PreAllocEntity{
			pe(1, shared, nil, sequence(streamed)),
			pe(2, nil, &templates.LazyCode{Size: len(lazy), Make: func() []byte { return bytes.Clone(lazy) }}, sequence(lazyStorage)),
			pe(3, delegation, nil, nil),
			pe(4, shared, nil, pairs([2]common.Hash{word(1), {}}, [2]common.Hash{word(2), {}})),
		},
		GenesisAccounts: map[common.Address]*types.StateAccount{
			address(5): account(1, max256),
			address(6): account(1<<64-1, nil),
			address(7): {Nonce: 1, Balance: uint256.NewInt(0), Root: storageRoot(t, mapped)},
			address(8): account(1, uint256.NewInt(1)),
		},
		GenesisStorage: map[common.Address]map[common.Hash]common.Hash{
			address(5): mapped,
			address(7): mapped,
		},
		GenesisCode:     map[common.Address][]byte{address(5): shared},
		GenesisLazyCode: map[common.Address]*templates.LazyCode{address(8): {Size: len(genesisLazy), Make: func() []byte { return bytes.Clone(genesisLazy) }}},
	}
	return cfg, map[common.Address]want{
		address(1): {1, uint256.NewInt(1), shared, streamed},
		address(2): {2, uint256.NewInt(2), lazy, lazyStorage},
		address(3): {3, uint256.NewInt(3), delegation, nil},
		address(4): {4, uint256.NewInt(4), shared, nil},
		address(5): {1, max256, shared, mapped},
		address(6): {1<<64 - 1, nil, nil, nil},
		address(7): {1, nil, nil, mapped},
		address(8): {1, uint256.NewInt(1), genesisLazy, nil},
	}
}

func nonZero(accounts map[common.Address]want) (slots int, slotBytes uint64) {
	for _, a := range accounts {
		for _, v := range a.storage {
			if v != (common.Hash{}) {
				slots++
				slotBytes += 33 + uint64(len(common.TrimLeftZeroes(v[:])))
			}
		}
	}
	return slots, slotBytes
}

func TestPopulateSpec(t *testing.T) {
	for _, fork := range []string{"prague", "osaka", "amsterdam"} {
		t.Run(fork, func(t *testing.T) {
			cfg, accounts := specConfig(t, fork)
			before := map[common.Address]types.StateAccount{}
			for addr, a := range cfg.GenesisAccounts {
				before[addr] = *a
			}
			stats := run(t, cfg)

			root := stateRoot(t, accounts)
			require.Equal(t, root, stats.StateRoot)
			r := verified(t, cfg, fork, root)
			slots, slotBytes := nonZero(accounts)
			require.Equal(t, uint64(len(accounts)), r.Accounts)
			require.Equal(t, uint64(slots), r.Slots)
			require.Equal(t, uint64(3), r.Codes)
			for addr, a := range before {
				require.Equal(t, a, *cfg.GenesisAccounts[addr], "Populate changed a caller's account")
			}

			var sizes, code uint64
			for _, name := range ga.DataNames() {
				info, err := os.Stat(filepath.Join(cfg.DBPath, name))
				require.NoError(t, err)
				sizes += uint64(info.Size()) - 32
				if name == "code.bin" {
					code = uint64(info.Size()) - 32
				}
			}
			require.Equal(t, slots, stats.StorageSlotsCreated)
			require.Equal(t, slotBytes, stats.StorageBytes)
			require.Equal(t, code, stats.CodeBytes)
			require.Equal(t, sizes, stats.TotalBytes)
			require.Equal(t, sizes-code-slotBytes, stats.AccountBytes)
			require.Equal(t, 1, stats.AccountsCreated)
			require.Equal(t, 7, stats.ContractsCreated)
		})
	}
}

func TestPopulateEveryStorageSource(t *testing.T) {
	cfg, accounts := specConfig(t, "osaka")
	cfg.AutoFill = e2e_testing.GoldenGiantRootCfg("").AutoFill
	cfg.Seed = 7
	stats := run(t, cfg)
	r := verified(t, cfg, "osaka", stats.StateRoot)
	plan := cfg.AutoFill
	require.Equal(t, uint64(len(accounts)+plan.NumEOAs+plan.NumContracts+plan.Giants), r.Accounts)
	require.Equal(t, uint64(stats.StorageSlotsCreated), r.Slots)
	require.Greater(t, r.Slots, plan.GiantSlots)
	require.Len(t, stats.SampleEOAs, 3)
	require.Len(t, stats.SampleContracts, 3)

	rng := mrand.New(mrand.NewSource(cfg.Seed))
	require.Equal(t, plan.DrawEOA(rng).Address, stats.SampleEOAs[0])
}

func decoded(t *testing.T, dir string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, ga.ManifestName))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

func TestPopulateIsDeterministic(t *testing.T) {
	var dirs []string
	for range 2 {
		cfg, _ := specConfig(t, "amsterdam")
		cfg.AutoFill = e2e_testing.GoldenGiantRootCfg("").AutoFill
		cfg.Seed = 99
		run(t, cfg)
		dirs = append(dirs, cfg.DBPath)
	}
	for _, name := range ga.DataNames() {
		first, err := os.ReadFile(filepath.Join(dirs[0], name))
		require.NoError(t, err)
		second, err := os.ReadFile(filepath.Join(dirs[1], name))
		require.NoError(t, err)
		require.True(t, bytes.Equal(first, second), "%s differs", name)
	}
	first, second := decoded(t, dirs[0]), decoded(t, dirs[1])
	require.NotEqual(t, first["generator"], second["generator"])
	require.Equal(t, map[string]any{"name": "state-actor", "version": "test", "seed": 99.0, "args": []any{"--db=" + dirs[0]}}, first["generator"])
	delete(first, "generator")
	delete(second, "generator")
	require.Equal(t, first, second)
}

func small(t *testing.T) generator.Config {
	t.Helper()
	return generator.Config{
		DBPath:          target(t),
		GenesisAccounts: map[common.Address]*types.StateAccount{address(1): account(1, uint256.NewInt(1))},
	}
}

func prealloc(n byte, a *types.StateAccount, code []byte, storage iter.Seq2[common.Hash, common.Hash]) templates.PreAllocEntity {
	return templates.PreAllocEntity{Address: address(n), Account: a, Code: code, Storage: storage}
}

func giantPlan(t *testing.T) *autofill.Plan {
	t.Helper()
	plan := e2e_testing.GoldenGiantRootCfg("").AutoFill
	plan.NumEOAs, plan.NumContracts = 0, 0
	return plan
}

func refused(t *testing.T, cfg generator.Config, want string) error {
	t.Helper()
	stats, err := populate(context.Background(), cfg)
	require.ErrorContains(t, err, want)
	require.Nil(t, stats)
	if list, readErr := os.ReadDir(cfg.DBPath); readErr == nil {
		for _, e := range list {
			require.False(t, e.IsDir(), "%s is left behind", e.Name())
			require.NotEqual(t, ga.ManifestName, e.Name())
		}
	}
	return err
}

func TestPopulateRefusals(t *testing.T) {
	name := func(n byte) string { return "account " + address(n).Hex() }
	k, one, two := word(5), word(1), word(2)
	code := []byte{0x60}
	twice := account(1, uint256.NewInt(1))
	set := func(a *types.StateAccount) func(cfg *generator.Config) {
		return func(cfg *generator.Config) { cfg.GenesisAccounts[address(2)] = a }
	}
	withCode := func(a *types.StateAccount, c []byte) func(cfg *generator.Config) {
		return func(cfg *generator.Config) {
			set(a)(cfg)
			cfg.GenesisCode = map[common.Address][]byte{address(2): c}
		}
	}
	stored := func(a *types.StateAccount, slots map[common.Hash]common.Hash) func(cfg *generator.Config) {
		return func(cfg *generator.Config) {
			set(a)(cfg)
			cfg.GenesisStorage = map[common.Address]map[common.Hash]common.Hash{address(2): slots}
		}
	}
	streamed := func(a *types.StateAccount, list ...[2]common.Hash) func(cfg *generator.Config) {
		return func(cfg *generator.Config) {
			cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, a, nil, pairs(list...))}
		}
	}
	atGiant := func(cfg *generator.Config) common.Address {
		cfg.AutoFill = giantPlan(t)
		return cfg.AutoFill.Giant(cfg.Seed, 0).Address
	}
	rooted := func(root common.Hash) *types.StateAccount {
		return &types.StateAccount{Nonce: 1, Root: root}
	}
	hashed := func(h []byte) *types.StateAccount { return &types.StateAccount{Nonce: 1, CodeHash: h} }
	giantAddress := func() common.Address { cfg := generator.Config{}; return atGiant(&cfg) }()

	tests := []struct {
		name string
		edit func(cfg *generator.Config)
		want string
	}{
		{"binary trie", func(cfg *generator.Config) { cfg.TrieMode = generator.TrieModeBinary }, `trie mode "binary"`},
		{"unknown trie", func(cfg *generator.Config) { cfg.TrieMode = "verkle" }, `trie mode "verkle"`},
		{"repeated PreAlloc", func(cfg *generator.Config) {
			cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, twice, nil, nil), prealloc(2, twice, nil, nil)}
		}, "PreAlloc[1]: address " + address(2).Hex() + " repeats"},
		{"PreAlloc over an account", func(cfg *generator.Config) {
			cfg.PreAlloc = []templates.PreAllocEntity{prealloc(1, twice, nil, nil)}
		}, "already present in GenesisAccounts"},
		{"no accounts", func(cfg *generator.Config) { cfg.GenesisAccounts = nil }, "no entities to emit"},
		{"nil account", set(nil), name(2) + ": GenesisAccounts holds nil"},
		{"nil PreAlloc account", func(cfg *generator.Config) {
			cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, nil, nil, nil)}
		}, name(2) + ": GenesisAccounts holds nil"},
		{"two storage sources", func(cfg *generator.Config) {
			cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, twice, nil, pairs())}
			cfg.GenesisStorage = map[common.Address]map[common.Hash]common.Hash{address(2): {k: one}}
		}, name(2) + ": storage in both GenesisStorage and PreAlloc"},
		{"genesis account and giant", func(cfg *generator.Config) {
			cfg.GenesisAccounts[atGiant(cfg)] = twice
		}, "account " + giantAddress.Hex() + " appears twice"},
		{"PreAlloc entity and giant", func(cfg *generator.Config) {
			cfg.PreAlloc = []templates.PreAllocEntity{{Address: atGiant(cfg), Account: twice}}
		}, "account " + giantAddress.Hex() + " appears twice"},
		{"repeated key", streamed(twice, [2]common.Hash{k, one}, [2]common.Hash{k, two}), name(2) + ": 1 of 2 storage entries repeat a key"},
		{"repeated key, zero first", streamed(twice, [2]common.Hash{k, {}}, [2]common.Hash{k, one}), name(2) + ": 1 of 2 storage entries repeat a key"},
		{"repeated key, zero last", streamed(twice, [2]common.Hash{k, one}, [2]common.Hash{k, {}}), name(2) + ": 1 of 2 storage entries repeat a key"},
		{"repeated key, both zero", streamed(twice, [2]common.Hash{k, {}}, [2]common.Hash{k, {}}), name(2) + ": 1 of 2 storage entries repeat a key"},
		{"empty", set(account(0, nil)), name(2) + ": empty account"},
		{"empty with a zero balance", set(account(0, new(uint256.Int))), name(2) + ": empty account"},
		{"empty with storage", stored(account(0, nil), map[common.Hash]common.Hash{k: one}), name(2) + ": empty account"},
		{"empty with streamed storage", streamed(account(0, nil), [2]common.Hash{k, one}), name(2) + ": empty account"},
		{"code above 2^24", withCode(account(1, nil), make([]byte, 1<<24+1)), name(2) + ": code of 16777217 bytes is above 16777216"},
		{"storage root", stored(rooted(common.Hash{1}), map[common.Hash]common.Hash{k: one}), name(2) + ": StorageRoot " + common.Hash{1}.Hex()},
		{"storage root without storage", set(rooted(common.Hash{1})), name(2) + ": StorageRoot " + common.Hash{1}.Hex()},
		{"code hash", withCode(hashed(crypto.Keccak256([]byte{1})), code), name(2) + ": CodeHash "},
		{"short code hash", withCode(hashed(crypto.Keccak256(code)[:31]), code), name(2) + ": CodeHash "},
		{"empty code hash with code", withCode(hashed(types.EmptyCodeHash[:]), code), name(2) + ": CodeHash "},
		{"code hash without code", set(hashed(crypto.Keccak256(code))), name(2) + ": CodeHash "},
		{"no directory", func(cfg *generator.Config) { cfg.DBPath = "" }, "no artifact directory"},
	}
	duringThePass := []string{
		"genesis account and giant", "PreAlloc entity and giant", "repeated key", "repeated key, zero first",
		"repeated key, zero last", "repeated key, both zero", "storage root", "storage root without storage",
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := small(t)
			tt.edit(&cfg)
			refused(t, cfg, tt.want)
			if !slices.Contains(duringThePass, tt.name) && cfg.DBPath != "" {
				require.NoFileExists(t, filepath.Join(cfg.DBPath, "code.bin"), "refused after the writing began")
			}
		})
	}

	accepted := map[string]func(cfg *generator.Config){
		"mpt by name": func(cfg *generator.Config) { cfg.TrieMode = generator.TrieModeMPT },
		"empty storage map beside a stream": func(cfg *generator.Config) {
			streamed(twice, [2]common.Hash{k, one})(cfg)
			cfg.GenesisStorage = map[common.Address]map[common.Hash]common.Hash{address(2): {}}
		},
		"claimed empty root with storage": stored(rooted(types.EmptyRootHash), map[common.Hash]common.Hash{k: one}),
		"claimed root":                    stored(rooted(storageRoot(t, map[common.Hash]common.Hash{k: one})), map[common.Hash]common.Hash{k: one}),
		"claimed empty code hash":         set(hashed(types.EmptyCodeHash[:])),
		"code of 2^24":                    withCode(account(1, nil), make([]byte, 1<<24)),
		"code alone":                      withCode(account(0, nil), code),
		"balance alone":                   set(account(0, uint256.NewInt(1))),
		"zero slots":                      stored(account(1, nil), map[common.Hash]common.Hash{k: {}, two: {}}),
		"zero slot beside a value":        stored(account(1, nil), map[common.Hash]common.Hash{k: {}, two: one}),
	}
	slots := map[string]uint64{"empty storage map beside a stream": 1, "claimed empty root with storage": 1, "claimed root": 1, "zero slot beside a value": 1}
	for label, edit := range accepted {
		t.Run(label, func(t *testing.T) {
			cfg := small(t)
			edit(&cfg)
			stats := run(t, cfg)
			r := verified(t, cfg, "prague", stats.StateRoot)
			require.Equal(t, uint64(len(cfg.GenesisAccounts)+len(cfg.PreAlloc)), r.Accounts)
			require.Equal(t, slots[label], r.Slots)
		})
	}
}

func TestPopulateRedrawsAGenesisAddress(t *testing.T) {
	const seed = 3
	funded := want{nonce: 1, balance: uint256.NewInt(1)}
	for name, edit := range map[string]func(p *autofill.Plan) func(*mrand.Rand) *entitygen.Account{
		"EOA": func(p *autofill.Plan) func(*mrand.Rand) *entitygen.Account {
			p.NumEOAs, p.NumContracts = 1, 0
			return p.DrawEOA
		},
		"contract": func(p *autofill.Plan) func(*mrand.Rand) *entitygen.Account {
			p.NumEOAs, p.NumContracts, p.DistinctBytecodes = 0, 1, 1000
			return p.DrawContract
		},
	} {
		t.Run(name, func(t *testing.T) {
			plan := e2e_testing.GoldenStateRootCfg("").AutoFill
			draw := edit(plan)
			rng := mrand.New(mrand.NewSource(seed))
			dropped, kept := draw(rng), draw(rng)
			if name == "contract" {
				require.False(t, bytes.Equal(dropped.Code, kept.Code))
			}
			cfg := generator.Config{
				DBPath:          target(t),
				Seed:            seed,
				AutoFill:        plan,
				GenesisAccounts: map[common.Address]*types.StateAccount{dropped.Address: account(funded.nonce, funded.balance)},
			}
			stats := run(t, cfg)

			storage := map[common.Hash]common.Hash{}
			for _, s := range kept.Storage {
				storage[s.Key] = s.Value
			}
			root := stateRoot(t, map[common.Address]want{
				dropped.Address: funded,
				kept.Address:    {kept.StateAccount.Nonce, kept.StateAccount.Balance, kept.Code, storage},
			})
			require.Equal(t, root, stats.StateRoot)
			require.Equal(t, uint64(2), verified(t, cfg, "prague", root).Accounts)
		})
	}
}

func TestPopulateKeepsExistingFiles(t *testing.T) {
	for _, name := range append(ga.DataNames(), ga.ManifestName) {
		t.Run(name, func(t *testing.T) {
			cfg := small(t)
			require.NoError(t, os.MkdirAll(cfg.DBPath, 0o755))
			path := filepath.Join(cfg.DBPath, name)
			require.NoError(t, os.WriteFile(path, []byte("mine"), 0o600))
			stats, err := populate(context.Background(), cfg)
			require.ErrorIs(t, err, fs.ErrExist)
			require.ErrorContains(t, err, path)
			require.Nil(t, stats)
			content, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "mine", string(content))
			require.Equal(t, []string{name}, entries(t, cfg.DBPath))
		})
	}
}

func TestPopulateFailsBeforeItWrites(t *testing.T) {
	for label, tt := range map[string]struct {
		edit func(cfg *generator.Config)
		args []string
		want string
	}{
		"argument":       {func(*generator.Config) {}, []string{"--db=\xff"}, "not valid UTF-8"},
		"later argument": {func(*generator.Config) {}, []string{"--seed=1", "\xed\xa0\x80"}, "not valid UTF-8"},
		"gas limit": {func(cfg *generator.Config) {
			cfg.Genesis = genesis.OrDefault(nil)
			cfg.Genesis.GasLimit = 100
		}, nil, "header.gasLimit: 100 is below 5000"},
		"chain config": {func(cfg *generator.Config) {
			cfg.Genesis = genesis.OrDefault(nil)
			cfg.Genesis.Config.MuirGlacierBlock = new(big.Int)
		}, nil, "config.muirGlacierBlock: unknown member"},
		"account": {func(cfg *generator.Config) { cfg.GenesisAccounts[address(2)] = nil }, nil, "GenesisAccounts holds nil"},
	} {
		t.Run(label, func(t *testing.T) {
			cfg := small(t)
			tt.edit(&cfg)
			_, err := artifact.Populate(context.Background(), cfg, artifact.Options{Args: tt.args})
			require.ErrorContains(t, err, tt.want)
			require.NoDirExists(t, cfg.DBPath)
		})
	}
	cfg := small(t)
	_, err := artifact.Populate(context.Background(), cfg, artifact.Options{Version: "\xff"})
	require.ErrorContains(t, err, "not valid UTF-8")
	require.NoDirExists(t, cfg.DBPath)
}

func TestPopulateLeavesNoManifestOnFailure(t *testing.T) {
	cfg := small(t)
	require.NoError(t, os.MkdirAll(cfg.DBPath, 0o755))
	cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, account(1, nil), nil, func(yield func(common.Hash, common.Hash) bool) {
		require.NoError(t, os.WriteFile(filepath.Join(cfg.DBPath, "state.f.bin"), nil, 0o600))
		yield(word(1), word(1))
	})}
	require.ErrorIs(t, refused(t, cfg, "state.f.bin"), fs.ErrExist)
}

type hook struct {
	context.Context
	err func() error
}

func (h hook) Err() error { return h.err() }

func canceled(t *testing.T, cfg generator.Config, after int, once string) {
	t.Helper()
	calls := 0
	ctx := hook{Context: context.Background(), err: func() error {
		if _, err := os.Stat(filepath.Join(cfg.DBPath, once)); once != "" && err != nil {
			return nil
		}
		if calls++; calls > after {
			return context.Canceled
		}
		return nil
	}}
	stats, err := populate(ctx, cfg)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, stats)
	require.NoFileExists(t, filepath.Join(cfg.DBPath, ga.ManifestName))
	for _, name := range entries(t, cfg.DBPath) {
		require.NotContains(t, name, "streamsort")
	}
}

func TestPopulateCanceled(t *testing.T) {
	accounts := func(cfg *generator.Config, n int) {
		for i := range n {
			cfg.GenesisAccounts[address(byte(i+2))] = account(1, nil)
		}
	}
	drawn := func(eoas, contracts int) generator.Config {
		cfg := e2e_testing.GoldenStateRootCfg(target(t))
		cfg.AutoFill.NumEOAs, cfg.AutoFill.NumContracts = eoas, contracts
		return cfg
	}
	for label, cfg := range map[string]generator.Config{
		"genesis accounts":  func() generator.Config { cfg := small(t); accounts(&cfg, 20); return cfg }(),
		"drawing EOAs":      drawn(20, 0),
		"drawing contracts": drawn(0, 20),
	} {
		t.Run(label, func(t *testing.T) {
			canceled(t, cfg, 5, "")
			require.NoFileExists(t, filepath.Join(cfg.DBPath, "code.bin"))
		})
	}

	t.Run("in the code file", func(t *testing.T) {
		cfg := small(t)
		cfg.GenesisCode = map[common.Address][]byte{address(1): {0x60}}
		ctx := hook{Context: context.Background(), err: func() error {
			if info, err := os.Stat(filepath.Join(cfg.DBPath, "code.bin")); err == nil && info.Size() == 0 {
				return context.Canceled
			}
			return nil
		}}
		_, err := populate(ctx, cfg)
		require.ErrorIs(t, err, context.Canceled)
		require.NoFileExists(t, filepath.Join(cfg.DBPath, ga.ManifestName))
	})
	t.Run("between accounts", func(t *testing.T) {
		cfg := small(t)
		accounts(&cfg, 20)
		canceled(t, cfg, 3, "code.bin")
	})
	t.Run("between slots", func(t *testing.T) {
		cfg := small(t)
		cfg.GenesisStorage = map[common.Address]map[common.Hash]common.Hash{address(1): numbered(5000)}
		canceled(t, cfg, 2, "code.bin")
	})
	t.Run("while a stream drains", func(t *testing.T) {
		cfg := small(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		yielded := 0
		cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, account(1, nil), nil, func(yield func(common.Hash, common.Hash) bool) {
			for i := range 5000 {
				if i == 100 {
					cancel()
				}
				yielded++
				if !yield(word(i), word(1)) {
					return
				}
			}
		})}
		_, err := populate(ctx, cfg)
		require.ErrorIs(t, err, context.Canceled)
		require.Less(t, yielded, 2000)
		for _, name := range entries(t, cfg.DBPath) {
			require.NotContains(t, name, "streamsort", "the store of a failed drain is left behind")
		}
	})
}

func TestConfigCanBeReused(t *testing.T) {
	code := []byte{0x60, 0x01}
	for name, codeHash := range map[string][]byte{"no CodeHash claim": nil, "right CodeHash claim": crypto.Keccak256(code)} {
		t.Run(name, func(t *testing.T) {
			cfg := small(t)
			acc := account(1, new(uint256.Int))
			acc.CodeHash = codeHash
			cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, acc, code, nil)}
			first := run(t, cfg)
			cfg.DBPath = target(t)
			second, err := populate(context.Background(), cfg)
			require.NoError(t, err, "the second run of one config is refused")
			require.Equal(t, first.StateRoot, second.StateRoot, "the second run of one config lost the PreAlloc code")
		})
	}
}

func TestSharedPointerKeepsCode(t *testing.T) {
	code := []byte{0x60, 0x01}
	cfg := small(t)
	acc := account(1, new(uint256.Int))
	cfg.GenesisAccounts[address(2)] = acc
	cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, acc, code, pairs([2]common.Hash{word(1), word(1)}))}
	if _, err := populate(context.Background(), cfg); err != nil {
		return
	}
	r, err := ga.Verify(context.Background(), cfg.DBPath, ga.VerifyOptions{})
	require.NoError(t, err)
	require.Equal(t, uint64(1), r.Slots)
	require.Equal(t, uint64(1), r.Codes, "Populate returned no error, kept the entity's storage and dropped its code")
}

func TestManifestIsNotOverwritten(t *testing.T) {
	cfg := small(t)
	path := filepath.Join(cfg.DBPath, ga.ManifestName)
	cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, account(1, nil), nil, func(yield func(common.Hash, common.Hash) bool) {
		require.NoError(t, os.WriteFile(path, []byte("mine"), 0o600))
		yield(word(1), word(1))
	})}
	_, runErr := populate(context.Background(), cfg)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "mine", string(got[:min(len(got), 28)]), "an existing manifest.json was replaced, Populate error: %v", runErr)
}

func TestStatsMatchGeth(t *testing.T) {
	config := func() generator.Config {
		return generator.Config{DBPath: target(t), PreAlloc: []templates.PreAllocEntity{
			prealloc(2, account(1, new(uint256.Int)), nil, pairs([2]common.Hash{word(1), word(1)})),
		}}
	}
	want, err := geth.Populate(context.Background(), config(), geth.Options{})
	require.NoError(t, err)
	got := run(t, config())
	require.Equal(t, want.StateRoot, got.StateRoot)
	require.Equal(t, [2]int{want.AccountsCreated, want.ContractsCreated}, [2]int{got.AccountsCreated, got.ContractsCreated},
		"{AccountsCreated, ContractsCreated} of an account with streamed storage and no code")
}

func TestValidatedConfigIsAccepted(t *testing.T) {
	code, lazy := []byte{0x60, 0x01}, []byte{0x60, 0x02}
	cfg := small(t)
	cfg.PreAlloc = []templates.PreAllocEntity{
		prealloc(2, account(1, new(uint256.Int)), code, nil),
		{Address: address(3), Account: account(1, new(uint256.Int)), LazyCode: &templates.LazyCode{Size: len(lazy), Make: func() []byte { return bytes.Clone(lazy) }}},
	}
	require.NoError(t, cfg.Validate())
	stats := run(t, cfg)
	require.Equal(t, uint64(2), verified(t, cfg, "prague", stats.StateRoot).Codes)
}

func TestForeignCodeAtAPreAllocAddressIsRefused(t *testing.T) {
	lazy := func() *templates.LazyCode {
		return &templates.LazyCode{Size: 1, Make: func() []byte { return []byte{0x60} }}
	}
	for name, edit := range map[string]func(cfg *generator.Config){
		"other code": func(cfg *generator.Config) {
			cfg.GenesisAccounts[address(2)] = cfg.PreAlloc[0].Account
			cfg.PreAlloc[0].Code = []byte{0x60}
			cfg.GenesisCode = map[common.Address][]byte{address(2): {0x61}}
		},
		"code where the entity has none": func(cfg *generator.Config) {
			cfg.GenesisCode = map[common.Address][]byte{address(2): {0x61}}
		},
		"lazy code of an entity that is skipped": func(cfg *generator.Config) {
			cfg.GenesisAccounts[address(2)] = cfg.PreAlloc[0].Account
			cfg.PreAlloc[0].LazyCode = lazy()
		},
		"other lazy code": func(cfg *generator.Config) {
			cfg.GenesisAccounts[address(2)] = cfg.PreAlloc[0].Account
			cfg.PreAlloc[0].LazyCode = lazy()
			cfg.GenesisLazyCode = map[common.Address]*templates.LazyCode{address(2): lazy()}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := small(t)
			cfg.PreAlloc = []templates.PreAllocEntity{prealloc(2, account(1, new(uint256.Int)), nil, nil)}
			edit(&cfg)
			refused(t, cfg, "account "+address(2).Hex()+": the config does not hold the code of PreAlloc[0]")
			require.NoDirExists(t, cfg.DBPath)
		})
	}
}

func TestPopulateLeavesTheCallersMaps(t *testing.T) {
	lazy := &templates.LazyCode{Size: 1, Make: func() []byte { return []byte{0x61} }}
	cfg := small(t)
	cfg.GenesisCode, cfg.GenesisLazyCode = map[common.Address][]byte{}, map[common.Address]*templates.LazyCode{}
	cfg.PreAlloc = []templates.PreAllocEntity{
		prealloc(2, account(1, nil), []byte{0x60}, nil),
		{Address: address(3), Account: account(1, nil), LazyCode: lazy},
	}
	run(t, cfg)
	require.Len(t, cfg.GenesisAccounts, 1)
	require.Empty(t, cfg.GenesisCode)
	require.Empty(t, cfg.GenesisLazyCode)
}
