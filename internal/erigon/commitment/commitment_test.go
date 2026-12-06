//go:build cgo_erigon_commitment

package commitment

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/erigontech/erigon/db/kv"
	"github.com/erigontech/erigon/execution/commitment"
	v3 "github.com/erigontech/erigon/execution/commitment/v3"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"

	"github.com/ethereum/state-actor/internal/erigon/account"
	"github.com/ethereum/state-actor/internal/streamsort"
)

type testAccount struct {
	addr    common.Address
	nonce   uint64
	balance uint64
	code    []byte
	storage map[common.Hash]common.Hash
}

// TestBuildMatchesErigonAndMPT builds each alloc with Build and with Erigon's own v3 trie from
// empty, and requires the same records byte for byte and geth's MPT root.
func TestBuildMatchesErigonAndMPT(t *testing.T) {
	src := rand.NewChaCha8([32]byte{1})
	rng := rand.New(src)
	slots := func(n int) map[common.Hash]common.Hash {
		m := make(map[common.Hash]common.Hash, n)
		for len(m) < n {
			var k, v common.Hash
			src.Read(k[:])
			src.Read(v[31-rng.IntN(32):])
			if v != (common.Hash{}) {
				m[k] = v
			}
		}
		return m
	}
	randomAlloc := func(n int) []testAccount {
		accts := make([]testAccount, n)
		for i := range accts {
			a := &accts[i]
			src.Read(a.addr[:])
			a.nonce, a.balance = rng.Uint64N(3), rng.Uint64()>>rng.UintN(64)
			switch i % 4 {
			case 1:
				a.code = []byte{0x60, byte(i)}
			case 2:
				a.code, a.storage = []byte{0x60, byte(i), 0x55}, slots(1+rng.IntN(3))
			case 3:
				a.storage = slots(rng.IntN(60))
			}
		}
		accts[0].storage = slots(5000)
		return accts
	}
	// Two addresses whose keccaks share a first nibble give a root extension.
	var shared []testAccount
	for i := 0; len(shared) < 2; i++ {
		a := testAccount{addr: common.BytesToAddress([]byte{byte(i + 1)}), balance: 1}
		if k := AccountKey(a.addr); len(shared) == 0 || k[0]>>4 == AccountKey(shared[0].addr)[0]>>4 {
			shared = append(shared, a)
		}
	}
	for _, tc := range []struct {
		name  string
		alloc []testAccount
	}{
		{"empty", nil},
		{"one account", []testAccount{{addr: common.HexToAddress("0xbeef"), balance: 7}}},
		{"one slot", []testAccount{{addr: common.HexToAddress("0xc0ffee"), nonce: 1, code: []byte{0x00}, storage: slots(1)}}},
		{"root extension", shared},
		{"random accounts", randomAlloc(3000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alloc := tc.alloc
			got, gotRoot := buildRecords(t, alloc)
			want, wantRoot := erigonRecords(t, alloc)
			if gotRoot != wantRoot {
				t.Fatalf("root %x, Erigon's %x", gotRoot, wantRoot)
			}
			if mpt := mptRoot(t, alloc); gotRoot != mpt {
				t.Fatalf("root %x, MPT %x", gotRoot, mpt)
			}
			if len(got) != len(want) {
				t.Fatalf("%d records, Erigon has %d", len(got), len(want))
			}
			for k, v := range want {
				if !bytes.Equal(got[k], v) {
					t.Fatalf("record %x = %x, Erigon's %x", k, got[k], v)
				}
			}
		})
	}
}

