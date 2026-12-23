# Genesis state artifact

| | |
|---|---|
| Format version | 1 |
| Status | Draft |
| Date | 2026-12-10 |

## 1. Abstract

This document defines a client-neutral file set that carries the complete state of an Ethereum execution chain at
block 0, with the chain config and the block-0 header. A producer writes the artifact once. Each execution client
reads it with its own importer.

## 2. Motivation

Test and benchmark tools generate large genesis states. A tool that writes each client's database itself must follow
every storage and fork change of every client. A neutral artifact moves the native encoding into each client's own
importer: one producer, one format, many readers.

```mermaid
flowchart LR
  gen["producer"] --> art["manifest.json<br/>code.bin<br/>state.0.bin … state.f.bin"]
  art --> r1["client A importer"]
  art --> r2["client B importer"]
  anc(["anchor<br/>block-0 hash + configDigest"]) --> r1
  anc --> r2
```

## 3. Conventions and terms

- Sections 3 to 12 are normative. Sections 1, 2, 13, 14, 15 and Appendix A are informative. Section 16 lists the
  documents that both kinds refer to.
- The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY are to be read as in RFC 2119 and RFC 8174 when, and only
  when, they appear in capitals.
- Fixed-width integers are unsigned and big-endian.
- **keccak256**: Keccak-256 as Ethereum uses it (original Keccak padding, not FIPS 202 SHA3-256).
  keccak256 of the empty string is `0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`. This
  document assumes that keccak256 is collision-resistant.
- **CRC-32C**: the CRC with the Castagnoli polynomial `0x1EDC6F41` (reflected `0x82F63B78`), initial value
  `0xFFFFFFFF`, reflected input and output, final XOR `0xFFFFFFFF`. Its value for ASCII `123456789` is `0xE3069283`.
- **Artifact**: one directory that holds `manifest.json`, the code file `code.bin` and 16 part files.
- **Part**: one of the 16 state files. **Data file**: a part or the code file.
- **Producer**: a program that writes an artifact. **Reader**: a program that checks and reads an artifact, for
  example a client's importer.
- **hashFn**: the hash function named in the data file headers. Version 1 defines keccak256 only.
- **uint**: the variable-length integer of section 5.2.
- **Empty account**: an account with nonce 0, balance 0 and no code (EIP-161). Storage does not count.
- **Delegation designator**: 23 bytes of code, `0xef0100` followed by a 20-byte address (EIP-7702).
- **Quantity** and **data**: the JSON encodings of the Ethereum execution APIs. A quantity is `0x` and hex digits
  with no leading zero; zero is `0x0`. Data is `0x` and two hex digits per byte. Producers write lowercase hex
  digits. Outside `config`, readers accept either case and compare decoded values; inside `config`, section 8.4
  requires lowercase.

## 4. File set

```text
manifest.json
code.bin
state.0.bin … state.f.bin
```

- The artifact directory MUST hold these 18 entries. Each of them MUST be a regular file; a symbolic link is invalid.
  A part name carries one lowercase hex digit `n`, `0` to `f`. Any other entry in the directory is not part of the
  artifact, and a reader ignores it.
- Part `n` MUST hold exactly the accounts whose `hashFn(address)` has `n` as its high nibble (first byte >> 4).
- `code.bin` MUST hold each distinct code that an account references by hash, once.
- A producer MUST write all 16 parts and the code file. A part with no account, and a code file with no code, is a
  header and a trailer only: 32 bytes.

## 5. Data files

### 5.1 Part layout

```text
part          = header | entry * accountCount | trailer
header        = magic[8] | version[2] | hashFn[2]
entry         = accountRecord | slotRecord * accountRecord.slotCount
accountRecord = address[20] | nonce:uint | balance:uint | kind[1] | codeRef | slotCount:uint
slotRecord    = slot[32] | value:uint
trailer       = accountCount[8] | partSlotCount[8] | crc[4]
uint          = len[1] | bytes[len]
```

| offset | size | field | value |
|---|---|---|---|
| 0 | 8 | `magic` | ASCII `ETHSTATE` |
| 8 | 2 | `version` | `0x0001` |
| 10 | 2 | `hashFn` | `0x0001` = keccak256; every other value is reserved |
| size − 20 | 8 | `accountCount` | the number of accountRecords in the part |
| size − 12 | 8 | `partSlotCount` | the number of slotRecords in the part |
| size − 4 | 4 | `crc` | CRC-32C (section 5.4) |

