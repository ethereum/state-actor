//go:build cgo_ethrex && oracle

package ethrex_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/state-actor/client/ethrex"
	"github.com/ethereum/state-actor/generator"
	stategenesis "github.com/ethereum/state-actor/genesis"
	"github.com/ethereum/state-actor/internal/autofill"
	e2e "github.com/ethereum/state-actor/internal/e2e_testing"
	"github.com/ethereum/state-actor/internal/engineapi"
	"github.com/ethereum/state-actor/internal/oracle"
	"github.com/ethereum/state-actor/internal/rpcprobe"
	"github.com/ethereum/state-actor/internal/syscontracts"
)

// pinnedEthrexImage is the upstream ethrex Docker image the e2e suite pins
// against, digest-pinned for reproducibility. Override with ETHREX_IMAGE=<ref>
// to test a specific build.
//
// ethrex v30.0.0 (commit 80b774a), the latest release. It schedules
// Amsterdam on Sepolia at 1791294816 (cmd/ethrex/networks/sepolia) and on
// Hoodi, and boots an amsterdamTime=0 genesis (TestE2ESuiteAmsterdam). The
// on-disk format that state-actor writes is the same as at the previous pin
// (ethpandaops glamsterdam-devnet-7, commit 80bcc71): STORE_SCHEMA_VERSION 4,
// the same 22 TABLES, and account_codes values with a JUMPDEST bitmap
// (lambdaclass/ethrex#7095). Boot requires --skip-genesis-validation
// (lambdaclass/ethrex#6783, ≥v16.0.0).
//
// This pin is also the source of internal/ethrex's Tables and StoreSchemaVersion
// and of testdata/genesis_dump.json; move them together.
const pinnedEthrexImage = "ghcr.io/lambdaclass/ethrex:30.0.0@sha256:775da9c7c67930bf8a77954d138d019f10cdfa487e58e7ae282ed43470de4d8a"

func ethrexImageRef() string {
	if v := os.Getenv("ETHREX_IMAGE"); v != "" {
		return v
	}
	return pinnedEthrexImage
}

// jwtSecretFileName is the filename written into the datadir and mounted into
// the ethrex container for authrpc authentication.
const jwtSecretFileName = "jwt.hex"

// writeJWTSecret generates a random 32-byte JWT secret, writes it as a
// 64-character hex string (no 0x prefix) to <datadir>/jwt.hex, and returns
// the host-side path. ethrex reads --authrpc.jwtsecret on startup; the engine
// driver reads the same file to sign Bearer tokens.
func writeJWTSecret(datadir string) (string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", fmt.Errorf("jwt secret: rand: %w", err)
	}
	hexStr := hex.EncodeToString(secret[:])
	path := filepath.Join(datadir, jwtSecretFileName)
	if err := os.WriteFile(path, []byte(hexStr+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("jwt secret: write %s: %w", path, err)
	}
	return path, nil
}

// TestE2ESuite — per-PR end-to-end gate for the ethrex writer + boot path.
// Phase 1-2 (datadir + ethrex.Run + boot ethrex container) is ethrex-specific;
// Phase 3-7 (capture root → re-query → spamoor → re-query → write result) is
// in internal/e2e.RunSuitePhases — same shape across all clients.
//
// Build-tagged `cgo_ethrex && oracle`. Run via the cgo-suite CI job;
// not in plain `go test ./...`. Spamoor binary must be on PATH or
// $SPAMOOR set; absent → t.Skip (or t.Fatal in CI when REQUIRE_SPAMOOR=1).
//
// JWT wiring: ethrex mandates authrpc JWT authentication and has no
// --engine-jwt-disabled equivalent. This test generates a random 32-byte
// secret, writes it to <datadir>/jwt.hex, mounts it into the container at
// the same container-relative path, and passes --authrpc.jwtsecret to
// ethrex. StartEngineDriverWithJWT reads the same file and signs every
// engine-API call with an HS256 Bearer token.
func TestE2ESuite(t *testing.T) {
	runE2ESuite(t, "osaka", engineapi.ForkOsaka)
}

// TestE2ESuiteAmsterdam runs the same suite on an Amsterdam genesis
// (Sepolia spec). On top of the Osaka suite it proves that ethrex accepts
// the stored Amsterdam header (blockAccessListHash, slotNumber), the
// amsterdamTime in the sidecar and the Amsterdam system contracts. The
// engine driver then builds Amsterdam blocks on top (forkchoiceUpdatedV4,
// getPayloadV6, newPayloadV5).
func TestE2ESuiteAmsterdam(t *testing.T) {
	// The cross-client aggregator compares ethrex-result.json with the
	// Osaka roots of the other clients. The Amsterdam system contracts
	// change the root, so this run must not write that file (CI's
	// `-run TestE2ESuite` filter matches both tests).
	t.Setenv("RESULT_PATH", "")
	runE2ESuite(t, "amsterdam", engineapi.ForkAmsterdam)
}

