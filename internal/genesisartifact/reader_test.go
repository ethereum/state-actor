package genesisartifact_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

	ga "github.com/ethereum/state-actor/internal/genesisartifact"
)

const (
	codeHashHex  = "7efcce47028dabcb0d42f3a7eda8820bf6f7f4e618398c2547d52f703cafb073"
	contractAddr = "0000000000000000000000000000000000001006"
	eoaAddr      = "0000000000000000000000000000000000001001"
	contractHead = contractAddr + "0101 00 01" + codeHashHex + "0105"
	slot0        = "0000000000000000000000000000000000000000000000000000000000000000"
	slot1        = "0000000000000000000000000000000000000000000000000000000000000001"
	entry0       = slot0 + "0101"
	entry1       = slot1 + "020100"
	contract     = contractHead + "0102" + entry0 + entry1
	eoa          = eoaAddr + "0101 080de0b6b3a7640000 00 00"
	codeRecord   = codeHashHex + "0105 6001600055"
	specRoot     = "0x3984d1a30151e9613ac82d7148fcdf0c1d2a52de443333ef12fe93acebdd0b37"
	specStorage  = "0x0d511b22e33543d00d074e398053bbf7ef8bcf0ebe8492f171b95c1a79917f72"
)

func data(t *testing.T, magic, entries string, count, total uint64) []byte {
	t.Helper()
	b := append([]byte(magic), 0, 1, 0, 1)
	b = append(b, unhex(t, entries)...)
	b = binary.BigEndian.AppendUint64(b, count)
	b = binary.BigEndian.AppendUint64(b, total)
	return binary.BigEndian.AppendUint32(b, crc32.Checksum(b, crc32.MakeTable(crc32.Castagnoli)))
}

func part(t *testing.T, entries string, count, total uint64) []byte {
	t.Helper()
	return data(t, "ETHSTATE", entries, count, total)
}

func codes(t *testing.T, entries string, count, total uint64) []byte {
	t.Helper()
	return data(t, "ETHCODES", entries, count, total)
}

type artifact struct {
	files    map[string][]byte
	manifest obj
}

func (a *artifact) put(name string, content []byte) {
	a.files[name] = content
	claim := obj{"bytes": num(len(content)), "digest": crypto.Keccak256Hash(content[min(12, len(content)):max(12, len(content)-20)]).Hex()}
	if name == "code.bin" {
		a.manifest["code"] = claim
		return
	}
	var i int
	fmt.Sscanf(name, "state.%x.bin", &i)
	a.manifest["parts"].([]any)[i] = claim
}

func (a *artifact) header() obj { return a.manifest["header"].(obj) }

func (a *artifact) write(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	raw, err := json.Marshal(a.manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600))
	for name, content := range a.files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), content, 0o600))
	}
	return dir
}

func vector(t *testing.T) *artifact {
	t.Helper()
	m := manifest(t, "prague")
	header, err := ga.HeaderFrom(built(t, "prague", common.HexToHash(specRoot)))
	require.NoError(t, err)
	hash := header.BlockHash(common.Hash{})
	header.Hash = &hash
	m.Header = header
	raw, err := m.Encode()
	require.NoError(t, err)
	a := &artifact{files: map[string][]byte{}, manifest: object(t, raw)}
	for i := range 16 {
		a.put(fmt.Sprintf("state.%x.bin", i), part(t, "", 0, 0))
	}
	a.put("state.6.bin", part(t, contract+eoa, 2, 2))
	a.put("code.bin", codes(t, codeRecord, 1, 5))
	return a
}

func verify(t *testing.T, dir string, o ga.VerifyOptions) (*ga.Report, error) {
	t.Helper()
	return ga.Verify(context.Background(), dir, o)
}

func violation(t *testing.T, dir string, o ga.VerifyOptions, check int, file string, offset int64, reason string) {
	t.Helper()
	r, err := verify(t, dir, o)
	var v *ga.Violation
	require.ErrorAs(t, err, &v)
	require.Nil(t, r)
	require.Contains(t, v.Reason, reason)
	require.Equal(t, ga.Violation{Check: check, File: file, Offset: offset, Reason: v.Reason}, *v)
}

