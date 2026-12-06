//go:build cgo_erigon_commitment

package commitment

import (
	"bytes"
	"container/heap"
	"errors"
	"fmt"
	"sync"

	"github.com/erigontech/erigon/execution/commitment"
	v3 "github.com/erigontech/erigon/execution/commitment/v3"
	gethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/ethereum/state-actor/internal/erigon/account"
	"github.com/ethereum/state-actor/internal/streamsort"
)

// NumInputParts is how many input stores Build folds in parallel: one per first nibble of
// keccak(address), so an account and its storage always share a part.
const NumInputParts = 16

// AccountKey is the input key of an account: keccak(address), the account's path in the trie.
func AccountKey(addr gethcommon.Address) [32]byte { return crypto.Keccak256Hash(addr[:]) }

// StorageKey is the input key of a storage slot: its account's key, then keccak(slot).
func StorageKey(accountKey [32]byte, slot gethcommon.Hash) []byte {
	h := crypto.Keccak256Hash(slot[:])
	return append(append(make([]byte, 0, 64), accountKey[:]...), h[:]...)
}

// Part returns the input store of an account or storage key.
func Part(key []byte) uint8 { return key[0] >> 4 }

// Result is a built trie: its root and its records in ascending key order, the commitment
// domain of the genesis state.
type Result struct {
	Root gethcommon.Hash
	// Count is how many entries Iterate yields: every record and the state row.
	Count uint64

	root  [2][]byte // key and record of the root node; nil for an empty trie
	state []byte
	sinks [NumInputParts]*streamsort.Store
}

// partResult is what buildPart returns for one part.
type partResult struct {
	top     *trieBuilder
	records uint64
	err     error
}

// Build folds the input stores into Erigon's commitment v3 trie. parts[i] holds, keyed by
// AccountKey and StorageKey, the accounts domain value of every account in part i and the
// storage domain value of every non-zero slot. stateTxNum is the transaction number the state
// row records for block 0. Records spill to sorted stores under tmpDir.
func Build(parts [NumInputParts]*streamsort.Store, tmpDir string, stateTxNum uint64) (_ *Result, err error) {
	r := &Result{}
	defer func() {
		if err != nil {
			r.Close()
		}
	}()
	for i := range r.sinks {
		// Write-once stores drained by one merge scan: small arenas suffice.
		if r.sinks[i], err = streamsort.NewWithOptions(tmpDir, streamsort.Options{MemTableBytes: 64 << 20}); err != nil {
			return nil, err
		}
	}
	var results [NumInputParts]partResult
	var wg sync.WaitGroup
	for i, in := range parts {
		wg.Go(func() {
			top, records, err := buildPart(in, r.sinks[i])
			if err != nil {
				err = fmt.Errorf("commitment: part %x: %w", i, err)
			}
			results[i] = partResult{top, records, err}
		})
	}
	wg.Wait()
	for _, res := range results {
		err = errors.Join(err, res.err)
	}
	if err != nil {
		return nil, err
	}

	// The parts differ in their first nibble, so the top of the trie is only the root record,
	// whose key sorts before every other record.
	top := newTrieBuilder(v3.PlaneAccount, func(key, record []byte) error {
		r.root = [2][]byte{bytes.Clone(key), bytes.Clone(record)}
		return nil
	})
	for _, res := range results {
		r.Count += res.records
		if res.top.has {
			if err := top.add(res.top.cur); err != nil {
				return nil, err
			}
		}
	}
	root, err := top.root()
	if err != nil {
		return nil, err
	}
	r.Root = root
	if r.state, err = commitment.EncodeCommitmentV3State(root[:], 0, stateTxNum); err != nil {
		return nil, err
	}
	if r.root[0] != nil {
		r.Count++
	}
	r.Count++
	return r, nil
}

