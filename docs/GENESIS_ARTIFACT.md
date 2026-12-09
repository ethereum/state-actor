# Genesis state artifact

| | |
|---|---|
| Format version | 1 |
| Status | Draft |
| Date | 2026-12-09 |
| Reference state generator | state-actor `a643f25` |

## 1. Abstract

This document defines a client-neutral file set that carries the complete state of an Ethereum execution chain at
block 0, with the chain config and the block-0 header. A producer writes the artifact once. Each execution client
reads it with its own importer. Section 11 defines how state-actor produces the artifact from its generated state.

## 2. Motivation

Test and benchmark tools generate large genesis states. A tool that writes each client's database itself must follow
every storage and fork change of every client. A neutral artifact moves the native encoding into each client's own
importer: one producer, one format, many readers.

```mermaid
flowchart LR
  gen["producer<br/>state-actor"] --> art["manifest.json<br/>state.0.bin … state.f.bin"]
  art --> r1["client A importer"]
  art --> r2["client B importer"]
  anc(["anchor<br/>block-0 hash + configDigest"]) --> r1
  anc --> r2
```

## 3. Conventions and terms

- Sections 3 to 13 are normative. Sections 1, 2, 14, 15, 16 and Appendix A are informative.
- The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY are to be read as in RFC 2119 and RFC 8174 when, and only
  when, they appear in capitals.
- Fixed-width integers are unsigned and big-endian.
- **keccak256**: Keccak-256 as Ethereum uses it (original Keccak padding, not FIPS 202 SHA3-256).
  keccak256 of the empty string is `0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`. This
  document assumes that keccak256 is collision-resistant.
- **CRC-32C**: the CRC with the Castagnoli polynomial `0x1EDC6F41` (reflected `0x82F63B78`), initial value
  `0xFFFFFFFF`, reflected input and output, final XOR `0xFFFFFFFF`. Its value for ASCII `123456789` is `0xE3069283`.
- **Artifact**: one directory that holds `manifest.json` and 16 part files.
- **Part**: one of the 16 state files.
- **Producer**: a program that writes an artifact. **Reader**: a program that checks and reads an artifact, for
  example a client's importer.
- **hashFn**: the hash function named in the part headers. Version 1 defines keccak256 only.
- **uint**: the variable-length integer of section 5.2.
- **Empty account**: an account with nonce 0, balance 0 and no code (EIP-161). Storage does not count.
- **Quantity** and **data**: the JSON encodings of the Ethereum execution APIs. A quantity is `0x` and hex digits
  with no leading zero; zero is `0x0`. Data is `0x` and two hex digits per byte. Producers write lowercase hex
  digits. Outside `config`, readers accept either case and compare decoded values; inside `config`, section 8.4
  requires lowercase.

## 4. File set

```text
manifest.json
state.0.bin … state.f.bin
```

- The artifact directory MUST hold exactly these 17 entries and nothing else. Each entry MUST be a regular file; a
  symbolic link is invalid. A part name carries one lowercase hex digit `n`, `0` to `f`. Files that describe or test an
  artifact, such as expected values, stay outside its directory.
- Part `n` MUST hold exactly the accounts whose `hashFn(address)` has `n` as its high nibble (first byte >> 4).
- A producer MUST write all 16 parts. A part with no account is a 32-byte header only.

## 5. Part format

### 5.1 Layout

```text
part          = header | entry * accountCount
header        = magic[8] | version[2] | hashFn[2] | crc[4] | accountCount[8] | slotCount[8]
entry         = accountRecord | slotRecord * accountRecord.slotCount
accountRecord = address[20] | nonce:uint | balance:uint | slotCount:uint | codeLen:uint | code[codeLen]
slotRecord    = slot[32] | value:uint
uint          = len[1] | bytes[len]
```