func plain(t *testing.T, r *ga.Report, err error) {
	t.Helper()
	require.Error(t, err)
	require.Nil(t, r)
	var v *ga.Violation
	require.NotErrorAs(t, err, &v)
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

func TestVerifyVector(t *testing.T) {
	a := vector(t)
	for name, crc := range map[string]string{"state.6.bin": "c5076323", "code.bin": "6c461438", "state.0.bin": "fe63c9c3"} {
		require.Equal(t, unhex(t, crc), a.files[name][len(a.files[name])-4:], name)
	}

	storage := common.HexToHash(specStorage)
	require.Equal(t, common.HexToHash(specRoot), oracle(t, map[common.Hash][]byte{
		crypto.Keccak256Hash(unhex(t, contractAddr)): leaf(t, &types.StateAccount{
			Nonce: 1, Balance: new(uint256.Int), Root: storage, CodeHash: unhex(t, codeHashHex)}),
		crypto.Keccak256Hash(unhex(t, eoaAddr)): leaf(t, &types.StateAccount{
			Nonce: 1, Balance: uint256.NewInt(1e18), Root: types.EmptyRootHash, CodeHash: types.EmptyCodeHash[:]}),
	}))

	r, err := verify(t, a.write(t), ga.VerifyOptions{})
	require.NoError(t, err)
	require.Equal(t, &ga.Report{
		StateRoot:    common.HexToHash(specRoot),
		BlockHash:    common.HexToHash(a.header()["hash"].(string)),
		ConfigDigest: common.HexToHash(pragueDigest),
		Accounts:     2,
		Slots:        2,
		Codes:        1,
	}, r)
}

type account struct {
	a       ga.Account
	code    []byte
	storage map[common.Hash]common.Hash
}

func hashed[K comparable](keys []K, hash func(K) common.Hash) []K {
	slices.SortFunc(keys, func(a, b K) int { return hash(a).Cmp(hash(b)) })
	return keys
}

func TestVerifyStateRoot(t *testing.T) {
	many := map[common.Hash]common.Hash{}
	for i := range 3000 {
		many[common.BigToHash(uint256.NewInt(uint64(i)).ToBig())] = crypto.Keccak256Hash([]byte{byte(i), byte(i >> 8)})
	}
	shared, other := []byte{0x60, 0x01}, bytes.Repeat([]byte{0x5b}, 300)
	accounts := []account{
		{a: ga.Account{Address: common.Address{19: 1}, Balance: uint256.NewInt(1)}},
		{a: ga.Account{Address: common.Address{1: 1}, Nonce: 1<<64 - 1, Balance: new(uint256.Int).SetAllOne()}},
		{a: ga.Account{Address: common.Address{1: 2}, Nonce: 1}, code: types.AddressToDelegation(common.Address{19: 1})},
		{a: ga.Account{Address: common.Address{1: 3}, Nonce: 1}, code: shared, storage: many},
		{a: ga.Account{Address: common.Address{1: 4}, Nonce: 1}, code: shared},
		{a: ga.Account{Address: common.Address{1: 5}, Nonce: 1}, code: other, storage: map[common.Hash]common.Hash{{}: {31: 1}}},
	}
	for i := range 40 {
		accounts = append(accounts, account{a: ga.Account{Address: common.Address{2: byte(i + 1)}, Nonce: uint64(i + 1)}})
	}
	byAddress := func(a account) common.Hash { return crypto.Keccak256Hash(a.a.Address[:]) }
	slices.SortFunc(accounts, func(a, b account) int { return byAddress(a).Cmp(byAddress(b)) })

	a := vector(t)
	var parts [16]*bytes.Buffer
	var writers [16]*ga.PartWriter
	for i := range parts {
		parts[i] = new(bytes.Buffer)
		w, err := ga.NewPartWriter(parts[i], byte(i))
		require.NoError(t, err)
		writers[i] = w
	}
	codesByHash := map[common.Hash][]byte{}
	state := map[common.Hash][]byte{}
	var slots uint64
	for _, acc := range accounts {
		ref, err := ga.RefCode(acc.code)
		require.NoError(t, err)
		acc.a.Code, acc.a.SlotCount = ref, uint64(len(acc.storage))
		if ref.Kind == ga.KindHash {
			codesByHash[ref.Hash] = acc.code
		}
		key := byAddress(acc)
		w := writers[key[0]>>4]
		require.NoError(t, w.Account(key, acc.a))
		storage := map[common.Hash][]byte{}
		var keys []common.Hash
		for slot := range acc.storage {
			keys = append(keys, slot)
		}
		for _, slot := range hashed(keys, func(k common.Hash) common.Hash { return crypto.Keccak256Hash(k[:]) }) {
			value := acc.storage[slot]
			require.NoError(t, w.Slot(crypto.Keccak256Hash(slot[:]), slot, value))
			storage[crypto.Keccak256Hash(slot[:])] = leaf(t, common.TrimLeftZeroes(value[:]))
			slots++
		}
		balance := acc.a.Balance
		if balance == nil {
			balance = new(uint256.Int)
		}
		state[key] = leaf(t, &types.StateAccount{Nonce: acc.a.Nonce, Balance: balance,
			Root: oracle(t, storage), CodeHash: crypto.Keccak256(acc.code)})
	}
	for i, w := range writers {
		_, err := w.Close()
		require.NoError(t, err)
		a.put(fmt.Sprintf("state.%x.bin", i), parts[i].Bytes())
	}
	var code bytes.Buffer
	cw, err := ga.NewCodeWriter(&code)
	require.NoError(t, err)
	var hashes []common.Hash
	for h := range codesByHash {
		hashes = append(hashes, h)
	}
	for _, h := range hashed(hashes, func(h common.Hash) common.Hash { return h }) {
		require.NoError(t, cw.Code(h, codesByHash[h]))
	}
	_, err = cw.Close()
	require.NoError(t, err)
	a.put("code.bin", code.Bytes())
	root := oracle(t, state)
	a.header()["stateRoot"] = root.Hex()
	delete(a.header(), "hash")

	r, err := verify(t, a.write(t), ga.VerifyOptions{})
	require.NoError(t, err)
	require.Equal(t, root, r.StateRoot)
	require.Equal(t, uint64(len(accounts)), r.Accounts)
	require.Equal(t, slots, r.Slots)
	require.Equal(t, uint64(2), r.Codes)
}

func TestVerifyAnchors(t *testing.T) {
	a := vector(t)
	dir := a.write(t)
	block := common.HexToHash(a.header()["hash"].(string))
	digest := common.HexToHash(pragueDigest)
	wrong := common.Hash{1}

	for name, tt := range map[string]struct {
		o        ga.VerifyOptions
		anchored bool
		refused  bool
	}{
		"none":                 {o: ga.VerifyOptions{}},
		"block hash":           {o: ga.VerifyOptions{BlockHash: &block}},
		"digest":               {o: ga.VerifyOptions{ConfigDigest: &digest}},
		"both":                 {o: ga.VerifyOptions{BlockHash: &block, ConfigDigest: &digest}, anchored: true},
		"none, required":       {o: ga.VerifyOptions{RequireAnchor: true}, refused: true},
		"block hash, required": {o: ga.VerifyOptions{BlockHash: &block, RequireAnchor: true}, refused: true},
		"digest, required":     {o: ga.VerifyOptions{ConfigDigest: &digest, RequireAnchor: true}, refused: true},
		"both, required":       {o: ga.VerifyOptions{BlockHash: &block, ConfigDigest: &digest, RequireAnchor: true}, anchored: true},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := verify(t, dir, tt.o)
			require.NoError(t, err)
			require.Equal(t, tt.anchored, r.Anchored)
			require.Equal(t, tt.refused, r.Refused)
		})
	}

	for name, tt := range map[string]struct {
		o      ga.VerifyOptions
		reason string
	}{
		"other block hash":      {ga.VerifyOptions{BlockHash: &wrong}, "the expected block hash is " + wrong.Hex()},
		"other digest":          {ga.VerifyOptions{ConfigDigest: &wrong}, "the expected configDigest is " + wrong.Hex()},
		"one of the two equals": {ga.VerifyOptions{BlockHash: &block, ConfigDigest: &wrong}, "the expected configDigest"},
		"the other one equals":  {ga.VerifyOptions{BlockHash: &wrong, ConfigDigest: &digest, RequireAnchor: true}, "the expected block hash"},
	} {
		t.Run(name, func(t *testing.T) {
			violation(t, dir, tt.o, 8, "manifest.json", -1, tt.reason)
		})
	}
}