func runE2ESuite(t *testing.T, fork string, engineFork engineapi.Fork) {
	if testing.Short() {
		t.Skip("e2e suite skipped in short mode")
	}

	const (
		seed = int64(42)
		// e2eBudget targets ~100 MB of synthetic trie state (matching the
		// pre-rewrite NumContracts=15_000 warmup).
		e2eBudget uint64 = 100 << 20
	)

	g, err := stategenesis.BuildSynthetic(fork, big.NewInt(1337), 60_000_000,
		1_700_000_000, []byte{0xde, 0xad, 0xbe, 0xef})
	if err != nil {
		t.Fatalf("BuildSynthetic: %v", err)
	}
	if fork == "amsterdam" {
		// The Amsterdam run also covers --base-fee=0: the client must
		// report baseFeePerGas 0 and state-actor's genesis hash.
		g.BaseFee.ToInt().SetInt64(0)
	}

	dd, cleanup := e2e.AcquireDatadir(t, "ETHREX")
	defer cleanup()

	plan, err := autofill.PlanForBudget(e2eBudget)
	if err != nil {
		t.Fatalf("PlanForBudget: %v", err)
	}
	cfg := generator.Config{
		DBPath:     dd.HostPath,
		AutoFill:   plan,
		Seed:       seed,
		Verbose:    true,
		TrieMode:   generator.TrieModeMPT,
		TargetSize: e2eBudget,
		Genesis:    g,
	}

	specDoc, preAlloc := e2e.LoadCISpec(t, "../../examples/full-matrix-spec-feature.yaml", "ethrex")
	cfg.PreAlloc = preAlloc
	syscontracts.AddCanonicalSystemContracts(&cfg)
	if stategenesis.ForkAtLeast(fork, "amsterdam") {
		syscontracts.AddAmsterdamSystemContracts(&cfg)
	}

	if _, err := ethrex.Run(context.Background(), cfg, ethrex.Options{}); err != nil {
		t.Fatalf("ethrex.Run: %v", err)
	}

	// Generate a JWT secret for the authrpc endpoint. ethrex requires this;
	// there is no --engine-jwt-disabled flag. The same file is mounted into
	// the container and read by StartEngineDriverWithJWT so the engine driver
	// can sign Bearer tokens.
	jwtPath, err := writeJWTSecret(dd.HostPath)
	if err != nil {
		t.Fatalf("writeJWTSecret: %v", err)
	}
	containerJWTPath := dd.ContainerDatadir + "/" + jwtSecretFileName

	eoas, contracts := oracle.Reproduce(oracle.ReproduceCfg{
		Seed:     seed,
		AutoFill: plan,
	})

	imageRef := ethrexImageRef()
	containerName := "state-actor-ethrex-boot-" + fork + "-" + e2e.RandSuffix(8)
	// ethrex reads --network to build genesis; --datadir for the RocksDB;
	// authrpc.jwtsecret for the engine-API JWT.
	networkPath := dd.ContainerDatadir + "/" + ethrex.GenesisFileName
	runArgs := append([]string{"run", "-d"}, e2e.DockerPlatformArgs("ETHREX_DOCKER_PLATFORM")...)
	runArgs = append(runArgs,
		"--name", containerName,
		"-v", dd.VolMount,
		imageRef,
		"--network", networkPath,
		"--datadir", dd.ContainerDatadir,
		// state-actor writes the state trie directly and ships a genesis sidecar
		// with an empty alloc, so ethrex must trust the stored state root rather
		// than recompute it from alloc. Requires lambdaclass/ethrex#6783.
		"--skip-genesis-validation",
		// Full sync, not the default snap. ethrex's engine fork_choice handler
		// (crates/networking/rpc/engine/fork_choice.rs) unconditionally returns
		// PayloadStatus::SYNCING with a null payloadId for EVERY forkchoiceUpdated
		// while sync_mode == Snap ("Ignore any FCU during snap-sync"), so the mock
		// CL can never get a payloadId to build on. With --syncmode full the FCU
		// reaches apply_fork_choice, which treats head==latest-canonical (our
		// genesis) as a normal build target and returns VALID + payloadId. There
		// are no peers, so neither mode actually syncs; full just doesn't gate.
		"--syncmode", "full",
		"--http.addr", "0.0.0.0",
		"--http.port", "8545",
		"--http.api", "eth,net,web3",
		"--authrpc.addr", "0.0.0.0",
		"--authrpc.port", "8551",
		"--authrpc.jwtsecret", containerJWTPath,
	)
	runOut, err := exec.Command("docker", runArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %s\n%v", runOut, err)
	}
	t.Logf("ethrex container started: %s", strings.TrimSpace(string(runOut)))
	t.Cleanup(func() {
		logs, _ := exec.Command("docker", "logs", containerName).CombinedOutput()
		t.Logf("ethrex container logs:\n%s", logs)
		exec.Command("docker", "stop", containerName).Run()     //nolint:errcheck
		exec.Command("docker", "rm", "-f", containerName).Run() //nolint:errcheck
	})

	containerIP, err := e2e.InspectContainerIP(containerName)
	if err != nil {
		logs, _ := exec.Command("docker", "logs", containerName).CombinedOutput()
		t.Fatalf("InspectContainerIP: %v\nethrex logs:\n%s", err, logs)
	}
	rpcURL := "http://" + containerIP + ":8545"
	t.Logf("ethrex JSON-RPC: %s", rpcURL)

	if err := rpcprobe.WaitForRPC(rpcURL, 120*time.Second); err != nil {
		t.Fatalf("RPC never came up (logs captured in t.Cleanup): %v", err)
	}

	// Drive block production via engine API. ethrex requires JWT on the
	// authrpc endpoint; StartEngineDriverWithJWT reads the secret from
	// jwtPath and signs every engine_forkchoiceUpdated / engine_newPayload
	// call with an HS256 Bearer token.
	e2e.StartEngineDriverWithJWT(t, containerIP, rpcURL, engineFork, jwtPath)

	e2e.RunSuitePhases(t, e2e.SuitePhasesCfg{
		ClientName:      "ethrex",
		RPCURL:          rpcURL,
		EOAs:            eoas,
		Contracts:       contracts,
		GeneratorConfig: &cfg,
		Spec:            specDoc,
		SpecSeed:        e2e.CISpecSeed,
	})
}
