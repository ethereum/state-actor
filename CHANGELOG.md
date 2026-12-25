# Changelog

## Unreleased

### Changed
- **`--client=nimbus` writes code in nimbus-eth1's current format.**
  nimbus-eth1 #5228 (`b0561af62`) moved contract code from key kind 6 (raw
  code) to kind 20 with a record header, and master migrates every kind-6
  row at startup, which took minutes on large datadirs. The writer now
  stores `0x01 ‖ code ‖ jumpdest bitmap`, the record nimbus writes itself,
  or `0x00 ‖ code` for EIP-7702 delegation designators, so nimbus neither
  migrates nor recomputes the bitmap. Nimbus before #5228, including every
  release up to v0.4.5, cannot find code in the new datadirs. The e2e suites
  move from `statusim/nimbus-eth1:v0.4.3` to `master-61ee072`, and the
  golden dump is regenerated there.

### Added
- **`--client=artifact` writes a client-neutral genesis artifact** into `--db`
  instead of a client database: the chain config, the block-0 header and the
  whole genesis state, for a client's own importer. It takes the same
  `--spec`, `--target-size` and genesis flags as the other clients, and no
  client boots from it. The format,
  [`docs/GENESIS_ARTIFACT.md`](docs/GENESIS_ARTIFACT.md), is a draft and can
  change.
- **`verify-artifact --dir=<dir>`** runs the reader checks of the
  [genesis artifact format](docs/GENESIS_ARTIFACT.md), prints the state root,
  block-0 hash and `configDigest`, and compares them with `--block-hash` and
  `--config-digest` when given. `--require-anchor` refuses an artifact without
  both.
- **`--base-fee` sets the genesis base fee** in wei (default 1 gwei, as
  before). `--base-fee=0` builds a chain whose base fee stays 0 while blocks
  stay below the gas target, which benchmarks that need zero-cost
  transactions rely on. Nethermind, ethrex, and nimbus sidecars now carry
  `baseFeePerGas` when it differs from 1 gwei, so they describe the same
  genesis as the stored header. The manifest records the value, and
  `reproduce` restores it. Nimbus serves a zero-base-fee genesis but
  rejects every block after it: it reads a base fee of 0 as missing
  ("Post EIP-1559 header expected to have base fee").
- **`sequential_recovered_accounts` template.** One entity plants `count`
  accounts at the addresses that the signatures `(msg_hash, v, r,
  start_s + i)` recover to, so nobody holds their keys (Nick's method).
  Each holds a literal `code:`, a `code_pattern:` or no code. Backs the
  execution-specs keyless EIP-8151 ecrecover benchmark, which steps `s` by
  one per call instead of passing signatures as call data.
- **`sequential_pkey_code` template.** One entity plants `count` accounts
  that hold the same code under sequential private keys, from a literal
  `code:` or a `code_pattern:`. The code is written straight into state,
  so code starting with `0xEF` (EIP-3541) is planted as given. Backs the
  execution-specs EIP-8151 ecrecover benchmarks, whose cold signers must
  hold code the account code check rejects.
- **`--fork=amsterdam` for `--client=geth`** (Sepolia spec, go-ethereum
  v1.17.6). The genesis header gets `blockAccessListHash` (EIP-7928, the
  empty-list hash) and `slotNumber = 0` (EIP-7843); the hash is pinned
  against `geth init` in `internal/genesisheader`. Amsterdam genesis state
  also carries the EIP-8282 `BuilderDeposit`/`BuilderExit` request
  contracts and the EIP-7997 deterministic factory
  (`syscontracts.AddAmsterdamSystemContracts`), which a spec entity at the
  factory address overrides. `TestE2ESuiteAmsterdam` boots geth v1.17.6 on
  it and builds blocks with spamoor. The other clients keep their `osaka`
  ceiling until their writers support Amsterdam.
- **`--fork=amsterdam` for `--client=ethrex`.** The sidecar and
  `chain_data` config get `amsterdamTime`; ethrex's header RLP already
  matches `genesisheader.Build` (pinned in `TestGenesisHeaderMatchesEthrex`).
  The e2e suites move from the `glamsterdam-devnet-7` pre-release to
  `ghcr.io/lambdaclass/ethrex:30.0.0` (Sepolia Amsterdam); the on-disk
  format is unchanged, and the golden dump is regenerated at v30.0.0, so
  `account_codes` values are compared byte for byte again.
  `TestE2ESuiteAmsterdam` reports the same genesis root as geth.
- **`--fork=amsterdam` for `--client=erigon`.** No writer change was
  needed: `erigon init` builds the Amsterdam header, genesis.json already
  carries `amsterdamTime`, and the state-root patch keeps both new fields.
  New tests pin the `erigon init` header against `genesisheader.Build`.
  `make test-erigon-suite` now uses CI's build tags (it lacked
  `cgo_erigon_commitment`, so the writer fell back to a failing stub).
