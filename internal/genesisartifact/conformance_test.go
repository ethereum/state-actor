package genesisartifact_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	ga "github.com/ethereum/state-actor/internal/genesisartifact"
)

const conformance = "testdata/conformance"

type fixtureAccount struct {
	Address     common.Address
	Nonce       hexutil.Uint64
	Balance     hexutil.Big
	Kind        byte
	Code        hexutil.Bytes
	CodeHash    common.Hash
	StorageRoot common.Hash
	Slots       []struct {
		Slot  common.Hash
		Value hexutil.Big
	}
}

type fixtureArtifact struct {
	Config       hexutil.Bytes
	ConfigDigest common.Hash
	HeaderRLP    hexutil.Bytes
	StateRoot    common.Hash
	BlockHash    common.Hash
	Accounts     []fixtureAccount
}

type fixtureRejection struct {
	Name, Base, Change string
	Check              []int
	Files              map[string]any
}

type fixtureAnchor struct {
	Name, Artifact            string
	BlockHash, ConfigDigest   *common.Hash
	RequireAnchor             bool
	Valid, Anchored, Imported bool
}

func fixtureJSON(t *testing.T, name string, v any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(conformance, name))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, v))
}

func artifactDir(name string) string { return filepath.Join(conformance, "artifacts", name) }

func fixtureArtifacts(t *testing.T) map[string]fixtureArtifact {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(conformance, "artifacts", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, paths)
	out := map[string]fixtureArtifact{}
	for _, path := range paths {
		var a fixtureArtifact
		fixtureJSON(t, filepath.Join("artifacts", filepath.Base(path)), &a)
		out[strings.TrimSuffix(filepath.Base(path), ".json")] = a
	}
	return out
}

func TestConformancePositives(t *testing.T) {
	for name, want := range fixtureArtifacts(t) {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want.ConfigDigest, crypto.Keccak256Hash(want.Config))
			require.Equal(t, want.BlockHash, crypto.Keccak256Hash(want.HeaderRLP))
			var header types.Header
			require.NoError(t, rlp.DecodeBytes(want.HeaderRLP, &header))
			require.Equal(t, want.StateRoot, header.Root)

			for _, a := range want.Accounts {
				for i := 1; i < len(a.Slots); i++ {
					require.Negative(t, a.Slots[i-1].Slot.Cmp(a.Slots[i].Slot), "slots of %s are not sorted", a.Address)
				}
			}
			leaves := map[common.Hash][]byte{}
			codeSet := map[common.Hash]bool{}
			var slots uint64
			for _, a := range want.Accounts {
				storage := map[common.Hash][]byte{}
				for _, s := range a.Slots {
					storage[crypto.Keccak256Hash(s.Slot[:])] = leaf(t, s.Value.ToInt())
					slots++
				}
				root := oracle(t, storage)
				require.Equal(t, a.StorageRoot, root, "storage root of %s", a.Address)
				require.Equal(t, a.CodeHash, crypto.Keccak256Hash(a.Code), "code hash of %s", a.Address)
				if a.Kind == ga.KindHash {
					codeSet[a.CodeHash] = true
				}
				balance, overflow := uint256.FromBig(a.Balance.ToInt())
				require.False(t, overflow)
				leaves[crypto.Keccak256Hash(a.Address[:])] = leaf(t, &types.StateAccount{
					Nonce: uint64(a.Nonce), Balance: balance, Root: root, CodeHash: a.CodeHash[:]})
			}
			require.Equal(t, want.StateRoot, oracle(t, leaves), "the decoded accounts give another state")

			r, err := ga.Verify(context.Background(), artifactDir(name), ga.VerifyOptions{
				BlockHash: &want.BlockHash, ConfigDigest: &want.ConfigDigest, RequireAnchor: true})
			require.NoError(t, err)
			require.Equal(t, &ga.Report{
				StateRoot: want.StateRoot, BlockHash: want.BlockHash, ConfigDigest: want.ConfigDigest,
				Accounts: uint64(len(want.Accounts)), Slots: slots, Codes: uint64(len(codeSet)), Anchored: true,
			}, r)
		})
	}
}

