package genesisartifact

import (
	"bufio"
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/holiman/uint256"
)

const (
	codeName    = "code.bin"
	headerSize  = 12
	trailerSize = 20
	minAccount  = 25
	minSlot     = 34
	minCode     = 35
	cancelEvery = 1024
)

type VerifyOptions struct {
	BlockHash, ConfigDigest *common.Hash
	RequireAnchor           bool
}

type Report struct {
	StateRoot, BlockHash, ConfigDigest common.Hash
	Accounts, Slots, Codes             uint64
	Anchored, Refused                  bool
}

func DataNames() []string {
	names := []string{codeName}
	for i := range 16 {
		names = append(names, fmt.Sprintf("state.%x.bin", i))
	}
	return names
}

func Verify(ctx context.Context, dir string, o VerifyOptions) (*Report, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m, err := readManifest(dir)
	if err != nil {
		return nil, err
	}
	sums := append([]FileSum{m.Code}, m.Parts[:]...)
	files := make([]*dataReader, len(sums))
	defer func() {
		for _, d := range files {
			if d != nil {
				d.f.Close()
			}
		}
	}()
	for i, name := range DataNames() {
		magic := partMagic
		if name == codeName {
			magic = codeMagic
		}
		if files[i], err = openData(dir, name, magic, sums[i]); err != nil {
			return nil, err
		}
	}

	v := &verifier{
		ctx:     ctx,
		in:      bufio.NewReaderSize(nil, 1<<20),
		state:   trie.NewStackTrie(nil),
		storage: trie.NewStackTrie(nil),
	}
	if err := v.codeFile(files[0]); err != nil {
		return nil, cmp.Or(files[0].sameSize(), err)
	}
	for i, d := range files[1:] {
		if err := v.part(d, byte(i)); err != nil {
			return nil, cmp.Or(d.sameSize(), err)
		}
	}
	if v.badRef != nil {
		return nil, v.badRef
	}
	for _, c := range v.codes {
		if !c.referenced {
			return nil, files[0].invalid(5, c.offset, "code %s is named by no account", c.hash)
		}
	}

	r := &v.report
	r.Codes = uint64(len(v.codes))
	r.StateRoot = v.state.Hash()
	r.BlockHash = m.Header.BlockHash(r.StateRoot)
	r.ConfigDigest = m.Config.Digest()
	claim := func(check int, what string, got common.Hash, want *common.Hash) error {
		if want == nil || *want == got {
			return nil
		}
		return &Violation{Check: check, File: ManifestName, Offset: -1,
			Reason: fmt.Sprintf("%s is %s, the computed value is %s", what, want, got)}
	}
	root := m.Header.stateRoot()
	claimedRoot := &root
	if root == (common.Hash{}) {
		claimedRoot = nil
	}
	for _, err := range []error{
		claim(6, "header.stateRoot", r.StateRoot, claimedRoot),
		claim(7, "header.hash", r.BlockHash, m.Header.Hash),
		claim(8, "the expected block hash", r.BlockHash, o.BlockHash),
		claim(8, "the expected configDigest", r.ConfigDigest, o.ConfigDigest),
	} {
		if err != nil {
			return nil, err
		}
	}
	r.Anchored = o.BlockHash != nil && o.ConfigDigest != nil
	r.Refused = o.RequireAnchor && !r.Anchored
	return r, nil
}

func readManifest(dir string) (*Manifest, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	invalid := func(name, reason string) error {
		return &Violation{Check: 1, File: name, Offset: -1, Reason: reason}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	sizes := map[string]uint64{}
	for _, name := range append(DataNames(), ManifestName) {
		if !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == name }) {
			return nil, invalid(name, "missing")
		}
		info, err := os.Lstat(filepath.Join(dir, name))
		switch {
		case err != nil:
			return nil, err
		case !info.Mode().IsRegular():
			return nil, invalid(name, "not a regular file")
		}
		sizes[name] = uint64(info.Size())
	}
	raw, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return nil, err
	}
	m, err := ParseManifest(raw)
	if err != nil {
		return nil, err
	}
	sums := append([]FileSum{m.Code}, m.Parts[:]...)
	for i, name := range DataNames() {
		if sizes[name] != sums[i].Bytes {
			return nil, invalid(name, fmt.Sprintf("%d bytes, the manifest says %d", sizes[name], sums[i].Bytes))
		}
	}
	return m, nil
}

