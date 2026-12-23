package genesisartifact_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"

	ga "github.com/ethereum/state-actor/internal/genesisartifact"
)

type obj = map[string]any

var (
	two32  = new(big.Int).Lsh(big.NewInt(1), 32)
	two63  = new(big.Int).Lsh(big.NewInt(1), 63)
	two64  = new(big.Int).Lsh(big.NewInt(1), 64)
	two256 = new(big.Int).Lsh(big.NewInt(1), 256)
)

func num(v any) json.Number { return json.Number(fmt.Sprint(v)) }

func less(v *big.Int) json.Number { return num(new(big.Int).Sub(v, big.NewInt(1))) }

func manifest(t *testing.T, fork string) ga.Manifest {
	t.Helper()
	g := synthetic(t, fork)
	config, err := ga.ConfigFromChain(g.Config, common.HexToAddress(deposit))
	require.NoError(t, err)
	header, err := ga.HeaderFrom(built(t, fork, types.EmptyRootHash))
	require.NoError(t, err)
	hash := header.BlockHash(common.Hash{})
	header.Hash = &hash
	m := ga.Manifest{
		Config:    config,
		Header:    header,
		Code:      ga.FileSum{Bytes: 71, Digest: common.Hash{1}},
		Generator: obj{"name": "state-actor", "seed": num(1), "args": []any{}},
	}
	for i := range m.Parts {
		m.Parts[i] = ga.FileSum{Bytes: uint64(32 + i), Digest: common.Hash{byte(i)}}
	}
	return m
}

func encoded(t *testing.T, fork string) []byte {
	t.Helper()
	raw, err := manifest(t, fork).Encode()
	require.NoError(t, err)
	return raw
}

func edited(t *testing.T, raw []byte, edit func(m obj)) []byte {
	t.Helper()
	m := object(t, raw)
	edit(m)
	out, err := json.Marshal(m)
	require.NoError(t, err)
	return out
}

func member(m obj, path string) (obj, string) {
	names := strings.Split(path, ".")
	for _, name := range names[:len(names)-1] {
		m = m[name].(obj)
	}
	return m, names[len(names)-1]
}

func set(path string, v any) func(obj) {
	return func(m obj) {
		parent, name := member(m, path)
		parent[name] = v
	}
}

func drop(paths ...string) func(obj) {
	return func(m obj) {
		for _, path := range paths {
			parent, name := member(m, path)
			delete(parent, name)
		}
	}
}

func all(edits ...func(obj)) func(obj) {
	return func(m obj) {
		for _, edit := range edits {
			edit(m)
		}
	}
}

func redigest(m obj) { m["configDigest"] = ga.Config(m["config"].(obj)).Digest().Hex() }

func refused(t *testing.T, raw []byte, want string) *ga.Violation {
	t.Helper()
	m, err := ga.ParseManifest(raw)
	var v *ga.Violation
	require.ErrorAs(t, err, &v)
	require.Nil(t, m)
	require.Equal(t, 1, v.Check)
	require.Equal(t, "manifest.json", v.File)
	require.Contains(t, v.Reason, want)
	return v
}

type edit struct {
	name string
	do   func(obj)
	want string
}

func refusals(t *testing.T, fork string, tests []edit) {
	t.Helper()
	raw := encoded(t, fork)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			refused(t, edited(t, raw, tt.do), tt.want)
		})
	}
}

func accepted(t *testing.T, fork string, edits map[string]func(obj)) {
	t.Helper()
	raw := encoded(t, fork)
	for name, do := range edits {
		t.Run(name, func(t *testing.T) {
			_, err := ga.ParseManifest(edited(t, raw, do))
			require.NoError(t, err)
		})
	}
}