- **`--fork=amsterdam` for `--client=nethermind`.** The chainspec gets the
  13 Amsterdam `eipNNNNTransitionTimestamp` keys of Nethermind 2.1.0's
  `sepolia.json` (removed again for pre-Amsterdam forks, so Osaka/Prague
  chainspecs stay byte-identical). Nethermind derives the genesis header
  from the eip7928/eip7843 keys and refuses a DB whose stored header
  disagrees. The header RLP needs no change. `TestE2ESuiteAmsterdam` runs
  on `nethermind/nethermind:2.1.0`; the Osaka suite stays on 1.39.0.
- **`--fork=amsterdam` for `--client=besu`.** The chainspec gets
  `amsterdamTime` and the EIP-8282 `builderDepositRequestContractAddress` /
  `builderExitRequestContractAddress`; besu rebuilds the genesis header
  from it. No header or RocksDB change. `TestE2ESuiteAmsterdam` runs on
  `hyperledger/besu:26.9.0` (override with `BESU_AMSTERDAM_IMAGE`); the
  Osaka suite stays on 25.11.0. `TestGenesisBlockHashPerFork` pins the
  stored genesis hash to geth's for Osaka and Amsterdam and joins the CI
  filter.
- **`--fork=amsterdam` for `--client=reth`.** The static-files header
  codec writes all three `HeaderExt` fields (requestsHash,
  blockAccessListHash, slotNumber), pinned as golden bytes checked against
  reth-codecs 0.8.1; the chainspec gets `slotNumber: "0x0"`. reth v2.7.0
  added the `BlockAccessLists` and `BlockAccessListBlockNumbers` MDBX
  tables; the writer now creates them empty (also for Osaka; no root
  change), because v2.7.0 refuses to open a DB without them. All reth
  tests move from the nightly pin to `ghcr.io/paradigmxyz/reth:v2.7.0`
  (Sepolia Amsterdam); the Osaka root is unchanged.
- **`--fork=amsterdam` for `--client=nimbus`.** The sidecar gets
  `amsterdamTime` and an explicit `blobSchedule.amsterdam` entry (the
  Prague 6/9 values geth inherits); nimbus's header already matches. The
  e2e suites move from `master-2f0ae87` to the release
  `statusim/nimbus-eth1:v0.4.3` (Sepolia Amsterdam; on-disk format
  unchanged, the golden dump still passes byte-exact) and boot with
  `--user 0:0`, because the release images run as an unprivileged user
  that cannot read the root-owned JWT file.
- **Engine driver: Amsterdam blocks** (`engineapi.ForkAmsterdam`):
  `forkchoiceUpdatedV4` with `slotNumber` and `targetGasLimit` (the head's
  gas limit; ethrex requires it per execution-apis#796), `getPayloadV6`,
  `newPayloadV5`. An unset `--fork` still resolves to `osaka`
  (`genesis.DefaultForkForClient`), the latest mainnet fork.
- **New `--client=nimbus` target** (nimbus-eth1). Writes nimbus's single
  RocksDB (`<db>/ecdb`: `AriVtx` state-trie vertices in the Aristo format
  with static/dynamic vertex IDs and stored Merkle keys, `KvtGen` genesis
  rows + bytecode) plus a `nimbus-genesis.json` sidecar, so nimbus boots
  without rebuilding state (`--debug-rewrite-datadir-id`; see
  `docs/RUNBOOK.md#nimbus`). Codec in `internal/nimbus/`, golden-pinned
  against a dump from nimbus's own genesis path and structurally verified by
  `internal/nimbus.VerifyState`. Docker-only (`Dockerfile.nimbus`,
  `cgo_nimbus`); e2e pinned to `statusim/nimbus-eth1:master-2f0ae87`, the
  first build carrying the current on-disk format. The writer supports
  `--storage-model=mainnet` (giants stream in Phase 0),
  `--account-model=mainnet`, and on-demand `code_pattern` runtimes
  (`Config.CodeAt`). `TestNimbusGoldenStateRootGiants` pins it to
  `e2e_testing.GoldenGiantRoot`.

### Changed
- **erigon: Erigon pin `546790a6a7` → main `46f7185138`, commitment in
  the v3 format.** Erigon main defaults to commitment v3 (one record per
  trie node, keyed by its path, leaf values inline, and a 49-byte state
  row under `0x42`) and refuses a datadir that holds the legacy branch
  rows. `internal/erigon/commitment` now builds the v3 records in one pass
  over the keccak-sorted state, with Erigon's own record encoder
  (`v3.NodeBuilder`); the vendored HexPatriciaHashed
  (`internal/erigon/hph`) and the `STATE_ACTOR_COMMITMENT_DIRECT` /
  `STATE_ACTOR_COMMITMENT_CACHE_GB` settings are gone. Code and storage
  files move to `v2.1`, commitment to `v3.0` `.kv` + `.bt` + `.kvei` (no
  `.kvi`), so generated datadirs open only on Erigon builds with
  commitment v3. State roots are unchanged. A 200 GB store (seed 42, the
  CI spec) generates in 1h30m against 1h49m, peaks at 449 GB of disk
  against 537 GB and 8.0 GB of anonymous memory against 8.1 GB, and is
  236 GB against 266 GB.
- **geth: L6 now has a bloom filter, as geth v1.17.6 does.** geth leaves
  its L6 options empty, and pebble v2 makes an empty level inherit the L5
  bloom filter. `gethLevelOptions` now sets the 10-bit filter on all seven
  levels. The shipped datadir's bulk state (in L6 after the Close-time
  compaction) now has bloom filters, like a real geth v1.17.6+ node.
  Benchmark reads against older geth datadirs had no L6 filter.
