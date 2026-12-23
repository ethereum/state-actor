package genesisartifact

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
)

const (
	KindNone byte = iota
	KindHash
	KindDelegation
)

const (
	partMagic   = "ETHSTATE"
	codeMagic   = "ETHCODES"
	maxCodeSize = 1 << 24
)

var (
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
	errClosed  = errors.New("writer is closed")
)

type CodeRef struct {
	Kind   byte
	Hash   common.Hash
	Size   uint32
	Target common.Address
}

func RefCode(code []byte) (CodeRef, error) {
	if len(code) == 0 {
		return CodeRef{}, nil
	}
	if target, ok := types.ParseDelegation(code); ok {
		return CodeRef{Kind: KindDelegation, Target: target}, nil
	}
	if len(code) > maxCodeSize {
		return CodeRef{}, fmt.Errorf("code of %d bytes is above %d", len(code), maxCodeSize)
	}
	return CodeRef{Kind: KindHash, Hash: crypto.Keccak256Hash(code), Size: uint32(len(code))}, nil
}

type Account struct {
	Address   common.Address
	Nonce     uint64
	Balance   *uint256.Int
	Code      CodeRef
	SlotCount uint64
}

type FileSum struct {
	Bytes  uint64      `json:"bytes"`
	Digest common.Hash `json:"digest"`
}

type dataFile struct {
	w      io.Writer
	crc    hash.Hash32
	digest crypto.KeccakState
	size   uint64
	buf    []byte
	err    error
}

func newDataFile(w io.Writer, magic string) (dataFile, error) {
	f := dataFile{w: w, crc: crc32.New(castagnoli), digest: crypto.NewKeccakState()}
	err := f.write(append([]byte(magic), 0, 1, 0, 1))
	return f, err
}

func (f *dataFile) fail(err error) error {
	f.err = err
	return err
}

func (f *dataFile) write(b []byte) error {
	if _, err := f.w.Write(b); err != nil {
		return f.fail(err)
	}
	f.crc.Write(b)
	f.size += uint64(len(b))
	return nil
}

func (f *dataFile) entry(b []byte) error {
	f.digest.Write(b)
	return f.write(b)
}

func (f *dataFile) close(first, second uint64) (FileSum, error) {
	counts := binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64(f.buf[:0], first), second)
	if err := f.write(counts); err != nil {
		return FileSum{}, err
	}
	if err := f.write(f.crc.Sum(nil)); err != nil {
		return FileSum{}, err
	}
	sum := FileSum{Bytes: f.size}
	f.digest.Read(sum.Digest[:])
	f.err = errClosed
	return sum, nil
}

func appendUint(b, v []byte) []byte {
	v = common.TrimLeftZeroes(v)
	return append(append(b, byte(len(v))), v...)
}

type PartWriter struct {
	dataFile
	part               byte
	accounts, slots    uint64
	addr               common.Address
	addrHash, slotHash common.Hash
	want, got          uint64
}

func NewPartWriter(w io.Writer, part byte) (*PartWriter, error) {
	if part > 0xf {
		return nil, fmt.Errorf("part %d is above 15", part)
	}
	f, err := newDataFile(w, partMagic)
	if err != nil {
		return nil, err
	}
	return &PartWriter{dataFile: f, part: part}, nil
}

func (w *PartWriter) slotsDone() error {
	if w.err != nil {
		return w.err
	}
	if w.got != w.want {
		return w.fail(fmt.Errorf("account %s: %d slots written, SlotCount is %d", w.addr, w.got, w.want))
	}
	return nil
}