func TestManifestRoundTrip(t *testing.T) {
	for _, fork := range []string{"prague", "osaka", "amsterdam"} {
		t.Run(fork, func(t *testing.T) {
			want := manifest(t, fork)
			raw, err := want.Encode()
			require.NoError(t, err)
			got, err := ga.ParseManifest(raw)
			require.NoError(t, err)
			require.Equal(t, &want, got)
			again, err := got.Encode()
			require.NoError(t, err)
			require.Equal(t, string(raw), string(again))
		})
	}

	bare := manifest(t, "osaka")
	bare.Generator = nil
	raw, err := bare.Encode()
	require.NoError(t, err)
	require.NotContains(t, string(raw), "generator")
	got, err := ga.ParseManifest(raw)
	require.NoError(t, err)
	require.Equal(t, &bare, got)

	bare.Generator = obj{}
	raw, err = bare.Encode()
	require.NoError(t, err)
	require.Contains(t, string(raw), `"generator":{}`)
}

func keys(t *testing.T, raw []byte) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	_, err := dec.Token()
	require.NoError(t, err)
	var names []string
	for dec.More() {
		name, err := dec.Token()
		require.NoError(t, err)
		names = append(names, name.(string))
		var skip json.RawMessage
		require.NoError(t, dec.Decode(&skip))
	}
	return names
}

func TestEncodeOrder(t *testing.T) {
	raw := encoded(t, "amsterdam")
	require.Equal(t, []string{"format", "version", "trie", "config", "configDigest", "header", "code", "parts", "generator"}, keys(t, raw))
	var parts struct{ Header json.RawMessage }
	require.NoError(t, json.Unmarshal(raw, &parts))
	require.Equal(t, []string{
		"parentHash", "sha3Uncles", "miner", "stateRoot", "transactionsRoot", "receiptsRoot", "logsBloom",
		"difficulty", "number", "gasLimit", "gasUsed", "timestamp", "extraData", "mixHash", "nonce", "baseFeePerGas",
		"withdrawalsRoot", "blobGasUsed", "excessBlobGas", "parentBeaconBlockRoot", "requestsHash",
		"blockAccessListHash", "slotNumber", "hash",
	}, keys(t, parts.Header))
}

func TestEncodeRefusesInvalid(t *testing.T) {
	m := manifest(t, "osaka")
	m.Header, _ = ga.HeaderFrom(built(t, "osaka", common.Hash{}))
	m.Header.Hash = &common.Hash{1}
	raw, err := m.Encode()
	require.ErrorContains(t, err, "header.hash: present while stateRoot is zero")
	require.Nil(t, raw)

	m.Header.Hash = nil
	_, err = m.Encode()
	require.NoError(t, err)

	m.Code.Bytes = 31
	_, err = m.Encode()
	require.ErrorContains(t, err, "code.bytes: 31 is below 32")

	_, err = ga.Manifest{}.Encode()
	require.ErrorContains(t, err, "config: null is not an object")
}