- **go-ethereum v1.17.2-pre → v1.17.6.** The geth writer now opens Pebble
  at `FormatFlushableIngest`, the minimum format pebble v2 opens. geth
  v1.17.6 opens new DBs with pebble v2, and an older format makes it fall
  back to pebble v1 with an upgrade warning. `EnableVerkleAtGenesis` is
  now `EnableUBTAtGenesis`, and geth's `--override.verkle` flag is now
  `--override.ubt` (docs and integration scripts updated). The upstream
  EIP-7864 key encoding changed, so binary-trie state roots change. The
  e2e suite pins `ethereum/client-go:v1.17.6`.
- **reth: StoragesTrie is written in addrHash order across contracts.** Rows
  were `Put` in contract generation order, so each contract's main key
  (keccak(address)) landed at a random point in the table's top-level
  B-tree, leaving it roughly half full. Rows are now spilled to a
  `streamsort.Store` keyed by (addrHash, packed SubKey) as contracts and
  PreAlloc storage entities are written, then drained with
  `cursor.AppendDup` in ascending main-key/dup order once nothing else
  writes the table. Table contents (every k/v) and the state root are
  unchanged; only insertion order, which governs the top-level tree's
  page-fill density. On a 1 GB store (20,972 contracts, 423,314
  StoragesTrie rows), leaf pages went from 27,987 to 25,258 and branch
  pages from 5,472 to 5,424.
- **code_pattern runtimes are made on demand.** `create2_deploys` and
  `create_preimage_deploys` kept every byte-unique runtime (`max_diff*`,
  `unique_jumpdest*`) in memory for the whole build: 100 000 × 64 KiB is
  6.1 GiB per entity. Expand now sets the code hash and a `LazyCode`, and
  each writer makes the runtime when it writes that account, then drops it.
  reth writes its alloc contracts in chunks of 10 000 for the same reason.
  The state root and the written bytes are unchanged. On a spec with
  4 × 20 000 unique runtimes (3.6 GiB of code), geth peak RSS went from
  8.8 GB to 2.0 GB. The 64 GiB `salt_count`/`count` cap and the
  resident-code warning are removed, because the runtimes are no longer
  resident.
- **reth: trie and storage rows are written key-ordered.** AccountsTrie rows
  arrive from the HashBuilder in post-order, not ascending key order; they
  are now buffered per 2-nibble prefix and Put sorted (at most 16 length-1
  ancestor rows total go straight through — too few to need ordering).
  HashedStorages slots are now written in ascending keccak(slot) order
  instead of raw slot-key order. Table contents and the state root are
  unchanged; only insertion order, which governs libmdbx page-fill density.
- **reth: HashedAccounts is written in hashed-key order.** Rows were `Put` in
  RNG draw order, so every insert landed inside the key range and libmdbx split
  pages in the middle: leaf fill ~0.50 and one level deeper than needed. They
  are now `cursor.Append`ed in AddrHash order from the sorted stream the account
  trie is built from, which fills pages densely. Table contents (every k/v) and
  the state root are unchanged. On a 1 GB store, HashedAccounts leaf pages went
  from 33,272 to 16,880.
- **reth: trie cache rows follow alloy_trie's rule.** AccountsTrie and
  StoragesTrie stored a row for every hashed branch ("full emissions"),
  including bottom branches whose children are all leaves. reth never stores
  those; their hash lives in the parent row. A row is now stored iff
  `tree_mask | hash_mask != 0`, as alloy_trie and reth's own genesis init do.
  Roots are unchanged. On a 1 GB store, AccountsTrie went from 441,257 to
  96,198 rows.
