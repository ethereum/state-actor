package nimbus

import (
	"encoding/binary"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// KvtGen row keys (execution_chain/db/storage_types.nim). DbKey.toOpenArray
// uses an INCLUSIVE end position, so the singleton keys are two bytes long.
// Hash keys are kind ‖ hash32; u64 keys are kind ‖ u64 little-endian (the
// key is a memcpy of the native integer).
const (
	kindGenericHash       byte = 0
	kindBlockNumberToHash byte = 1
	kindBlockHashToScore  byte = 2
	kindCanonicalHeadHash byte = 4
	kindFcuNumAndHash     byte = 8
	kindContractCode      byte = 20 // replaces the legacy contractHash = 6 (raw code)
)

// FCU record indexes for KeyFcu (db/fcu_db.nim).
const (
	FcuHead      uint64 = 0
	FcuFinalized uint64 = 1
	FcuSafe      uint64 = 2
)

func hashKey(kind byte, h common.Hash) []byte {
	out := make([]byte, 33)
	out[0] = kind
	copy(out[1:], h[:])
	return out
}

func u64Key(kind byte, u uint64) []byte {
	out := make([]byte, 9)
	out[0] = kind
	binary.LittleEndian.PutUint64(out[1:], u)
	return out
}

// KeyHeader → RLP(Header) of the block with hash h.
func KeyHeader(h common.Hash) []byte { return hashKey(kindGenericHash, h) }

// KeyBlockNumToHash → RLPHash(canonical hash of block n).
func KeyBlockNumToHash(n uint64) []byte { return u64Key(kindBlockNumberToHash, n) }

// KeyScore → RLP(total difficulty as UInt256) of the block with hash h.
// persistHeader reads the parent's score, so block 1 cannot be imported
// without the genesis row.
func KeyScore(h common.Hash) []byte { return hashKey(kindBlockHashToScore, h) }

// KeyCanonicalHead → RLPHash(head). Its presence is what initializeDb treats
// as "database already initialised".
var KeyCanonicalHead = []byte{kindCanonicalHeadHash, 0x00}

// KeyCode → CodeRecord(code) for codeHash. Never write an empty value: Kvt
// treats it as a delete.
func KeyCode(codeHash common.Hash) []byte { return hashKey(kindContractCode, codeHash) }

// Code record headers (core_db/core_apps.nim encodeCodeRecord).
const (
	codeOnlyRecord          byte = 0
	codeWithJumpdestsRecord byte = 1
)

// CodeRecord is the KeyCode value nimbus's ledger writes for code
// (persistCodeByHash with storedJumpdests): 0x01 ‖ code ‖ jumpdest bitmap,
// or 0x00 ‖ code for an EIP-7702 delegation designator, which gets no
// bitmap. Storing the bitmap spares nimbus from computing it when it loads
// the code; nimbus validates JUMP targets against it as stored, so a wrong
// bit is a consensus bug. code must be non-empty.
func CodeRecord(code []byte) []byte {
	if _, ok := types.ParseDelegation(code); ok {
		return append([]byte{codeOnlyRecord}, code...)
	}
	n := len(code)
	out := make([]byte, 1+n+(n+7)/8)
	out[0] = codeWithJumpdestsRecord
	copy(out[1:], code)
	markJumpdests(out[1+n:], code)
	return out
}

// markJumpdests sets bit i%8 of bitmap[i/8] for each JUMPDEST (0x5b) at
// offset i that is an opcode, not PUSH1..PUSH32 data (code_bytes.nim
// jumpdestBitmap). The bit order is LSB first, unlike geth's codeBitmap.
func markJumpdests(bitmap, code []byte) {
	for i := 0; i < len(code); i++ {
		switch op := code[i]; {
		case op == 0x5b:
			bitmap[i>>3] |= 1 << (i & 7)
		case op >= 0x60 && op <= 0x7f:
			i += int(op) - 0x5f
		}
	}
}

// KeyFcu → FcuValue for FcuHead / FcuFinalized / FcuSafe.
func KeyFcu(idx uint64) []byte { return u64Key(kindFcuNumAndHash, idx) }

// RLPHash is the RLP encoding of a 32-byte hash: 0xa0 ‖ h.
func RLPHash(h common.Hash) []byte {
	out := make([]byte, 33)
	out[0] = 0xa0
	copy(out[1:], h[:])
	return out
}

// RLPZeroScore is RLP(UInt256(0)), the total difficulty of a PoS genesis.
var RLPZeroScore = []byte{0x80}

// FcuValue is fcu_db.nim's record: BE64(number) ‖ hash (not RLP).
func FcuValue(number uint64, hash common.Hash) []byte {
	out := make([]byte, 40)
	binary.BigEndian.PutUint64(out[0:8], number)
	copy(out[8:], hash[:])
	return out
}
