package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/holiman/uint256"

	ga "github.com/ethereum/state-actor/internal/genesisartifact"
	"github.com/ethereum/state-actor/internal/syscontracts"
)

type account struct {
	address common.Address
	nonce   uint64
	balance *uint256.Int
	code    []byte
	storage map[common.Hash]common.Hash
}

type positive struct {
	name     string
	config   map[string]any
	header   *types.Header
	zeroRoot bool
	accounts []account
}

type built struct {
	positive
	files map[string][]byte
	root  common.Hash
}

func (b built) headerAt(root common.Hash) *types.Header {
	h := types.CopyHeader(b.header)
	h.Root = root
	return h
}

func blob(target, max, fraction int) map[string]any {
	return map[string]any{"target": target, "max": max, "baseFeeUpdateFraction": fraction}
}

func pragueConfig() map[string]any {
	config := map[string]any{
		"chainId":                1337,
		"depositContractAddress": strings.ToLower(syscontracts.DepositContractAddress.Hex()),
		"blobSchedule":           map[string]any{"cancun": blob(3, 6, 3338477), "prague": blob(6, 9, 5007716)},
	}
	for _, name := range []string{
		"homesteadBlock", "eip150Block", "eip155Block", "eip158Block", "byzantiumBlock", "constantinopleBlock",
		"petersburgBlock", "istanbulBlock", "berlinBlock", "londonBlock", "terminalTotalDifficulty",
		"shanghaiTime", "cancunTime", "pragueTime",
	} {
		config[name] = 0
	}
	return config
}

const launch = 1_700_000_000

func amsterdamConfig() map[string]any {
	config := pragueConfig()
	config["osakaTime"] = 0
	config["bpo1Time"] = 0
	config["bpo2Time"] = 1
	config["amsterdamTime"] = launch
	schedule := config["blobSchedule"].(map[string]any)
	schedule["bpo1"] = blob(10, 15, 8346193)
	schedule["bpo2"] = blob(14, 21, 11684671)
	return config
}

func defaultHeader() *types.Header {
	withdrawals, requests := types.EmptyWithdrawalsHash, types.EmptyRequestsHash
	return &types.Header{
		UncleHash:        types.EmptyUncleHash,
		TxHash:           types.EmptyTxsHash,
		ReceiptHash:      types.EmptyReceiptsHash,
		Difficulty:       new(big.Int),
		Number:           new(big.Int),
		GasLimit:         30_000_000,
		Extra:            []byte{},
		BaseFee:          big.NewInt(params.InitialBaseFee),
		WithdrawalsHash:  &withdrawals,
		BlobGasUsed:      new(uint64),
		ExcessBlobGas:    new(uint64),
		ParentBeaconRoot: new(common.Hash),
		RequestsHash:     &requests,
	}
}

func eth(n uint64) *uint256.Int { return new(uint256.Int).Mul(uint256.NewInt(n), uint256.NewInt(1e18)) }

func word(n uint64) common.Hash { return uint256.NewInt(n).Bytes32() }

func contract(address common.Address, code []byte) account {
	return account{address: address, nonce: 1, balance: new(uint256.Int), code: code}
}

func specAccounts() []account {
	c := contract(common.HexToAddress("0x1006"), []byte{0x60, 0x01, 0x60, 0x00, 0x55})
	c.storage = map[common.Hash]common.Hash{word(0): word(1), word(1): word(256)}
	return []account{c, {address: common.HexToAddress("0x1001"), nonce: 1, balance: eth(1)}}
}

