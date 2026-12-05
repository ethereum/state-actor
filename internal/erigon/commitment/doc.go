//go:build cgo_erigon_commitment

// Package commitment builds the commitment domain of a genesis state in Erigon's commitment v3
// format: the trie's records, written in one pass over the state in trie order with Erigon's
// own record encoder, and the state row Erigon resumes from.
//
// It imports github.com/erigontech/erigon, so it must only be imported from files under the
// cgo_erigon_commitment build tag.
package commitment