func applied(t *testing.T, base string, files map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(artifactDir(base))))
	links := map[string]string{}
	for name, change := range files {
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err != nil {
			require.ErrorIs(t, err, fs.ErrNotExist)
		}
		switch change := change.(type) {
		case string:
			require.NoError(t, os.WriteFile(path, hexutil.MustDecode(change), 0o600))
		case map[string]any:
			links[path] = change["symlink"].(string)
		default:
			require.Nil(t, change)
		}
	}
	for path, target := range links {
		require.NoError(t, os.Symlink(target, path))
	}
	return dir
}

func rejectionCases(t *testing.T) []fixtureRejection {
	t.Helper()
	var cases []fixtureRejection
	fixtureJSON(t, "rejections.json", &cases)
	return cases
}

func TestConformanceRejections(t *testing.T) {
	for _, c := range rejectionCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			r, err := ga.Verify(context.Background(), applied(t, c.Base, c.Files), ga.VerifyOptions{})
			var v *ga.Violation
			require.ErrorAs(t, err, &v, "%s: %s", c.Name, c.Change)
			require.Nil(t, r)
			require.Contains(t, c.Check, v.Check, "%s", v)
		})
	}
}

func anchorCases(t *testing.T) []fixtureAnchor {
	t.Helper()
	var cases []fixtureAnchor
	fixtureJSON(t, "anchors.json", &cases)
	return cases
}

func TestConformanceAnchors(t *testing.T) {
	for _, c := range anchorCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			r, err := ga.Verify(context.Background(), artifactDir(c.Artifact), ga.VerifyOptions{
				BlockHash: c.BlockHash, ConfigDigest: c.ConfigDigest, RequireAnchor: c.RequireAnchor})
			if !c.Valid {
				var v *ga.Violation
				require.ErrorAs(t, err, &v)
				require.Equal(t, 8, v.Check)
				require.False(t, c.Anchored || c.Imported)
				return
			}
			require.NoError(t, err)
			require.Equal(t, c.Anchored, r.Anchored)
			require.Equal(t, c.Imported, !r.Refused)
		})
	}
}

func TestSizeDiffersNamesTheStreamedCheck(t *testing.T) {
	for _, c := range rejectionCases(t) {
		if c.Name == "size-differs" {
			require.Contains(t, c.Check, 4, "spec section 9 check 4: a streamed data file has its size against its bytes in check 4")
			return
		}
	}
	t.Fatal("no case size-differs")
}