func buildRecords(t *testing.T, alloc []testAccount) (map[string][]byte, common.Hash) {
	var parts [NumInputParts]*streamsort.Store
	for i := range parts {
		s, err := streamsort.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		parts[i] = s
	}
	for _, a := range alloc {
		key := AccountKey(a.addr)
		acct := account.Account{Nonce: a.nonce, CodeHash: account.EmptyCodeHash}
		acct.Balance.SetUint64(a.balance)
		if len(a.code) > 0 {
			acct.CodeHash = crypto.Keccak256Hash(a.code)
		}
		put(t, parts[Part(key[:])], key[:], account.SerialiseV3(acct))
		for slot, v := range a.storage {
			put(t, parts[Part(key[:])], StorageKey(key, slot), bytes.TrimLeft(v[:], "\x00"))
		}
	}
	res, err := Build(parts, t.TempDir(), 7)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	records := map[string][]byte{}
	var prev []byte
	if err := res.Iterate(func(k, v []byte) bool {
		if prev != nil && bytes.Compare(prev, k) >= 0 {
			t.Fatalf("key %x after %x", k, prev)
		}
		prev = bytes.Clone(k)
		records[string(k)] = bytes.Clone(v)
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if uint64(len(records)) != res.Count {
		t.Fatalf("Iterate yielded %d entries, Count %d", len(records), res.Count)
	}
	state := records[string(commitment.KeyCommitmentV3State)]
	delete(records, string(commitment.KeyCommitmentV3State))
	blockNum, txNum, root, err := commitment.DecodeCommitmentV3State(state)
	if err != nil || blockNum != 0 || txNum != 7 || !bytes.Equal(root, res.Root[:]) {
		t.Fatalf("state row %x: block %d tx %d root %x err %v", state, blockNum, txNum, root, err)
	}
	return records, res.Root
}

func put(t *testing.T, s *streamsort.Store, k, v []byte) {
	if err := s.Put(k, v); err != nil {
		t.Fatal(err)
	}
}

// recordStore is a PatriciaContext over a map, enough for Erigon's v3 trie, which reads and
// writes records only.
type recordStore struct{ m map[string][]byte }

func (s *recordStore) Branch(prefix []byte) ([]byte, kv.Step, error) {
	return s.m[string(prefix)], 0, nil
}

func (s *recordStore) PutBranch(prefix, data, _ []byte) error {
	if len(data) == 0 {
		delete(s.m, string(prefix))
	} else {
		s.m[string(prefix)] = bytes.Clone(data)
	}
	return nil
}

func (s *recordStore) Account([]byte) (*commitment.Update, error) {
	return nil, fmt.Errorf("unexpected account read")
}

func (s *recordStore) Storage([]byte) (*commitment.Update, error) {
	return nil, fmt.Errorf("unexpected storage read")
}

func erigonRecords(t *testing.T, alloc []testAccount) (map[string][]byte, common.Hash) {
	store := &recordStore{m: map[string][]byte{}}
	tr, _ := v3.NewTrie(t.TempDir())
	tr.ResetContext(store)
	feed := &commitment.Feed{}
	for _, a := range alloc {
		u := &commitment.Update{Flags: commitment.BalanceUpdate | commitment.NonceUpdate | commitment.CodeUpdate, Nonce: a.nonce, CodeHash: [32]byte(crypto.Keccak256Hash(a.code))}
		u.Balance.SetUint64(a.balance)
		fa := commitment.FeedAccount{Hash: crypto.Keccak256Hash(a.addr[:]), Update: u}
		for slot, v := range a.storage {
			fa.Slots = append(fa.Slots, commitment.FeedSlot{Hash: crypto.Keccak256Hash(slot[:]), Value: bytes.TrimLeft(v[:], "\x00")})
		}
		feed.Accounts = append(feed.Accounts, fa)
		feed.Keys += 1 + len(fa.Slots)
	}
	root, err := tr.(*v3.Trie).ProcessFeed(context.Background(), feed, nil)
	if err != nil {
		t.Fatal(err)
	}
	return store.m, common.BytesToHash(root)
}

func mptRoot(t *testing.T, alloc []testAccount) common.Hash {
	db := triedb.NewDatabase(rawdb.NewMemoryDatabase(), nil)
	accounts := trie.NewEmpty(db)
	for _, a := range alloc {
		storage := trie.NewEmpty(db)
		for k, v := range a.storage {
			enc, _ := rlp.EncodeToBytes(bytes.TrimLeft(v[:], "\x00"))
			storage.MustUpdate(crypto.Keccak256(k[:]), enc)
		}
		acct, _ := rlp.EncodeToBytes(&types.StateAccount{Nonce: a.nonce, Balance: uint256.NewInt(a.balance), Root: storage.Hash(), CodeHash: crypto.Keccak256(a.code)})
		accounts.MustUpdate(crypto.Keccak256(a.addr[:]), acct)
	}
	return accounts.Hash()
}