| offset | size | header field | value |
|---|---|---|---|
| 0 | 8 | `magic` | ASCII `ETHSTATE` |
| 8 | 2 | `version` | `0x0001` |
| 10 | 2 | `hashFn` | `0x0001` = keccak256; every other value is reserved |
| 12 | 4 | `crc` | CRC-32C (section 5.3) |
| 16 | 8 | `accountCount` | the number of accountRecords in the part |
| 24 | 8 | `slotCount` | the number of slotRecords in the part |

| record field | encoding | meaning |
|---|---|---|
| `address` | 20 bytes | the account address |
| `nonce` | uint, at most 8 bytes | the account nonce (EIP-2681) |
| `balance` | uint, at most 32 bytes | the balance in wei |
| `slotCount` | uint, at most 8 bytes | the number of slotRecords that follow this accountRecord |
| `codeLen` | uint, at most 4 bytes, value at most 2^24 | the code length; 0 for an account without code |
| `code` | `codeLen` bytes | the full bytecode |
| `slot` | 32 bytes | the storage key |
| `value` | uint, at most 32 bytes, not zero | the storage value |

```mermaid
%%{init: {"flowchart": {"wrappingWidth": 300}}}%%
flowchart LR
  H["header, 32 bytes<br/>@0 magic 8<br/>@8 version 2<br/>@10 hashFn 2<br/>@12 crc 4<br/>@16 accountCount 8<br/>@24 slotCount 8"] --> A1
  subgraph E1["entry, ascending hashFn(address)"]
    direction LR
    A1["accountRecord<br/>address 20 · nonce uint · balance uint<br/>slotCount uint · codeLen uint · code"] --> S1["slotRecord<br/>slot 32 · value uint"]
    S1 --> SN["… slotCount slotRecords,<br/>ascending hashFn(slot)"]
  end
  E1 --> EN["… accountCount entries"]
  EN --> END["end of file<br/>no padding, no trailer"]
```

### 5.2 uint

- `bytes` is the value in big-endian order with no leading zero byte. Zero is `len` 0 with no `bytes`.
- `len` MUST NOT exceed the width of the field. A reader left-pads `bytes` with zero bytes to that width.

### 5.3 Checksum and digest

- `crc` is the CRC-32C over the entries (all bytes after the header), continued over the 32-byte header with the
  `crc` field set to zero. It is stored as a big-endian uint32.
- Vector: a part with no account is `455448535441544500010001e97c52ca00000000000000000000000000000000`. Its `crc` is
  `0xE97C52CA`.
- The part digest is `hashFn` over the entries. The manifest records it (section 8.2). The digest of a part with no
  account is keccak256 of the empty string.

### 5.4 Part rules

- The file ends right after the last entry. It has no padding and no terminator.
- An accountRecord in a valid part takes 25 to 76 bytes plus its code, because a valid account is not empty
  (section 6). A slotRecord takes 34 to 65 bytes.

## 6. Canonical form

A producer MUST write an artifact with these properties, and a reader MUST refuse an artifact without them:

1. In each part, accounts are in strictly ascending order of `hashFn(address)`, compared as byte strings.
2. In each account, slots are in strictly ascending order of `hashFn(slot)`.
3. Every uint is minimal and within its width (section 5.2).
4. No slot value is zero.
5. No account is empty, with or without slots. Version 1 covers chains merged at genesis, and EIP-7523 forbids empty
   accounts in their genesis.

A reader reads exactly `codeLen` bytes of code for each account and keeps them unchanged. The parts are the whole
state at block 0: an address has an account only when a record for it exists, and a precompile address without a
record has no account. A reader MUST NOT add an account from `config` or from its own defaults, and MUST NOT drop a
record.

These are producer obligations that no reader can check: the parts hold every account of the source state, system
contracts and predeploys included, and each account carries its full code, also when another account has the same
code. Version 1 has no list of mandatory addresses.

A state in which two addresses, or two slots of one account, have the same `hashFn` value cannot be written; a
producer MUST refuse it. Every other state whose records fit the field widths of section 5.1 and whose parts fit the
size limit of section 8.2 has exactly one encoding as 16 parts.