func TestConformanceRejectionCoverage(t *testing.T) {
	targets := map[int]bool{}
	names := map[string]bool{}
	for _, c := range rejectionCases(t) {
		require.NotEmpty(t, c.Check, c.Name)
		require.NotEmpty(t, c.Change, c.Name)
		require.False(t, names[c.Name], "%s is there twice", c.Name)
		targets[c.Check[0]], names[c.Name] = true, true
	}
	for check := 1; check <= 7; check++ {
		require.True(t, targets[check], "no rejection targets check %d", check)
	}
	for example, name := range map[string]string{
		"a reserved trie": "reserved-trie", "an unknown hashFn": "unknown-hashfn", "an unknown kind": "unknown-kind",
		"two non-empty parts swapped": "non-empty-parts-swapped", "entries cut off": "entries-cut-off",
		"a non-minimal uint": "non-minimal-uint", "wrong trailer counts": "part-slot-count-high",
		"a wrong crc": "wrong-crc", "a wrong digest": "wrong-digest",
		"a code file entry that no account names":  "code-named-by-no-account",
		"a reference with no code file entry":      "reference-without-code",
		"a codeSize that differs":                  "code-size-differs",
		"a delegation designator in the code file": "designator-in-code-file",
		"a codeHash that is not the hash":          "code-hash", "a repeated JSON member": "repeated-member",
		"a byte order mark": "byte-order-mark", "an unknown header member": "unknown-header-member",
		"an unknown config member": "unknown-config-member", "an uppercase hex digit in config": "uppercase-hex-in-config",
		"a fork time out of order": "fork-time-order", "a missing Amsterdam member": "missing-amsterdam-member",
		"an extra Amsterdam member": "extra-amsterdam-member", "a non-zero logsBloom": "non-zero-logs-bloom",
		"an empty account": "empty-account", "a slotCount over the bound": "slot-count-over-bound",
		"manifest.json is a symbolic link": "manifest-symlink", "a data file is a symbolic link": "data-file-symlink",
		"format":                              "wrong-format",
		"version 2":                           "version-2",
		"version 2 in the manifest only":      "version-2-in-the-manifest",
		"15 parts":                            "fifteen-parts",
		"generator not an object":             "generator-not-an-object",
		"invalid UTF-8":                       "invalid-utf-8",
		"null in config":                      "null-config-member",
		"a missing top-level member":          "missing-member",
		"a missing config member":             "missing-config-member",
		"an unknown top-level member":         "unknown-member",
		"an unknown member of a part":         "unknown-part-member",
		"chainId 0":                           "chain-id-zero",
		"chainId 2^256":                       "chain-id-too-wide",
		"a fixed-0 member with 1":             "fixed-fork-not-zero",
		"bpo1Time without osakaTime":          "bpo1-without-osaka",
		"amsterdamTime without osakaTime":     "amsterdam-without-osaka",
		"target above max":                    "blob-target-above-max",
		"target 0":                            "blob-target-zero",
		"max 2^32":                            "blob-max-too-wide",
		"baseFeeUpdateFraction 2^64":          "blob-fraction-too-wide",
		"a missing blobSchedule entry":        "blob-entry-missing",
		"an extra blobSchedule entry":         "blob-entry-extra",
		"hash with a zero stateRoot":          "hash-with-zero-state-root",
		"parentHash":                          "other-parent-hash",
		"sha3Uncles":                          "other-ommers-hash",
		"transactionsRoot":                    "other-transactions-root",
		"receiptsRoot":                        "other-receipts-root",
		"difficulty":                          "other-difficulty",
		"number":                              "other-number",
		"gasUsed":                             "other-gas-used",
		"nonce":                               "other-nonce",
		"withdrawalsRoot":                     "other-withdrawals-root",
		"blobGasUsed":                         "other-blob-gas-used",
		"parentBeaconBlockRoot":               "other-parent-beacon-root",
		"requestsHash":                        "other-requests-hash",
		"blockAccessListHash":                 "other-access-list-hash",
		"gasLimit 4999":                       "gas-limit-too-low",
		"gasLimit 2^63":                       "gas-limit-too-high",
		"extraData of 33 bytes":               "extra-data-too-long",
		"miner of 19 bytes":                   "miner-too-short",
		"mixHash of 33 bytes":                 "mix-hash-too-long",
		"timestamp 2^64":                      "timestamp-too-wide",
		"baseFeePerGas 2^256":                 "base-fee-too-wide",
		"a quantity with a leading zero":      "quantity-with-a-leading-zero",
		"one account twice":                   "account-twice",
		"one slot twice":                      "slot-twice",
		"one code twice":                      "code-twice",
		"an empty account that has slots":     "empty-account-with-slots",
		"codeLen 0":                           "code-length-zero",
		"a delegation record that is cut off": "delegation-record-cut-off",
		"a wrong digest of code.bin":          "wrong-code-digest",
		"slotCount above the slots left":      "slot-count-above-trailer",
		"accLeft above rem / 25":              "accounts-left-over-bound",
		"codesLeft above rem / 35":            "codes-left-over-bound",
	} {
		require.True(t, names[name], "no case %s for %q", name, example)
	}
}