func TestManifestMembers(t *testing.T) {
	var tests []edit
	for _, name := range []string{"format", "version", "trie", "config", "configDigest", "header", "code", "parts"} {
		tests = append(tests, edit{"no " + name, drop(name), "manifest." + name + ": missing"})
	}
	parts := func(change func([]any) []any) func(obj) {
		return func(m obj) { m["parts"] = change(m["parts"].([]any)) }
	}
	part3 := func(change func(obj)) func(obj) {
		return func(m obj) { change(m["parts"].([]any)[3].(obj)) }
	}
	digest31 := "0x" + strings.Repeat("00", 31)
	refusals(t, "osaka", append(tests,
		edit{"unknown", set("extra", num(1)), "manifest.extra: unknown member with value 1"},
		edit{"format", set("format", "state"), `format: "state" is not "eth-genesis-state"`},
		edit{"version 2", set("version", num(2)), "version: 2 is not 1"},
		edit{"version string", set("version", "1"), `version: "1" is not 1`},
		edit{"trie pbt", set("trie", "pbt"), `trie: "pbt" is not "mpt"`},
		edit{"trie eip7864", set("trie", "eip7864"), `trie: "eip7864" is not "mpt"`},
		edit{"config array", set("config", []any{}), "config: [] is not an object"},
		edit{"wrong digest", set("configDigest", common.Hash{1}.Hex()), "configDigest: 0x01"},
		edit{"short digest", set("configDigest", digest31), "configDigest: "},
		edit{"header null", set("header", nil), "header: null is not an object"},
		edit{"code number", set("code", num(1)), "code: 1 is not an object"},
		edit{"no code bytes", drop("code.bytes"), "code.bytes: missing"},
		edit{"no code digest", drop("code.digest"), "code.digest: missing"},
		edit{"code extra", set("code.name", "x"), "code.name: unknown member"},
		edit{"code bytes low", set("code.bytes", num(31)), "code.bytes: 31 is below 32"},
		edit{"code bytes high", set("code.bytes", num(two63)), "does not fit 63 bits"},
		edit{"code bytes string", set("code.bytes", "32"), `code.bytes: "32" is not a non-negative integer`},
		edit{"code digest short", set("code.digest", digest31), "code.digest: "},
		edit{"15 parts", parts(func(p []any) []any { return p[:15] }), "parts: not an array of 16 objects"},
		edit{"17 parts", parts(func(p []any) []any { return append(p, p[0]) }), "parts: not an array of 16 objects"},
		edit{"parts object", set("parts", obj{}), "parts: not an array of 16 objects"},
		edit{"part bytes", part3(func(p obj) { p["bytes"] = num(31) }), "parts[3].bytes: 31 is below 32"},
		edit{"part extra", part3(func(p obj) { p["x"] = num(1) }), "parts[3].x: unknown member"},
		edit{"generator array", set("generator", []any{}), "generator: [] is not an object"},
		edit{"generator null", set("generator", nil), "generator: null is not an object"},
	))
	accepted(t, "osaka", map[string]func(obj){
		"no generator":      drop("generator"),
		"smallest code":     set("code.bytes", num(32)),
		"largest code":      set("code.bytes", less(two63)),
		"free generator":    set("generator", obj{"a": nil, "b": json.Number("-1.5e3"), "c": []any{json.Number("-0"), obj{"d": true}}}),
		"uppercase digests": func(m obj) { m["configDigest"] = "0x" + strings.ToUpper(m["configDigest"].(string)[2:]) },
	})
}

func replaced(t *testing.T, raw []byte, old, new string) []byte {
	t.Helper()
	require.Contains(t, string(raw), old)
	return bytes.Replace(raw, []byte(old), []byte(new), 1)
}