func pragueAccounts() []account {
	shared := []byte{0x60, 0x02, 0x60, 0x01, 0x55}
	many := map[common.Hash]common.Hash{}
	for i := range uint64(2000) {
		many[word(i)] = word(i + 1)
	}
	widest := contract(common.HexToAddress("0xc002"), shared)
	widest.storage = map[common.Hash]common.Hash{
		word(0): word(1),
		word(1): word(0x0100),
		word(2): new(uint256.Int).SetAllOne().Bytes32(),
	}
	large := contract(common.HexToAddress("0xb10a7"), []byte{0x00})
	large.storage = many
	return []account{
		contract(params.BeaconRootsAddress, params.BeaconRootsCode),
		contract(params.HistoryStorageAddress, params.HistoryStorageCode),
		contract(params.WithdrawalQueueAddress, params.WithdrawalQueueCode),
		contract(params.ConsolidationQueueAddress, params.ConsolidationQueueCode),
		contract(syscontracts.DepositContractAddress, syscontracts.DepositContractCode()),
		{address: common.HexToAddress("0x01"), balance: uint256.NewInt(1)},
		{address: common.HexToAddress("0xe0a1"), balance: eth(1)},
		{address: common.HexToAddress("0xe0a2"), nonce: 1<<64 - 1, balance: new(uint256.Int).SetAllOne()},
		{address: common.HexToAddress("0xde1e"), nonce: 1, balance: eth(2), code: types.AddressToDelegation(common.HexToAddress("0xc001"))},
		contract(common.HexToAddress("0xc001"), shared),
		widest,
		{address: common.HexToAddress("0xc003"), balance: new(uint256.Int), code: shared},
		large,
	}
}

func amsterdamAccounts() []account {
	stored := contract(common.HexToAddress("0xc0de"), []byte{0x60, 0x03})
	stored.storage = map[common.Hash]common.Hash{word(5): word(6)}
	return []account{
		contract(params.BuilderDepositAddress, params.BuilderDepositCode),
		contract(params.BuilderExitAddress, params.BuilderExitCode),
		contract(params.DeterministicFactoryAddress, params.DeterministicFactoryCode),
		{address: common.HexToAddress("0xe0a3"), balance: eth(3)},
		stored,
	}
}

func positives() []positive {
	rich := defaultHeader()
	excess := uint64(131072)
	rich.Coinbase, rich.MixDigest = common.HexToAddress("0xc0ffee"), common.HexToHash("0x5eed")
	rich.Extra, rich.Time, rich.ExcessBlobGas = []byte("conformance"), launch, &excess

	amsterdam := defaultHeader()
	accessList, slot := types.EmptyBlockAccessListHash, uint64(7)
	amsterdam.Time, amsterdam.BlockAccessListHash, amsterdam.SlotNumber = launch, &accessList, &slot

	return []positive{
		{name: "spec-5.4", config: pragueConfig(), header: defaultHeader(), accounts: specAccounts()},
		{name: "prague", config: pragueConfig(), header: rich, accounts: pragueAccounts()},
		{name: "amsterdam", config: amsterdamConfig(), header: amsterdam, zeroRoot: true, accounts: amsterdamAccounts()},
	}
}

func byHash(keys []common.Hash) []common.Hash {
	slices.SortFunc(keys, common.Hash.Cmp)
	return keys
}

func rootOf(leaves map[common.Hash][]byte) common.Hash {
	t := trie.NewStackTrie(nil)
	for _, key := range byHash(slices.Collect(maps.Keys(leaves))) {
		check(t.Update(key[:], leaves[key]))
	}
	return t.Hash()
}

func storageRoot(storage map[common.Hash]common.Hash) common.Hash {
	leaves := map[common.Hash][]byte{}
	for slot, value := range storage {
		leaves[crypto.Keccak256Hash(slot[:])] = must(rlp.EncodeToBytes(common.TrimLeftZeroes(value[:])))
	}
	return rootOf(leaves)
}

func stateRoot(accounts []account) common.Hash {
	leaves := map[common.Hash][]byte{}
	for _, a := range accounts {
		leaves[crypto.Keccak256Hash(a.address[:])] = must(rlp.EncodeToBytes(&types.StateAccount{
			Nonce: a.nonce, Balance: a.balance, Root: storageRoot(a.storage), CodeHash: crypto.Keccak256(a.code),
		}))
	}
	return rootOf(leaves)
}

