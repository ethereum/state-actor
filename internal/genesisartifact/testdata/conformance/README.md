# Genesis artifact conformance fixture, format version 1

Test data for readers and producers of [the genesis state artifact](https://github.com/ethereum/state-actor/blob/main/docs/GENESIS_ARTIFACT.md), which is
a draft and can change. A JSON parser and a hex decoder are all that a test needs. Data is `0x` and hex digits.

`go run ./scripts/gen-artifact-fixture` writes every file here except this one. With `-archive <file>` it also writes
a tar of those files and this one, and prints the keccak256 of the archive bytes. Do not edit the other files by hand.

## Files

| path | holds |
|---|---|
| `artifacts/<name>/` | a valid artifact: `manifest.json`, `code.bin`, `state.0.bin` to `state.f.bin` |
| `artifacts/<name>.json` | what a reader must get from `artifacts/<name>/` |
| `rejections.json` | invalid artifacts, each as one change to a valid one |
| `anchors.json` | expected values given to a reader, with the outcome |
| `producer.json` | what a producer must write for two generator configs |

`spec-5.4` is the artifact of spec section 5.4. `prague` and `amsterdam` hold the other positive cases of spec
section 11; `amsterdam` has Amsterdam active at block 0 and claims no state root.

## `artifacts/<name>.json`

| field | value |
|---|---|
| `config` | the canonical bytes of the chain config (spec 8.5) |
| `configDigest` | keccak256 of `config` |
| `headerRlp` | the RLP of the block-0 header, with the computed state root |
| `stateRoot`, `blockHash` | what the reader computes |
| `accounts` | every account, sorted by address |

Each account has `address`, `nonce` and `balance` (quantities), `kind` (0, 1 or 2, as in the account record), `code`
(the code, or the delegation designator for kind 2, or `0x`), `codeHash`, `storageRoot` and `slots`. Each slot has
`slot` (32 bytes) and `value` (a quantity); `slots` is sorted by `slot`.

## `rejections.json`

A list. Each case has `name`, `base` (a directory under `artifacts/`), `check` (an array), `change` (what was done)
and `files`. To build the case:

1. Copy `artifacts/<base>/` to an empty directory.
2. For each entry of `files`, remove that name from the directory, if it is there. Then:
   - a string: write a file of that name with these bytes;
   - `null`: nothing more;
   - `{"symlink": "x"}`: make a symbolic link of that name to `x`, relative to the directory. `files` also holds `x`.

A passing reader judges the artifact **invalid**. The check of spec section 9 that it reports should be one of
`check`; spec section 11 lets a diagnostic name another violated check. `check[0]` is the one the case targets.

A case targets one rule. A derived value (`bytes`, crc, a digest, `configDigest`, `stateRoot`, `header.hash`) is
recomputed for the change, unless its mismatch is what the case tests. Where a case breaks a further rule, or keeps a
derived value that does not match its content, its `change` says so.
Check 8 has no case here, since it needs expected values: see `anchors.json`.

## `anchors.json`

A list. Give the reader `artifacts/<artifact>/`, the expected `blockHash` and `configDigest` (`null`: none) and
`requireAnchor`. A passing reader reports:

| field | meaning |
|---|---|
| `valid` | the artifact is valid; `false` is a violation of check 8 |
| `anchored` | both expected values are given and equal the computed ones |
| `imported` | the reader goes on to import: the artifact is valid, and anchored if an anchor is required |

## `producer.json`

One entry for each golden config of state-actor, with `header` (the manifest member, with `hash`), `headerRlp`,
`stateRoot`, `blockHash` and `configDigest`. A producer that shares state-actor's generator writes exactly these. The
artifacts themselves are too large to check in.

Both configs: auto-fill with a target budget of 256 KiB and the mainnet profile, seed 12345, Prague, chain id 1337,
default header values, and the system contracts of EIP-4788, EIP-2935, EIP-7002, EIP-7251 and the deposit contract.

| name | storage model | account model | giants |
|---|---|---|---|
| `golden` | `normal` | `normal` | none |
| `golden-giant` | `mainnet` | `mainnet` | one, with 1,000,000 slots |