- **Erigon snapshot files now written by the pinned Erigon's own code, in
  its current format.** state-actor wrote every domain file with pure-Go
  ports of Erigon's v1.0 format: `.kv` words raw (no pattern dictionary),
  `.bt` / `.kvi` / `.kvei` from ported builders, every name at `v1.0`. A
  24,576-byte EEST test contract took 24,577 B and seven 4 KB pages per
  uncached read instead of ~200 B and one, so distinct-contract calls
  benchmarked at 0.64 of a mainnet-derived store; written the way Erigon
  writes it, 0.98. The cgo build now hands each domain to
  `internal/erigon/erigonfiles`, which follows Erigon's `buildFileRange`:
  `seg.Compressor` at the schema's compression, `recsplit` for `.kvi`,
  `btindex` for `.bt` + `.kvei`, names and versions from `statecfg.Schema`.
  At the pin that is `v2.0` `.kv`/`.bt` and `v1.2` `.kvei` for accounts,
  storage and code, and `v2.2` `.kv` + `v2.1` `.kvi` for commitment (no
  `.kvei`), the versions the benchmark's glamsterdam-devnet-7 build
  writes. The ports (`internal/erigon/{seg,btindex,recsplit,existence,eliasfano}`)
  are deleted; `snap` keeps the datadir layout and takes a `FileSet`.
  Erigon pin moves from `14273f79a6` (bal-devnet-7) to main `546790a6a7`
  (Go 1.26 builder); the commitment engine fallback now drives Erigon's
  `ParallelPatriciaHashed`. Generated datadirs no longer open on Erigon
  builds that predate the v2 file versions. State root and RPC answers
  are unchanged. Each domain's compressor and `.kvi` build run with
  `STATE_ACTOR_ERIGON_FILE_WORKERS` workers (default min(NumCPU, 8);
  replaces `STATE_ACTOR_RECSPLIT_WORKERS`); Erigon writes the same bytes
  at any worker count. Erigon's compressor holds a raw copy of a domain
  plus two compressed ones while it compresses, so each domain's sorted
  source is dropped as soon as the compressor has read it, and the
  commitment domain (the largest) is written after the others instead
  of beside them. A 50 GB store (seed 42) peaks at 133 GB of disk
  against 135 GB before, and generates in 20m18s against 16m05s.
- **Besu DB now created with all 17 mainnet Bonsai column families.**
  A fresh mainnet Besu init creates every `KeyValueSegmentIdentifier`
  segment with `BONSAI` in its format set, including `CHAIN_PRUNER_STATE`
  with Besu's default BAL pruning — 17 CFs. state-actor previously created only the
  8 it writes to, leaving Besu to auto-create the other 9 on first boot
  (`create_missing_column_families`), so the pre-boot DB layout and CF-ID
  assignment did not match a Besu-initialized database. The 9 additional
  CFs (legacy privacy 0x03/0x04/0x0c, backward-sync 0x0d–0x0f, snap-sync
  0x10/0x11, and chain-pruner state 0x12) are now created empty, in Besu's
  enum order, from the new single-source-of-truth `keys.BonsaiCFNames()`.
- **Besu Bloom filters are now enabled on every column family.** grocksdb's
  `SetFilterPolicy` transfers ownership of its native policy, so reusing one
  policy silently configured only the first CF. Each CF now receives its own
  full Bloom filter at 10 bits/key, matching Besu.
- **Auto-fill EIP-7702 delegation: rate 30 % → 2 %, targets drawn from a fixed
  256-address pool instead of fresh random bytes.** Unique designators were
  94.6 % of Besu's code CF (mainnet 4.2 %). Writers put each shared code
  once. Rotates the auto-fill goldens (`CanonicalOsakaMPTRoot`, binary-trie
  golden).
- **Auto-fill contracts share bytecode from a deterministic pool** (~32
  accounts per distinct code, mainnet 28.2; slices of the embedded OZ ERC20
  runtime, not random bytes — real code reuses heavily and compresses under
  LZ4). Rotates the auto-fill goldens.
- **RocksDB writers now force bottommost compaction on close (besu, ethrex,
  nethermind, reth).** The Close-time `CompactRange` left
  `bottommost_level_compaction` at its default `kIfHaveCompactionFilter`, and
  no compaction filter is configured — so RocksDB *trivially moved* the
  flushed L0 files into the empty bottom level instead of rewriting them. The
  tree looked flat, but every file kept `largest_seqno != 0`, and RocksDB
  rewrites exactly those files the moment the opening client releases its
  first snapshot (`ComputeBottommostFilesMarkedForCompaction`). Measured on a
  4 GB Besu store: the 1,606 MB `ACCOUNT_STORAGE_STORAGE` CF had 10
  bottommost files all carrying seqnos, and one snapshot release cost the
  client a ~55 s full-CF rewrite; with `KForce` it is 0 files and no
  compaction. The rewrite is not visible while a node idles — it needs one
  snapshot release — and it recurs on every restart that does not finish it.
  Costs one extra bottom-level pass at generation (~120 MB/s; +82 s on a
  4 GB store, ≈42 min on 350 GB). reth previously ran no Close-time
  compaction at all on its RocksDB history CFs; it now does (a no-op unless
  `--archive`).

### Fixed
- **No generated account is empty any more (nonce 0, balance 0, no code).**
  EIP-7523 forbids an empty account in the genesis of a chain merged at
  genesis, and mainnet holds none. Two paths wrote them.
  `--account-model=mainnet` drew a plain EOA's nonce size and balance size
  independently, so about 2% of plain EOAs got a zero nonce with a zero
  balance; a zero nonce now never draws a zero balance, and both census
  histograms are still reproduced exactly. A `--spec` entity could also
  declare one (`kind: eoa` with no balance, nonce or code); the build now
  rejects it with an error that gives the entity's index and address. State
  roots under `--account-model=mainnet` change
  (`e2e_testing.GoldenGiantRoot` is rotated), so datadirs generated with
  that flag must be regenerated to be free of empty accounts. The default
  account model never drew one and its roots are unchanged. Fixture entity
  20 (`zero-balance-eoa`) gets `nonce: 1`.

