//go:build cgo_erigon_commitment

package commitment

import (
	"fmt"

	"github.com/erigontech/erigon/common/empty"
	v3 "github.com/erigontech/erigon/execution/commitment/v3"
)

const (
	leafDepth = 64
	// maxLeaf bounds a leaf's suffix and value in a record (Erigon stores the value length in one byte).
	maxLeaf = 32 + 255
)

// subtree is a finished child waiting for its parent: a leaf, or a branch at key[:depth].
type subtree struct {
	key   [32]byte // the leaf's key, or the key of any leaf under the branch
	depth int      // leafDepth for a leaf
	value []byte   // leaf value
	hash  [32]byte // branch hash
}

// frame is an open branch at key[:depth]. Its leaves point into arena, which never grows past
// its capacity, so the slices handed to the node stay valid until the frame closes.
type frame struct {
	depth int
	path  [leafDepth]byte
	node  v3.NodeBuilder
	arena []byte
}

// trieBuilder builds one commitment v3 trie (the account trie or one account's storage trie)
// from leaves in ascending key order, emitting each node's record once the node is complete,
// the way Erigon's v3 trie lays out a trie built from empty.
type trieBuilder struct {
	plane byte
	owner []byte // keccak(address) of a storage trie
	emit  func(key, record []byte) error

	stack []*frame
	free  []*frame
	cur   subtree
	has   bool

	value [maxLeaf]byte
	key   []byte
	rec   []byte
	ext   [leafDepth]byte
}

func newTrieBuilder(plane byte, emit func(key, record []byte) error) *trieBuilder {
	return &trieBuilder{plane: plane, emit: emit}
}

// add appends a leaf or a finished subtree; keys must ascend.
func (b *trieBuilder) add(t *subtree) error {
	if b.has {
		l := commonNibbles(&b.cur.key, &t.key, min(b.cur.depth, t.depth))
		if l == min(b.cur.depth, t.depth) {
			return fmt.Errorf("commitment: key %x is not above %x", t.key, b.cur.key)
		}
		if err := b.attachUpTo(l); err != nil {
			return err
		}
	}
	b.cur = *t
	b.cur.value = append(b.value[:0], t.value...)
	b.has = true
	return nil
}

func (b *trieBuilder) addLeaf(key *[32]byte, value []byte) error {
	return b.add(&subtree{key: *key, depth: leafDepth, value: value})
}

// attachUpTo closes every open branch below depth l and hangs the pending subtree on the
// branch at depth l, opening it if needed.
func (b *trieBuilder) attachUpTo(l int) error {
	for len(b.stack) > 0 && b.top().depth > l {
		if err := b.closeTop(); err != nil {
			return err
		}
	}
	if len(b.stack) == 0 || b.top().depth < l {
		b.open(l)
	}
	b.attach(b.top())
	return nil
}

// drain closes every open branch; the pending subtree is then the trie's single top child.
func (b *trieBuilder) drain() error {
	for len(b.stack) > 0 {
		if err := b.closeTop(); err != nil {
			return err
		}
	}
	return nil
}

// root drains the builder, writes the root record and returns the root hash. The builder is
// empty afterwards.
func (b *trieBuilder) root() ([32]byte, error) {
	if !b.has {
		return empty.RootHash, nil
	}
	b.has = false
	if err := b.drain(); err != nil {
		return [32]byte{}, err
	}
	if b.cur.depth == 0 {
		return b.cur.hash, nil
	}
	f := b.open(0)
	defer b.release()
	if b.cur.depth == leafDepth {
		b.attach(f)
	} else {
		// A root extension: the root record carries the path down to its only branch.
		unpack(&b.cur.key, 0, b.cur.depth, f.path[:])
		f.node.Reset(f.path[:b.cur.depth], b.plane)
		f.node.SetStoredChild(int(f.path[0]), b.cur.hash[:], nil)
	}
	return b.write(f)
}

func (b *trieBuilder) top() *frame { return b.stack[len(b.stack)-1] }

func (b *trieBuilder) open(depth int) *frame {
	var f *frame
	if n := len(b.free); n > 0 {
		f, b.free = b.free[n-1], b.free[:n-1]
	} else {
		f = &frame{arena: make([]byte, 0, 16*maxLeaf)}
	}
	f.depth, f.arena = depth, f.arena[:0]
	unpack(&b.cur.key, 0, depth, f.path[:])
	f.node.Reset(f.path[:depth], b.plane)
	b.stack = append(b.stack, f)
	return f
}

func (b *trieBuilder) release() {
	b.free = append(b.free, b.top())
	b.stack = b.stack[:len(b.stack)-1]
}

// attach hangs the pending subtree on f.
func (b *trieBuilder) attach(f *frame) {
	nib := int(nibble(&b.cur.key, f.depth))
	if b.cur.depth == leafDepth {
		suffix := v3.AppendHashSuffix(&f.arena, &b.cur.key, f.depth+1)
		f.arena = append(f.arena, b.cur.value...)
		f.node.SetLeaf(nib, suffix, f.arena[len(f.arena)-len(b.cur.value):])
		return
	}
	ext := b.ext[:b.cur.depth-f.depth-1]
	unpack(&b.cur.key, f.depth+1, b.cur.depth, ext)
	f.node.SetStoredChild(nib, b.cur.hash[:], ext)
}

// closeTop hangs the pending subtree on the innermost branch, writes the branch and makes it
// the pending subtree.
func (b *trieBuilder) closeTop() error {
	f := b.top()
	b.attach(f)
	h, err := b.write(f)
	if err != nil {
		return err
	}
	b.cur.depth, b.cur.hash = f.depth, h
	b.release()
	return nil
}

func (b *trieBuilder) write(f *frame) ([32]byte, error) {
	h, err := f.node.Hash(f.depth)
	if err != nil {
		return h, err
	}
	b.key = v3.NodeKey(b.plane, b.owner, f.path[:f.depth], b.key[:0])
	b.rec = f.node.AppendRecord(f.depth, b.rec[:0])
	return h, b.emit(b.key, b.rec)
}

func nibble(key *[32]byte, i int) byte {
	if i&1 == 0 {
		return key[i/2] >> 4
	}
	return key[i/2] & 0x0f
}

func unpack(key *[32]byte, from, to int, dst []byte) {
	for i := from; i < to; i++ {
		dst[i-from] = nibble(key, i)
	}
}

// commonNibbles returns the length of the common nibble prefix of a and b, at most limit.
func commonNibbles(a, b *[32]byte, limit int) int {
	for i := range (limit + 1) / 2 {
		if x := a[i] ^ b[i]; x != 0 {
			if x&0xf0 != 0 {
				return min(2*i, limit)
			}
			return min(2*i+1, limit)
		}
	}
	return limit
}