func TestVerifyClaims(t *testing.T) {
	block := common.HexToHash(vector(t).header()["hash"].(string))
	for name, edit := range map[string]func(a *artifact){
		"no header hash": func(a *artifact) { delete(a.header(), "hash") },
		"no state root":  func(a *artifact) { a.header()["stateRoot"] = common.Hash{}.Hex(); delete(a.header(), "hash") },
	} {
		t.Run(name, func(t *testing.T) {
			a := vector(t)
			edit(a)
			r, err := verify(t, a.write(t), ga.VerifyOptions{BlockHash: &block})
			require.NoError(t, err)
			require.Equal(t, block, r.BlockHash)
			require.Equal(t, common.HexToHash(specRoot), r.StateRoot)
		})
	}

	a := vector(t)
	a.header()["stateRoot"] = common.Hash{1}.Hex()
	violation(t, a.write(t), ga.VerifyOptions{}, 6, "manifest.json", -1, "header.stateRoot is "+common.Hash{1}.Hex())

	a = vector(t)
	a.header()["hash"] = common.Hash{1}.Hex()
	violation(t, a.write(t), ga.VerifyOptions{}, 7, "manifest.json", -1, "header.hash is "+common.Hash{1}.Hex())
}

func TestVerifyDirectory(t *testing.T) {
	for _, name := range []string{"manifest.json", "code.bin", "state.0.bin", "state.f.bin"} {
		t.Run("missing "+name, func(t *testing.T) {
			dir := vector(t).write(t)
			require.NoError(t, os.Remove(filepath.Join(dir, name)))
			violation(t, dir, ga.VerifyOptions{}, 1, name, -1, "missing")
		})
		t.Run("symlink "+name, func(t *testing.T) {
			dir := vector(t).write(t)
			target := filepath.Join(t.TempDir(), name)
			require.NoError(t, os.Rename(filepath.Join(dir, name), target))
			require.NoError(t, os.Symlink(target, filepath.Join(dir, name)))
			violation(t, dir, ga.VerifyOptions{}, 1, name, -1, "not a regular file")
		})
	}
	t.Run("JSON rules", func(t *testing.T) {
		dir := vector(t).write(t)
		path := filepath.Join(dir, "manifest.json")
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, append([]byte("\xef\xbb\xbf"), raw...), 0o600))
		violation(t, dir, ga.VerifyOptions{}, 1, "manifest.json", 0, "byte order mark")
	})
	t.Run("directory entry", func(t *testing.T) {
		dir := vector(t).write(t)
		require.NoError(t, os.Remove(filepath.Join(dir, "state.3.bin")))
		require.NoError(t, os.Mkdir(filepath.Join(dir, "state.3.bin"), 0o700))
		violation(t, dir, ga.VerifyOptions{}, 1, "state.3.bin", -1, "not a regular file")
	})
	t.Run("other entries are ignored", func(t *testing.T) {
		dir := vector(t).write(t)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "state.10.bin"), []byte("x"), 0o600))
		require.NoError(t, os.Symlink("nowhere", filepath.Join(dir, "notes")))
		_, err := verify(t, dir, ga.VerifyOptions{})
		require.NoError(t, err)
	})
	t.Run("artifact directory behind a symlink", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "link")
		require.NoError(t, os.Symlink(vector(t).write(t), link))
		_, err := verify(t, link, ga.VerifyOptions{})
		require.NoError(t, err)
	})
}