### Added
- **`--account-model=mainnet` draws auto-fill accounts from a mainnet census.**
  `normal` (default) is unchanged. `mainnet` draws each storage-less account's
  class (EOA, EIP-7702 delegation, contract), nonce and balance size, and the
  contract's code from a census of a mainnet-derived reth store's 354.8M
  accounts: mostly a few reused 45-byte clone codes, as on mainnet's 41.7M
  storage-less contracts. Storage accounts, giants included, take the census's
  nonce/balance shape. Not supported with `--binary-trie`. Changes the state
  root; recorded in the manifest and restored by `reproduce`.
- **`--storage-model=mainnet` draws auto-fill contract storage from a mainnet
  shape.** `normal` (default) gives every contract ~35 KiB of 32-byte random
  values, so a mainnet-sized store holds a few million mid-size contracts.
  `mainnet` draws each contract's slot count and each value's length from a
  full walk of a mainnet-derived reth store (25.2M storage accounts, 1.49B
  slots, the bloated test contract excluded): 55 % of contracts hold one slot,
  97 % hold at most 28, and values are stored at their significant length (20
  bytes for half of them). Contracts with 1M+ slots ("giants") follow
  mainnet's alpha≈1 power law with no cap; their number grows with the store.
  A giant's slots are generated on demand in keccak order: no client holds
  them in memory or sorts them through a temp store. The contract count
  follows from the storage budget; contracts come out of the account budget,
  so the total account count is unchanged. On a 1 GB store: 117,038
  contracts plus one 1M-slot giant (normal: 20,972 contracts). Realized
  storage over 20 seeds spans 1.55x of the budget at 1 GB and 1.04x at
  100 GB. Not supported with `--binary-trie`. Changes the state root;
  recorded in the manifest and restored by `reproduce`.

- **reth: `--mdbx-fill-profile` and `--mdbx-fill` control MDBX B-tree page
  fill.** `migrated` and `aged` target a reference node's measured leaf fill
  per table via `MDBX_opt_split_reserve`, switched right before each
  table's writes; `--mdbx-fill` overrides individual tables on top of a
  profile. Also forces libmdbx's `prefer_waf_insteadof_balance` to reth's
  own default, which changes the page fill of every non-ascending insert
  for every run — including the default `fresh` profile — reading the
  option back and failing generation on a mismatch. Both flags are
  rejected for clients other than reth; the resolved profile, per-table
  fill/reserve, and libmdbx version land in the run manifest's
  `result.mdbx_fill`.

- **Nethermind flat-DB state generation (closes #111).** `--client=nethermind`
  now always writes Nethermind's flat-state layout — an eighth RocksDB
  (`<db>/flat`, a column DB holding Account/Storage leaf rows plus the relocated
  Merkle-Patricia trie in four node column families, and the
  `Layout`/`SlotEncoding`/`CurrentState` metadata markers) — so Nethermind
  ≥ 1.39.0 detects and serves the DB as its **flat** backend instead of
  **patricia**, matching how real networks run it. The byte-exact layout lives
  in the new dependency-free `internal/neth/flat` package, pinned to release tag
  1.39.0. The state root is unchanged (the trie is relocated into the flat DB,
  not removed). Boot a flat datadir with `--FlatDb.Enabled=true` (the bloatnet
  bench and the e2e suite pass it). The legacy patricia (`state`-DB) layout is
  no longer written.
- **Manifest `result.composition`** records the planned auto-fill mix (counts,
  delegation rate, distinct bytecodes).

### Changed
- **ethrex `account_codes` values carry a JUMPDEST bitmap** rather than an
  RLP list of u32 offsets (ethrex#7095). Also adds the `state_history`
  column family (22 CFs) and mirrors ethrex's table options for both code
  CFs, and writes `schema_version: 4`. Boot image and golden fixture
  repinned to ethrex commit 80bcc71.
- **ethrex tracking bumped v16.0.0 → v23.0.0.** Adds the `bad_blocks`
  column family (21 CFs; upstream added it in v22.0.0, ethrex#6948 —
  previously ethrex created it itself on first boot) and writes
  `schema_version: 3` to `metadata.json` (ethrex's value since v16 —
  writing 2 sent every first boot through the migration branch, which
  also rewrites `metadata.json`, mutating the generated datadir). Boot
  image and golden fixture repinned to 23.0.0; every state-bearing CF
  is byte-identical to the v16 dump, so the state root and the Go
  trie/code codecs are unaffected.
- **Nethermind writer runs Nethermind's own RocksDB configuration.** All
  8 databases (and every column family) now parse the verbatim DbConfig
  option strings through RocksDB's own parser instead of hand-tuned
  grocksdb defaults — bloom/ribbon filter policies, index types, block
  sizes, compression now match what Nethermind itself writes. Transient
  bulk-import tuning is layered on top and leaves no trace in the SSTs.
  A new `TestNethOptionsPersisted` locks the composed options via each
  DB's OPTIONS-* file.
- **Geth writer mirrors geth's per-level Pebble options** (10-bit bloom
  filters on L0–L5, none on L6, 2→128 MiB file-size ladder), locked to
  the pinned go-ethereum by a new OPTIONS-file parity test. Effect is
  config parity + upstream-drift detection: the shipped datadir's bulk
  data still lands filter-less in L6 via the Close-time compaction,
  matching a real synced geth node. The final compaction's error is no
  longer swallowed on the success path.
- **Pinned Nethermind image bumped 1.37.0 → 1.39.0.** The flat-DB backend and
  its startup `State backend: flat/patricia` detection log only exist in
  Nethermind ≥ 1.39.0. A new `neth.PinnedNethermindVersion` constant plus a
  consistency test keep the image pin aligned across the Makefile, bench script,
  and `validate-big-db.sh`.

### Documentation
- **RUNBOOK and `client/besu/doc.go` document Besu's p2p requirement for the Engine
  API.** Besu accepts `engine_forkchoiceUpdated` on an isolated snapshot node only with
  p2p enabled — its synchronizer must register the post-merge head as in-sync, otherwise
  Besu answers `SYNCING`.

### Added
- **`--client=ethrex` reports its memory split every 30s.** New
  `internal/memstat` samples process RSS against the Go runtime's own total —
  their difference being the cgo memory no `GOMEMLIMIT` can govern — plus
  host-wide `MemAvailable`/`Dirty`/`Writeback`, which distinguish "this process
  exhausted memory" from "unreclaimable page cache did". Alongside it the
  ethrex writer logs RocksDB's own accounting (memtables, table readers,
  block-cache usage, L0 file count), and `Close()` logs per-CF compaction
  duration and memory — the phases a SIGKILL would otherwise leave unrecorded.

