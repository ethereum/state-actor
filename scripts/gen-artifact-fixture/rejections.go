package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"

	ga "github.com/ethereum/state-actor/internal/genesisartifact"
)

const (
	part6 = "state.6.bin"
	code  = "code.bin"

	versionAt    = 8
	hashFnAt     = 10
	firstEntry   = 12
	nonceAt      = 32
	codeHashAt   = 36
	codeSizeAt   = 68
	slotCountAt  = 70
	value0At     = 104
	slot1At      = 106
	eoaAt        = 141
	eoaNonceAt   = 161
	eoaKindAt    = 172
	part6Counts  = 174
	codeLenAt    = 44
	codeByteAt   = 50
	codeCountsAt = 51
)

var headerMembers = []string{
	"parentHash", "sha3Uncles", "miner", "stateRoot", "transactionsRoot", "receiptsRoot", "logsBloom", "difficulty",
	"number", "gasLimit", "gasUsed", "timestamp", "extraData", "mixHash", "nonce", "baseFeePerGas", "withdrawalsRoot",
	"blobGasUsed", "excessBlobGas", "parentBeaconBlockRoot", "requestsHash", "blockAccessListHash", "slotNumber",
}

type link struct {
	Symlink string `json:"symlink"`
}

type rejection struct {
	Name   string         `json:"name"`
	Base   string         `json:"base"`
	Check  []int          `json:"check"`
	Change string         `json:"change"`
	Files  map[string]any `json:"files"`
}

type draft struct {
	base  built
	files map[string][]byte
	links map[string]string
}

func object(raw []byte) map[string]any {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	check(dec.Decode(&m))
	return m
}

func (d *draft) manifest(edit func(m map[string]any)) {
	m := object(d.files[ga.ManifestName])
	edit(m)
	d.files[ga.ManifestName] = must(json.Marshal(m))
}

func (d *draft) header(edit func(h map[string]any)) {
	d.manifest(func(m map[string]any) { edit(m["header"].(map[string]any)) })
}

func (d *draft) config(edit func(c map[string]any)) {
	d.manifest(func(m map[string]any) {
		config := m["config"].(map[string]any)
		edit(config)
		m["configDigest"] = crypto.Keccak256Hash(canonical(config))
	})
}

func (d *draft) text(old, new string) {
	raw := d.files[ga.ManifestName]
	if !bytes.Contains(raw, []byte(old)) {
		panic("manifest does not hold " + old)
	}
	d.files[ga.ManifestName] = bytes.Replace(raw, []byte(old), []byte(new), 1)
}

func (d *draft) claim(name string, edit func(sum map[string]any)) {
	d.manifest(func(m map[string]any) {
		if name == code {
			edit(m["code"].(map[string]any))
			return
		}
		edit(m["parts"].([]any)[slices.Index(ga.DataNames(), name)-1].(map[string]any))
	})
}

func (d *draft) put(name string, content []byte) {
	d.files[name] = content
	binary.BigEndian.PutUint32(content[len(content)-4:], crc32.Checksum(content[:len(content)-4], crc32.MakeTable(crc32.Castagnoli)))
	d.claim(name, func(sum map[string]any) {
		sum["bytes"] = len(content)
		sum["digest"] = crypto.Keccak256Hash(content[firstEntry : len(content)-20])
	})
}

func unhex(s string) []byte { return must(hex.DecodeString(strings.ReplaceAll(s, " ", ""))) }

func (d *draft) splice(name string, at int, old, new string) {
	content, was := d.files[name], unhex(old)
	if !bytes.Equal(content[at:at+len(was)], was) {
		panic(fmt.Sprintf("%s at %d holds %x, not %s", name, at, content[at:at+len(was)], old))
	}
	d.put(name, slices.Concat(content[:at], unhex(new), content[at+len(was):]))
}

func (d *draft) count(name string, at int, n uint64) {
	content := bytes.Clone(d.files[name])
	binary.BigEndian.PutUint64(content[at:], n)
	d.put(name, content)
}

func (d *draft) records(name string, first, second, end int) {
	content := d.files[name]
	d.put(name, slices.Concat(content[:first], content[second:end], content[first:second], content[end:]))
}