func TestVerifyRejections(t *testing.T) {
	const p6, code = "state.6.bin", "code.bin"
	put := func(name string, content []byte) func(a *artifact) {
		return func(a *artifact) { a.put(name, content) }
	}
	with := func(entries string, count, total uint64) func(a *artifact) {
		return put(p6, part(t, entries, count, total))
	}
	withCodes := func(entries string, count, total uint64) func(a *artifact) {
		return put(code, codes(t, entries, count, total))
	}
	patch := func(name string, at int, b ...byte) func(a *artifact) {
		return func(a *artifact) {
			content := bytes.Clone(a.files[name])
			copy(content[at:], b)
			a.put(name, content)
		}
	}
	flip := func(name string) func(a *artifact) {
		return func(a *artifact) { a.files[name][len(a.files[name])-1] ^= 1 }
	}
	digest := func(name string) func(a *artifact) {
		return func(a *artifact) {
			claim := a.manifest["code"].(obj)
			if name != code {
				claim = a.manifest["parts"].([]any)[6].(obj)
			}
			claim["digest"] = common.Hash{1}.Hex()
		}
	}
	zeros := func(n int) string { return strings.Repeat("00", n) }
	ones := func(n int) string { return strings.Repeat("11", n) }
	record := func(body []byte) string {
		return fmt.Sprintf("%x 01%02x %x", crypto.Keccak256(body), len(body), body)
	}
	short, long := []byte{0x60}, bytes.Repeat([]byte{0x5b}, 40)
	first, second := record([]byte{0x60, 0x01, 0x60, 0x00, 0x55}), record(short)
	if first > second {
		first, second = second, first
	}
	delegation := types.AddressToDelegation(common.Address{19: 1})
	edited := func(old, new string) string {
		require.Contains(t, contract+eoa, old)
		return strings.Replace(contract+eoa, old, new, 1)
	}
	eoaAs := func(fields string) func(a *artifact) { return with(contract+eoaAddr+fields, 2, 2) }
	wide := contractHead + "0102" + slot0 + "20" + ones(32) + slot1 + "20" + ones(32)

	tests := []struct {
		name   string
		edit   func(a *artifact)
		check  int
		file   string
		offset int64
		reason string
	}{
		{"size", func(a *artifact) { a.manifest["parts"].([]any)[6].(obj)["bytes"] = num(195) }, 1, p6, -1, "194 bytes, the manifest says 195"},
		{"cut without bytes", func(a *artifact) { a.files[p6] = a.files[p6][:193] }, 1, p6, -1, "193 bytes, the manifest says 194"},
		{"31 bytes", put(p6, make([]byte, 31)), 1, "manifest.json", -1, "parts[6].bytes: 31 is below 32"},
		{"manifest", func(a *artifact) { a.manifest["trie"] = "pbt" }, 1, "manifest.json", -1, `trie: "pbt" is not "mpt"`},

		{"config", func(a *artifact) {
			a.manifest["config"].(obj)["londonBlock"] = num(1)
			redigest(a.manifest)
		}, 1, "manifest.json", -1, "config.londonBlock: 1 is not the fixed value 0"},
		{"configDigest", func(a *artifact) { a.manifest["configDigest"] = common.Hash{1}.Hex() }, 1, "manifest.json", -1, "is not the digest"},
		{"header", func(a *artifact) { a.header()["logsBloom"] = "0x" + strings.Repeat("11", 256) }, 1, "manifest.json", -1, "header.logsBloom: "},

		{"empty account with slots", with(contract+eoaAddr+"00 00 00 0101"+entry0, 2, 3), 3, p6, 141, "is empty"},
		{"codeCount above body/35", withCodes(record(bytes.Repeat([]byte{0x5b}, 35)), 2, 0), 2, code, 81, "codeCount 2 does not fit 101 bytes"},
		{"part magic", patch(p6, 0, 'X'), 2, p6, 0, `magic "XTHSTATE" is not "ETHSTATE"`},
		{"code magic in a part", patch(p6, 0, []byte("ETHCODES")...), 2, p6, 0, "magic"},
		{"part magic in the code file", patch(code, 0, []byte("ETHSTATE")...), 2, code, 0, `is not "ETHCODES"`},
		{"version", patch("state.f.bin", 9, 2), 2, "state.f.bin", 8, "version 2 is not 1"},
		{"hashFn", patch(p6, 11, 2), 2, p6, 10, "hashFn 2 is not 1"},
		{"code version", patch(code, 9, 0), 2, code, 8, "version 0 is not 1"},
		{"accountCount", with(contract+eoa, 7, 2), 2, p6, 174, "accountCount 7 does not fit 194 bytes"},
		{"partSlotCount", with(contract+eoa, 2, 4), 2, p6, 182, "partSlotCount 4 does not fit 194 bytes"},
		{"hostile counts", with(contract+eoa, 1<<64-1, 1<<64-1), 2, p6, 174, "accountCount 18446744073709551615"},
		{"hostile slot count", with(contract+eoa, 2, 1<<64-1), 2, p6, 182, "partSlotCount 18446744073709551615"},
		{"codeCount", withCodes(codeRecord, 2, 5), 2, code, 51, "codeCount 2 does not fit 71 bytes"},
		{"codeBytes", withCodes(codeRecord, 1, 6), 2, code, 59, "codeBytes 6 does not fit 71 bytes"},
		{"hostile codeCount", withCodes(codeRecord, 1<<64-1, 5), 2, code, 51, "codeCount 18446744073709551615"},
		{"hostile codeBytes", withCodes(codeRecord, 1, 1<<64-1), 2, code, 59, "codeBytes 18446744073709551615"},

		{"account order", with(eoa+contract, 2, 2), 3, p6, 45, "is not strictly after the account before it"},
		{"account twice", with(eoa+eoa, 2, 0), 3, p6, 45, "is not strictly after the account before it"},
		{"slot order", with(contractHead+"0102"+entry1+entry0+eoa, 2, 2), 3, p6, 107, "is not strictly after the slot before it"},
		{"slot twice", with(contractHead+"0102"+entry0+entry0+eoa, 2, 2), 3, p6, 106, "is not strictly after the slot before it"},
		{"wrong part", func(a *artifact) {
			a.put("state.5.bin", a.files[p6])
			a.put(p6, part(t, "", 0, 0))
		}, 3, "state.5.bin", 12, "is not in part 5"},
		{"leading zero nonce", eoaAs("020001 080de0b6b3a7640000 00 00"), 3, p6, 161, "leading zero"},
		{"leading zero balance", eoaAs("0101 020001 00 00"), 3, p6, 163, "leading zero"},
		{"zero written as a byte", eoaAs("0101 00 00 0100"), 3, p6, 165, "leading zero"},
		{"leading zero codeSize", with(edited("01050102", "0200050102"), 2, 2), 3, p6, 68, "leading zero"},
		{"leading zero value", with(edited("020100", "020001"), 2, 2), 3, p6, 138, "leading zero"},
		{"wide nonce", eoaAs("09" + ones(9) + "00 00 00"), 3, p6, 161, "uint of 9 bytes in a field of 8"},
		{"wide balance", eoaAs("00 21" + ones(33) + "00 00"), 3, p6, 162, "uint of 33 bytes in a field of 32"},
		{"wide slotCount", eoaAs("0101 00 00 09" + ones(9)), 3, p6, 165, "uint of 9 bytes in a field of 8"},
		{"wide codeSize", with(edited("01050102", "05"+ones(5)+"0102"), 2, 2), 3, p6, 68, "uint of 5 bytes in a field of 4"},
		{"wide value", with(edited("020100", "21"+ones(33)), 2, 2), 3, p6, 138, "uint of 33 bytes in a field of 32"},
		{"zero value", with(contractHead+"0102"+slot0+"00"+entry1+eoa, 2, 2), 3, p6, 72, "zero value"},
		{"empty account", eoaAs("00 00 00 00"), 3, p6, 141, "is empty"},
		{"unknown kind", eoaAs("0101 00 03 00"), 3, p6, 164, "unknown code kind 3"},
		{"codeSize 0", with(edited("01050102", "000102"), 2, 2), 3, p6, 68, "codeSize 0 is not from 1 to 16777216"},
		{"codeSize above 2^24", with(edited("01050102", "04010000010102"), 2, 2), 3, p6, 68, "codeSize 16777217 is not from 1"},
		{"cut inside an address", with(wide+eoaAddr[:20], 2, 2), 3, p6, 202, "entry cut off before the trailer"},
		{"cut inside a value", with(contractHead+"0102"+entry0+slot1+"0201", 1, 2), 3, p6, 139, "entry cut off before the trailer"},
		{"cut inside a balance", with(wide+eoaAddr+"0101 080de0b6", 2, 2), 3, p6, 225, "entry cut off before the trailer"},
		{"cut between accounts", with(wide, 2, 2), 3, p6, 202, "entry cut off before the trailer"},
		{"slotCount above the trailer", with(contract+eoa, 2, 1), 3, p6, 70, "slotCount 2 is above the 1 slots left"},
		{"accounts do not fit", with(eoa+zeros(17), 2, 0), 3, p6, 44, "1 more accounts do not fit"},
		{"slots do not fit", with(edited("01050102", "01050103"), 2, 3), 3, p6, 70, "slotCount 3 does not fit 77 bytes"},

		{"code order", withCodes(second+first, 2, 6), 3, code, int64(12 + len(unhex(t, second))), "is not strictly after the code before it"},
		{"code twice", withCodes(codeRecord+codeRecord, 2, 10), 3, code, 51, "is not strictly after the code before it"},
		{"code hash", withCodes(codeHashHex+"0105 6001600056", 1, 5), 3, code, 12, "the keccak256 of the code is"},
		{"designator", withCodes(record(delegation), 1, 23), 3, code, 12, "is a delegation designator"},
		{"codeLen 0", withCodes(codeHashHex+"00 6001600055", 1, 0), 3, code, 44, "codeLen 0 is not from 1 to 16777216"},
		{"codeLen above 2^24", withCodes(codeHashHex+"0401000001 6001600055", 1, 5), 3, code, 44, "codeLen 16777217 is not from 1"},
		{"leading zero codeLen", withCodes(codeHashHex+"020005 6001600055", 1, 5), 3, code, 44, "leading zero"},
		{"wide codeLen", withCodes(codeHashHex+"05"+ones(5)+"6001600055", 1, 5), 3, code, 44, "uint of 5 bytes in a field of 4"},
		{"codeLen above the rest", withCodes(codeHashHex+"0106 6001600055", 1, 5), 3, code, 44, "codeLen 6 is above the 5 bytes left"},
		{"codes do not fit", withCodes(record(long), 2, 5), 3, code, 44, "1 more codes do not fit after this one"},

		{"accountCount low", with(contract+eoa, 1, 2), 4, p6, 174, "the trailer counts differ from the entries"},
		{"partSlotCount high", with(contract+eoa, 2, 3), 4, p6, 174, "the trailer counts differ"},
		{"bytes after the entries", with(contract+eoa+zeros(3), 2, 2), 4, p6, 177, "the trailer counts differ"},
		{"codeCount low", withCodes(codeRecord, 0, 5), 4, code, 51, "the trailer counts differ"},
		{"codeBytes low", withCodes(codeRecord, 1, 4), 4, code, 51, "the trailer counts differ"},
		{"part crc", flip(p6), 4, p6, 190, "crc 0xc5076322, the content has 0xc5076323"},
		{"empty part crc", flip("state.f.bin"), 4, "state.f.bin", 28, "crc"},
		{"code crc", flip(code), 4, code, 67, "crc"},
		{"part digest", digest(p6), 4, p6, -1, "the manifest says " + common.Hash{1}.Hex()},
		{"code digest", digest(code), 4, code, -1, "the manifest says"},

		{"no code entry", withCodes("", 0, 0), 5, p6, 35, "is not in code.bin"},
		{"other codeSize", with(edited("01050102", "01060102"), 2, 2), 5, p6, 35, "codeSize 6, the code has 5 bytes"},
		{"largest codeSize", with(edited("01050102", "04010000000102"), 2, 2), 5, p6, 35, "codeSize 16777216"},
		{"code named by no account", with(eoa, 1, 0), 5, code, 12, "is named by no account"},
		{"framing of every file comes first", func(a *artifact) {
			a.put(code, codes(t, codeHashHex+"0105 6001600056", 1, 5))
			patch("state.f.bin", 9, 2)(a)
		}, 2, "state.f.bin", 8, "version 2 is not 1"},
		{"a part check comes first", func(a *artifact) {
			a.put(code, codes(t, "", 0, 0))
			flip("state.f.bin")(a)
		}, 4, "state.f.bin", 28, "crc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := vector(t)
			tt.edit(a)
			violation(t, a.write(t), ga.VerifyOptions{}, tt.check, tt.file, tt.offset, tt.reason)
		})
	}
}

