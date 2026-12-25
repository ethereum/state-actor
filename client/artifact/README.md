# client/artifact

`Populate` writes a version-1 genesis state artifact ([docs/GENESIS_ARTIFACT.md](../../docs/GENESIS_ARTIFACT.md))
into `cfg.DBPath` from the same `generator.Config` that the client writers take.

## Producer rules

1. An empty `TrieMode` means MPT. Every other mode is refused.
2. A `PreAlloc` address that repeats is refused before `cfg.Validate()`, because `Validate` skips a repeat that has
   the same pointer. A nil account in `GenesisAccounts` is refused. A nil balance is zero.
3. The accounts, in draw order: each `GenesisAccounts` address once, `Plan.NumEOAs` EOAs, `Plan.NumContracts`
   contracts, then `Plan.Giants` giants. Both draw loops use one `math/rand` source seeded with `cfg.Seed`. A draw on
   a `GenesisAccounts` address is drawn again, and nothing of the first draw is kept.
4. The storage of a `GenesisAccounts` address has one source: a non-empty `GenesisStorage` entry or a `PreAlloc`
   storage iterator. Both together are refused.
5. Two accounts with one address are refused, and so are two slots with one key in one source.
6. A slot with value zero is dropped. A key that repeats with a zero value is still a repeat.
7. An empty account (nonce 0, balance 0, no code) and a code above 2^24 bytes are refused.
8. A `StateAccount.Root` that is neither zero nor the empty root must equal the derived storage root. A `CodeHash`
   that is set must equal keccak256 of the code. Both claims are checked on `GenesisAccounts` only; for drawn accounts
   and giants the producer derives them.
9. The header is `genesisheader.Build(genesis, 0, zero hash, state root)`.

## What is refused, and when

A run can take hours, so these fail before the first account is drawn and before anything is created: the trie mode,
a repeated `PreAlloc` address, `cfg.Validate`, a `PreAlloc` entity whose code the config does not hold, a nil account,
a double storage source, an artifact file or a sort store that already exists, a chain config or header that the
format does not admit, and a `generator` value that the manifest cannot hold, such as an argument that is not valid
UTF-8.

While the accounts are collected: an empty account, oversized code, a wrong `CodeHash`, a repeated key in a drawn
contract. While the parts are written: two accounts with one address, a repeated key in a `PreAlloc` iterator, a
wrong `StorageRoot`.

Each refusal protects the reader's side of the contract: an artifact holds each account and slot once, in one
canonical form, and its claims match its content.

## Files and failure

Every file is created with `O_EXCL`; an existing artifact file is never overwritten. `manifest.json` is created last
and written in one pass. A directory without it, or with a cut-off one, is not an artifact: a cut-off JSON object is
never valid JSON. A failed or canceled run leaves the files it wrote, and a killed run also leaves its `streamsort-*`
stores; delete the directory before a new run.

## Stats

`StorageSlotsCreated` counts the slots of `PreAlloc` iterators too, which the geth writer leaves out.

## Temporary disk and memory

The producer sorts in Pebble stores inside `cfg.DBPath` and removes them when `Populate` returns. Their sizes follow
from the record layout and are estimates, not measurements:

| store | holds | about |
|---|---|---|
| accounts | one record per account, with the slots of drawn contracts and `GenesisStorage` | 100 B per account, 96 B per such slot |
| codes | each distinct code once | the size of `code.bin` |
| one stream | the slots of one `PreAlloc` iterator, while that account is written | 96 B per slot of the largest stream |

Free space must cover these together with the artifact itself.

`PreAlloc` iterators are streamed, so their slot count does not change the memory use. A drawn contract and a
`GenesisStorage` map are held whole. A giant costs one byte of memory per slot while it is sorted
(`autofill.Giant.Sorted`).

## Concurrency

One goroutine writes the 16 parts, in order, and feeds the storage tries and the account trie. The parts are not
written in parallel. Only the sort of a giant's slots uses more cores.
