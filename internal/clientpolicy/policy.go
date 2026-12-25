// Package clientpolicy centralizes per-(flag, client) compatibility rules.
//
// The previous main.go shape carried a recognition switch + three
// per-client `if *client == "X"` validation blocks (~50 lines of
// scattered if/log.Fatalf). Each addition of a new client meant
// remembering to add a fourth/fifth block and updating the human-readable
// error strings in three places. This package collapses that into one
// table-driven function so the rules live next to each other and
// surfacing them in tests is trivial.
package clientpolicy

import (
	"fmt"

	"github.com/ethereum/state-actor/genesis"
)

// FlagValues is the subset of CLI flags ValidateForClient needs to make a
// per-client compatibility decision. The rest of the flags either apply
// uniformly to every client (--seed, --target-size, --spec, --db, ...) or
// are validated by the flag parser itself (--db required, --extra-data hex
// well-formed, ...).
type FlagValues struct {
	BinaryTrie bool   // --binary-trie
	TargetSize string // --target-size (non-empty means active)
	Fork       string // --fork (canonical fork name; "" means "auto")

	MdbxFillProfile    string // --mdbx-fill-profile (non-"fresh" means active)
	MdbxFillOverridden bool   // --mdbx-fill has at least one Table=fill override

	StorageModel string // --storage-model
	AccountModel string // --account-model
}

// ValidateForClient returns nil when every flag in fv is compatible with
// the chosen client. Otherwise it returns a human-readable error matching
// the strings the legacy if-blocks in main.go used to emit, so existing
// CI and documentation that grep for these strings keep working.
//
// Two layers:
//  1. Client recognition: unknown → reject.
//  2. Per-client compatibility: --binary-trie is geth-only (the others
//     lack EIP-7864 support); --fork is clamped at each client's writer
//     ceiling (see genesis.MaxForkForClient). --target-size is honored
//     by every client.
func ValidateForClient(client string, fv FlagValues) error {
	switch client {
	case "geth", "nethermind", "besu", "reth", "erigon", "ethrex", "nimbus", "artifact":
		// recognized; per-flag checks below
	default:
		return fmt.Errorf("--client=%s is not recognized; valid values: geth, nethermind, besu, reth, erigon, ethrex, nimbus, artifact", client)
	}

	// EIP-7864 binary trie — geth-only.
	if fv.BinaryTrie && client != "geth" {
		switch client {
		case "nethermind":
			return fmt.Errorf("--binary-trie is not supported with --client=nethermind (Nethermind does not implement EIP-7864)")
		case "besu":
			return fmt.Errorf("--binary-trie is not supported with --client=besu (Besu does not implement EIP-7864)")
		case "reth":
			return fmt.Errorf("--binary-trie is not supported with --client=reth (Reth does not implement EIP-7864)")
		case "erigon":
			return fmt.Errorf("--binary-trie is not supported with --client=erigon (Erigon does not implement EIP-7864)")
		case "ethrex":
			return fmt.Errorf("--binary-trie is not supported with --client=ethrex (ethrex does not implement EIP-7864)")
		case "nimbus":
			return fmt.Errorf("--binary-trie is not supported with --client=nimbus (Nimbus does not implement EIP-7864)")
		case "artifact":
			return fmt.Errorf("--binary-trie is not supported with --client=artifact (artifact format version 1 does not hold an EIP-7864 binary trie)")
		}
	}

	// The binary-trie generator writes no giants (the contracts --storage-model=mainnet streams)
	// and the mainnet account model is untested there.
	if fv.BinaryTrie && (fv.StorageModel == "mainnet" || fv.AccountModel == "mainnet") {
		return fmt.Errorf("--storage-model=mainnet and --account-model=mainnet are not supported with --binary-trie")
	}

	// --mdbx-fill-profile / --mdbx-fill — reth-only: every other client
	// writes through a different store (or none) that split_reserve/
	// prefer_waf_insteadof_balance don't apply to. "" (zero value, same as
	// unset) and "fresh" are both the inactive/default profile.
	if client != "reth" && ((fv.MdbxFillProfile != "" && fv.MdbxFillProfile != "fresh") || fv.MdbxFillOverridden) {
		return fmt.Errorf("--mdbx-fill-profile/--mdbx-fill are only supported with --client=reth; got --client=%s", client)
	}

	// Per-client fork ceiling. Empty means "auto"; the caller resolves
	// to DefaultForkForClient(client) so this branch never fires for the
	// auto path.
	if fv.Fork != "" {
		ceiling := genesis.MaxForkForClient(client)
		if !genesis.ForkAtLeast(ceiling, fv.Fork) {
			return fmt.Errorf("--fork=%s is past --client=%s's writer ceiling (%s); pass --fork=%s or earlier, or use a different --client",
				fv.Fork, client, ceiling, ceiling)
		}
	}

	return nil
}