func TestVerifyReaderFailures(t *testing.T) {
	t.Run("no directory", func(t *testing.T) {
		r, err := verify(t, filepath.Join(t.TempDir(), "none"), ga.VerifyOptions{})
		plain(t, r, err)
		require.ErrorIs(t, err, fs.ErrNotExist)
	})
	t.Run("not a directory", func(t *testing.T) {
		r, err := verify(t, filepath.Join(vector(t).write(t), "code.bin"), ga.VerifyOptions{})
		plain(t, r, err)
		require.ErrorContains(t, err, "is not a directory")
	})
	for _, name := range []string{"", "manifest.json", "state.6.bin"} {
		t.Run("no permission "+name, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root reads every file")
			}
			dir := vector(t).write(t)
			path := filepath.Join(dir, name)
			require.NoError(t, os.Chmod(path, 0))
			t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
			r, err := verify(t, dir, ga.VerifyOptions{})
			plain(t, r, err)
			require.ErrorIs(t, err, fs.ErrPermission)
		})
	}
}

type hook struct {
	context.Context
	calls, on int
	do        func() error
}

func (h *hook) Err() error {
	h.calls++
	if h.calls == h.on {
		return h.do()
	}
	return nil
}

func TestVerifySizeChange(t *testing.T) {
	for label, tt := range map[string]struct {
		file string
		size int64
		want string
	}{
		"shorter":            {"code.bin", 20, "code.bin: size changed from 71 to 20"},
		"longer code file":   {"code.bin", 72, "code.bin: size changed from 71 to 72"},
		"longer part":        {"state.6.bin", 200, "state.6.bin: size changed from 194 to 200"},
		"shorter part later": {"state.f.bin", 31, "state.f.bin: size changed from 32 to 31"},
	} {
		t.Run(label, func(t *testing.T) {
			dir := vector(t).write(t)
			ctx := &hook{Context: context.Background(), on: 2, do: func() error {
				return os.Truncate(filepath.Join(dir, tt.file), tt.size)
			}}
			r, err := ga.Verify(ctx, dir, ga.VerifyOptions{})
			plain(t, r, err)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestVerifyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	empty := vector(t)
	empty.put("state.6.bin", part(t, "", 0, 0))
	empty.put("code.bin", codes(t, "", 0, 0))
	r, err := ga.Verify(ctx, empty.write(t), ga.VerifyOptions{})
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, r)

	var slots []common.Hash
	for i := range 3000 {
		slots = append(slots, common.Hash{30: byte(i >> 8), 31: byte(i)})
	}
	key := func(k common.Hash) common.Hash { return crypto.Keccak256Hash(k[:]) }
	owner := common.HexToAddress(eoaAddr)
	var buf bytes.Buffer
	w, err := ga.NewPartWriter(&buf, 6)
	require.NoError(t, err)
	require.NoError(t, w.Account(crypto.Keccak256Hash(owner[:]), ga.Account{Address: owner, Nonce: 1, SlotCount: 3000}))
	for _, slot := range hashed(slots, key) {
		require.NoError(t, w.Slot(key(slot), slot, one))
	}
	_, err = w.Close()
	require.NoError(t, err)
	a := vector(t)
	a.put("state.6.bin", buf.Bytes())
	a.put("code.bin", codes(t, "", 0, 0))

	mid := &hook{Context: context.Background(), on: 3, do: func() error { return context.Canceled }}
	r, err = ga.Verify(mid, a.write(t), ga.VerifyOptions{})
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, r)
}

func TestVerifyEntryNamesAreExact(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(vector(t).write(t))))
	require.NoError(t, os.Rename(filepath.Join(dir, "state.a.bin"), filepath.Join(dir, "state.A.bin")))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	require.NotContains(t, names, "state.a.bin")

	r, err := verify(t, dir, ga.VerifyOptions{})
	require.Errorf(t, err, "the directory holds state.A.bin and no state.a.bin, the report is %+v", r)
	violation(t, dir, ga.VerifyOptions{}, 1, "state.a.bin", -1, "missing")
}