| record field | encoding | meaning |
|---|---|---|
| `address` | 20 bytes | the account address |
| `nonce` | uint, at most 8 bytes | the account nonce (EIP-2681) |
| `balance` | uint, at most 32 bytes | the balance in wei |
| `kind` | 1 byte | what `codeRef` holds: `0x00`, `0x01` or `0x02`; every other value is invalid |
| `codeRef` | by `kind` | `0x00`: empty, the account has no code. `0x01`: `codeHash[32] \| codeSize:uint`, the code is the code file entry with that hash; `codeSize` has at most 4 bytes and a value from 1 to 2^24. `0x02`: `target[20]`, the code is the delegation designator `0xef0100 \|\| target` |
| `slotCount` | uint, at most 8 bytes | the number of slotRecords that follow this accountRecord |
| `slot` | 32 bytes | the storage key |
| `value` | uint, at most 32 bytes, not zero | the storage value |

### 5.2 uint

- `bytes` is the value in big-endian order with no leading zero byte. Zero is `len` 0 with no `bytes`.
- `len` MUST NOT exceed the width of the field. A reader left-pads `bytes` with zero bytes to that width.

### 5.3 Code file layout

```text
code.bin  = header | codeEntry * codeCount | trailer
header    = magic[8] | version[2] | hashFn[2]
codeEntry = codeHash[32] | codeLen:uint | code[codeLen]
trailer   = codeCount[8] | codeBytes[8] | crc[4]
```

- `magic` is ASCII `ETHCODES`; `version` and `hashFn` are those of the parts.
- `codeHash` is `hashFn(code)`. `codeLen` has at most 4 bytes and a value from 1 to 2^24.
- `codeCount` is the number of entries; `codeBytes` is the sum of their `codeLen`.

### 5.4 Checksum and digest

- `crc` is the CRC-32C over every byte of the data file before the `crc` field: the header, the entries and the two
  counts, in file order. It is stored as a big-endian uint32. A producer writes a data file in one pass.
- The digest of a data file is `hashFn` over its entries: the bytes after the header and before the trailer. The
  manifest records it (section 8.2). The digest of a data file with no entry is keccak256 of the empty string.
- Vectors. A part with no account, 32 bytes, `crc` `0xFE63C9C3`:

  ```text
  45544853544154450001000100000000000000000000000000000000fe63c9c3
  ```

- A part with two accounts, `state.6.bin`, 194 bytes, `crc` `0xC5076323`, digest
  `0xf05f44b2ae0a5f271e46dc0cdb6e7dc73226847454224286dc7d79172c07cba7`. It holds, in this order, the contract
  `0x0000000000000000000000000000000000001006` (nonce 1, balance 0, code `0x6001600055` by hash, slot 0 = `0x01`,
  slot 1 = `0x0100`) and the EOA `0x0000000000000000000000000000000000001001` (nonce 1, balance 10^18, no code):

  ```text
  455448535441544500010001
  0000000000000000000000000000000000001006 0101 00 01
    7efcce47028dabcb0d42f3a7eda8820bf6f7f4e618398c2547d52f703cafb073 0105 0102
    0000000000000000000000000000000000000000000000000000000000000000 0101
    0000000000000000000000000000000000000000000000000000000000000001 020100
  0000000000000000000000000000000000001001 0101 080de0b6b3a7640000 00 00
  0000000000000002 0000000000000002 c5076323
  ```

- The code file of that artifact, 71 bytes, `crc` `0x6C461438`, digest
  `0x1b1980d07b2404475784566876fad48119e7897651026e5b056a1d0df458c16e`:

  ```text
  455448434f44455300010001
  7efcce47028dabcb0d42f3a7eda8820bf6f7f4e618398c2547d52f703cafb073 0105 6001600055
  0000000000000001 0000000000000005 6c461438
  ```

- The state root of that artifact, the other 15 parts empty, is
  `0x3984d1a30151e9613ac82d7148fcdf0c1d2a52de443333ef12fe93acebdd0b37`; the contract's storage root is
  `0x0d511b22e33543d00d074e398053bbf7ef8bcf0ebe8492f171b95c1a79917f72`.

### 5.5 Data file rules

- The file ends right after the trailer. It has no padding.
- In a valid part, an accountRecord takes 25 to 109 bytes and a slotRecord 34 to 65 bytes. A codeEntry takes 34 to
  37 bytes plus its code.

## 6. Canonical form

A producer MUST write an artifact with these properties, and a reader MUST judge an artifact without them invalid:

1. In each part, accounts are in strictly ascending order of `hashFn(address)`, compared as byte strings.
2. In each account, slots are in strictly ascending order of `hashFn(slot)`.
3. Every uint is minimal and within its width (section 5.2).
4. No slot value is zero.
5. No account is empty, with or without slots: nonce 0, balance 0 and `kind` `0x00` together are invalid. Version 1
   covers chains merged at genesis, and EIP-7523 forbids empty accounts in their genesis.
6. An account whose code is a delegation designator has `kind` `0x02`. The code file holds no delegation designator.
7. In the code file, entries are in strictly ascending order of `codeHash`, and each `codeHash` equals `hashFn(code)`.
8. Every `kind` `0x01` reference names an entry of the code file, and its `codeSize` equals that entry's `codeLen`.
   Every entry of the code file is named by at least one account.

The parts are the whole state at block 0: an address has an account only when a record for it exists, and a
precompile address without a record has no account. A reader MUST NOT add an account from `config` or from its own
defaults, and MUST NOT drop a record. A producer MUST write every account of the state it intends, system contracts
and predeploys included; no reader can check this. Version 1 has no list of mandatory addresses.

A state in which two addresses, or two slots of one account, have the same `hashFn` value cannot be written; a
producer MUST refuse it. Every other state whose records fit the field widths of sections 5.1 and 5.3 and whose data
files fit the size limit of section 8.2 has exactly one encoding as 17 data files.

## 7. State root

The state root is the root of the Ethereum Merkle Patricia Trie, built from the records as this section says. RLP,
hex-prefix encoding and the trie are those of the Ethereum Yellow Paper, Appendices B, C and D. go-ethereum's
`trie.StackTrie` (`trie/stacktrie.go` at `3ffef733ca`) computes the same roots and serves as the reference
implementation. The state root does not depend on `hashFn`.

- The storage trie of an account maps `keccak256(slot)` to `RLP(v)`, for each of its slotRecords. `v` is the value
  as a big-endian byte string with no leading zero byte, the uint `bytes` field.
- The storage root of an account is the root of its storage trie. An account with no slots has the empty trie root
  `0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421`.
- The code hash of an account is keccak256 of the empty string for `kind` `0x00`, `codeHash` for `kind` `0x01`, and
  `keccak256(0xef0100 || target)` for `kind` `0x02`.
- The state trie maps `keccak256(address)` to `RLP([nonce, balance, storageRoot, codeHash])` for each account.
  `nonce` and `balance` are RLP integers; `storageRoot` and `codeHash` are 32-byte strings.
- The state root is the root of the state trie.

## 8. Manifest

### 8.1 Example (abridged)

```json
{
  "format": "eth-genesis-state",
  "version": 1,
  "trie": "mpt",
  "config": { "chainId": 1337, "homesteadBlock": 0, "…": 0, "londonBlock": 0, "terminalTotalDifficulty": 0,
              "shanghaiTime": 0, "cancunTime": 0, "pragueTime": 0, "osakaTime": 0,
              "depositContractAddress": "0x00000000219ab540356cbb839cbe05303d7705fa",
              "blobSchedule": { "cancun": { "target": 3, "max": 6, "baseFeeUpdateFraction": 3338477 },
                                "prague": { "target": 6, "max": 9, "baseFeeUpdateFraction": 5007716 } } },
  "configDigest": "0x…",
  "header": {
    "parentHash": "0x0000…0000", "sha3Uncles": "0x1dcc…9347", "miner": "0x0000…0000", "stateRoot": "0x…",
    "transactionsRoot": "0x56e8…b421", "receiptsRoot": "0x56e8…b421", "logsBloom": "0x0000…0000",
    "difficulty": "0x0", "number": "0x0", "gasLimit": "0x3938700", "gasUsed": "0x0", "timestamp": "0x0",
    "extraData": "0x", "mixHash": "0x0000…0000", "nonce": "0x0000000000000000", "baseFeePerGas": "0x3b9aca00",
    "withdrawalsRoot": "0x56e8…b421", "blobGasUsed": "0x0", "excessBlobGas": "0x0",
    "parentBeaconBlockRoot": "0x0000…0000", "requestsHash": "0xe3b0…b855", "hash": "0x…"
  },
  "code": { "bytes": 71, "digest": "0x1b19…c16e" },
  "parts": [ { "bytes": 32, "digest": "0xc5d2…a470" }, "… 15 more …" ],
  "generator": { "name": "state-actor", "version": "…", "seed": 1, "args": [] }
}
```