func TestManifestJSON(t *testing.T) {
	raw := encoded(t, "osaka")
	name := func(v string) []byte { return replaced(t, raw, `"name":"state-actor"`, `"name":`+v) }
	after := func(prefix string) int64 {
		require.Contains(t, string(raw), prefix)
		return int64(bytes.Index(raw, []byte(prefix)) + len(prefix))
	}
	value := after(`"name":`)
	tests := []struct {
		name string
		raw  []byte
		want string
		at   int64
	}{
		{"byte order mark", append([]byte("\xef\xbb\xbf"), raw...), "byte order mark", 0},
		{"data after the value", append(bytes.Clone(raw), "{}"...), "not one JSON value", int64(len(raw))},
		{"cut off", raw[:len(raw)-1], "not one JSON value", int64(len(raw) - 2)},
		{"leading zero", replaced(t, raw, `"version":1`, `"version":01`), "not one JSON value", after(`"version":`) + 1},
		{"empty", nil, "not one JSON value", -1},
		{"top array", []byte("[]"), "manifest: [] is not an object", -1},
		{"repeat at top", replaced(t, raw, `"trie":"mpt"`, `"trie":"mpt","trie":"mpt"`), `repeated member "trie"`, after(`"trie":"mpt",`)},
		{"repeat in config", replaced(t, raw, `"chainId":1337`, `"chainId":1,"chainId":1337`), `repeated member "chainId"`, after(`"config":{`) + int64(bytes.Index(raw[after(`"config":{`):], []byte(`"chainId"`))) + int64(len(`"chainId":1,`))},
		{"repeat in header", replaced(t, raw, `"number":"0x0"`, `"number":"0x0", "number":"0x0"`), `repeated member "number"`, after(`"number":"0x0",`) + 1},
		{"repeat in part", replaced(t, raw, `"bytes":35`, `"bytes":35,"bytes":35`), `repeated member "bytes"`, after(`"bytes":35,`)},
		{"repeat in generator", name(`{"a":[{"b":1,"b":2}]}`), `repeated member "b"`, value + int64(len(`{"a":[{"b":1,`))},
		{"repeat by escape", name(`1,"n\u0061me":2`), `repeated member "name"`, value + int64(len(`1,`))},
		{"invalid UTF-8", name("\"\xff\""), "invalid UTF-8", value + 1},
		{"encoded surrogate", name("\"\xed\xa0\x80\""), "invalid UTF-8", value + 1},
		{"lone high surrogate", name(`"\ud800"`), "lone surrogate", value + 1},
		{"lone low surrogate", name(`"\udc00"`), "lone surrogate", value + 1},
		{"high then letter", name(`"\ud800\u0041"`), "lone surrogate", value + 1},
		{"high then high", name(`"\ud800\ud800"`), "lone surrogate", value + 1},
		{"surrogate after another escape", name(`"\n\ud800"`), "lone surrogate", value + 3},
		{"high then an escape that is no code unit", name(`"\ud800\ndc00"`), "lone surrogate", value + 1},
		{"surrogate in a name", name(`{"\ud800":1}`), "lone surrogate", value + 2},
		{"surrogate as the whole text", []byte(`"\ud800"`), "lone surrogate", 1},
		{"escaped noncharacter", name(`"\ufffe"`), "noncharacter U+FFFE", value + 1},
		{"noncharacter pair", name(`"\udbff\udfff"`), "noncharacter U+10FFFF", value + 1},
		{"literal noncharacter", name("\"\ufdd0\""), "noncharacter U+FDD0", value + 1},
		{"last noncharacter of the block", name("\"\ufdef\""), "noncharacter U+FDEF", value + 1},
		{"negative", replaced(t, raw, `"chainId":1337`, `"chainId":-1`), "number -1 is not", after(`"chainId":`)},
		{"fraction", replaced(t, raw, `"version":1`, `"version":1.0`), "number 1.0 is not", after(`"version":`)},
		{"exponent", replaced(t, raw, `"bytes":71`, `"bytes":71e0`), "number 71e0 is not", after(`"code":{"bytes":`)},
		{"minus zero", replaced(t, raw, `"londonBlock":0`, `"londonBlock": -0`), "number -0 is not", after(`"londonBlock":`) + 1},
		{"number in a nested generator name", replaced(t, raw, `"version":1`, `"version":{"generator":-1}`), "number -1 is not", after(`"version":`) + int64(len(`{"generator":`))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.at, refused(t, tt.raw, tt.want).Offset)
		})
	}

	for label, v := range map[string]string{
		"surrogate pair":            `"\ud83d\ude00"`,
		"escaped backslash":         `"\\ud800"`,
		"quote then text":           `"\"ud800"`,
		"replacement character":     `"\ufffd"`,
		"below the noncharacters":   `"\ufdcf"`,
		"above the noncharacters":   `"\ufdf0"`,
		"literal multibyte":         "\"é€😀\"",
		"literal replacement":       "\"\ufffd\"",
		"escaped control character": `"\u0000"`,
	} {
		t.Run(label, func(t *testing.T) {
			_, err := ga.ParseManifest(name(v))
			require.NoError(t, err)
		})
	}

	var pretty bytes.Buffer
	require.NoError(t, json.Indent(&pretty, edited(t, raw, func(obj) {}), "", "\t"))
	got, err := ga.ParseManifest(append([]byte(" \r\n"), pretty.Bytes()...))
	require.NoError(t, err)
	want, err := ga.ParseManifest(raw)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestEncodeKeepsGeneratorStrings(t *testing.T) {
	want := manifest(t, "osaka")
	want.Generator = obj{"args": []any{"--db=/tmp/\xff"}}
	raw, err := want.Encode()
	if err != nil {
		return
	}
	got, err := ga.ParseManifest(raw)
	require.NoError(t, err)
	require.Equal(t, want.Generator, got.Generator, "Encode returned no error and changed the generator")
}