func TestVerifyShrunkFileIsNoVerdict(t *testing.T) {
	const slot2 = "0000000000000000000000000000000000000000000000000000000000000002"
	shorter := part(t, eoaAddr+"0101 080de0b6b3a7640000 00 0103"+entry0+slot2+"0101"+slot1+"0101", 1, 3)
	require.Len(t, shorter, 168)
	dir := vector(t).write(t)
	ctx := &hook{Context: context.Background(), on: 2, do: func() error {
		return os.WriteFile(filepath.Join(dir, "state.6.bin"), shorter, 0o600)
	}}
	r, err := ga.Verify(ctx, dir, ga.VerifyOptions{})
	require.Error(t, err)
	require.Nil(t, r)
	var v *ga.Violation
	require.Falsef(t, errors.As(err, &v), "state.6.bin shrank from 194 to 168 bytes during the read, the verdict is %v", err)
}

func TestVerifyAcceptsCodeWithoutNonceOrBalance(t *testing.T) {
	for label, tail := range map[string]struct{ kind, code string }{
		"code":       {"01" + codeHashHex + "0105", codeRecord},
		"delegation": {"02" + strings.Repeat("22", 20), ""},
	} {
		t.Run(label, func(t *testing.T) {
			a := vector(t)
			a.put("state.6.bin", part(t, eoaAddr+"00 00"+tail.kind+"00", 1, 0))
			if tail.code == "" {
				a.put("code.bin", codes(t, "", 0, 0))
			}
			a.header()["stateRoot"] = common.Hash{}.Hex()
			delete(a.header(), "hash")
			r, err := verify(t, a.write(t), ga.VerifyOptions{})
			require.NoError(t, err)
			require.Equal(t, uint64(1), r.Accounts)
		})
	}
}