func build(p positive) built {
	var parts [16]bytes.Buffer
	var writers [16]*ga.PartWriter
	for i := range writers {
		writers[i] = must(ga.NewPartWriter(&parts[i], byte(i)))
	}

	accounts := map[common.Hash]account{}
	for _, a := range p.accounts {
		accounts[crypto.Keccak256Hash(a.address[:])] = a
	}
	if len(accounts) != len(p.accounts) {
		panic(fmt.Sprintf("%s: %d accounts have %d addresses", p.name, len(p.accounts), len(accounts)))
	}
	codes := map[common.Hash][]byte{}
	for _, key := range byHash(slices.Collect(maps.Keys(accounts))) {
		a := accounts[key]
		ref := must(ga.RefCode(a.code))
		if ref.Kind == ga.KindHash {
			codes[ref.Hash] = a.code
		}
		w := writers[key[0]>>4]
		check(w.Account(key, ga.Account{Address: a.address, Nonce: a.nonce, Balance: a.balance, Code: ref, SlotCount: uint64(len(a.storage))}))
		slots := map[common.Hash]common.Hash{}
		for slot := range a.storage {
			slots[crypto.Keccak256Hash(slot[:])] = slot
		}
		for _, hash := range byHash(slices.Collect(maps.Keys(slots))) {
			check(w.Slot(hash, slots[hash], a.storage[slots[hash]]))
		}
	}

	b := built{positive: p, files: map[string][]byte{}, root: stateRoot(p.accounts)}
	names := ga.DataNames()
	m := ga.Manifest{Config: p.config, Generator: map[string]any{"name": "gen-artifact-fixture"}}
	for i, w := range writers {
		m.Parts[i] = must(w.Close())
		b.files[names[i+1]] = parts[i].Bytes()
	}
	var code bytes.Buffer
	cw := must(ga.NewCodeWriter(&code))
	for _, hash := range byHash(slices.Collect(maps.Keys(codes))) {
		check(cw.Code(hash, codes[hash]))
	}
	m.Code = must(cw.Close())
	b.files[names[0]] = code.Bytes()

	if p.zeroRoot {
		m.Header = must(ga.HeaderFrom(b.headerAt(common.Hash{})))
	} else {
		header := b.headerAt(b.root)
		m.Header = must(ga.HeaderFrom(header))
		hash := header.Hash()
		m.Header.Hash = &hash
	}
	b.files[ga.ManifestName] = must(m.Encode())
	return b
}

type slotValue struct {
	Slot  common.Hash  `json:"slot"`
	Value *hexutil.Big `json:"value"`
}

type decoded struct {
	Address     common.Address `json:"address"`
	Nonce       hexutil.Uint64 `json:"nonce"`
	Balance     *hexutil.Big   `json:"balance"`
	Kind        byte           `json:"kind"`
	Code        hexutil.Bytes  `json:"code"`
	CodeHash    common.Hash    `json:"codeHash"`
	StorageRoot common.Hash    `json:"storageRoot"`
	Slots       []slotValue    `json:"slots"`
}

type expected struct {
	Config       hexutil.Bytes `json:"config"`
	ConfigDigest common.Hash   `json:"configDigest"`
	HeaderRLP    hexutil.Bytes `json:"headerRlp"`
	StateRoot    common.Hash   `json:"stateRoot"`
	BlockHash    common.Hash   `json:"blockHash"`
	Accounts     []decoded     `json:"accounts"`
}

func canonical(config map[string]any) []byte { return must(json.Marshal(config)) }

func (b built) expected() expected {
	header := b.headerAt(b.root)
	e := expected{
		Config:       canonical(b.config),
		ConfigDigest: crypto.Keccak256Hash(canonical(b.config)),
		HeaderRLP:    must(rlp.EncodeToBytes(header)),
		StateRoot:    b.root,
		BlockHash:    header.Hash(),
	}
	for _, a := range b.accounts {
		d := decoded{
			Address:     a.address,
			Nonce:       hexutil.Uint64(a.nonce),
			Balance:     (*hexutil.Big)(a.balance.ToBig()),
			Kind:        must(ga.RefCode(a.code)).Kind,
			Code:        a.code,
			CodeHash:    crypto.Keccak256Hash(a.code),
			StorageRoot: storageRoot(a.storage),
			Slots:       []slotValue{},
		}
		for _, slot := range byHash(slices.Collect(maps.Keys(a.storage))) {
			value := a.storage[slot]
			d.Slots = append(d.Slots, slotValue{slot, (*hexutil.Big)(value.Big())})
		}
		e.Accounts = append(e.Accounts, d)
	}
	slices.SortFunc(e.Accounts, func(a, b decoded) int { return a.Address.Cmp(b.Address) })
	return e
}