### 8.2 Members

The top-level object has exactly these members:

| member | required | value |
|---|---|---|
| `format` | yes | the string `"eth-genesis-state"` |
| `version` | yes | the integer `1`; equal to every data file's `version` |
| `trie` | yes | the commitment that `header.stateRoot` is in: `"mpt"`, the state root of section 7. `"pbt"` and `"eip7864"` are reserved. A reader judges every value but `"mpt"` invalid |
| `config` | yes | the chain config (section 8.4) |
| `configDigest` | yes | data, 32 bytes: keccak256 of the canonical encoding of `config` (section 8.5) |
| `header` | yes | the block-0 header (section 8.6) |
| `code` | yes | an object with exactly the members `bytes` (integer from 32 to 2^63 − 1: the size of `code.bin`) and `digest` (data, 32 bytes: its digest) |
| `parts` | yes | an array of exactly 16 objects, for `state.0.bin` to `state.f.bin` in that order, each with exactly the members `bytes` and `digest` as in `code` |
| `generator` | no | an object for provenance. A reader MUST NOT use its contents for any check other than the JSON rules |

### 8.3 JSON rules

- The manifest is I-JSON (RFC 7493), UTF-8, with no byte order mark: its first three bytes MUST NOT be `EF BB BF`.
- No member name repeats in any object of the manifest; a reader MUST judge a manifest with a repeat invalid.
- Every number outside `generator` MUST match `0|[1-9][0-9]*`: no sign, fraction, exponent or leading zero. A reader
  MUST decode it exactly, at any size.
- `null` is not a valid value anywhere in `config` or `header`.
- An object member that this document does not list makes the manifest invalid, except inside `generator`.
- Whitespace and member order are free in every object, `config` and `header` included.

### 8.4 Chain config

`config` uses the member names of the `config` object of a go-ethereum `genesis.json`. Version 1 admits only chains
merged at genesis with Prague active at block 0. A member not in this table makes the artifact invalid; examples are
`daoForkBlock`, `muirGlacierBlock`, `arrowGlacierBlock`, `grayGlacierBlock`, `mergeNetsplitBlock`, `eip170Time`,
`bogotaTime`, `binaryTrieTime`, `ethash` and `clique`.

| member | required | value |
|---|---|---|
| `chainId` | yes | integer from 1 to 2^256 − 1 |
| `homesteadBlock`, `eip150Block`, `eip155Block`, `eip158Block`, `byzantiumBlock`, `constantinopleBlock`, `petersburgBlock`, `istanbulBlock`, `berlinBlock`, `londonBlock` | yes | `0` |
| `terminalTotalDifficulty` | yes | `0` |
| `shanghaiTime`, `cancunTime`, `pragueTime` | yes | `0` |
| `osakaTime`, `bpo1Time`, `bpo2Time`, `amsterdamTime`, `bpo3Time`, `bpo4Time`, `bpo5Time` | no | integer from 0 to 2^64 − 1 |
| `depositContractAddress` | yes | data, 20 bytes, lowercase hex digits: the deposit contract address of EIP-6110 |
| `blobSchedule` | yes | an object with exactly the members `cancun`, `prague`, and `bpoN` for each `bpoNTime` present |

- The optional fork times, when present, MUST NOT decrease in the table order: `osakaTime` ≤ `bpo1Time` ≤ `bpo2Time`
  ≤ `amsterdamTime` ≤ `bpo3Time` ≤ `bpo4Time` ≤ `bpo5Time`. Each of them except `osakaTime` requires `osakaTime`.
- Each `blobSchedule` entry has exactly the members `target`, `max` and `baseFeeUpdateFraction`, all integers, with
  1 ≤ `target` ≤ `max` ≤ 2^32 − 1 (the bound that `compute_fork_digest` of EIP-7892 puts on `max`) and
  1 ≤ `baseFeeUpdateFraction` ≤ 2^64 − 1.
- At a given time, the blob parameters in force are those of the last entry, in the order `cancun`, `prague`, `bpo1`
  to `bpo5`, whose fork is active. Osaka and Amsterdam have no entry of their own.
- Version 1 has no config member that selects a commitment other than MPT.

### 8.5 configDigest

`configDigest` = keccak256 of the canonical encoding of `config`. The canonical encoding exists only to compute the
digest; the manifest itself can write `config` with any whitespace and member order. The encoding is computed from
the parsed JSON value of `config` as the manifest gives it, with string escapes decoded, and not from a client's
structure with defaults applied.

