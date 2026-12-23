package genesisartifact_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	ga "github.com/ethereum/state-actor/internal/genesisartifact"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.Join(strings.Fields(s), ""))
	require.NoError(t, err)
	return b
}

func TestPartVector(t *testing.T) {
	var buf bytes.Buffer
	w, err := ga.NewPartWriter(&buf, 6)
	require.NoError(t, err)

	contract := common.HexToAddress("0x0000000000000000000000000000000000001006")
	code, err := ga.RefCode(unhex(t, "6001600055"))
	require.NoError(t, err)
	require.NoError(t, w.Account(crypto.Keccak256Hash(contract[:]), ga.Account{Address: contract, Nonce: 1, Code: code, SlotCount: 2}))
	for _, s := range [][2]common.Hash{
		{common.HexToHash("0x00"), common.HexToHash("0x01")},
		{common.HexToHash("0x01"), common.HexToHash("0x0100")},
	} {
		require.NoError(t, w.Slot(crypto.Keccak256Hash(s[0][:]), s[0], s[1]))
	}

	eoa := common.HexToAddress("0x0000000000000000000000000000000000001001")
	require.NoError(t, w.Account(crypto.Keccak256Hash(eoa[:]), ga.Account{Address: eoa, Nonce: 1, Balance: uint256.NewInt(1e18)}))

	sum, err := w.Close()
	require.NoError(t, err)
	require.Equal(t, unhex(t, `
		455448535441544500010001
		0000000000000000000000000000000000001006 0101 00 01
		  7efcce47028dabcb0d42f3a7eda8820bf6f7f4e618398c2547d52f703cafb073 0105 0102
		  0000000000000000000000000000000000000000000000000000000000000000 0101
		  0000000000000000000000000000000000000000000000000000000000000001 020100
		0000000000000000000000000000000000001001 0101 080de0b6b3a7640000 00 00
		0000000000000002 0000000000000002 c5076323`), buf.Bytes())
	require.Equal(t, ga.FileSum{
		Bytes:  194,
		Digest: common.HexToHash("0xf05f44b2ae0a5f271e46dc0cdb6e7dc73226847454224286dc7d79172c07cba7"),
	}, sum)
}

func TestEmptyPartVector(t *testing.T) {
	var buf bytes.Buffer
	w, err := ga.NewPartWriter(&buf, 0)
	require.NoError(t, err)
	sum, err := w.Close()
	require.NoError(t, err)
	require.Equal(t, unhex(t, "45544853544154450001000100000000000000000000000000000000fe63c9c3"), buf.Bytes())
	require.Equal(t, ga.FileSum{
		Bytes:  32,
		Digest: common.HexToHash("0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470"),
	}, sum)
}

func TestCodeVector(t *testing.T) {
	var buf bytes.Buffer
	w, err := ga.NewCodeWriter(&buf)
	require.NoError(t, err)
	code := unhex(t, "6001600055")
	require.NoError(t, w.Code(crypto.Keccak256Hash(code), code))
	sum, err := w.Close()
	require.NoError(t, err)
	require.Equal(t, unhex(t, `
		455448434f44455300010001
		7efcce47028dabcb0d42f3a7eda8820bf6f7f4e618398c2547d52f703cafb073 0105 6001600055
		0000000000000001 0000000000000005 6c461438`), buf.Bytes())
	require.Equal(t, ga.FileSum{
		Bytes:  71,
		Digest: common.HexToHash("0x1b1980d07b2404475784566876fad48119e7897651026e5b056a1d0df458c16e"),
	}, sum)
}

var (
	addr   = common.HexToAddress("0x00000000000000000000000000000000000000aa")
	funded = ga.Account{Address: addr, Nonce: 1}
)

func at(first, last byte) common.Hash { return common.Hash{0: first, 31: last} }

func withSlots(n uint64) ga.Account { return ga.Account{Address: addr, Nonce: 1, SlotCount: n} }

var one = common.HexToHash("0x01")

