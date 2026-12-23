# Genesis artifact: producer, reader and conformance fixture

Spec: `docs/GENESIS_ARTIFACT.md` (format version 1, PR #158 head `0928bb0`). The spec is the authority for every byte
and every verdict. Where this plan and the spec differ, the spec wins; report the difference under `NOTES`.
Base: `origin/main` `bcd3c7d`, plus a merge of the spec.

## Goal

1. `state-actor --client=artifact --db=<dir>` writes a version-1 artifact from the same `generator.Config` that the
   client writers take.
2. `state-actor verify-artifact --dir=<dir>` runs every reader check of spec section 9 and reports the verdict.
3. The conformance fixture of spec section 11 is generated from the code and checked in, ready to be published.

Out of scope: a client's importer, a refactor of the seven client writers, parallel writing of parts, a change to
`genesis.BuildChainConfigForFork`, publication of the fixture archive.

## Acceptance

- `GoldenStateRootCfg` gives `entitygen.CanonicalOsakaMPTRoot`; `GoldenGiantRootCfg` gives
  `e2e_testing.GoldenGiantRoot`. Both through `e2e_testing.AssertGolden*Root`, the helper that the other writers use.
- The reader accepts every artifact the producer writes, and computes the same state root, block-0 hash and
  `configDigest`. The reader decodes the files itself and shares no state-root code path with the producer.
- Every vector of spec sections 5.4 and 8.5 is a test.
- Two runs with one config and seed, in different directories, give byte-identical data files and equal decoded
  manifests without `generator`.
- Memory does not grow with the slot count of one account, in the producer (streamed storage) and in the reader.

## Packages

| path | holds |
|---|---|
| `internal/genesisartifact` | the format: data file writers, config, header, manifest, reader |
| `client/artifact` | the producer: `Populate(ctx, cfg, Options) (*generator.Stats, error)`, as the geth writer has |
| `scripts/gen-artifact-fixture` | writes the conformance fixture |
| `main.go` | `--client=artifact` dispatch and the `verify-artifact` subcommand |

`internal/genesisartifact` imports go-ethereum only, nothing from state-actor. `client/artifact` imports it.

## Rules for every task

- Go standard library, go-ethereum, uint256 and the packages already in `go.mod`. No new dependency.
- No code comments: a hook denies them. Explanations go in `client/artifact/README.md`, `docs/`, or the commit subject.
- Each refusal and each reader check has a test that reaches it through the public entry point (`Populate`, `Verify`,
  the writers), and asserts the error, not only that an error came back.
- Errors name what failed: an account or slot error names the address, a config error names the member and its value.

---

### Task 1: data file writers

Entry points in `internal/genesisartifact`:

- `RefCode(code []byte) (CodeRef, error)`: `kind` 0x00 for no code, 0x02 for a delegation designator (exactly 23
  bytes with prefix `0xef0100`), 0x01 otherwise. An error above 2^24 bytes.
- `NewPartWriter(w io.Writer, part byte) (*PartWriter, error)`, with `Account(addrHash common.Hash, a Account) error`,
  `Slot(slotHash, slot, value common.Hash) error` and `Close() (FileSum, error)`.
- `NewCodeWriter(w io.Writer) (*CodeWriter, error)`, with `Code(codeHash common.Hash, code []byte) error` and
  `Close() (FileSum, error)`.
- `FileSum{Bytes uint64, Digest common.Hash}`.

Direction:

- The writers are one-pass: header, entries, trailer. They never seek. `w` is an `io.Writer`, so a pipe works.
- The caller passes the keccak hash of the key, because its sorter already has it. The writer checks order on that hash
  and does not hash the key again.
- The writers refuse what spec section 6 rules 1 to 7 forbid: an account or slot that is not strictly after the one
  before it, an account in the wrong part, an empty account, a zero slot value, a delegation designator as `kind` 0x01
  in the code file, more or fewer slots than `SlotCount`, a second code with the same hash, a code of length 0 or
  above 2^24.
- After an error the writer is dead: each later call returns that error, `Close` included.

- [x] writers, `RefCode` and `FileSum`
- [x] tests for the three byte vectors of spec section 5.4 (empty part, `state.6.bin`, `code.bin`): bytes, crc, digest
- [x] a test per refusal, with the boundary on both sides (code of 2^24 and 2^24 + 1 bytes, nonce 2^64 − 1, balance
      2^256 − 1, a slot value of 1 byte and of 32 bytes)

### Task 2: config, header and manifest

Entry points in `internal/genesisartifact`:

- `ConfigFromChain(c *params.ChainConfig, depositContract common.Address) (Config, error)`
- `(Config) Digest() common.Hash`, over the canonical encoding of spec section 8.5
- `HeaderFrom(h *types.Header) (Header, error)`, `(Header) BlockHash(stateRoot common.Hash) common.Hash`
- `(Manifest) Encode() ([]byte, error)`, `ParseManifest(raw []byte) (*Manifest, error)`

Direction:

- One table drives the config rules (spec 8.4) and one drives the header rules (spec 8.6): name, kind, width, fixed
  value. `ParseManifest` and the `From` functions validate through the same tables.
- `ConfigFromChain` must refuse a setting that it does not know, including a field that a later go-ethereum adds.
  Marshal the `ChainConfig` to JSON, decode it to a map, take out the members of spec 8.4, and refuse what is left.
  These are dropped without an error, and only with these values: `arrowGlacierBlock`, `grayGlacierBlock` and
  `mergeNetsplitBlock` equal to 0. `depositContractAddress` in the source is the zero address or `depositContract`;
  any other value is refused. The output always holds `depositContract` in lowercase.
- `blobSchedule` in the output holds `cancun`, `prague`, and `bpoN` for each `bpoNTime` present. A missing entry is
  refused. An entry for an absent `bpoNTime` is refused.
- `BlockHash` builds the RLP list from the header table, not through `types.Header`. A test compares it with
  `types.Header.Hash()` for Prague, Osaka and Amsterdam headers from `genesisheader.Build`, and with the hashes that
  `internal/genesisheader/amsterdam_test.go` pins from `geth init`. Those tests live in an external test package if
  the import rule above needs it.
- `ParseManifest` follows spec 8.3 exactly. `encoding/json` alone is not enough: it keeps the last of two equal member
  names, replaces invalid UTF-8 and lone surrogate escapes, and matches struct fields without case. Walk the tokens
  with `UseNumber`, and check UTF-8 and surrogates on the raw bytes. Numbers outside `generator` keep their literal
  text and must match `0|[1-9][0-9]*`. Data after the top-level value is invalid.
- `ParseManifest` returns a `*Violation` (Task 3 defines how `Verify` uses it): `Violation{Check int, File string,
  Offset int64, Reason string}`. `Offset` is −1 when no byte offset applies.

- [x] config: conversion, validation, canonical encoding, digest; both vectors of spec 8.5
- [x] header: conversion, validation, block hash
- [x] manifest: encoder and strict parser
- [x] a test per rule of spec 8.2, 8.3, 8.4 and 8.6

### Task 3: reader and `verify-artifact`

Entry point: `Verify(ctx context.Context, dir string, o VerifyOptions) (*Report, error)` with
`VerifyOptions{BlockHash, ConfigDigest *common.Hash, RequireAnchor bool}` and `Report{StateRoot, BlockHash,
ConfigDigest common.Hash, Accounts, Slots, Codes uint64, Anchored, Refused bool}`.

Direction:

- An invalid artifact gives a `*Violation` with the check number of spec section 9. A failure of the reader itself
  (an I/O error other than a missing entry) gives a plain error, never a `*Violation`: spec section 9 separates them.
- The check order is: directory and manifest; framing of all 17 data files; `code.bin`; the 16 parts in order;
  references; state root; block-0 hash; expected values.
- Read `code.bin` first and keep, per entry, its hash, its length and one "referenced" bit. Then each part checks its
  references as it streams. The memory is bounded by `codeCount`, as Appendix A of the spec says.
- The framing bounds use the subtraction order of the spec, so nothing overflows for a hostile count. Allocate only
  after the bound of check 3 passes.
- Slots stream: no slice grows with `slotCount`. The storage root comes from a `trie.StackTrie` fed during the stream,
  the state root from a second one fed at the end of each account.
- `Refused` is true when the artifact is valid, unanchored, and `RequireAnchor` is set.
- The subcommand is dispatched as `reproduce` is, before the global flags. It prints the verdict, the check, file and
  offset of a violation, the computed state root, block-0 hash and `configDigest`, and the anchor state. Exit code 0:
  valid and not refused. 1: invalid or refused. 2: the reader failed or the flags are wrong.

- [x] `Verify` and `Violation`
- [x] the `verify-artifact` subcommand, with a `main_test.go` test for each exit code
- [x] the state root and storage root vectors of spec section 5.4
- [x] a rejection test per bullet of check 1 to 8, built by an edit of a valid artifact with sizes, crc and digest
      corrected, so that the intended check is the one that fires

### Task 4: producer

Entry point: `client/artifact.Populate(ctx, cfg generator.Config, opts Options) (*generator.Stats, error)` with
`Options{Version string, Args []string}` for the manifest's `generator` member. `cfg.DBPath` is the artifact directory.

The producer rules (moved here from an earlier draft of the spec, owner decision 2026-12-10):

1. An empty `TrieMode` means MPT. Refuse every other mode.
2. Refuse a repeated address in `cfg.PreAlloc` before `cfg.Validate()`, because `Validate` skips a repeat that has the
   same pointer. Then call `Validate`. Refuse a nil account in `GenesisAccounts`. A nil balance is zero.
3. The accounts, in draw order: each `GenesisAccounts` address once; `Plan.NumEOAs` accepted `DrawEOA`;
   `Plan.NumContracts` accepted `DrawContract`; `Plan.Giant(cfg.Seed, k)` for each k. Both draw loops use one
   `rand.New(rand.NewSource(cfg.Seed))` from `math/rand`. A draw on a `GenesisAccounts` address is drawn again, as
   `client/geth/state_writer.go` does.
4. The storage of a `GenesisAccounts` address has one source: a non-empty `GenesisStorage` entry or a non-nil
   `PreAlloc` storage iterator. Refuse both together.
5. Refuse two accounts with one address, whatever their classes, and two slots with one key in one storage source.
   No sorter may merge the two first.
6. Drop a slot with value zero. A key that repeats with a zero value is still a repeat.
7. Refuse an empty account and a code above 2^24 bytes.
8. `StateAccount.Root` that is neither the zero hash nor the empty root must equal the derived storage root.
   `CodeHash` that is not empty must be 32 bytes and equal keccak256 of the code. Refuse a mismatch.
9. The header is `genesisheader.Build(genesis.OrDefault(cfg.Genesis), 0, zero hash, root)`, through `HeaderFrom`.

Direction:

- One account sorter, a `streamsort.Store` in `cfg.DBPath`, keyed by `addrHash ‖ sequence[8]`. The sequence keeps two
  records of one address apart, so the scan sees both and names the address.
- The record of an account with small storage (a drawn contract, a `GenesisStorage` map) holds its slots. The record
  of a `PreAlloc` iterator or a giant holds only which one it is; the scan opens the stream when it reaches the account.
- A `PreAlloc` iterator is drained into its own store, keyed by keccak(slot). The part needs `slotCount` before the
  first slot, so the drain counts the entries put and the non-zero ones. Zero values go into the store too. After the
  scan, fewer entries read than put means a repeated key: refuse. At most one such store is open at a time.
- A giant streams from `Giant.Sorted` with `Giant.Slots` known; the part writer's order check refuses a repeat.
- One code store keyed by code hash holds each distinct code once. `LazyCode` is made, stored and released.
- One pass over the account sorter writes the 16 parts, feeds the storage tries and the account trie. Single goroutine.
- `Populate` must not write to `cfg.GenesisAccounts` values (the geth writer sets `Root` there; this one does not).
- Create each file with `O_EXCL`: an existing artifact file is an error that names it, never overwritten. Write
  `manifest.json` last, through a temporary name and a rename, so a failed run never leaves a complete-looking
  artifact.
- Fill `generator.Stats` as the geth writer does, sample addresses and byte counts included.

- [x] `Populate`
- [x] both golden roots; the block-0 hash equals `genesisheader.Build(...).Hash()`
- [x] `Verify` accepts the output for: both golden configs, Prague, Osaka and Amsterdam, and a spec with every storage
      source, a delegation, a shared code and a `LazyCode`
- [x] the determinism test of the Acceptance section
- [x] a test per refusal of rules 1 to 8; rule 5 for each pair of classes that can collide, a giant included
- [x] `client/artifact/README.md`: the producer rules above, in the present tense, for a maintainer

### Task 5: command line and docs

- [x] `--client=artifact` in `clientpolicy.ValidateForClient` (binary trie refused with its reason), in
      `genesis.MaxForkForClient` (`amsterdam`), in the dispatch and the flag help of `main.go`
- [x] `--archive` stays refused for it; its message still lists the right clients
- [x] `reproduce` works on a run with `--client=artifact`; a `main_test.go` test runs generate, `verify-artifact`,
      `reproduce`, `verify-artifact`, and compares the data files of the two runs byte for byte
- [x] a test that generates `examples/full-matrix-spec-feature.yaml` with `--client=artifact` and with `--client=geth`
      at one seed and fork, and compares the state roots. Reuse the entry points of `client/geth` in process
- [x] README (flag table, a short section), `docs/SKILL.md`, `docs/RUNBOOK.md`, `docs/ARCHITECTURE.md`,
      `CHANGELOG.md`. The existing tests that list clients get the new one

### Task 6: conformance fixture

`scripts/gen-artifact-fixture` writes `internal/genesisartifact/testdata/conformance/`:

- `artifacts/<name>/`: the positive artifacts of spec section 11, one with Amsterdam inactive and one with it active,
  that together hold every positive case of the spec's list. One of them is the artifact of spec section 5.4.
- `artifacts/<name>.json`: the canonical config bytes, the header RLP, the state root, block-0 hash, `configDigest`,
  and each decoded account and slot.
- `rejections.json`: a list of `{name, base, check, change, files}`. `change` says in words what one change was made.
  `files` maps an entry name to its new content in hex, to `null` (entry removed), or to `{"symlink": target}`.
- `anchors.json`: a list of `{name, artifact, blockHash, configDigest, requireAnchor, valid, anchored, imported}`.
- `producer.json`: for the two golden configs with Prague, the header, state root, block-0 hash and `configDigest`.

Direction: the generator builds artifacts with the writers of Task 1 and 2 and edits bytes for the rejections. It does
not call `Verify`, so the expected verdicts do not come from the code under test. Output is deterministic: no time, no
version, no map order. `-archive <file>` writes the generated files and `README.md` as a tar with fixed metadata and prints keccak256 of its
bytes.

- [x] the generator and the checked-in fixture, at most 2 MiB in total
- [x] a test that regenerates the fixture into a temporary directory and compares it byte for byte with testdata
- [x] a test that runs `Verify` on every positive, rejection and anchor case; a rejection must report the check that
      the case names, or the case lists the other check that the spec allows, with the reason in `change`
- [x] a test that every check, 1 to 8, and every example in the rejection list of spec section 11 has a case
- [x] a `producer.json` test against `Populate`