func (d *draft) stateRoot(root common.Hash) {
	d.header(func(h map[string]any) {
		h["stateRoot"] = root
		h["hash"] = d.base.headerAt(root).Hash()
	})
}

func (d *draft) rehash(edit func(h *types.Header)) {
	h := d.base.headerAt(d.base.root)
	edit(h)
	d.header(func(m map[string]any) { m["hash"] = h.Hash() })
}

func (d *draft) member(name string, value any) {
	text := value
	switch v := value.(type) {
	case []byte:
		text = hexutil.Bytes(v)
	case *big.Int:
		text = hexutil.EncodeBig(v)
	}
	d.header(func(h map[string]any) { h[name] = text })
	if d.base.zeroRoot {
		return
	}
	var fields []rlp.RawValue
	check(rlp.DecodeBytes(must(rlp.EncodeToBytes(d.base.headerAt(d.base.root))), &fields))
	fields[slices.Index(headerMembers, name)] = must(rlp.EncodeToBytes(value))
	d.header(func(h map[string]any) { h["hash"] = crypto.Keccak256Hash(must(rlp.EncodeToBytes(fields))) })
}

func codeFile(entries ...[]byte) []byte {
	hashed := map[common.Hash][]byte{}
	for _, body := range entries {
		hashed[crypto.Keccak256Hash(body)] = body
	}
	content := []byte("ETHCODES\x00\x01\x00\x01")
	var total uint64
	for _, hash := range byHash(slices.Collect(maps.Keys(hashed))) {
		body := hashed[hash]
		content = append(append(content, hash[:]...), 1, byte(len(body)))
		content = append(content, body...)
		total += uint64(len(body))
	}
	content = binary.BigEndian.AppendUint64(content, uint64(len(hashed)))
	content = binary.BigEndian.AppendUint64(content, total)
	return append(content, 0, 0, 0, 0)
}

func codeRecords(content []byte) (starts []int) {
	for at := firstEntry; at < len(content)-20; {
		starts = append(starts, at)
		n := int(content[at+32])
		size := int(new(big.Int).SetBytes(content[at+33 : at+33+n]).Int64())
		at += 33 + n + size
	}
	return append(starts, len(content)-20)
}