- Members are sorted by name in byte order, at every level. All names are ASCII.
- No whitespace occurs outside strings.
- Strings are escaped as RFC 8785 escapes them.
- A number is written in decimal with no sign, leading zero, fraction or exponent.

Vectors:

| config | digest |
|---|---|
| `{"chainId":1337,"terminalTotalDifficulty":0}` (an encoding vector only; it is not a valid version-1 config) | `0xd8e91311706520fa11c8b9d42e2f0c88bcf6cdfccc2e740cba9c8f46a4453069` |
| `{"berlinBlock":0,"blobSchedule":{"cancun":{"baseFeeUpdateFraction":3338477,"max":6,"target":3},"prague":{"baseFeeUpdateFraction":5007716,"max":9,"target":6}},"byzantiumBlock":0,"cancunTime":0,"chainId":1337,"constantinopleBlock":0,"depositContractAddress":"0x00000000219ab540356cbb839cbe05303d7705fa","eip150Block":0,"eip155Block":0,"eip158Block":0,"homesteadBlock":0,"istanbulBlock":0,"londonBlock":0,"petersburgBlock":0,"pragueTime":0,"shanghaiTime":0,"terminalTotalDifficulty":0}` | `0xc9f920d3411bef6aad44cb9c0fd319322a6b0a604f13e149ec734ba08c83ab5d` |

A reader MUST compute the digest and MUST judge the artifact invalid when it differs from `configDigest`.

### 8.6 Header

`header` has the members of this table and, optionally, `hash`. The table order is the RLP field order; the JSON
member order is free. Amsterdam is active at block 0 when `amsterdamTime` is present and at most `header.timestamp`;
`blockAccessListHash` and `slotNumber` MUST be present if, and only if, Amsterdam is active at block 0. Every other row
is required.

| # | member | JSON | width | value |
|---|---|---|---|---|
| 1 | `parentHash` | data | 32 bytes | the zero hash |
| 2 | `sha3Uncles` | data | 32 bytes | `0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347` |
| 3 | `miner` | data | 20 bytes | free |
| 4 | `stateRoot` | data | 32 bytes | the state root in the commitment `trie` names, or the zero hash when the producer claims no root |
| 5 | `transactionsRoot` | data | 32 bytes | the empty trie root |
| 6 | `receiptsRoot` | data | 32 bytes | the empty trie root |
| 7 | `logsBloom` | data | 256 bytes | all zero |
| 8 | `difficulty` | quantity | 256 bits | `0x0` |
| 9 | `number` | quantity | 64 bits | `0x0` |
| 10 | `gasLimit` | quantity | 64 bits | free, from 5,000 to 2^63 − 1 |
| 11 | `gasUsed` | quantity | 64 bits | `0x0` |
| 12 | `timestamp` | quantity | 64 bits | free |
| 13 | `extraData` | data | 0 to 32 bytes | free |
| 14 | `mixHash` | data | 32 bytes | free |
| 15 | `nonce` | data | 8 bytes | `0x0000000000000000` |
| 16 | `baseFeePerGas` | quantity | 256 bits | free |
| 17 | `withdrawalsRoot` | data | 32 bytes | the empty trie root |
| 18 | `blobGasUsed` | quantity | 64 bits | `0x0` |
| 19 | `excessBlobGas` | quantity | 64 bits | free |
| 20 | `parentBeaconBlockRoot` | data | 32 bytes | the zero hash |
| 21 | `requestsHash` | data | 32 bytes | `0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`, sha256 of the empty string (EIP-7685) |
| 22 | `blockAccessListHash` | data | 32 bytes | `0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347`, keccak256(rlp([])) (EIP-7928) |
| 23 | `slotNumber` | quantity | 64 bits | free |

- A data member MUST have exactly its width, or a length within its range. A quantity MUST fit its width.
- The empty trie root is `0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421`.
- `hash` is data, 32 bytes: the block-0 hash. It MUST be absent when `stateRoot` is the zero hash, and MAY be present
  otherwise. It never enters the RLP list.
- Block-0 hash: keccak256 of the RLP list of the table members present, in table order. A data member is an RLP byte
  string of its bytes; a quantity is an RLP integer (zero is the empty byte string). When `stateRoot` is the zero
  hash, the reader uses the state root it computed for member 4.

## 9. Reader checks