### Fixed
- **Erigon datadirs survive `FCU(head=genesis)` on erigon ≥ 2e41aa8308
  (PR erigontech/erigon#22344; on `main` only, no release tag as of
  v3.5.4).** That change rebuilds `MaxTxNum[0]` from the genesis body's
  `TxCount` during the bootstrap FCU, clobbering the fat-genesis
  `StepSize-1` and failing every FCU with `seems broken TxNums index not
  filled`. `patchGenesisHeaderStateRoot` now fattens the genesis
  `BodyForStorage.TxCount` to `StepSize` and bumps `Sequence[EthTx]` to
  match, so any body-derived rebuild reproduces the fat value. Inert on
  pre-22344 daemons. Erigon datadirs must be regenerated.
- **`--client=ethrex` no longer OOM-kills on large `--target-size` runs
  (closes #116).** A 350 GB fill died at 51.3 GiB anon RSS on a 62 GiB host
  (kernel-confirmed OOM; 16 GiB of it transparent huge pages). Fixed on two
  fronts. **Allocator**: the runtime image now runs RocksDB on jemalloc via
  `LD_PRELOAD` — RocksDB-on-glibc is the documented pathological pairing
  behind unbounded allocator retention, and jemalloc is what ethrex itself
  ships as its default global allocator (`MALLOC_ARENA_MAX=2` stays as the
  fallback for a failed preload). **Structure**, aligning the writer with the
  besu/nethermind/geth/erigon disciplines: Phase-2 workers capped at 8 (was
  uncapped `NumCPU()`); state-CF memtables 256 MiB × 4 (was 512 MiB × 6 with
  min-merge) under a 4 GiB `db_write_buffer_size` backstop; index and
  bloom-filter blocks routed through the shared block cache (512 MiB — as a
  4 GiB bystander they sat in per-SST table readers outside every budget)
  with `max_open_files` bounded; `Close()`-time CompactRange serialized
  (concurrent manual compactions of never-compacted L0 stacked readahead at
  the run's peak); Phase-1 sort spill moved from `/tmp` to the datadir
  volume. The new `internal/memlimit` derives a `GOMEMLIMIT` from the host's
  real ceiling (cgroup v2 → cgroup v1 → `/proc/meminfo`) minus the writer's
  declared off-heap reserve; an explicit `GOMEMLIMIT` wins, and a limit too
  small to help is declined and logged — one below the live heap trades an
  OOM kill for an unbounded GC stall. The reserve is measured, not guessed:
  a 40 GB same-seed A/B put the jemalloc off-heap plateau at ~4.4 GiB
  (flat; the glibc baseline climbed to 6.2 GiB on identical work), so the
  reserve is 8 GiB — budgeted caps plus a 1.5 GiB allocator slack — and the
  heap takes half the post-reserve remainder. These are process-runtime knobs only:
  the produced database is **logically identical** — same KV content, same
  state root, pinned by `TestEthrexGoldenStateRoot` and
  `TestGenesisDumpGolden` (physical SST packing legitimately varies with
  flush cadence).

- **`erc20` template now honors `approximate_size_bytes`.** Previously
  the universal entity-level sizing knob was silently ignored on the
  `erc20` template (only `raw` and `eoa` consumed it), even though
  [`docs/SPEC.md`](docs/SPEC.md) described it as the cross-template
  storage-budget control. Now the slot budget falls back to deriving
  `total_owners` (one slot per random holder, minus up to three metadata
  slots — `_name`/`_symbol` always, `_totalSupply` only when supply > 0).
  Explicit
  `total_owners` / `total_allowances` continue to win — precedence is
  "explicit > implicit", matching the existing `owners` + `total_owners`
  composition pattern. Adds four regression tests in
  `internal/templates/erc20_test.go` pinning the new derivation,
  equivalence with explicit `total_owners`, explicit-precedence, and
  the floor against shrinking explicit owners.

### Breaking
- **Removed `--accounts`, `--contracts`, `--max-slots`, `--min-slots`,
  `--distribution`, `--code-size` flags.** Synthetic state generation is
  now driven by a single `--target-size` flag plus the new
  `internal/autofill` Plan, which emits mainnet-shaped 20 / 10 / 70
  proportions (account-trie / bytecode / contract storage) up to the
  budget. Per-contract code is a truncated normal in `[1 KiB, 24 KiB]`
  centered at 5 KiB; per-contract storage size is a truncated normal in
  `[1 KiB, 100 MiB]` with budget-derived mean. EOAs randomize balance
  (90 % non-zero), nonce (always non-zero), and EIP-7702 delegation
  (30 %) independently. **Closes
  [ethereum/state-actor#82](https://github.com/ethereum/state-actor/issues/82).**
- **`--target-size` is now required when `--spec` is not set.** Replaces
  the previous default-1100-entity silent behavior. Existing invocations
  that combined `--spec` with default `--accounts=1000 --contracts=100`
  (and worked around the collision with `--accounts=0 --contracts=0`)
  become simply `--spec=...`.
- **Golden state-root hashes regenerated.**
  `entitygen.CanonicalOsakaMPTRoot` and the binary-trie golden in
  `generator/generator_test.go` are pinned to the new auto-fill output.

### Added
- **`--spec <file>.yaml` flag** — declarative state customization via YAML.
  Users can specify concrete EOAs + contracts (with optional ERC-20
  template, raw bytecode, EIP-7702 delegation marker, balance/nonce, and
  `approximate_size_bytes` storage bloat). Spec entities are written
  first; the synthetic-fill loop then runs on top until `--target-size`
  is reached. See [`docs/SPEC.md`](docs/SPEC.md) for the schema. Closes
  the customizable-state-generation feature plan.
- **Deterministic invariant**: same `--spec` + same `--seed` produces
  byte-identical state on the same client. Pinned at unit level
  (address derivation, storage synthesis, end-to-end PreAlloc) and at
  CI level via `client/geth/e2e_test.go:TestE2ESuiteSpec` (geth boot +
  spamoor + golden-hash). Cross-client byte-equal state root across
  geth/besu/nethermind/reth lands in v1.5 (see limitations).
- New packages: `internal/spec/` (YAML parser + schema), `internal/templates/`
  (template registry: `erc20`, `raw`, `eoa`), `internal/specbuild/`
  (Spec→entities translator with 3-mode address resolution),
  `internal/sizecal/` (per-client storage-slot calibration table).

### Changed
- `generator.Config` gained a `PreAlloc []templates.PreAllocEntity` field
  populated by `--spec`. `Config.Validate()` materializes PreAlloc into
  the legacy `GenesisAccounts/Code/Storage` maps so existing client
  writer code paths handle spec entities unchanged.
- Nethermind synthetic-accounts writer (`client/nethermind/`) now
  threads alloc storage through the storage-trie path — **closes
  https://github.com/ethereum/state-actor/issues/22**. Specs combining
  storage-bearing entities with synthetic auto-fill (`--target-size`)
  work on nethermind for the first time.

### Removed
- **`--inject-accounts` flag AND `Config.InjectAddresses` Go field** —
  fully superseded by `--spec`. Migration: an EOA that was previously
  written as `--inject-accounts=0xABC...` is now declared in YAML as:
  ```yaml
  entities:
    - kind: eoa
      address: 0xABC...
      balance: "999999999000000000000000000"
  ```
  Programmatic Go callers that wired `cfg.InjectAddresses = [...]` must
  migrate to `cfg.PreAlloc = [...]templates.PreAllocEntity{...}`. All
  in-tree CI/test code already migrated. The per-client writer code
  paths that consumed `cfg.InjectAddresses` have been deleted in geth
  / besu / nethermind / reth.

### Tested
- Per-package unit tests (`internal/spec/`, `internal/templates/`,
  `internal/specbuild/`, `internal/sizecal/`, `generator/prealloc_test.go`).
- `TestMainSpecFlagSmoke` (in default CI job): builds state-actor, runs
  `--spec` end-to-end against the geth writer, asserts the db dir is
  non-empty. Pins the wiring CLI → parser → templates → specbuild →
  Config.PreAlloc → writer.
- `TestMainInjectAccountsFlagRemoved`: confirms the removed flag exits
  non-zero — prevents an accidental re-add.
- **Every per-client `TestE2ESuite` now drives `Config.PreAlloc` from
  `examples/spec-ci-baseline.yaml`** via the shared
  `internal/e2e_testing.LoadCISpecPreAlloc` helper. Same YAML on all
  four clients (geth/besu/nethermind/reth) → identical state root
  (via `sizecal.NewFixed(64)`) → the existing
  `cross-client-genesis-root` aggregator job automatically becomes the
  cross-client spec invariant. This is the v1 CI guarantee: `--spec`
  drives writer → boot → spamoor → RPC re-query → golden-hash on
  every client.
- **`CheckInjections` extended** to walk `cfg.GenesisAccounts` for
  balance verification AND `cfg.GenesisStorage` (with deterministic
  sampling — see below) for storage-slot verification. All spec
  entities are now RPC-verified at Phase 4: balances, code, AND
  storage slots get the round-trip eth_getBalance / eth_getCode /
  eth_getStorageAt treatment.
- **Storage-slot sampling**: `sampleStorageSlots` deterministically
  picks up to 5 keys per entity (first/last/middle-spaced) from a
  sorted view. Same input → same sampled keys → reproducible across
  CI runs and clients. Bounds RPC roundtrips at
  O(addresses × 5) regardless of fixture size; ~30 calls for the
  CI baseline. Catches the bug class "spec entity injected into the
  writer but vanished by RPC time" — ERC-20 holder balances, 7702 EOA
  storage-bloat slots, raw-contract synthesized storage.
- `examples/spec-ci-baseline.yaml`: rewritten as the rich CI fixture
  (~12 entities) including the spamoor sender at
  `oracle.SpamoorSenderAddr`, replacing the legacy
  `cfg.InjectAddresses: [SpamoorSenderAddr]` mechanism. Exercises every
  schema variant: explicit/name-derived/position-derived addresses,
  ERC-20 with `holders`, ERC-20 with explicit nonce, raw bytecode, 7702
  delegation, 7702 + storage bloat, plain EOAs.
- **`internal/e2e_testing/spec_setup_test.go:TestCISpecMatchesSpamoorSender`**
  asserts the YAML's spamoor entity address matches
  `oracle.SpamoorSenderAddr` — catches future drift.
- Audit-driven coverage additions:
  - `TestValidateRejectsEIP170OversizeCode` + `TestValidateAcceptsExactlyMaxCodeSize`
  - `TestValidateCaseSensitiveKind` + `TestValidateCaseSensitiveTemplate`
  - `TestParseBalanceRejections` (8 sub-cases: underscored, scientific,
    negative, float, bool, alpha-no-prefix, empty, unquoted-int)
  - `TestParseBalanceMaxUint256` + `TestParseBalanceOverflowUint256`
  - `TestParseAddressEdgeCases` (zero, max, too-long, prefix-only, unquoted-hex)
  - `TestParseCodeEdgeCases` (empty, prefix-only, single-byte, 23-byte 7702 marker, odd-length, non-hex)
  - `TestERC20BalancesSlotComputationManyHolders` (extends single-holder
    Solidity-equivalence to 25 holders)
  - `TestERC20NonceHonorsUserValue` (3 sub-cases pinning the EIP-161 floor + user override)
  - `TestValidateRejectsSpecExceedingTargetSize` + `TestValidateAcceptsSpecUnderTargetSize`
  - `TestBuildDeterminismEndToEnd`

### Limitations (tracked for v1.5)
- `--spec` materializes `approximate_size_bytes` storage into a Go map
  before writers consume it; per-entity practical limit is ~1 GB on
  16 GB RAM. Multi-GB per-entity workloads (Story 1's "10 GB ERC-20")
  will gain a streaming writer integration in a follow-up that doesn't
  change the schema.
- `erc20` template ships with a stub runtime bytecode in v1 — storage
  layout is correct (OZ v5: `_balances` mapping at slot 0,
  `_totalSupply` at slot 2, short-string `_name`/`_symbol` at slots
  3/4) but `eth_call balanceOf()` returns zero. Audited OZ v5 runtime
  bytecode lands as a one-file v1.5 swap.
- `erc721` and `uniswapv2` templates are deferred to v1.5 (the registry
  pattern makes adding them a single-file change).
- **Cross-client spec-state-root invariant: in CI for all 4 clients
  from v1.** Every existing `TestE2ESuite` now loads
  `examples/spec-ci-baseline.yaml` via the shared helper and runs
  through the same boot + spamoor + golden-hash pipeline. The existing
  `cross-client-genesis-root` aggregator job pins byte-equal state root
  across geth/besu/nethermind/reth. The `sizecal.NewFixed(64)`
  override in the helper neutralizes per-client calibration divergence
  so the invariant is robust.
- **ERC-20 template hardcodes nonce-floor at 1.** Per EIP-161, contracts
  on Spurious-Dragon+ forks have nonce ≥ 1. Users who explicitly set
  `nonce: 0` on a `template: erc20` entity get nonce=1 silently.
  Override by setting `nonce: 1` (or higher) explicitly. v1.5 may grow
  a `*uint64` Entity.Nonce to distinguish "unset" from "explicit 0".