func rejections(artifacts map[string]built) []rejection {
	vector, amsterdam := artifacts["spec-5.4"], artifacts["amsterdam"]
	accounts := vector.accounts
	contractOnly := accounts[:1]
	body := accounts[0].code
	delegation := types.AddressToDelegation(common.HexToAddress("0xc001"))
	delegated := slices.Clone(accounts)
	delegated[0].code = delegation
	withoutSlot0 := slices.Clone(accounts)
	withoutSlot0[0].storage = map[common.Hash]common.Hash{word(1): word(256)}
	emptied := slices.Clone(accounts)
	emptied[1] = account{address: accounts[1].address, balance: eth(0)}
	emptiedWithSlot := slices.Clone(emptied)
	emptiedWithSlot[1].storage = map[common.Hash]common.Hash{word(0): word(1)}
	withoutSlot1 := slices.Clone(accounts)
	withoutSlot1[0].storage = map[common.Hash]common.Hash{word(0): word(1)}
	long := bytes.Repeat([]byte{0x5b}, 40)
	longCoded := slices.Clone(accounts)
	longCoded[0].code = long

	var full []string
	for i, name := range ga.DataNames()[1:] {
		if len(amsterdam.files[name]) > 32 {
			full = append(full, ga.DataNames()[i+1])
		}
	}

	var out []rejection
	add := func(base built, name string, checks []int, change string, edit func(d *draft)) {
		d := &draft{base: base, files: map[string][]byte{}, links: map[string]string{}}
		for file, content := range base.files {
			d.files[file] = bytes.Clone(content)
		}
		edit(d)
		r := rejection{Name: name, Base: base.name, Check: checks, Change: change, Files: map[string]any{}}
		for file, content := range d.files {
			if !bytes.Equal(content, base.files[file]) {
				r.Files[file] = hexutil.Bytes(content)
			}
		}
		for file := range base.files {
			if _, kept := d.files[file]; !kept {
				r.Files[file] = nil
			}
		}
		for file, target := range d.links {
			r.Files[file] = link{target}
		}
		if len(r.Files) == 0 {
			panic(name + " changes nothing")
		}
		out = append(out, r)
	}
	one := func(name string, check int, change string, edit func(d *draft)) {
		add(vector, name, []int{check}, change, edit)
	}
	const streamed = " A reader that streams the file runs the bounds at the trailer, as part of check 4 (spec section 9)."
	const countsToo = " The trailer counts then differ from the entries too."

	one("reserved-trie", 1, `trie is "pbt", a reserved value.`, func(d *draft) {
		d.manifest(func(m map[string]any) { m["trie"] = "pbt" })
	})
	one("repeated-member", 1, "The manifest holds the member trie twice.", func(d *draft) {
		d.text(`"trie":"mpt"`, `"trie":"mpt","trie":"mpt"`)
	})
	one("byte-order-mark", 1, "The manifest starts with a byte order mark.", func(d *draft) {
		d.files[ga.ManifestName] = append([]byte("\xef\xbb\xbf"), d.files[ga.ManifestName]...)
	})
	one("lone-surrogate", 1, "A generator string holds a lone surrogate escape.", func(d *draft) {
		d.text(`"gen-artifact-fixture"`, `"\ud800"`)
	})
	one("number-with-an-exponent", 1, "version is written as 1e0.", func(d *draft) {
		d.text(`"version":1`, `"version":1e0`)
	})
	one("unknown-header-member", 1, "header holds the member totalDifficulty.", func(d *draft) {
		d.header(func(h map[string]any) { h["totalDifficulty"] = "0x0" })
	})
	one("null-header-member", 1, "header.miner is null; header.hash stays that of the zero miner.", func(d *draft) {
		d.header(func(h map[string]any) { h["miner"] = nil })
	})
	one("unknown-config-member", 1, "config holds muirGlacierBlock; configDigest is that of the new config.", func(d *draft) {
		d.config(func(c map[string]any) { c["muirGlacierBlock"] = 0 })
	})
	one("uppercase-hex-in-config", 1, "One hex digit of config.depositContractAddress is uppercase; configDigest is that of the new config.", func(d *draft) {
		d.config(func(c map[string]any) {
			c["depositContractAddress"] = strings.Replace(c["depositContractAddress"].(string), "b", "B", 1)
		})
	})
	one("fork-time-order", 1, "config holds osakaTime 10 and bpo1Time 5, with its blobSchedule entry; configDigest is that of the new config.", func(d *draft) {
		d.config(func(c map[string]any) {
			c["osakaTime"], c["bpo1Time"] = 10, 5
			c["blobSchedule"].(map[string]any)["bpo1"] = blob(10, 15, 8346193)
		})
	})
	one("wrong-config-digest", 1, "configDigest is not the digest of config.", func(d *draft) {
		d.manifest(func(m map[string]any) { m["configDigest"] = common.Hash{1} })
	})
	add(amsterdam, "missing-amsterdam-member", []int{1}, "header.slotNumber is removed while Amsterdam is active.", func(d *draft) {
		d.header(func(h map[string]any) { delete(h, "slotNumber") })
	})
	one("extra-amsterdam-member", 1, "header holds blockAccessListHash while Amsterdam is not active; header.hash covers it.", func(d *draft) {
		accessList := types.EmptyBlockAccessListHash
		d.header(func(h map[string]any) { h["blockAccessListHash"] = accessList })
		d.rehash(func(h *types.Header) { h.BlockAccessListHash = &accessList })
	})
	one("amsterdam-members-while-inactive", 1, "header holds blockAccessListHash and slotNumber while Amsterdam is not active; header.hash covers them.", func(d *draft) {
		accessList, slot := types.EmptyBlockAccessListHash, uint64(0)
		d.header(func(h map[string]any) { h["blockAccessListHash"], h["slotNumber"] = accessList, "0x0" })
		d.rehash(func(h *types.Header) { h.BlockAccessListHash, h.SlotNumber = &accessList, &slot })
	})
	add(amsterdam, "amsterdam-members-missing", []int{1}, "header lacks blockAccessListHash and slotNumber while Amsterdam is active.", func(d *draft) {
		d.header(func(h map[string]any) {
			delete(h, "blockAccessListHash")
			delete(h, "slotNumber")
		})
	})
	one("non-zero-logs-bloom", 1, "One bit of header.logsBloom is set; header.hash covers it.", func(d *draft) {
		var bloom types.Bloom
		bloom[255] = 1
		d.header(func(h map[string]any) { h["logsBloom"] = hexutil.Bytes(bloom[:]) })
		d.rehash(func(h *types.Header) { h.Bloom = bloom })
	})
	one("missing-data-file", 1, "state.f.bin is removed.", func(d *draft) { delete(d.files, "state.f.bin") })
	add(vector, "size-differs", []int{1, 4}, "bytes of state.6.bin in the manifest is one more than the file holds. A reader that streams the file compares its size at the end, as part of check 4 (spec section 9).", func(d *draft) {
		d.claim(part6, func(sum map[string]any) { sum["bytes"] = len(vector.files[part6]) + 1 })
	})
	one("manifest-symlink", 1, "manifest.json is a symbolic link to a file with the same content.", func(d *draft) {
		d.files["manifest.real"] = d.files[ga.ManifestName]
		d.links[ga.ManifestName] = "manifest.real"
		delete(d.files, ga.ManifestName)
	})
	one("data-file-symlink", 1, "state.6.bin is a symbolic link to a file with the same content.", func(d *draft) {
		d.files["state.6.real"] = d.files[part6]
		d.links[part6] = "state.6.real"
		delete(d.files, part6)
	})

	add(vector, "data-file-below-32-bytes", []int{1, 2}, "state.f.bin has 31 bytes and its bytes in the manifest is 31: a manifest value below 32 (check 1) and a short data file (check 2). The cut takes a byte of the crc too.", func(d *draft) {
		d.files["state.f.bin"] = d.files["state.f.bin"][:31]
		d.claim("state.f.bin", func(sum map[string]any) { sum["bytes"] = 31 })
	})

	one("unknown-hashfn", 2, "hashFn of state.6.bin is 2.", func(d *draft) { d.splice(part6, hashFnAt, "0001", "0002") })
	one("version-differs", 2, "version of state.6.bin is 2.", func(d *draft) { d.splice(part6, versionAt, "0001", "0002") })
	one("wrong-magic", 2, "The magic of code.bin is ETHCODEX.", func(d *draft) { d.splice(code, 7, "53", "58") })
	add(vector, "account-count-over-bound", []int{2, 4}, "accountCount of state.6.bin is 7, above (194 - 32) / 25."+countsToo+streamed, func(d *draft) {
		d.count(part6, part6Counts, 7)
	})
	add(vector, "hostile-slot-count", []int{2, 4}, "partSlotCount of state.6.bin is 2^64 - 1."+countsToo+streamed, func(d *draft) {
		d.count(part6, part6Counts+8, 1<<64-1)
	})
	add(vector, "code-count-over-bound", []int{2, 4}, "codeCount is 2, above (71 - 32) / 35."+countsToo+streamed, func(d *draft) {
		d.count(code, codeCountsAt, 2)
	})

	add(vector, "code-bytes-over-bound", []int{2, 4}, "codeBytes is 6, above 71 - 32 - 34."+countsToo+streamed, func(d *draft) {
		d.count(code, codeCountsAt+8, 6)
	})

	one("unknown-kind", 3, "kind of the second account is 3; stateRoot stays, as kind 3 gives no state.", func(d *draft) { d.splice(part6, eoaKindAt, "00", "03") })
	one("non-minimal-uint", 3, "nonce of the first account has a leading zero byte.", func(d *draft) {
		d.splice(part6, nonceAt, "0101", "020001")
	})
	one("uint-wider-than-field", 3, "nonce of the first account has 9 bytes; stateRoot stays that of nonce 1.", func(d *draft) {
		d.splice(part6, nonceAt, "0101", "09010000000000000001")
	})
	one("empty-account", 3, "The second account has nonce 0, balance 0 and no code; stateRoot covers it.", func(d *draft) {
		d.splice(part6, eoaNonceAt, "0101 080de0b6b3a7640000", "00 00")
		d.stateRoot(stateRoot(emptied))
	})
	one("zero-slot-value", 3, "The value of the first slot is zero; stateRoot is that of the state without the slot.", func(d *draft) {
		d.splice(part6, value0At, "0101", "00")
		d.stateRoot(stateRoot(withoutSlot0))
	})
	one("account-order", 3, "The two accounts of state.6.bin change places.", func(d *draft) {
		d.records(part6, firstEntry, eoaAt, part6Counts)
	})
	one("slot-order", 3, "The two slots of the first account change places.", func(d *draft) {
		d.records(part6, slotCountAt+2, slot1At, eoaAt)
	})
	one("account-in-the-wrong-part", 3, "state.5.bin and state.6.bin change contents, one of them empty.", func(d *draft) {
		five, six := d.files["state.5.bin"], d.files[part6]
		d.put("state.5.bin", six)
		d.put(part6, five)
	})
	add(amsterdam, "non-empty-parts-swapped", []int{3}, full[0]+" and "+full[1]+" change contents.", func(d *draft) {
		a, b := d.files[full[0]], d.files[full[1]]
		d.put(full[0], b)
		d.put(full[1], a)
	})
	add(vector, "entries-cut-off", []int{3, 4}, "The second account is removed, the trailer counts stay, bytes is the new size; stateRoot is that of the first account."+streamed+" The counts differ too.", func(d *draft) {
		content := d.files[part6]
		d.put(part6, slices.Concat(content[:eoaAt], content[part6Counts:]))
		d.stateRoot(stateRoot(contractOnly))
	})
	add(vector, "slot-count-over-bound", []int{3, 4}, "slotCount of the first account and partSlotCount are 3; the file has room for 2 such slots. A third slot is not there, so an entry is cut off too; stateRoot stays."+streamed, func(d *draft) {
		d.splice(part6, slotCountAt, "0102", "0103")
		d.count(part6, part6Counts+8, 3)
	})
	add(amsterdam, "code-order", []int{3}, "The first two entries of code.bin change places.", func(d *draft) {
		at := codeRecords(d.files[code])
		d.records(code, at[0], at[1], at[2])
	})
	one("code-hash", 3, "One byte of the code differs, and codeHash stays.", func(d *draft) {
		d.splice(code, codeByteAt, "55", "56")
	})
	one("designator-in-code-file", 3, "The code of the first account is a delegation designator, in code.bin and referenced with kind 1; stateRoot covers it.", func(d *draft) {
		d.put(code, codeFile(delegation))
		d.splice(part6, codeHashAt, hex.EncodeToString(crypto.Keccak256(body)), hex.EncodeToString(crypto.Keccak256(delegation)))
		d.splice(part6, codeSizeAt, "0105", "0117")
		d.stateRoot(stateRoot(delegated))
	})
	add(vector, "code-length-over-bound", []int{3, 4}, "codeLen is 6 and 5 bytes are left before the trailer. The entry is cut off too, and codeSize of the first account stays 5."+streamed, func(d *draft) {
		d.splice(code, codeLenAt, "0105", "0106")
	})

	add(vector, "code-size-zero", []int{3, 5}, "codeSize of the first account is 0: below its range (check 3) and not the size of the code (check 5).", func(d *draft) {
		d.splice(part6, codeSizeAt, "0105", "00")
	})
	add(vector, "code-size-above-the-limit", []int{3, 5}, "codeSize of the first account is 2^24 + 1: above its range (check 3) and not the size of the code (check 5).", func(d *draft) {
		d.splice(part6, codeSizeAt, "0105", "0401000001")
	})
	add(vector, "code-length-above-the-limit", []int{3, 4}, "codeLen is 2^24 + 1. The entry is cut off too, and codeSize of the first account stays 5."+streamed, func(d *draft) {
		d.splice(code, codeLenAt, "0105", "0401000001")
	})

	one("part-slot-count-high", 4, "partSlotCount of state.6.bin is 3.", func(d *draft) { d.count(part6, part6Counts+8, 3) })
	add(vector, "account-count-high", []int{3, 4}, "accountCount of state.6.bin is 3. The third entry is cut off (check 3) and the counts differ (check 4).", func(d *draft) {
		d.count(part6, part6Counts, 3)
	})
	one("account-count-low", 4, "accountCount of state.6.bin is 1. The second account is then left over, and stateRoot stays that of both.", func(d *draft) { d.count(part6, part6Counts, 1) })
	one("code-bytes-low", 4, "codeBytes of code.bin is 4.", func(d *draft) { d.count(code, codeCountsAt+8, 4) })
	one("wrong-crc", 4, "The last byte of the crc of state.6.bin differs.", func(d *draft) {
		d.files[part6][len(d.files[part6])-1] ^= 1
	})
	one("wrong-code-crc", 4, "The last byte of the crc of code.bin differs.", func(d *draft) {
		d.files[code][len(d.files[code])-1] ^= 1
	})
	one("wrong-digest", 4, "digest of state.6.bin in the manifest differs.", func(d *draft) {
		d.claim(part6, func(sum map[string]any) { sum["digest"] = common.Hash{1} })
	})

	one("code-named-by-no-account", 5, "code.bin holds a second code.", func(d *draft) {
		d.put(code, codeFile(body, []byte{0x60}))
	})
	one("reference-without-code", 5, "code.bin holds no entry.", func(d *draft) { d.put(code, codeFile()) })
	one("code-size-differs", 5, "codeSize of the first account is 6 and the code has 5 bytes.", func(d *draft) {
		d.splice(part6, codeSizeAt, "0105", "0106")
	})

	for _, c := range []struct {
		name, change string
		edit         func(m map[string]any)
	}{
		{"wrong-format", `format is "eth-state".`, func(m map[string]any) { m["format"] = "eth-state" }},
		{"missing-member", "The manifest has no trie.", func(m map[string]any) { delete(m, "trie") }},
		{"unknown-member", "The manifest holds the member extra.", func(m map[string]any) { m["extra"] = 1 }},
		{"fifteen-parts", "parts has 15 objects.", func(m map[string]any) { m["parts"] = m["parts"].([]any)[:15] }},
		{"unknown-part-member", "parts[6] holds the member name.", func(m map[string]any) {
			m["parts"].([]any)[6].(map[string]any)["name"] = part6
		}},
		{"generator-not-an-object", "generator is an array.", func(m map[string]any) { m["generator"] = []any{} }},
	} {
		one(c.name, 1, c.change, func(d *draft) { d.manifest(c.edit) })
	}
	one("invalid-utf-8", 1, "A generator string holds a byte that is not UTF-8.", func(d *draft) {
		d.text(`"gen-artifact-fixture"`, "\"\xff\"")
	})
	add(vector, "version-2-in-the-manifest", []int{1, 2}, "version is 2 in the manifest only. A reader that compares the version of a data file with the manifest can report check 2.", func(d *draft) {
		d.manifest(func(m map[string]any) { m["version"] = 2 })
	})
	add(vector, "version-2", []int{1, 2}, "version is 2 in the manifest and in all 17 data files. A reader that requires 1 in a data file can report check 2.", func(d *draft) {
		for _, name := range ga.DataNames() {
			d.splice(name, versionAt, "0001", "0002")
		}
		d.manifest(func(m map[string]any) { m["version"] = 2 })
	})

	blobSchedule := func(c map[string]any) map[string]any { return c["blobSchedule"].(map[string]any) }
	prague := func(name string, v any) func(map[string]any) {
		return func(c map[string]any) { blobSchedule(c)["prague"].(map[string]any)[name] = v }
	}
	power := func(bits uint) json.Number { return json.Number(new(big.Int).Lsh(big.NewInt(1), bits).String()) }
	for _, c := range []struct {
		name, change string
		edit         func(c map[string]any)
	}{
		{"null-config-member", "config.osakaTime is null", func(c map[string]any) { c["osakaTime"] = nil }},
		{"missing-config-member", "config has no londonBlock", func(c map[string]any) { delete(c, "londonBlock") }},
		{"chain-id-zero", "config.chainId is 0", func(c map[string]any) { c["chainId"] = 0 }},
		{"chain-id-too-wide", "config.chainId is 2^256", func(c map[string]any) { c["chainId"] = power(256) }},
		{"fixed-fork-not-zero", "config.londonBlock is 1", func(c map[string]any) { c["londonBlock"] = 1 }},
		{"bpo1-without-osaka", "config holds bpo1Time, with its blobSchedule entry, and no osakaTime", func(c map[string]any) {
			c["bpo1Time"] = 0
			blobSchedule(c)["bpo1"] = blob(10, 15, 8346193)
		}},
		{"amsterdam-without-osaka", "config holds amsterdamTime 1, after the block, and no osakaTime", func(c map[string]any) { c["amsterdamTime"] = 1 }},
		{"blob-target-above-max", "target of the prague blob entry is 10, above max 9", prague("target", 10)},
		{"blob-target-zero", "target of the prague blob entry is 0", prague("target", 0)},
		{"blob-max-too-wide", "max of the prague blob entry is 2^32", prague("max", power(32))},
		{"blob-fraction-too-wide", "baseFeeUpdateFraction of the prague blob entry is 2^64", prague("baseFeeUpdateFraction", power(64))},
		{"blob-entry-missing", "blobSchedule has no prague entry", func(c map[string]any) { delete(blobSchedule(c), "prague") }},
		{"blob-entry-extra", "blobSchedule holds a bpo1 entry and config has no bpo1Time", func(c map[string]any) {
			blobSchedule(c)["bpo1"] = blob(10, 15, 8346193)
		}},
	} {
		one(c.name, 1, c.change+"; configDigest is that of the new config.", func(d *draft) { d.config(c.edit) })
	}

	filled := func(n int) []byte { return bytes.Repeat([]byte{0x11}, n) }
	quantity := big.NewInt
	wide := func(bits uint) *big.Int { return new(big.Int).Lsh(big.NewInt(1), bits) }
	for _, c := range []struct {
		name, member, what string
		value              any
	}{
		{"other-parent-hash", "parentHash", "is not the zero hash", filled(32)},
		{"other-ommers-hash", "sha3Uncles", "is not the hash of the empty ommer list", filled(32)},
		{"other-transactions-root", "transactionsRoot", "is not the empty trie root", filled(32)},
		{"other-receipts-root", "receiptsRoot", "is not the empty trie root", filled(32)},
		{"other-difficulty", "difficulty", "is 1", quantity(1)},
		{"other-number", "number", "is 1", quantity(1)},
		{"other-gas-used", "gasUsed", "is 1", quantity(1)},
		{"other-nonce", "nonce", "is not zero", filled(8)},
		{"other-withdrawals-root", "withdrawalsRoot", "is not the empty trie root", filled(32)},
		{"other-blob-gas-used", "blobGasUsed", "is 1", quantity(1)},
		{"other-parent-beacon-root", "parentBeaconBlockRoot", "is not the zero hash", filled(32)},
		{"other-requests-hash", "requestsHash", "is not the hash of no requests", filled(32)},
		{"gas-limit-too-low", "gasLimit", "is 4999", quantity(4999)},
		{"gas-limit-too-high", "gasLimit", "is 2^63", wide(63)},
		{"extra-data-too-long", "extraData", "has 33 bytes", filled(33)},
		{"miner-too-short", "miner", "has 19 bytes", filled(19)},
		{"mix-hash-too-long", "mixHash", "has 33 bytes", filled(33)},
		{"timestamp-too-wide", "timestamp", "is 2^64", wide(64)},
		{"base-fee-too-wide", "baseFeePerGas", "is 2^256", wide(256)},
	} {
		one(c.name, 1, "header."+c.member+" "+c.what+"; header.hash covers it.", func(d *draft) { d.member(c.member, c.value) })
	}
	add(amsterdam, "other-access-list-hash", []int{1}, "header.blockAccessListHash is not the hash of the empty list.", func(d *draft) {
		d.member("blockAccessListHash", filled(32))
	})
	one("quantity-with-a-leading-zero", 1, `header.gasUsed is written "0x00".`, func(d *draft) {
		d.header(func(h map[string]any) { h["gasUsed"] = "0x00" })
	})
	one("hash-with-zero-state-root", 1, "header.stateRoot is zero and header.hash stays: it is the hash with the computed root.", func(d *draft) {
		d.header(func(h map[string]any) { h["stateRoot"] = common.Hash{} })
	})

	insert := func(d *draft, name string, at, cut int, add ...[]byte) {
		content := d.files[name]
		d.put(name, slices.Concat(content[:at], slices.Concat(add...), content[at+cut:]))
	}
	trailer := func(d *draft, name string, first, second uint64) {
		end := len(d.files[name])
		d.count(name, end-20, first)
		d.count(name, end-12, second)
	}
	for _, c := range []struct {
		name, change string
		checks       []int
		edit         func(d *draft)
	}{
		{"account-twice", "The second account of state.6.bin is there twice; accountCount is 3.", []int{3}, func(d *draft) {
			insert(d, part6, part6Counts, 0, d.files[part6][eoaAt:part6Counts])
			trailer(d, part6, 3, 2)
		}},
		{"slot-twice", "The first account has its first slot twice and not its second; stateRoot is that of the one slot.", []int{3}, func(d *draft) {
			insert(d, part6, slot1At, eoaAt-slot1At, d.files[part6][slotCountAt+2:slot1At])
			d.stateRoot(stateRoot(withoutSlot1))
		}},
		{"code-twice", "code.bin holds its code twice; the trailer counts both.", []int{3}, func(d *draft) {
			insert(d, code, codeCountsAt, 0, d.files[code][firstEntry:codeCountsAt])
			trailer(d, code, 2, 10)
		}},
		{"empty-account-with-slots", "The second account has nonce 0, balance 0, no code and one slot; partSlotCount and stateRoot cover it.", []int{3}, func(d *draft) {
			insert(d, part6, eoaNonceAt, part6Counts-eoaNonceAt, unhex("00 00 00 0101"), d.files[part6][slotCountAt+2:value0At+2])
			trailer(d, part6, 2, 3)
			d.stateRoot(stateRoot(emptiedWithSlot))
		}},
		{"code-length-zero", "codeLen is 0 and the code bytes stay. codeBytes is 0, so that the bound of check 2 holds. The 5 bytes are then left over, and codeSize of the first account stays 5.", []int{3}, func(d *draft) {
			insert(d, code, codeLenAt, 2, []byte{0})
			trailer(d, code, 1, 0)
		}},
		{"delegation-record-cut-off", "The second account has kind 2 and 10 of the 20 bytes of its target, then the trailer; stateRoot stays.", []int{3}, func(d *draft) {
			insert(d, part6, eoaKindAt, part6Counts-eoaKindAt, []byte{ga.KindDelegation}, bytes.Repeat([]byte{0x22}, 10))
		}},
		{"slot-count-above-trailer", "partSlotCount of state.6.bin is 1 and the first account has 2 slots." + countsToo + streamed, []int{3, 4}, func(d *draft) {
			trailer(d, part6, 2, 1)
		}},
		{"accounts-left-over-bound", "state.6.bin holds the second account and 17 zero bytes, and accountCount is 2: one more account needs 25 bytes. code.bin is empty and stateRoot is that of the second account. The zero bytes are a cut off entry too." + streamed, []int{3, 4}, func(d *draft) {
			insert(d, part6, firstEntry, part6Counts-firstEntry, d.files[part6][eoaAt:part6Counts], make([]byte, 17))
			trailer(d, part6, 2, 0)
			d.put(code, codeFile())
			d.stateRoot(stateRoot(accounts[1:]))
		}},
		{"codes-left-over-bound", "The code of the first account has 40 bytes and fills code.bin, and codeCount is 2: one more code needs 35 bytes. codeBytes is 5, so that the bound of check 2 holds; stateRoot covers the new code." + countsToo + streamed, []int{3, 4}, func(d *draft) {
			d.put(code, codeFile(long))
			trailer(d, code, 2, 5)
			d.splice(part6, codeHashAt, hex.EncodeToString(crypto.Keccak256(body)), hex.EncodeToString(crypto.Keccak256(long)))
			d.splice(part6, codeSizeAt, "0105", "0128")
			d.stateRoot(stateRoot(longCoded))
		}},
	} {
		add(vector, c.name, c.checks, c.change, c.edit)
	}
	one("wrong-code-digest", 4, "digest of code.bin in the manifest differs.", func(d *draft) {
		d.claim(code, func(sum map[string]any) { sum["digest"] = common.Hash{1} })
	})

	one("wrong-state-root", 6, "header.stateRoot differs from the state; header.hash is that of the new header.", func(d *draft) {
		d.stateRoot(common.Hash{1})
	})
	one("changed-slot-value", 6, "The value of the first slot is 2.", func(d *draft) { d.splice(part6, value0At, "0101", "0102") })
	one("wrong-block-hash", 7, "header.hash is not the hash of the header.", func(d *draft) {
		d.header(func(h map[string]any) { h["hash"] = common.Hash{1} })
	})
	return out
}