func TestPartRefusals(t *testing.T) {
	name := "account " + addr.Hex()
	slot := " slot " + one.Hex()
	tests := []struct {
		name string
		run  func(w *ga.PartWriter) error
		want string
	}{
		{"same account", func(w *ga.PartWriter) error {
			require.NoError(t, w.Account(at(0x60, 5), funded))
			return w.Account(at(0x60, 5), funded)
		}, name + ": not strictly after account " + addr.Hex()},
		{"account before", func(w *ga.PartWriter) error {
			require.NoError(t, w.Account(at(0x60, 5), funded))
			return w.Account(at(0x60, 4), funded)
		}, name + ": not strictly after account"},
		{"part below", func(w *ga.PartWriter) error {
			return w.Account(at(0x5f, 0), funded)
		}, name + ": hash " + at(0x5f, 0).Hex() + " is not in part 6"},
		{"part above", func(w *ga.PartWriter) error {
			return w.Account(at(0x70, 0), funded)
		}, "is not in part 6"},
		{"empty", func(w *ga.PartWriter) error {
			return w.Account(at(0x60, 0), ga.Account{Address: addr, Balance: new(uint256.Int)})
		}, name + ": empty account"},
		{"empty with slots", func(w *ga.PartWriter) error {
			return w.Account(at(0x60, 0), ga.Account{Address: addr, SlotCount: 1})
		}, name + ": empty account"},
		{"kind", func(w *ga.PartWriter) error {
			return w.Account(at(0x60, 0), ga.Account{Address: addr, Nonce: 1, Code: ga.CodeRef{Kind: 3}})
		}, name + ": unknown code kind 3"},
		{"code size 0", func(w *ga.PartWriter) error {
			return w.Account(at(0x60, 0), ga.Account{Address: addr, Code: ga.CodeRef{Kind: ga.KindHash}})
		}, name + ": code size 0 is not from 1 to 16777216"},
		{"code size above", func(w *ga.PartWriter) error {
			return w.Account(at(0x60, 0), ga.Account{Address: addr, Code: ga.CodeRef{Kind: ga.KindHash, Size: 1<<24 + 1}})
		}, name + ": code size 16777217 is not from 1 to 16777216"},
		{"zero value", func(w *ga.PartWriter) error {
			require.NoError(t, w.Account(at(0x60, 0), withSlots(1)))
			return w.Slot(at(1, 0), one, common.Hash{})
		}, name + slot + ": zero value"},
		{"same slot", func(w *ga.PartWriter) error {
			require.NoError(t, w.Account(at(0x60, 0), withSlots(2)))
			require.NoError(t, w.Slot(at(1, 5), one, one))
			return w.Slot(at(1, 5), one, one)
		}, name + slot + ": not strictly after the slot before it"},
		{"slot before", func(w *ga.PartWriter) error {
			require.NoError(t, w.Account(at(0x60, 0), withSlots(2)))
			require.NoError(t, w.Slot(at(1, 5), one, one))
			return w.Slot(at(1, 4), one, one)
		}, "not strictly after the slot before it"},
		{"slot without account", func(w *ga.PartWriter) error {
			return w.Slot(at(1, 0), one, one)
		}, "slot " + one.Hex() + ": no account before it"},
		{"extra slot", func(w *ga.PartWriter) error {
			require.NoError(t, w.Account(at(0x60, 0), withSlots(1)))
			require.NoError(t, w.Slot(at(1, 0), one, one))
			return w.Slot(at(1, 1), one, one)
		}, name + slot + ": more slots than SlotCount 1"},
		{"missing slot at next account", func(w *ga.PartWriter) error {
			require.NoError(t, w.Account(at(0x60, 0), withSlots(2)))
			require.NoError(t, w.Slot(at(1, 0), one, one))
			return w.Account(at(0x60, 1), funded)
		}, name + ": 1 slots written, SlotCount is 2"},
		{"missing slot at close", func(w *ga.PartWriter) error {
			require.NoError(t, w.Account(at(0x60, 0), withSlots(1)))
			_, err := w.Close()
			return err
		}, name + ": 0 slots written, SlotCount is 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			w, err := ga.NewPartWriter(&buf, 6)
			require.NoError(t, err)
			err = tt.run(w)
			require.ErrorContains(t, err, tt.want)

			n := buf.Len()
			require.Equal(t, err, w.Account(at(0x6f, 0xff), funded))
			require.Equal(t, err, w.Slot(at(2, 0), one, one))
			sum, again := w.Close()
			require.Equal(t, err, again)
			require.Zero(t, sum)
			require.Equal(t, n, buf.Len())
		})
	}
}

func TestPartNumber(t *testing.T) {
	var buf bytes.Buffer
	_, err := ga.NewPartWriter(&buf, 16)
	require.ErrorContains(t, err, "part 16 is above 15")
	require.Zero(t, buf.Len())

	w, err := ga.NewPartWriter(&buf, 15)
	require.NoError(t, err)
	require.NoError(t, w.Account(at(0xf0, 0), funded))
	require.NoError(t, w.Account(at(0xff, 0xff), funded))
	_, err = w.Close()
	require.NoError(t, err)
}