## 7. State root

The state root is the root of the Ethereum Merkle Patricia Trie, built from the records as this section says. RLP,
hex-prefix encoding and the trie are those of the Ethereum Yellow Paper, Appendices B, C and D. go-ethereum's
`trie.StackTrie` (`trie/stacktrie.go` at `fc2029c3c4`) computes the same roots and serves as the reference
implementation. The state root does not depend on `trie` or on `hashFn`.

- The storage trie of an account maps `keccak256(slot)` to `RLP(v)`, for each of its slotRecords. `v` is the value
  as a big-endian byte string with no leading zero byte, the uint `bytes` field.
- The storage root of an account is the root of its storage trie. An account with no slots has the empty trie root
  `0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421`.
- The code hash of an account is `keccak256(code)`; an account without code has keccak256 of the empty string.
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
  "parts": [ { "file": "state.0.bin", "bytes": 32, "digest": "0xc5d2…a470" }, "… 15 more …" ],
  "generator": { "name": "state-actor", "version": "…", "seed": 1, "args": [] }
}
```

### 8.2 Members

The top-level object has exactly these members:

| member | required | value |
|---|---|---|
| `format` | yes | the string `"eth-genesis-state"` |
| `version` | yes | the integer `1`; equal to every part's `version` |
| `trie` | yes | `"mpt"`: `header.stateRoot` is the state root of section 7. `"none"`: the producer claims no root. `"pbt"` and `"eip7864"` are reserved. A reader refuses every value but `"mpt"` and `"none"` |
| `config` | yes | the chain config (section 8.4) |
| `configDigest` | yes | data, 32 bytes: keccak256 of the canonical encoding of `config` (section 8.5) |
| `header` | yes | the block-0 header (section 8.6) |
| `parts` | yes | an array of exactly 16 objects, for `state.0.bin` to `state.f.bin` in that order. Each object has exactly the members `file` (string: the part name), `bytes` (integer from 32 to 2^63 − 1: the file size) and `digest` (data, 32 bytes: the part digest) |
| `generator` | no | an object for provenance. A reader MUST NOT use its contents for any check other than the JSON rules |

### 8.3 JSON rules

- The manifest is I-JSON (RFC 7493), UTF-8, with no byte order mark: its first three bytes MUST NOT be `EF BB BF`.
- No member name repeats in any object of the manifest; a reader MUST refuse a repeat.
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
  1 ≤ `target` ≤ `max` ≤ 65,535 and 1 ≤ `baseFeeUpdateFraction` ≤ 2^64 − 1.
- At a given time, the blob parameters in force are those of the last entry, in the order `cancun`, `prague`, `bpo1`
  to `bpo5`, whose fork is active. Osaka and Amsterdam have no entry of their own.
- The commitment at block 0 is MPT, whatever `trie` says. Version 1 has no config member that selects another one.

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

A reader MUST compute the digest and MUST refuse a mismatch with `configDigest`.

### 8.6 Header

`header` has the members of this table and `hash`. The table order is the RLP field order; the JSON member order is
free. Amsterdam is active at block 0 when `amsterdamTime` is present and at most `header.timestamp`;
`blockAccessListHash` and `slotNumber` MUST be present if, and only if, Amsterdam is active at block 0. Every other row
is required.

| # | member | JSON | width | value |
|---|---|---|---|---|
| 1 | `parentHash` | data | 32 bytes | the zero hash |
| 2 | `sha3Uncles` | data | 32 bytes | `0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347` |
| 3 | `miner` | data | 20 bytes | free |
| 4 | `stateRoot` | data | 32 bytes | the state root when `trie` is `"mpt"`; the zero hash when `trie` is `"none"` |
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
- `hash` is data, 32 bytes: the block-0 hash. It MUST be absent when `trie` is `"none"`, and MAY be present when
  `trie` is `"mpt"`. It never enters the RLP list.
- Block-0 hash: keccak256 of the RLP list of the table members present, in table order. A data member is an RLP byte
  string of its bytes; a quantity is an RLP integer (zero is the empty byte string). When `trie` is `"none"`, the
  reader uses the state root it computed for member 4.

## 9. Reader checks

A reader MUST refuse an artifact that fails any of these checks, and MUST accept an artifact that passes all of them.
It SHOULD report the check, the file and the byte offset of a violation it finds; when an artifact has several
violations, a reader MAY report any of them. A failure of the reader itself, such as no disk space, is not a verdict
on the artifact.

1. Directory and manifest: the directory entries (section 4); the JSON rules (section 8.3); the members (section
   8.2); the config (section 8.4); `configDigest` (section 8.5); the header members, widths and fixed values (section
   8.6). Each part file's size equals its `bytes`.
2. Part headers: `magic`, the manifest's `version`, `hashFn` `0x0001` in all 16, and counts that fit the file, in this
   order: `accountCount ≤ (bytes − 32) / 25`, then `slotCount ≤ (bytes − 32 − 25·accountCount) / 34`.
3. Records, while streaming: the canonical form (section 6), the part nibble of each account, `codeLen ≤ 2^24`, and
   no record cut off by the end of the file. After it reads an account's `codeLen` and before it allocates memory for
   the account, the reader checks, with `rem` the bytes left in the part, `accLeft` the accounts after this one and
   `slotsLeft` the header's `slotCount` minus the slots already read:
   1. `slotCount ≤ slotsLeft`;
   2. `codeLen ≤ rem`, then `rem ← rem − codeLen`;
   3. `accLeft ≤ rem / 25`, then `rem ← rem − 25·accLeft`;
   4. `slotCount ≤ rem / 34`.
4. End of each part: no trailing byte; `crc` and the part digest match; the header counts equal the records read.
5. When `trie` is `"mpt"`: the state root the reader computes (section 7) equals `header.stateRoot`.
6. The block-0 hash (section 8.6) equals `header.hash` when it is present.
7. The expected values the reader was given (section 10) equal the computed ones.

```mermaid
stateDiagram-v2
  direction LR
  [*] --> Manifest
  Manifest --> Parts: check 1
  Parts --> Records: check 2
  Records --> PartEnd: check 3
  PartEnd --> Root: check 4, all 16 parts
  Root --> Block0: check 5, or trie none
  Block0 --> Expected: check 6
  Expected --> Valid: check 7
  Valid --> [*]
  Manifest --> Invalid: entries, JSON, members, config, digest, header, sizes
  Parts --> Invalid: magic, version, hashFn, counts
  Records --> Invalid: canonical form, nibble, code length, bounds, cut-off record
  PartEnd --> Invalid: trailing byte, crc, digest, counts
  Root --> Invalid: root differs
  Block0 --> Invalid: hash differs
  Expected --> Invalid: expected value differs
  Invalid --> [*]