func TestDeepGeneratorIsNoViolation(t *testing.T) {
	const depth = 10_000
	raw := replaced(t, encoded(t, "osaka"), `"name":"state-actor"`,
		`"name":`+strings.Repeat("[", depth)+strings.Repeat("]", depth))
	_, err := ga.ParseManifest(raw)
	var v *ga.Violation
	require.False(t, errors.As(err, &v), "a manifest that meets spec 8.2 to 8.6 is judged invalid: %v", err)
}

func TestEncodeRefusesLossyStrings(t *testing.T) {
	for name, generator := range map[string]obj{
		"value":       {"args": []any{"--db=/tmp/\xff"}},
		"member name": {"a\xff": num(1)},
		"nested":      {"a": []string{"ok", "\xed\xa0\x80"}},
		"in a struct": {"a": &struct{ B [1]string }{[1]string{"\xff"}}},
	} {
		t.Run(name, func(t *testing.T) {
			m := manifest(t, "osaka")
			m.Generator = generator
			raw, err := m.Encode()
			require.ErrorContains(t, err, "not valid UTF-8")
			require.Nil(t, raw)
		})
	}
	m := manifest(t, "osaka")
	m.Generator = obj{"args": []any{"\ufffd", `\ufffd`, `\\ufffd`, "a\nb<>&\u2028"}}
	raw, err := m.Encode()
	require.NoError(t, err)
	got, err := ga.ParseManifest(raw)
	require.NoError(t, err)
	require.Equal(t, m.Generator, got.Generator)
}

func TestNestingLimit(t *testing.T) {
	nested := func(depth int) []byte {
		return replaced(t, encoded(t, "osaka"), `"name":"state-actor"`,
			`"name":`+strings.Repeat("[", depth)+strings.Repeat("]", depth))
	}
	_, err := ga.ParseManifest(nested(9_998))
	require.NoError(t, err)
	m, err := ga.ParseManifest(nested(9_999))
	require.ErrorContains(t, err, "exceeded max depth")
	require.ErrorContains(t, err, "manifest.json: ")
	require.Nil(t, m)
}

func TestViolationText(t *testing.T) {
	require.Equal(t, "check 3: state.6.bin at byte 12: empty account",
		(&ga.Violation{Check: 3, File: "state.6.bin", Offset: 12, Reason: "empty account"}).Error())
	require.Equal(t, "check 1: manifest.json: trie",
		(&ga.Violation{Check: 1, File: "manifest.json", Offset: -1, Reason: "trie"}).Error())
}

var forkTimes = []string{"osakaTime", "bpo1Time", "bpo2Time", "amsterdamTime", "bpo3Time", "bpo4Time", "bpo5Time"}

func blobs() obj { return obj{"target": num(1), "max": num(2), "baseFeeUpdateFraction": num(3)} }

func allForks(times ...uint64) func(obj) {
	return func(m obj) {
		c := m["config"].(obj)
		for i, name := range forkTimes {
			c[name] = num(times[i])
			if fork, ok := strings.CutSuffix(name, "Time"); ok && strings.HasPrefix(fork, "bpo") {
				c["blobSchedule"].(obj)[fork] = blobs()
			}
		}
	}
}

func inactiveAmsterdam(m obj) {
	drop("header.blockAccessListHash", "header.slotNumber")(m)
}