A reader MUST judge an artifact invalid, and MUST NOT import it, when it fails any of these checks. It MUST judge the
artifact valid when it passes all of them. It SHOULD report the check, the file and the byte offset of a violation it
finds; when an artifact has several violations, a reader MAY report any of them. A failure of the reader itself, such
as no disk space, is not a verdict on the artifact. Neither is a limit of the reader: when it cannot import a valid
artifact, for example one with Amsterdam active at block 0 on a client without Amsterdam, the artifact stays valid.
A reader MAY parse data files before it has the manifest or the whole of each file; it judges the artifact valid only
after every check has passed.

1. Directory and manifest: the directory entries (section 4); the JSON rules (section 8.3); the members (section
   8.2); the config (section 8.4); `configDigest` (section 8.5); the header members, widths and fixed values (section
   8.6). Each data file's size `B` equals its `bytes`.
2. Framing of each data file: a data file of fewer than 32 bytes is invalid, and a reader checks this before it reads
   the trailer. Then `magic`, the manifest's `version`, and `hashFn` `0x0001` in all 17; trailer counts that fit `B`,
   in this order so that nothing overflows. For a part: `accountCount ≤ (B − 32) / 25`, then
   `partSlotCount ≤ (B − 32 − 25·accountCount) / 34`. For the code file: `codeCount ≤ (B − 32) / 35`, then
   `codeBytes ≤ B − 32 − 34·codeCount`. A reader that holds a whole data file reads its trailer first. A reader that
   streams a data file holds back the last 20 bytes it has received; at the end of the stream they are the trailer,
   `B` is the number of bytes received, and the reader runs these bounds then.
3. Entries: the canonical form (section 6), the part nibble of each account, a known `kind`, the `codeSize` and
   `codeLen` ranges, and no entry cut off before the trailer. A reader that holds the whole data file also checks
   these bounds before it allocates memory for an entry, with `rem` the bytes left before the trailer:
   - in a part, after an account's `slotCount`, with `accLeft` the accounts after this one and `slotsLeft` the
     trailer's `partSlotCount` minus the slots already read: `slotCount ≤ slotsLeft`; then `accLeft ≤ rem / 25` and
     `rem ← rem − 25·accLeft`; then `slotCount ≤ rem / 34`;
   - in the code file, after an entry's `codeLen`, with `codesLeft` the entries after this one: `codeLen ≤ rem`, then
     `rem ← rem − codeLen`, then `codesLeft ≤ rem / 35`.

   A reader that streams a data file runs these bounds at the trailer, as part of check 4. While it streams, the
   `codeSize` and `codeLen` limit of 2^24 bounds each code allocation, and it reads slots without memory that grows
   with `slotCount`.
4. End of each data file: the trailer counts equal the entries read; `crc` and the digest match; for a streamed data
   file, the bounds of checks 2 and 3, and its size against its `bytes` once the manifest is read.
5. References: rule 8 of section 6, over the 16 parts and the code file.
6. When `header.stateRoot` is not the zero hash: the state root the reader computes (section 7) equals it.
7. The block-0 hash (section 8.6) equals `header.hash` when it is present.
8. The expected values the reader was given (section 10) equal the computed ones.

## 10. Anchoring and trust

- The producer writes the manifest and the data files. Its claims (`stateRoot`, `hash`, `configDigest`, digests,
  crc) detect corruption and drift between producer and reader. A producer that drops an account and recomputes every
  claim passes every internal check; only an expected value obtained independently of the producer can detect that.
- The block-0 hash covers the header and the state root, not the chain config. Two configs can give the same block-0
  hash, for example with Prague or with Osaka active at genesis, because Osaka adds no header member. So an anchor is
  an expected block-0 hash and an expected `configDigest` together.
- An expected value counts only when the reader takes it through a channel that does not depend on the artifact or
  its producer. The two values can come from different sources. The execution block hash of a consensus-layer genesis
  supplies the expected block hash only. A value copied from the manifest is not an expected value.

| expected values given | artifact | anchor |
|---|---|---|
| a given value differs from the computed one | invalid | — |
| block hash and `configDigest`, both equal | valid | anchored |
| one or none, each given value equal | valid | unanchored |

- For a valid unanchored artifact, the reader reports the state root, the block-0 hash and the `configDigest` it
  computed, and that the artifact is unanchored.
- A reader MAY require an anchor. It then refuses to import an unanchored artifact; the artifact stays valid.
- Results that people share, such as a published benchmark or a cross-client comparison, SHOULD use anchored
  artifacts only.