func TestAccountRecords(t *testing.T) {
	max256 := new(uint256.Int).SetAllOne()
	head := "00000000000000000000000000000000000000aa "
	ff32 := strings.Repeat("ff", 32)
	target := strings.Repeat("22", 20)
	tests := []struct {
		name string
		a    ga.Account
		want string
	}{
		{"max nonce", ga.Account{Nonce: 1<<64 - 1}, "08ffffffffffffffff 00 00 00"},
		{"max balance", ga.Account{Balance: max256}, "00 20" + ff32 + " 00 00"},
		{"nil balance", ga.Account{Nonce: 1}, "0101 00 00 00"},
		{"zero balance", ga.Account{Nonce: 1, Balance: new(uint256.Int)}, "0101 00 00 00"},
		{"code of 1 byte", ga.Account{Code: ga.CodeRef{Kind: ga.KindHash, Hash: one, Size: 1}},
			"00 00 01 " + strings.Repeat("00", 31) + "01 0101 00"},
		{"code of 2^24 bytes", ga.Account{Code: ga.CodeRef{Kind: ga.KindHash, Hash: one, Size: 1 << 24}},
			"00 00 01 " + strings.Repeat("00", 31) + "01 0401000000 00"},
		{"delegation", ga.Account{Code: ga.CodeRef{Kind: ga.KindDelegation, Target: common.HexToAddress(target)}},
			"00 00 02 " + target + " 00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			w, err := ga.NewPartWriter(&buf, 0)
			require.NoError(t, err)
			tt.a.Address = addr
			require.NoError(t, w.Account(at(0, 0), tt.a))
			require.Equal(t, unhex(t, head+tt.want), buf.Bytes()[12:])
			_, err = w.Close()
			require.NoError(t, err)
		})
	}
}

func TestSlotRecords(t *testing.T) {
	ff32 := strings.Repeat("ff", 32)
	var buf bytes.Buffer
	w, err := ga.NewPartWriter(&buf, 0)
	require.NoError(t, err)
	require.NoError(t, w.Account(at(0, 0), withSlots(2)))
	n := buf.Len()
	require.NoError(t, w.Slot(common.Hash{}, one, one))
	require.NoError(t, w.Slot(at(0, 1), one, common.HexToHash(ff32)))
	key := strings.Repeat("00", 31) + "01"
	require.Equal(t, unhex(t, key+"0101"+key+"20"+ff32), buf.Bytes()[n:])
	_, err = w.Close()
	require.NoError(t, err)
}

func TestSlotOrderIsPerAccount(t *testing.T) {
	w, err := ga.NewPartWriter(io.Discard, 0)
	require.NoError(t, err)
	require.NoError(t, w.Account(at(0, 1), withSlots(1)))
	require.NoError(t, w.Slot(at(9, 0), one, one))
	require.NoError(t, w.Account(at(0, 2), withSlots(1)))
	require.NoError(t, w.Slot(at(1, 0), one, one))
	_, err = w.Close()
	require.NoError(t, err)
}

func TestCodeRefusals(t *testing.T) {
	short := []byte{0x60}
	shortHash := crypto.Keccak256Hash(short)
	other := []byte{0x61}
	otherHash := crypto.Keccak256Hash(other)
	first, second := short, other
	if shortHash.Cmp(otherHash) > 0 {
		first, second = other, short
	}
	firstHash, secondHash := crypto.Keccak256Hash(first), crypto.Keccak256Hash(second)
	over := make([]byte, 1<<24+1)
	delegation := types.AddressToDelegation(addr)

	tests := []struct {
		name string
		run  func(w *ga.CodeWriter) error
		want string
	}{
		{"no code", func(w *ga.CodeWriter) error {
			return w.Code(crypto.Keccak256Hash(nil), nil)
		}, "length 0 is not from 1 to 16777216"},
		{"too long", func(w *ga.CodeWriter) error {
			return w.Code(crypto.Keccak256Hash(over), over)
		}, "length 16777217 is not from 1 to 16777216"},
		{"delegation", func(w *ga.CodeWriter) error {
			return w.Code(crypto.Keccak256Hash(delegation), delegation)
		}, "code " + crypto.Keccak256Hash(delegation).Hex() + ": delegation designator"},
		{"wrong hash", func(w *ga.CodeWriter) error {
			return w.Code(otherHash, short)
		}, "code " + otherHash.Hex() + ": the keccak256 of the code is " + shortHash.Hex()},
		{"same code", func(w *ga.CodeWriter) error {
			require.NoError(t, w.Code(shortHash, short))
			return w.Code(shortHash, short)
		}, "code " + shortHash.Hex() + ": not strictly after code " + shortHash.Hex()},
		{"code before", func(w *ga.CodeWriter) error {
			require.NoError(t, w.Code(secondHash, second))
			return w.Code(firstHash, first)
		}, "code " + firstHash.Hex() + ": not strictly after code " + secondHash.Hex()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			w, err := ga.NewCodeWriter(&buf)
			require.NoError(t, err)
			err = tt.run(w)
			require.ErrorContains(t, err, tt.want)

			n := buf.Len()
			require.Equal(t, err, w.Code(shortHash, short))
			sum, again := w.Close()
			require.Equal(t, err, again)
			require.Zero(t, sum)
			require.Equal(t, n, buf.Len())
		})
	}
}