type dataReader struct {
	name         string
	f            *os.File
	size, offset uint64
	count, total uint64
	digest       common.Hash
	head         [headerSize]byte
	tail         [trailerSize]byte
	in           *bufio.Reader
	crc          hash.Hash32
	entries      crypto.KeccakState
	scratch      [32]byte
}

func openData(dir, name, magic string, sum FileSum) (*dataReader, error) {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	d := &dataReader{name: name, f: f, size: sum.Bytes, digest: sum.Digest, offset: headerSize}
	return d, d.frame(magic)
}

func (d *dataReader) invalid(check int, offset uint64, format string, args ...any) *Violation {
	return &Violation{Check: check, File: d.name, Offset: int64(offset), Reason: fmt.Sprintf(format, args...)}
}

func (d *dataReader) sameSize() error {
	info, err := d.f.Stat()
	if err != nil {
		return err
	}
	if uint64(info.Size()) != d.size {
		return fmt.Errorf("%s: size changed from %d to %d during the read", d.name, d.size, info.Size())
	}
	return nil
}

func (d *dataReader) frame(magic string) error {
	if err := d.sameSize(); err != nil {
		return err
	}
	if _, err := d.f.ReadAt(d.tail[:], int64(d.size-trailerSize)); err != nil {
		return fmt.Errorf("read %s: %w", d.name, err)
	}
	if _, err := d.f.ReadAt(d.head[:], 0); err != nil {
		return fmt.Errorf("read %s: %w", d.name, err)
	}
	switch {
	case string(d.head[:8]) != magic:
		return d.invalid(2, 0, "magic %q is not %q", d.head[:8], magic)
	case binary.BigEndian.Uint16(d.head[8:]) != 1:
		return d.invalid(2, 8, "version %d is not 1", binary.BigEndian.Uint16(d.head[8:]))
	case binary.BigEndian.Uint16(d.head[10:]) != 1:
		return d.invalid(2, 10, "hashFn %d is not 1", binary.BigEndian.Uint16(d.head[10:]))
	}
	d.count = binary.BigEndian.Uint64(d.tail[0:])
	d.total = binary.BigEndian.Uint64(d.tail[8:])
	countAt, totalAt := d.size-trailerSize, d.size-trailerSize+8
	body := d.size - headerSize - trailerSize
	if magic == codeMagic {
		switch {
		case d.count > body/minCode:
			return d.invalid(2, countAt, "codeCount %d does not fit %d bytes", d.count, d.size)
		case d.total > body-minSlot*d.count:
			return d.invalid(2, totalAt, "codeBytes %d does not fit %d bytes", d.total, d.size)
		}
		return nil
	}
	switch {
	case d.count > body/minAccount:
		return d.invalid(2, countAt, "accountCount %d does not fit %d bytes", d.count, d.size)
	case d.total > (body-minAccount*d.count)/minSlot:
		return d.invalid(2, totalAt, "partSlotCount %d does not fit %d bytes", d.total, d.size)
	}
	return nil
}

func (d *dataReader) start(in *bufio.Reader) {
	in.Reset(io.NewSectionReader(d.f, headerSize, int64(d.size-headerSize-trailerSize)))
	d.in = in
	d.crc = crc32.New(castagnoli)
	d.crc.Write(d.head[:])
	d.entries = crypto.NewKeccakState()
}

func (d *dataReader) rem() uint64 { return d.size - trailerSize - d.offset }

func (d *dataReader) read(p []byte) error {
	if uint64(len(p)) > d.rem() {
		return d.invalid(3, d.offset, "entry cut off before the trailer")
	}
	if _, err := io.ReadFull(d.in, p); err != nil {
		return fmt.Errorf("read %s: %w", d.name, err)
	}
	d.crc.Write(p)
	d.entries.Write(p)
	d.offset += uint64(len(p))
	return nil
}

func (d *dataReader) uint(width int) ([]byte, error) {
	at := d.offset
	if err := d.read(d.scratch[:1]); err != nil {
		return nil, err
	}
	n := int(d.scratch[0])
	if n > width {
		return nil, d.invalid(3, at, "uint of %d bytes in a field of %d", n, width)
	}
	b := d.scratch[:n]
	if err := d.read(b); err != nil {
		return nil, err
	}
	if n > 0 && b[0] == 0 {
		return nil, d.invalid(3, at, "uint with a leading zero byte")
	}
	return b, nil
}