func TestConfigRules(t *testing.T) {
	config := func(do func(obj)) func(obj) { return all(do, redigest) }
	var tests []edit
	fixed := []string{
		"homesteadBlock", "eip150Block", "eip155Block", "eip158Block", "byzantiumBlock", "constantinopleBlock",
		"petersburgBlock", "istanbulBlock", "berlinBlock", "londonBlock", "terminalTotalDifficulty",
		"shanghaiTime", "cancunTime", "pragueTime",
	}
	for _, name := range fixed {
		path := "config." + name
		tests = append(tests,
			edit{"no " + name, config(drop(path)), path + ": missing"},
			edit{name + " at 1", config(set(path, num(1))), path + ": 1 is not the fixed value 0"})
	}
	for _, name := range []string{"chainId", "depositContractAddress", "blobSchedule"} {
		tests = append(tests, edit{"no " + name, config(drop("config." + name)), "config." + name + ": missing"})
	}
	for _, name := range []string{
		"daoForkBlock", "muirGlacierBlock", "arrowGlacierBlock", "grayGlacierBlock", "mergeNetsplitBlock",
		"eip170Time", "bogotaTime", "binaryTrieTime", "ethash", "clique",
	} {
		tests = append(tests, edit{"unknown " + name, config(set("config."+name, num(0))), "config." + name + ": unknown member"})
	}
	for _, name := range forkTimes {
		path := "config." + name
		tests = append(tests, edit{"wide " + name, config(set(path, num(two64))), path + ": 18446744073709551616 does not fit 64 bits"})
		if name != "osakaTime" {
			tests = append(tests, edit{name + " without osaka", config(all(drop("config.osakaTime"), set(path, num(0)))), path + ": 0 requires osakaTime"})
		}
	}
	for i := 1; i < len(forkTimes); i++ {
		times := []uint64{10, 20, 30, 40, 50, 60, 70}
		times[i] = times[i-1] - 1
		want := fmt.Sprintf("config.%s: %d is before %s %d", forkTimes[i], times[i], forkTimes[i-1], times[i-1])
		tests = append(tests, edit{forkTimes[i] + " out of order", config(all(allForks(times...), inactiveAmsterdam)), want})
	}
	prague := "config.blobSchedule.prague"
	for _, name := range []string{"target", "max", "baseFeeUpdateFraction"} {
		tests = append(tests,
			edit{"no " + name, config(drop(prague + "." + name)), prague + "." + name + ": missing"},
			edit{name + " 0", config(set(prague+"."+name, num(0))), prague + "." + name + ": 0 is below 1"},
			edit{name + " string", config(set(prague+"."+name, "1")), prague + "." + name + `: "1" is not a non-negative integer`})
	}
	upper := "0x00000000219AB540356cbb839cbe05303d7705fa"
	refusals(t, "osaka", append(tests,
		edit{"chainId 0", config(set("config.chainId", num(0))), "config.chainId: 0 is below 1"},
		edit{"wide chainId", config(set("config.chainId", num(two256))), "does not fit 256 bits"},
		edit{"chainId string", config(set("config.chainId", "1337")), `config.chainId: "1337" is not a non-negative integer`},
		edit{"null block", config(set("config.londonBlock", nil)), "config.londonBlock: null is not"},
		edit{"null time", config(set("config.osakaTime", nil)), "config.osakaTime: null is not"},
		edit{"null schedule", config(set("config.blobSchedule", nil)), "config.blobSchedule: null is not an object"},
		edit{"null address", config(set("config.depositContractAddress", nil)), "config.depositContractAddress: null is not data"},
		edit{"uppercase address", config(set("config.depositContractAddress", upper)), "is not lowercase"},
		edit{"short address", config(set("config.depositContractAddress", deposit[:40])), "is not 20 bytes"},
		edit{"address without 0x", config(set("config.depositContractAddress", deposit[2:])), "is not data"},
		edit{"skipped bpo out of order", config(all(set("config.osakaTime", num(5)), set("config.bpo2Time", num(3)))),
			"config.bpo2Time: 3 is before osakaTime 5"},
		edit{"no cancun entry", config(drop("config.blobSchedule.cancun")), "config.blobSchedule.cancun: missing"},
		edit{"no prague entry", config(drop(prague)), prague + ": missing"},
		edit{"no bpo entry", config(set("config.bpo1Time", num(0))), "config.blobSchedule.bpo1: missing"},
		edit{"bpo entry without time", config(set("config.blobSchedule.bpo1", blobs())), "config.blobSchedule.bpo1: unknown member"},
		edit{"osaka entry", config(set("config.blobSchedule.osaka", blobs())), "config.blobSchedule.osaka: unknown member"},
		edit{"entry number", config(set(prague, num(1))), prague + ": 1 is not an object"},
		edit{"entry extra", config(set(prague+".min", num(1))), prague + ".min: unknown member"},
		edit{"target above max", config(set(prague+".target", num(10))), prague + ".target: 10 is above max 9"},
		edit{"wide max", config(set(prague+".max", num(two32))), prague + ".max: 4294967296 does not fit 32 bits"},
		edit{"wide target", config(set(prague+".target", num(two32))), prague + ".target: 4294967296 does not fit 32 bits"},
		edit{"wide fraction", config(set(prague+".baseFeeUpdateFraction", num(two64))), "does not fit 64 bits"},
		edit{"digest of another config", set("config.chainId", num(1)), "is not the digest"},
	))

	accepted(t, "osaka", map[string]func(obj){
		"smallest chainId": config(set("config.chainId", num(1))),
		"largest chainId":  config(set("config.chainId", less(two256))),
		"largest time":     config(set("config.osakaTime", less(two64))),
		"no osaka":         config(drop("config.osakaTime")),
		"equal times":      config(all(allForks(9, 9, 9, 9, 9, 9, 9), inactiveAmsterdam, set("header.timestamp", "0x1"))),
		"rising times":     config(all(allForks(1, 2, 3, 4, 5, 6, 7), set("header.timestamp", "0x3"))),
		"largest blobs": config(set(prague, obj{
			"target": less(two32), "max": less(two32), "baseFeeUpdateFraction": less(two64),
		})),
	})
}