- An anchor proves that the artifact is the state that the anchor names. It does not prove that the state is the
  workload a user intended.

## 11. Conformance fixture

Before this format leaves Draft, a fixture MUST be published as an immutable archive, with its retrieval location
and the keccak256 of its exact archive bytes. It holds:

- **Positive artifacts**, one with Amsterdam inactive and one with Amsterdam active at block 0, among them the
  vectors of section 5.4. For each: the artifact directory, the canonical config bytes, the header RLP, the expected
  state root, block-0 hash and `configDigest`, and the decoded value of each account field and slot.
- **Positive cases** inside those artifacts: a part with no account; an EOA with a delegation (`kind` `0x02`); one
  code named by several accounts; an account without code; a slot value whose 32-byte form has leading zero bytes; the
  system contracts; a precompile address with a record and one without; an account with many slots; a `stateRoot` of
  zero with no `hash`.
- **Rejection cases**, each given as a base artifact, one change, and the check of section 9 that it targets. The
  expected verdict is invalid; the diagnostic may name another violated check. The set covers every check, for
  example: a reserved `trie`; an unknown `hashFn`; an unknown `kind`; two non-empty parts swapped; entries cut off,
  with `bytes` set to the new size; a non-minimal uint; wrong trailer counts; a wrong crc; a wrong digest; a code
  file entry that no account names; a reference with no code file entry; a `codeSize` that differs from the entry's
  `codeLen`; a delegation designator in the code file; a `codeHash` that is not the hash of its code; a repeated JSON
  member; a byte order mark; an unknown header or config member; an uppercase hex digit in `config`; a fork time out
  of order; a missing and an extra Amsterdam member; a non-zero `logsBloom`; an empty account; a `slotCount` over the
  bound; `manifest.json` or a data file that is a symbolic link.
- **Anchor cases**, each given as four inputs (the artifact, the expected block hash or none, the expected
  `configDigest` or none, and whether the reader requires an anchor) and three outcomes (artifact valid or invalid,
  anchored or unanchored, imported or refused). The set covers every row of the table in section 10.

## 12. Versioning

A change to the data file layouts, the canonical form, the state root mapping, the config table, the header table or
a reader check makes a new `version`. A fork that adds a header member or a config member is such a change, and so is
a fork that changes what an account or a slot holds (EIP-8188, for example, adds a `last_written_block` to both). A
version-1 reader judges every other version invalid.

## 13. Rationale

- **No RLP in data files.** Keys are fixed-width; an integer is one length byte and only the bytes it needs. RLP
  remains where consensus uses it: trie nodes, trie values and the header hash.
- **Minimal uints.** A typical plain EOA has a small nonce and balance and no code or storage. Random 32-byte storage
  values cost one byte over fixed width.
- **Code once, by hash.** Generated states share code the way mainnet does: few distinct codes over many accounts.
  The account names its code by hash, as the `kind` byte of EIP-8347 does, and each distinct code is stored once, as
  clients store it. A delegation is its 20-byte target, since the designator is fixed except for the target.
- **codeSize in the reference.** A reader knows each account's code size without the code file, and the reference
  check catches a mismatch between the two.
- **Counts and crc in a trailer.** A producer writes each data file in one pass, so a data file can go to a pipe, a
  compressor or an upload while it is generated, and a reader can parse it as it arrives, before the manifest
  exists. A reader holding the whole file reads the trailer first and keeps every early bound; a stream reader
  learns the counts last, and the `codeSize` and `codeLen` limits and slot streaming still bound its memory.
- **hashFn in each data file header.** The order, the part split and the digests all depend on it.
- **`trie` names a hash.** The records are commitment-neutral; `trie` says which root `stateRoot` is. Version 1
  admits MPT only: the binary-tree proposals (EIP-7864, EIP-8297) are drafts, and their layouts hold less than a
  version-1 record (a 16-byte balance in both, a 3-byte code size in EIP-7864).
- **Optional root claim.** A producer without commitment code writes a zero `stateRoot`. The reader computes the root
  in any case, and an anchor works the same with or without the claim.
- **A closed config table.** Every reader validates the same version-1 rules, so the set of members is fixed per
  version. A member that one reader knows and another does not would split their verdicts.
- **configDigest.** The block-0 hash does not cover the config (section 10).
- **crc and digest both.** The crc checks a data file alone, during transport or a resumed download. The digest names
  the content in the manifest and lets two producers compare.