```

## 10. Anchoring and trust

- The producer writes the manifest, the part headers and the records. Its claims (`stateRoot`, `hash`,
  `configDigest`, digests, crc) detect corruption and drift between producer and reader. A producer that drops an
  account and recomputes every claim passes every internal check; only an expected value obtained independently of
  the producer can detect that.
- The block-0 hash covers the header and the state root, not the chain config. Two configs can give the same block-0
  hash, for example with Prague or with Osaka active at genesis, because Osaka adds no header member. So an anchor is
  an expected block-0 hash and an expected `configDigest` together.
- An expected value counts only when the reader takes it through a channel that does not depend on the artifact or
  its producer. The two values can come from different sources. The execution block hash of a consensus-layer genesis
  supplies the expected block hash only. A value copied from the manifest is not an expected value.

| expected values given | `trie` | `header.hash` | artifact | anchor |
|---|---|---|---|---|
| a given value differs from the computed one | any | any | invalid | — |
| block hash and `configDigest`, both equal | `"mpt"` | present | valid | anchored |
| block hash and `configDigest`, both equal | `"mpt"` | absent | valid | unanchored |
| block hash and `configDigest`, both equal | `"none"` | absent | valid | unanchored |
| one or none, each given value equal | any | any | valid | unanchored |

- For a valid unanchored artifact, the reader MUST print the state root, the block-0 hash and the `configDigest` it
  computed, and MUST label the result unanchored.
- A reader SHOULD offer a mode that requires an anchor. In that mode the reader refuses to import an unanchored
  artifact; the artifact stays valid.
- Results that people share, such as a published benchmark or a cross-client comparison, SHOULD use anchored
  artifacts only.
- An anchor proves that the artifact is the state that the anchor names. It does not prove that the state is the
  workload a user intended.

## 11. Producing an artifact with state-actor

This section is normative for state-actor as a producer. Identifiers refer to state-actor `a643f25`; Appendix A
lists their locations.

### 11.1 Input

The producer takes the `generator.Config` that state-actor builds before it runs a client writer: the genesis from
`genesis.BuildSynthetic` (or `genesis.OrDefault` when `Config.Genesis` is nil), the system contracts from
`AddCanonicalSystemContracts` and, with Amsterdam, `AddAmsterdamSystemContracts`, and the spec entities in
`Config.PreAlloc`.

1. An empty `Config.TrieMode` means MPT. The producer MUST refuse every other effective mode.
2. The producer MUST refuse a repeated address within `Config.PreAlloc` before it calls `Config.Validate()`.
3. The producer MUST call `Config.Validate()` and MUST stop on its error. `Validate()` merges the spec accounts and
   their code into `Config.GenesisAccounts` and the code maps.
4. The producer MUST refuse a `Config.GenesisAccounts` entry whose account is nil. A nil balance means zero.

### 11.2 Accounts

The producer produces the accounts in this order. The order decides which account each random draw becomes; the byte
order of the artifact comes from section 6 alone. `Plan` is `Config.AutoFill`; when it is nil, steps 2 to 4 produce
nothing.

1. **Foundational.** Each address of `Config.GenesisAccounts`, once. Its code is `Config.CodeAt(address)`. Its storage
   has at most one source: a non-empty `Config.GenesisStorage[address]`, or a non-nil storage iterator on its
   `Config.PreAlloc` entity. An address with both sources MUST be refused. An address with neither has no slots.
2. **Autofill EOAs.** `Plan.NumEOAs` accepted draws of `Plan.DrawEOA`.
3. **Autofill contracts.** `Plan.NumContracts` accepted draws of `Plan.DrawContract`.
4. **Giants.** For `k = 0 … Plan.Giants − 1`, `Plan.Giant(Config.Seed, k)`: its code is `Giant.Code`, its slots
   come from `Giant.Sorted`. For a fixed plan the giant is deterministic.

Steps 2 and 3 use one generator, `rand.New(rand.NewSource(Config.Seed))` from `math/rand`. A draw whose address equals
a foundational address is not accepted, and the producer draws again. Giants are never drawn again. The producer MUST
refuse a giant whose address equals another account's, and two accepted draws with the same address.

### 11.3 Requirements

1. The producer MUST derive each storage root from the slots and each code hash from the code. `StateAccount.Root`
   equal to the empty trie root or to the zero hash, and a `CodeHash` of length 0, are placeholders that mean "derive
   it". Any other `Root` MUST equal the derived storage root, and any other `CodeHash` MUST be 32 bytes equal to
   keccak256 of the code; the producer MUST refuse a mismatch.
2. The producer MUST refuse a repeated slot key within one storage source, before any sort or keyed store can merge
   the two values.
3. The producer MUST drop a slot with value zero, write each value with its leading zero bytes removed, and write
   nonce and balance as minimal uints.
4. The producer MUST refuse an empty account, a `codeLen` above 2^24, and two addresses, or two slots of one account,
   with the same keccak256 value.
5. Config: the producer writes `config` from `Config.Genesis.Config` with the members of section 8.4 only: each
   required member, each optional fork time whose source value is set, `depositContractAddress` with its source value
   in lowercase, and the `blobSchedule` entries the table requires. Arrow Glacier, Gray Glacier and Merge Netsplit
   at block 0 have no effect on a chain merged at genesis and are left out. The producer MUST refuse a source config
   with any other setting, such as an EIP-170 override, Bogota, a binary-trie time, a DAO fork, Ethash or Clique, and
   a source config that fails section 8.4.
6. Header: the producer builds the header with `genesisheader.Build(genesis, 0, zero hash, root)` from the resolved
   genesis and the computed root, writes its members one by one (a member that is not active is absent, never
   `null`), and MUST refuse a header that fails section 8.6.
7. The producer writes `configDigest`, `header` with `hash`, and the manifest after the 16 parts.
8. For an account or slot error, the producer reports the address. For a config error, it reports the member and its
   value.
9. The 16 part files MUST depend only on `Config` and the seed, byte for byte. The decoded manifest without
   `generator` MUST depend only on them too. Neither depends on the worker count or a temporary path.

### 11.4 Acceptance

- For `GoldenStateRootCfg`, with the system contracts that `AssertGoldenStateRoot` adds, the state root MUST be
  `CanonicalOsakaMPTRoot` = `0x1c88756ab8cd1b68417ccc3b937e083c89434698ac2ea3373303279064580892`. The fixture
  (section 12) publishes the header, the block-0 hash and the `configDigest` of this artifact.
- For `GoldenGiantRootCfg`, the producer MUST refuse with an empty-account error that names the address: with
  `--account-model=mainnet`, the storage-less EOA class draws a nonce of length 0 and a balance of length 0 together,
  and at seed 12345 such accounts occur. The client writers write these accounts, so `GoldenGiantRoot` is not the
  root of a valid artifact.

## 12. Conformance fixture

Before this format leaves Draft, a fixture MUST be published as an immutable archive, with its retrieval location
and the keccak256 of its exact archive bytes. It holds:

- **Positive artifacts**, one with Amsterdam inactive and one with Amsterdam active at block 0. For each: the artifact
  directory, the canonical config bytes, the header RLP, the expected state root, block-0 hash and `configDigest`, and
  the decoded value of each account field and slot.
- **Positive cases** inside those artifacts: a part with no account; an EOA with a 23-byte `0xef0100` delegation
  (EIP-7702); one code on several accounts; an account without code; a slot value whose 32-byte form has leading zero
  bytes; the system contracts; a precompile address with a record and one without; an account with storage drawn as
  a giant.
- **Rejection cases**, each given as a base artifact, one change, and the check of section 9 that it targets. The
  expected result is refusal; the diagnostic may name another violated check. The set covers every check, for
  example: a reserved `trie`; an unknown `hashFn`; two non-empty parts swapped; code or slots cut off, with `bytes` set
  to the new size; a non-minimal uint; wrong counts; a wrong crc; a wrong digest; a repeated JSON member; a byte order
  mark; an unknown header or config member; an uppercase hex digit in `config`; a fork time out of order; a missing and
  an extra Amsterdam member; a non-zero `logsBloom`; an empty account; a `slotCount` over the bound; an extra file and
  a symbolic link in the directory.
- **Anchor cases**, each given as four inputs (the artifact, the expected block hash or none, the expected
  `configDigest` or none, and whether the reader requires an anchor) and three outcomes (artifact valid or invalid,
  anchored or unanchored, imported or refused). The set covers every row of the table in section 10, including a
  successful `trie` `"none"` artifact.
- **Producer cases**: one `Config` with two worker counts and two temporary paths gives byte-identical parts and equal
  decoded manifests without `generator`; each refusal of sections 11.1 to 11.3 has an input that triggers it, except the
  keccak256 collision refusal, which a producer unit test exercises with an injected sort key.

## 13. Versioning

A change to the part layout, the canonical form, the state root mapping, the config table, the header table or a
reader check makes a new `version`. A fork that adds a header member or a config member is such a change. A
version-1 reader refuses every other version.

## 14. Rationale

- **No RLP in part records.** Keys are fixed-width; an integer is one length byte and only the bytes it needs. RLP
  remains where consensus uses it: trie nodes, trie values and the header hash.
- **Minimal uints.** A typical plain EOA has a small nonce and balance and no code or storage. Random 32-byte storage
  values cost one byte over fixed width.
- **hashFn in each part header.** The order, the part split and the digests all depend on it.
- **MPT only.** The binary-tree proposals (EIP-7864, EIP-8297) are drafts. Their layouts hold less than a version-1
  record: a 16-byte balance in both, and a 3-byte code size in EIP-7864.
- **A closed config table.** Every reader validates the same version-1 rules, so the set of members is fixed per
  version. A member that one reader knows and another does not would split their verdicts.
- **configDigest.** The block-0 hash does not cover the config (section 10).
- **Root and trie in the manifest only.** One copy; part bytes depend only on the state; no part waits for the root.
- **crc and digest both.** The crc checks a part alone, during transport or a resumed download. The digest names the
  content in the manifest and lets two producers compare.
- **A fixed header.** Each reader builds the same block 0. A free execution output, a missing member or an extra
  member gives a hash that depends on the client's own block constructor. The fixed `difficulty` and `nonce` are the
  values of a proof-of-stake block (EIP-3675); 32 bytes is the `extraData` limit of every block after genesis.
- **Genesis only, merged at genesis, Prague at block 0.** `header.number` is 0 and `terminalTotalDifficulty` is 0.
  Fixing the forks up to Prague fixes the header shape except for the Amsterdam members.
- **Optional root claim.** With `trie` `"none"`, a producer with no commitment code can still write an artifact for
  local use. The reader computes the root in any case.
- **keccak order.** It is the MPT walk order: a hash-keyed client loads the stream as it comes, and a plain-keyed
  client sorts once.
- **Plain keys inline.** A plain-keyed client needs them; a separate preimage file would force a join.
- **Slot counts, not byte lengths.** The producer knows each account's slot count before its slots, and a reader can
  bound memory before it reads them.
- **Code inline on every account.** Each record stands alone, and a reader needs no second file. Repeated code costs
  space.
- **No codeHash in records.** It is keccak256(code); the reader derives it.
- **codeLen at most 2^24.** One record cannot force an unbounded allocation. EIP-170 allows 24,576 bytes and
  EIP-7954 (Last Call) 65,536.
- **16 parts by hash nibble.** Producer and reader run 16-way without a split pass.

## 15. Relation to EIP-8347

| | EIP-8347 | this format |
|---|---|---|
| keys | PBT tree keys, and a separate preimage file `address[20] \| slotCount[4] \| slotKey[32]*` | plain address and slot, inline |
| order | zone order, then tree key; the preimage file in keccak(address), then keccak(slotKey) order | hashFn(address), then hashFn(slot) |
| records | tagged records, tags `0x00` to `0x06` | untagged account and slot records |
| fields | fixed-width fields and variable-width integers (length byte, minimal big-endian); nonce up to 8, balance up to 16 bytes | fixed-width fields and the same integers; nonce up to 8, balance up to 32 bytes |
| code | EIP-8297 code groups, all-zero chunks left out; a delegation as its 20-byte target in the account header record | the whole bytecode on every account that has it |
| empty accounts | excluded (EIP-7523) | excluded (EIP-7523) |
| framing | records, end tag `0x07`, `pbtRoot[32]` trailer; no front header, no count | a 32-byte header with hashFn, counts and crc, then the entries |
| digests | `snapshotDigest` over the whole snapshot stream, trailer included; `preimageDigest` over the preimage file | hashFn over each part's entries; CRC-32C in each header |
| trie data | the claimed `pbtRoot` in the trailer | none in the parts; `trie` and `stateRoot` in the manifest |
| anchor | the `ANCHOR_BLOCK` header from the node's own chain | an expected block-0 hash and `configDigest`, from outside the producer |

## 16. Out of scope

- How a client stores the state, writes block 0 with its body and access list, records its progress, restarts and
  lays out its files.
- Equivalence of the client databases built from one artifact.
- Execution checks after import.

## 17. References

- EIPs (ethereum/EIPs `master` `78597b80`): EIP-161, EIP-170, EIP-2681, EIP-3675, EIP-4788, EIP-6110, EIP-7523,
  EIP-7685, EIP-7702, EIP-7843, EIP-7864, EIP-7928, EIP-7954, EIP-8297, EIP-8347.
- Ethereum Yellow Paper, Appendix B (RLP), Appendix C (hex-prefix encoding) and Appendix D (Merkle Patricia Trie).
- RFC 2119 and RFC 8174 (key words), RFC 3720 (CRC-32C), RFC 7493 (I-JSON), RFC 8785 (JSON string escaping).
- go-ethereum `master` `fc2029c3c4`: `trie/stacktrie.go` (reference trie), `core/types/hashes.go` (fixed hash
  values), `params/config.go` (config member names, fork order, blob schedule), `params/protocol_params.go`
  (`MinGasLimit`).
- state-actor `origin/main` `a643f25` (section 11, Appendix A).

## Appendix A. Notes for implementers (informative)

- A producer that does not know the counts in advance can write the entries from offset 32 and then backpatch the
  header at offset 0.
- Some JSON decoders keep the last of two members with one name and report no error (Go's `encoding/json`). A
  reader checks repeats itself.
- A producer and a reader can process the 16 parts in parallel.
- A reader streams slots: one account can hold hundreds of millions of slots.
- At `a643f25`, state-actor's seven client writers do not share one redraw rule. The geth and Erigon writers draw
  again on a foundational address, as section 11.2 requires. The besu, ethrex, Nimbus, Nethermind and reth writers do
  not, so the seven writers agree only when no draw equals a foundational address.
- state-actor locations at `a643f25`:

  | item | location |
  |---|---|
  | draw order as the cross-client contract | `internal/entitygen/types.go:5-10` |
  | foundational set, EOA loop, contract loop, giants (Erigon writer) | `client/erigon/snapshot_cgo.go:331,364,388,420` |
  | EOA draw without a repeated draw (besu writer) | `client/besu/state_writer_cgo.go:86-106` |
  | `TrieMode` default, `Config` state maps, `PreAlloc`, `Validate`, `CodeAt` | `generator/config.go:18-27,50-53,70-78,107,121,198` |
  | template `Root` placeholder | `internal/templates/template.go:21-23` |
  | system contracts, deposit contract address | `main.go:316,321`, `internal/syscontracts/syscontracts.go:13-21` |
  | `genesis.OrDefault` in the geth writer | `client/geth/run.go:77` |
  | fork list and its block-0 settings | `genesis/forks.go:39-75` |
  | giant slots, sorted stream | `internal/autofill/giants.go:73,132` |
  | zero-value drop and keccak sort of spec storage | `internal/streamingtrie/streamingtrie.go:84,106` |
  | mainnet EOA class tables, zero-length draw | `internal/autofill/mainnet_account_table.go:21-25`, `internal/autofill/account_model.go:65-67,128-138` |
  | header per fork | `internal/genesisheader/header.go:41,111-114` |
  | golden roots and configs | `internal/entitygen/canonical.go:38`, `internal/e2e_testing/golden.go:25-56,63-93` |
  | `--binary-trie` builds EIP-7864 state | `main.go:50` |