func TestAmsterdamMembers(t *testing.T) {
	const timestamp = 1_700_000_000
	at := func(v uint64) func(obj) { return all(set("config.amsterdamTime", num(v)), redigest) }
	both := "header: blockAccessListHash and slotNumber present is "
	refusals(t, "amsterdam", []edit{
		{"no access list", drop("header.blockAccessListHash"), "present only together"},
		{"no slot number", drop("header.slotNumber"), "present only together"},
		{"neither", inactiveAmsterdam, both + "false, Amsterdam active at block 0 is true"},
		{"activation at the timestamp", all(at(timestamp), inactiveAmsterdam), both + "false"},
		{"activation after the timestamp", at(timestamp + 1), both + "true, Amsterdam active at block 0 is false"},
		{"no amsterdam", all(drop("config.amsterdamTime"), redigest), both + "true"},
	})
	accepted(t, "amsterdam", map[string]func(obj){
		"active at the timestamp": at(timestamp),
		"later":                   all(at(timestamp+1), inactiveAmsterdam),
	})
}

func TestHeaderRules(t *testing.T) {
	var tests []edit
	data := map[string]int{
		"parentHash": 32, "sha3Uncles": 32, "miner": 20, "stateRoot": 32, "transactionsRoot": 32,
		"receiptsRoot": 32, "logsBloom": 256, "mixHash": 32, "nonce": 8, "withdrawalsRoot": 32,
		"parentBeaconBlockRoot": 32, "requestsHash": 32, "blockAccessListHash": 32,
	}
	free := []string{"miner", "stateRoot", "mixHash"}
	for name, width := range data {
		path := "header." + name
		tests = append(tests,
			edit{"long " + name, set(path, "0x"+strings.Repeat("00", width+1)), fmt.Sprintf("is not %d bytes", width)},
			edit{"short " + name, set(path, "0x"+strings.Repeat("00", width-1)), fmt.Sprintf("is not %d bytes", width)})
		if !slices.Contains(free, name) {
			tests = append(tests, edit{"other " + name, set(path, "0x"+strings.Repeat("11", width)), path + ": "})
		}
	}
	for _, name := range []string{"difficulty", "number", "gasUsed", "blobGasUsed"} {
		path := "header." + name
		tests = append(tests, edit{name + " at 1", set(path, "0x1"), path + ": 1 is not the fixed value 0"})
	}
	for _, name := range []string{
		"parentHash", "sha3Uncles", "miner", "stateRoot", "transactionsRoot", "receiptsRoot", "logsBloom",
		"difficulty", "number", "gasLimit", "gasUsed", "timestamp", "extraData", "mixHash", "nonce", "baseFeePerGas",
		"withdrawalsRoot", "blobGasUsed", "excessBlobGas", "parentBeaconBlockRoot", "requestsHash",
	} {
		tests = append(tests, edit{"no " + name, drop("header." + name), "header." + name + ": missing"})
	}
	for label, v := range map[string]any{
		"leading zero": "0x01", "no digits": "0x", "upper prefix": "0X1", "no prefix": "1", "number": num(1), "sign": "0x-1",
	} {
		tests = append(tests, edit{"quantity with " + label, set("header.timestamp", v), "is not a quantity"})
	}
	for label, v := range map[string]any{
		"odd digits": "0x1", "no prefix": "00", "upper prefix": "0X00", "not hex": "0xzz", "number": num(0),
	} {
		tests = append(tests, edit{"data with " + label, set("header.extraData", v), "is not data"})
	}
	refusals(t, "amsterdam", append(tests,
		edit{"unknown", set("header.totalDifficulty", "0x0"), "header.totalDifficulty: unknown member"},
		edit{"null", set("header.miner", nil), "header.miner: null is not data"},
		edit{"gas limit low", set("header.gasLimit", "0x1387"), "header.gasLimit: 4999 is below 5000"},
		edit{"gas limit high", set("header.gasLimit", "0x8000000000000000"), "does not fit 63 bits"},
		edit{"wide timestamp", set("header.timestamp", "0x10000000000000000"), "does not fit 64 bits"},
		edit{"wide excess", set("header.excessBlobGas", "0x10000000000000000"), "does not fit 64 bits"},
		edit{"wide slot number", set("header.slotNumber", "0x10000000000000000"), "does not fit 64 bits"},
		edit{"wide base fee", set("header.baseFeePerGas", "0x1"+strings.Repeat("0", 64)), "is not a quantity of at most 256 bits"},
		edit{"long extra data", set("header.extraData", "0x"+strings.Repeat("00", 33)), "is above 32 bytes"},
		edit{"short hash", set("header.hash", "0x00"), "header.hash: "},
		edit{"hash without a root", set("header.stateRoot", common.Hash{}.Hex()), "header.hash: present while stateRoot is zero"},
	))

	upper := func(path string) func(obj) {
		return func(m obj) {
			parent, name := member(m, path)
			parent[name] = "0x" + strings.ToUpper(parent[name].(string)[2:])
		}
	}
	accepted(t, "amsterdam", map[string]func(obj){
		"no hash":            drop("header.hash"),
		"no root, no hash":   all(set("header.stateRoot", common.Hash{}.Hex()), drop("header.hash")),
		"smallest gas limit": set("header.gasLimit", "0x1388"),
		"largest gas limit":  set("header.gasLimit", "0x7fffffffffffffff"),
		"largest base fee":   set("header.baseFeePerGas", "0x"+strings.Repeat("f", 64)),
		"empty extra data":   set("header.extraData", "0x"),
		"long extra data":    set("header.extraData", "0x"+strings.Repeat("ab", 32)),
		"other free data":    all(set("header.miner", "0x"+strings.Repeat("11", 20)), set("header.mixHash", "0x"+strings.Repeat("11", 32))),
		"uppercase digits":   all(upper("header.sha3Uncles"), upper("header.requestsHash"), upper("header.baseFeePerGas"), upper("header.hash")),
	})
}