func (d *dataReader) number(width int) (uint64, error) {
	b, err := d.uint(width)
	if err != nil {
		return 0, err
	}
	return new(uint256.Int).SetBytes(b).Uint64(), nil
}

func (d *dataReader) finish(countsMatch bool) error {
	if err := d.sameSize(); err != nil {
		return err
	}
	if d.rem() != 0 || !countsMatch {
		return d.invalid(4, d.size-trailerSize, "the trailer counts differ from the entries")
	}
	d.crc.Write(d.tail[:16])
	if got, want := d.crc.Sum32(), binary.BigEndian.Uint32(d.tail[16:]); got != want {
		return d.invalid(4, d.size-4, "crc %#08x, the content has %#08x", want, got)
	}
	var digest common.Hash
	d.entries.Read(digest[:])
	if digest != d.digest {
		return &Violation{Check: 4, File: d.name, Offset: -1,
			Reason: fmt.Sprintf("digest %s, the manifest says %s", digest, d.digest)}
	}
	return nil
}

type codeEntry struct {
	hash       common.Hash
	size       uint64
	offset     uint64
	referenced bool
}

type verifier struct {
	ctx            context.Context
	steps          uint64
	in             *bufio.Reader
	codes          []codeEntry
	code           []byte
	badRef         *Violation
	state, storage *trie.StackTrie
	report         Report
}

func (v *verifier) step() error {
	v.steps++
	if v.steps%cancelEvery == 1 {
		return v.ctx.Err()
	}
	return nil
}

func (v *verifier) codeFile(d *dataReader) error {
	d.start(v.in)
	var total uint64
	for i := range d.count {
		if err := v.step(); err != nil {
			return err
		}
		c := codeEntry{offset: d.offset}
		if err := d.read(c.hash[:]); err != nil {
			return err
		}
		lenAt := d.offset
		var err error
		if c.size, err = d.number(4); err != nil {
			return err
		}
		if c.size == 0 || c.size > maxCodeSize {
			return d.invalid(3, lenAt, "codeLen %d is not from 1 to %d", c.size, maxCodeSize)
		}
		rem := d.rem()
		if c.size > rem {
			return d.invalid(3, lenAt, "codeLen %d is above the %d bytes left", c.size, rem)
		}
		if left := d.count - i - 1; left > (rem-c.size)/minCode {
			return d.invalid(3, lenAt, "%d more codes do not fit after this one", left)
		}
		v.code = slices.Grow(v.code[:0], int(c.size))[:c.size]
		if err := d.read(v.code); err != nil {
			return err
		}
		if i > 0 && c.hash.Cmp(v.codes[i-1].hash) <= 0 {
			return d.invalid(3, c.offset, "code %s is not strictly after the code before it", c.hash)
		}
		if got := crypto.Keccak256Hash(v.code); got != c.hash {
			return d.invalid(3, c.offset, "code %s: the keccak256 of the code is %s", c.hash, got)
		}
		if _, ok := types.ParseDelegation(v.code); ok {
			return d.invalid(3, c.offset, "code %s is a delegation designator", c.hash)
		}
		v.codes = append(v.codes, c)
		total += c.size
	}
	return d.finish(total == d.total)
}

func (v *verifier) reference(d *dataReader, at uint64, address common.Address, codeHash common.Hash, size uint64) {
	i, found := slices.BinarySearchFunc(v.codes, codeHash, func(c codeEntry, h common.Hash) int { return c.hash.Cmp(h) })
	var bad *Violation
	switch {
	case !found:
		bad = d.invalid(5, at, "account %s: code %s is not in %s", address, codeHash, codeName)
	case v.codes[i].size != size:
		bad = d.invalid(5, at, "account %s: codeSize %d, the code has %d bytes", address, size, v.codes[i].size)
	default:
		v.codes[i].referenced = true
	}
	v.badRef = cmp.Or(v.badRef, bad)
}