func (w *PartWriter) Account(addrHash common.Hash, a Account) error {
	if err := w.slotsDone(); err != nil {
		return err
	}
	balance := cmp.Or(a.Balance, new(uint256.Int))
	switch {
	case w.accounts > 0 && addrHash.Cmp(w.addrHash) <= 0:
		return w.fail(fmt.Errorf("account %s: not strictly after account %s", a.Address, w.addr))
	case addrHash[0]>>4 != w.part:
		return w.fail(fmt.Errorf("account %s: hash %s is not in part %x", a.Address, addrHash, w.part))
	case a.Code.Kind > KindDelegation:
		return w.fail(fmt.Errorf("account %s: unknown code kind %d", a.Address, a.Code.Kind))
	case a.Code.Kind == KindHash && (a.Code.Size == 0 || a.Code.Size > maxCodeSize):
		return w.fail(fmt.Errorf("account %s: code size %d is not from 1 to %d", a.Address, a.Code.Size, maxCodeSize))
	case a.Nonce == 0 && balance.IsZero() && a.Code.Kind == KindNone:
		return w.fail(fmt.Errorf("account %s: empty account", a.Address))
	}

	b := append(w.buf[:0], a.Address[:]...)
	b = appendUint(b, binary.BigEndian.AppendUint64(nil, a.Nonce))
	b = appendUint(b, balance.Bytes())
	b = append(b, a.Code.Kind)
	switch a.Code.Kind {
	case KindHash:
		b = append(b, a.Code.Hash[:]...)
		b = appendUint(b, binary.BigEndian.AppendUint32(nil, a.Code.Size))
	case KindDelegation:
		b = append(b, a.Code.Target[:]...)
	}
	b = appendUint(b, binary.BigEndian.AppendUint64(nil, a.SlotCount))
	w.buf = b

	w.accounts++
	w.addr, w.addrHash = a.Address, addrHash
	w.want, w.got = a.SlotCount, 0
	return w.entry(b)
}

func (w *PartWriter) Slot(slotHash, slot, value common.Hash) error {
	switch {
	case w.err != nil:
		return w.err
	case w.accounts == 0:
		return w.fail(fmt.Errorf("slot %s: no account before it", slot))
	case w.got == w.want:
		return w.fail(fmt.Errorf("account %s slot %s: more slots than SlotCount %d", w.addr, slot, w.want))
	case value == common.Hash{}:
		return w.fail(fmt.Errorf("account %s slot %s: zero value", w.addr, slot))
	case w.got > 0 && slotHash.Cmp(w.slotHash) <= 0:
		return w.fail(fmt.Errorf("account %s slot %s: not strictly after the slot before it", w.addr, slot))
	}
	w.buf = appendUint(append(w.buf[:0], slot[:]...), value[:])
	w.got++
	w.slots++
	w.slotHash = slotHash
	return w.entry(w.buf)
}

func (w *PartWriter) Close() (FileSum, error) {
	if err := w.slotsDone(); err != nil {
		return FileSum{}, err
	}
	return w.close(w.accounts, w.slots)
}

type CodeWriter struct {
	dataFile
	codes, codeBytes uint64
	last             common.Hash
}

func NewCodeWriter(w io.Writer) (*CodeWriter, error) {
	f, err := newDataFile(w, codeMagic)
	if err != nil {
		return nil, err
	}
	return &CodeWriter{dataFile: f}, nil
}

func (w *CodeWriter) Code(codeHash common.Hash, code []byte) error {
	if w.err != nil {
		return w.err
	}
	if len(code) == 0 || len(code) > maxCodeSize {
		return w.fail(fmt.Errorf("code %s: length %d is not from 1 to %d", codeHash, len(code), maxCodeSize))
	}
	if _, ok := types.ParseDelegation(code); ok {
		return w.fail(fmt.Errorf("code %s: delegation designator", codeHash))
	}
	if w.codes > 0 && codeHash.Cmp(w.last) <= 0 {
		return w.fail(fmt.Errorf("code %s: not strictly after code %s", codeHash, w.last))
	}
	if got := crypto.Keccak256Hash(code); got != codeHash {
		return w.fail(fmt.Errorf("code %s: the keccak256 of the code is %s", codeHash, got))
	}
	w.codes++
	w.codeBytes += uint64(len(code))
	w.last = codeHash
	w.buf = appendUint(append(w.buf[:0], codeHash[:]...), binary.BigEndian.AppendUint32(nil, uint32(len(code))))
	if err := w.entry(w.buf); err != nil {
		return err
	}
	return w.entry(code)
}

func (w *CodeWriter) Close() (FileSum, error) {
	if w.err != nil {
		return FileSum{}, w.err
	}
	return w.close(w.codes, w.codeBytes)
}