func TestConformancePositiveCoverage(t *testing.T) {
	found := map[string]bool{}
	present := map[common.Address]bool{}
	for name, a := range fixtureArtifacts(t) {
		users := map[common.Hash]int{}
		for _, account := range a.Accounts {
			present[account.Address] = true
			switch account.Kind {
			case ga.KindNone:
				found["an account without code"] = true
			case ga.KindDelegation:
				found["a delegation"] = account.Nonce > 0
			case ga.KindHash:
				users[account.CodeHash]++
				if users[account.CodeHash] > 2 {
					found["a code named by several accounts"] = true
				}
			}
			if len(account.Slots) >= 2000 {
				found["an account with many slots"] = true
			}
			for _, s := range account.Slots {
				if s.Value.ToInt().Cmp(new(big.Int).Lsh(big.NewInt(1), 248)) < 0 {
					found["a value with leading zero bytes"] = true
				}
			}
		}
		for _, file := range ga.DataNames()[1:] {
			info, err := os.Stat(filepath.Join(artifactDir(name), file))
			require.NoError(t, err)
			if info.Size() == 32 {
				found["a part with no account"] = true
			}
		}
		var m struct{ Header map[string]string }
		fixtureJSON(t, filepath.Join("artifacts", name, "manifest.json"), &m)
		if m.Header["stateRoot"] == (common.Hash{}).Hex() && m.Header["hash"] == "" {
			found["a zero stateRoot with no hash"] = true
		}
		if m.Header["slotNumber"] == "" {
			found["Amsterdam inactive"] = true
		} else {
			found["Amsterdam active"] = true
		}
	}
	for _, c := range []string{
		"a part with no account", "a delegation", "a code named by several accounts", "an account without code",
		"a value with leading zero bytes", "an account with many slots", "a zero stateRoot with no hash",
		"Amsterdam inactive", "Amsterdam active",
	} {
		require.True(t, found[c], c)
	}
	for _, system := range []string{
		"0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02", "0x0000F90827F1C53a10cb7A02335B175320002935",
		"0x00000961Ef480Eb55e80D19ad83579A64c007002", "0x0000BBdDc7CE488642fb579F8B00f3a590007251",
		"0x00000000219ab540356cBB839Cbe05303d7705Fa",
	} {
		require.True(t, present[common.HexToAddress(system)], "system contract %s", system)
	}
	require.True(t, present[common.HexToAddress("0x01")], "a precompile with a record")
	require.False(t, present[common.HexToAddress("0x02")], "a precompile without one")
}

func TestConformanceAnchorCoverage(t *testing.T) {
	rows := map[string]bool{}
	for _, c := range anchorCases(t) {
		row := "invalid"
		switch {
		case c.Valid && c.BlockHash != nil && c.ConfigDigest != nil:
			row = "both equal"
		case c.Valid && (c.BlockHash != nil || c.ConfigDigest != nil):
			row = "one"
		case c.Valid:
			row = "none"
		}
		if c.RequireAnchor {
			row += ", required"
		}
		rows[row] = true
	}
	for _, row := range []string{"invalid", "both equal", "one", "none"} {
		require.True(t, rows[row], row)
		require.True(t, rows[row+", required"], "%s, required", row)
	}
}

func TestConformanceFiles(t *testing.T) {
	var size int64
	require.NoError(t, filepath.WalkDir(conformance, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		require.True(t, e.Type().IsRegular(), "%s is not a regular file", path)
		info, err := e.Info()
		if err != nil {
			return err
		}
		size += info.Size()
		return nil
	}))
	require.LessOrEqual(t, size, int64(2<<20))
	readme, err := os.ReadFile(filepath.Join(conformance, "README.md"))
	require.NoError(t, err)
	require.LessOrEqual(t, strings.Count(string(readme), "\n"), 80)
}