func TestLongestCode(t *testing.T) {
	code := make([]byte, 1<<24)
	w, err := ga.NewCodeWriter(io.Discard)
	require.NoError(t, err)
	require.NoError(t, w.Code(crypto.Keccak256Hash(code), code))
	sum, err := w.Close()
	require.NoError(t, err)
	require.Equal(t, uint64(12+32+5+1<<24+20), sum.Bytes)
}

func TestRefCode(t *testing.T) {
	delegation := types.AddressToDelegation(addr)
	hashed := func(code []byte) ga.CodeRef {
		return ga.CodeRef{Kind: ga.KindHash, Hash: crypto.Keccak256Hash(code), Size: uint32(len(code))}
	}
	notPrefixed := append([]byte{0xef, 0x01, 0x01}, addr[:]...)
	longer := append(bytes.Clone(delegation), 0)
	longest := make([]byte, 1<<24)
	for name, tt := range map[string]struct {
		code []byte
		want ga.CodeRef
	}{
		"nil":          {nil, ga.CodeRef{}},
		"empty":        {[]byte{}, ga.CodeRef{}},
		"delegation":   {delegation, ga.CodeRef{Kind: ga.KindDelegation, Target: addr}},
		"not prefixed": {notPrefixed, hashed(notPrefixed)},
		"22 bytes":     {delegation[:22], hashed(delegation[:22])},
		"24 bytes":     {longer, hashed(longer)},
		"2^24 bytes":   {longest, hashed(longest)},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ga.RefCode(tt.code)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
	_, err := ga.RefCode(make([]byte, 1<<24+1))
	require.ErrorContains(t, err, "code of 16777217 bytes is above 16777216")
}

func TestClosed(t *testing.T) {
	var buf bytes.Buffer
	part, err := ga.NewPartWriter(&buf, 0)
	require.NoError(t, err)
	_, err = part.Close()
	require.NoError(t, err)
	n := buf.Len()
	_, err = part.Close()
	require.ErrorContains(t, err, "writer is closed")
	require.ErrorContains(t, part.Account(at(0, 0), funded), "writer is closed")
	require.ErrorContains(t, part.Slot(at(0, 0), one, one), "writer is closed")
	require.Equal(t, n, buf.Len())

	code, err := ga.NewCodeWriter(&buf)
	require.NoError(t, err)
	_, err = code.Close()
	require.NoError(t, err)
	n = buf.Len()
	_, err = code.Close()
	require.ErrorContains(t, err, "writer is closed")
	require.ErrorContains(t, code.Code(crypto.Keccak256Hash([]byte{1}), []byte{1}), "writer is closed")
	require.Equal(t, n, buf.Len())
}

var errDisk = errors.New("disk full")

type failOnce struct{ after int }

func (f *failOnce) Write(p []byte) (int, error) {
	f.after--
	if f.after == -1 {
		return 0, errDisk
	}
	return len(p), nil
}

func TestPartWriteError(t *testing.T) {
	for failed := range 5 {
		w, err := ga.NewPartWriter(&failOnce{after: failed}, 0)
		if failed == 0 {
			require.ErrorIs(t, err, errDisk, "header write")
			require.Nil(t, w)
		}
		if err == nil {
			err = w.Account(at(0, 0), withSlots(1))
			if err == nil {
				err = w.Slot(at(0, 0), one, one)
			}
			_, closeErr := w.Close()
			require.ErrorIs(t, closeErr, errDisk, "write %d", failed)
		}
		require.ErrorIs(t, err, errOrNil(failed < 3), "write %d", failed)
	}
}

func TestCodeWriteError(t *testing.T) {
	code := []byte{0x60}
	for failed := range 5 {
		w, err := ga.NewCodeWriter(&failOnce{after: failed})
		if failed == 0 {
			require.ErrorIs(t, err, errDisk, "header write")
			require.Nil(t, w)
		}
		if err == nil {
			err = w.Code(crypto.Keccak256Hash(code), code)
			_, closeErr := w.Close()
			require.ErrorIs(t, closeErr, errDisk, "write %d", failed)
		}
		require.ErrorIs(t, err, errOrNil(failed < 3), "write %d", failed)
	}
}

func errOrNil(failed bool) error {
	if failed {
		return errDisk
	}
	return nil
}