func TestVerifyCanceledBetweenEntries(t *testing.T) {
	canceled := func(t *testing.T, a *artifact, call int) {
		t.Helper()
		ctx := &hook{Context: context.Background(), on: call, do: func() error { return context.Canceled }}
		r, err := ga.Verify(ctx, a.write(t), ga.VerifyOptions{})
		require.ErrorIs(t, err, context.Canceled)
		require.Nil(t, r)
	}
	t.Run("in the code file", func(t *testing.T) {
		a := vector(t)
		a.put("state.6.bin", part(t, "", 0, 0))
		canceled(t, a, 2)
	})
	t.Run("between accounts without slots", func(t *testing.T) {
		var owners []common.Address
		for i := 0; len(owners) < 1100; i++ {
			owner := common.BigToAddress(uint256.NewInt(uint64(i)).ToBig())
			if crypto.Keccak256(owner[:])[0]>>4 == 6 {
				owners = append(owners, owner)
			}
		}
		key := func(a common.Address) common.Hash { return crypto.Keccak256Hash(a[:]) }
		var buf bytes.Buffer
		w, err := ga.NewPartWriter(&buf, 6)
		require.NoError(t, err)
		for _, owner := range hashed(owners, key) {
			require.NoError(t, w.Account(key(owner), ga.Account{Address: owner, Nonce: 1}))
		}
		_, err = w.Close()
		require.NoError(t, err)
		a := vector(t)
		a.put("state.6.bin", buf.Bytes())
		a.put("code.bin", codes(t, "", 0, 0))
		canceled(t, a, 3)
	})
}