func (v *verifier) part(d *dataReader, nibble byte) error {
	d.start(v.in)
	var last common.Hash
	slotsLeft := d.total
	for i := range d.count {
		if err := v.step(); err != nil {
			return err
		}
		at := d.offset
		var address common.Address
		if err := d.read(address[:]); err != nil {
			return err
		}
		account := types.StateAccount{Root: types.EmptyRootHash, CodeHash: types.EmptyCodeHash[:]}
		var err error
		if account.Nonce, err = d.number(8); err != nil {
			return err
		}
		balance, err := d.uint(32)
		if err != nil {
			return err
		}
		account.Balance = new(uint256.Int).SetBytes(balance)

		kindAt := d.offset
		var kind [1]byte
		if err := d.read(kind[:]); err != nil {
			return err
		}
		var codeHash common.Hash
		var codeSize uint64
		switch kind[0] {
		case KindNone:
		case KindHash:
			if err := d.read(codeHash[:]); err != nil {
				return err
			}
			sizeAt := d.offset
			if codeSize, err = d.number(4); err != nil {
				return err
			}
			if codeSize == 0 || codeSize > maxCodeSize {
				return d.invalid(3, sizeAt, "codeSize %d is not from 1 to %d", codeSize, maxCodeSize)
			}
			account.CodeHash = codeHash[:]
		case KindDelegation:
			var target common.Address
			if err := d.read(target[:]); err != nil {
				return err
			}
			account.CodeHash = crypto.Keccak256(types.AddressToDelegation(target))
		default:
			return d.invalid(3, kindAt, "unknown code kind %d", kind[0])
		}

		slotsAt := d.offset
		slots, err := d.number(8)
		if err != nil {
			return err
		}
		key := crypto.Keccak256Hash(address[:])
		switch {
		case key[0]>>4 != nibble:
			return d.invalid(3, at, "account %s: hash %s is not in part %x", address, key, nibble)
		case i > 0 && key.Cmp(last) <= 0:
			return d.invalid(3, at, "account %s is not strictly after the account before it", address)
		case account.Nonce == 0 && account.Balance.IsZero() && kind[0] == KindNone:
			return d.invalid(3, at, "account %s is empty", address)
		}
		last = key

		left, rem := d.count-i-1, d.rem()
		if slots > slotsLeft {
			return d.invalid(3, slotsAt, "slotCount %d is above the %d slots left in the trailer count", slots, slotsLeft)
		}
		if left > rem/minAccount {
			return d.invalid(3, slotsAt, "%d more accounts do not fit after this one", left)
		}
		if rem -= minAccount * left; slots > rem/minSlot {
			return d.invalid(3, slotsAt, "slotCount %d does not fit %d bytes", slots, rem)
		}
		slotsLeft -= slots

		if kind[0] == KindHash {
			v.reference(d, kindAt, address, codeHash, codeSize)
		}
		if slots > 0 {
			if account.Root, err = v.storageRoot(d, address, slots); err != nil {
				return err
			}
		}
		leaf, err := rlp.EncodeToBytes(&account)
		if err != nil {
			return err
		}
		if err := v.state.Update(key[:], leaf); err != nil {
			return err
		}
		v.report.Accounts++
	}
	return d.finish(slotsLeft == 0)
}

func (v *verifier) storageRoot(d *dataReader, address common.Address, slots uint64) (common.Hash, error) {
	v.storage.Reset()
	var last common.Hash
	for i := range slots {
		if err := v.step(); err != nil {
			return common.Hash{}, err
		}
		at := d.offset
		var slot common.Hash
		if err := d.read(slot[:]); err != nil {
			return common.Hash{}, err
		}
		value, err := d.uint(32)
		if err != nil {
			return common.Hash{}, err
		}
		if len(value) == 0 {
			return common.Hash{}, d.invalid(3, at, "account %s slot %s: zero value", address, slot)
		}
		key := crypto.Keccak256Hash(slot[:])
		if i > 0 && key.Cmp(last) <= 0 {
			return common.Hash{}, d.invalid(3, at, "account %s slot %s is not strictly after the slot before it", address, slot)
		}
		last = key
		leaf, err := rlp.EncodeToBytes(value)
		if err != nil {
			return common.Hash{}, err
		}
		if err := v.storage.Update(key[:], leaf); err != nil {
			return common.Hash{}, err
		}
		v.report.Slots++
	}
	return v.storage.Hash(), nil
}