// buildPart builds the subtrees of one part, writing their records to sink, and returns the
// account builder holding the part's top subtree.
func buildPart(in, sink *streamsort.Store) (*trieBuilder, uint64, error) {
	var records uint64
	emit := func(key, record []byte) error {
		records++
		return sink.Put(key, record)
	}
	accounts := newTrieBuilder(v3.PlaneAccount, emit)
	storage := newTrieBuilder(v3.PlaneStorage, emit)

	var (
		key    [32]byte
		has    bool
		u      commitment.Update
		leaf   []byte
		finish = func() error {
			if !has {
				return nil
			}
			root, err := storage.root()
			if err != nil {
				return err
			}
			leaf = v3.EncodeAccountLeaf(&u, root[:], leaf[:0])
			return accounts.addLeaf(key, leaf)
		}
	)
	storage.owner = key[:]
	cur, err := in.NewCursor()
	if err != nil {
		return nil, 0, err
	}
	defer cur.Close()
	for ; cur.Valid(); cur.Next() {
		k, v := cur.Key(), cur.Value()
		switch len(k) {
		case 32:
			if err := finish(); err != nil {
				return nil, 0, err
			}
			a, err := account.DeserialiseV3(v)
			if err != nil {
				return nil, 0, fmt.Errorf("account %x: %w", k, err)
			}
			key, has = [32]byte(k), true
			u = commitment.Update{Nonce: a.Nonce, Balance: a.Balance, CodeHash: a.CodeHash}
		case 64:
			if !has || !bytes.Equal(k[:32], key[:]) {
				return nil, 0, fmt.Errorf("storage row %x without its account row", k)
			}
			if err := storage.addLeaf([32]byte(k[32:]), v); err != nil {
				return nil, 0, err
			}
		default:
			return nil, 0, fmt.Errorf("input key %x of %d bytes", k, len(k))
		}
	}
	if err := cur.Err(); err != nil {
		return nil, 0, err
	}
	if err := finish(); err != nil {
		return nil, 0, err
	}
	if err := accounts.drain(); err != nil {
		return nil, 0, err
	}
	return accounts, records, sink.Finalize()
}

// Iterate yields every record and then the state row, in ascending key order. The slices are
// valid only until yield returns.
func (r *Result) Iterate(yield func(key, value []byte) bool) error {
	if r.root[0] != nil && !yield(r.root[0], r.root[1]) {
		return nil
	}
	// Each sink holds its part's account records and its part's storage records, so the sinks
	// interleave and are merged.
	h := make(cursorHeap, 0, len(r.sinks))
	defer func() {
		for _, c := range h {
			_ = c.Close()
		}
	}()
	for _, s := range r.sinks {
		c, err := s.NewCursor()
		if err != nil {
			return err
		}
		if c.Valid() {
			h = append(h, c)
			continue
		}
		if err := errors.Join(c.Err(), c.Close()); err != nil {
			return err
		}
	}
	heap.Init(&h)
	for len(h) > 0 {
		c := h[0]
		if !yield(c.Key(), c.Value()) {
			return nil
		}
		if c.Next() {
			heap.Fix(&h, 0)
			continue
		}
		if err := c.Err(); err != nil {
			return err
		}
		_ = heap.Pop(&h).(*streamsort.Cursor).Close()
	}
	yield(commitment.KeyCommitmentV3State, r.state)
	return nil
}

// Close releases the record sinks. It is safe to call more than once.
func (r *Result) Close() {
	for i, s := range r.sinks {
		if s != nil {
			_ = s.Close()
			r.sinks[i] = nil
		}
	}
}

type cursorHeap []*streamsort.Cursor

func (h cursorHeap) Len() int           { return len(h) }
func (h cursorHeap) Less(i, j int) bool { return bytes.Compare(h[i].Key(), h[j].Key()) < 0 }
func (h cursorHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *cursorHeap) Push(x any)        { *h = append(*h, x.(*streamsort.Cursor)) }
func (h *cursorHeap) Pop() any {
	old := *h
	c := old[len(old)-1]
	*h = old[:len(old)-1]
	return c
}