- **A fixed header.** Each reader builds the same block 0. A free execution output, a missing member or an extra
  member gives a hash that depends on the client's own block constructor. The fixed `difficulty` and `nonce` are the
  values of a proof-of-stake block (EIP-3675); 32 bytes is the `extraData` limit of every block after genesis.
- **Genesis only, merged at genesis, Prague at block 0.** `header.number` is 0 and `terminalTotalDifficulty` is 0.
  Fixing the forks up to Prague fixes the header shape except for the Amsterdam members.
- **keccak order.** It is the MPT walk order: a hash-keyed client loads the stream as it comes, and a plain-keyed
  client sorts once.
- **Plain keys inline.** A plain-keyed client needs them; a separate preimage file would force a join.
- **Slot counts, not byte lengths.** The producer knows each account's slot count before its slots, and a reader can
  bound memory before it reads them.
- **codeSize and codeLen at most 2^24.** One entry cannot force an unbounded allocation. EIP-170 allows 24,576 bytes
  and EIP-7954 (Last Call) 65,536.
- **16 parts by hash nibble.** Producer and reader run 16-way without a split pass.

## 14. Relation to other formats

| | EIP-8347 | this format |
|---|---|---|
| keys | PBT tree keys, and a separate preimage file `address[20] \| slotCount[4] \| slotKey[32]*` | plain address and slot, inline |
| order | zone order, then tree key; the preimage file in keccak(address), then keccak(slotKey) order | hashFn(address), then hashFn(slot) |
| records | tagged records, tags `0x00` to `0x06` | untagged account and slot records |
| fields | fixed-width fields and variable-width integers (length byte, minimal big-endian); nonce up to 8, balance up to 16 bytes | fixed-width fields and the same integers; nonce up to 8, balance up to 32 bytes |
| code | the account names its code by `kind`: none, `codeHash` and `codeSize`, or a delegation target; code as EIP-8297 code groups, all-zero chunks left out | the same `kind` and references; each distinct code once, whole, in `code.bin` |
| empty accounts | excluded (EIP-7523) | excluded (EIP-7523) |
| framing | records, end tag `0x07`, `pbtRoot[32]` trailer; no front header, no count | a 12-byte header, the entries, a 20-byte trailer with the counts and the crc |
| digests | `snapshotDigest` over the whole snapshot stream, trailer included; `preimageDigest` over the preimage file | hashFn over each data file's entries; CRC-32C in each trailer |
| trie data | the claimed `pbtRoot` in the trailer | none in the data files; `trie` and `stateRoot` in the manifest |
| anchor | the `ANCHOR_BLOCK` header from the node's own chain | an expected block-0 hash and `configDigest`, from outside the producer |

reth's `init-state` command already imports a state dump on the client side: a JSON Lines file of accounts whose
first line must hold the state root. This format differs in its binary records, keccak order, 16 parts, shared code
and closed config and header.

## 15. Out of scope

- How a producer builds the state it writes.
- How a client stores the state, writes block 0 with its body and access list, records its progress, restarts and
  lays out its files.
- Equivalence of the client databases built from one artifact.
- Execution checks after import.

## 16. References

- EIPs (ethereum/EIPs `master` `2156d431`): EIP-161, EIP-170, EIP-2681, EIP-3675, EIP-4788, EIP-6110, EIP-7523,
  EIP-7685, EIP-7702, EIP-7840, EIP-7843, EIP-7864, EIP-7892, EIP-7928, EIP-7954, EIP-8188, EIP-8297, EIP-8347.
- Ethereum Yellow Paper, Appendix B (RLP), Appendix C (hex-prefix encoding) and Appendix D (Merkle Patricia Trie).
- RFC 2119 and RFC 8174 (key words), RFC 3720 (CRC-32C), RFC 7493 (I-JSON), RFC 8785 (JSON string escaping).
- go-ethereum `master` `3ffef733ca`: `trie/stacktrie.go` (reference trie), `core/types/hashes.go` (fixed hash
  values), `params/config.go` (config member names, fork order, blob schedule), `params/protocol_params.go`
  (`MinGasLimit`).

## Appendix A. Notes for implementers (informative)

- Some JSON decoders keep the last of two members with one name and report no error (Go's `encoding/json`). A
  reader checks repeats itself.
- A producer and a reader can process the 17 data files in parallel.
- A reader streams slots: one account can hold hundreds of millions of slots.
- A reader keeps the set of code hashes the parts reference, at most `codeCount` hashes, to check that every code
  file entry is referenced.
