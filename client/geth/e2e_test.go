//go:build oracle

package geth

import (
	"context"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/state-actor/generator"
	stategenesis "github.com/ethereum/state-actor/genesis"
	"github.com/ethereum/state-actor/internal/autofill"
	e2e "github.com/ethereum/state-actor/internal/e2e_testing"
	"github.com/ethereum/state-actor/internal/oracle"
	"github.com/ethereum/state-actor/internal/rpcprobe"
	"github.com/ethereum/state-actor/internal/syscontracts"
)

// defaultGethImage is the upstream geth Docker tag the e2e suite pins
// against. Override with GETH_IMAGE=ethereum/client-go:vX.Y.Z to test a
// pre-release version or a fork.
//
// v1.17.6 is the Sepolia Amsterdam release, the first that boots an
// Amsterdam genesis (see TestE2ESuiteAmsterdam).
const defaultGethImage = "ethereum/client-go:v1.17.6"

func gethImageRef() string {
	if v := os.Getenv("GETH_IMAGE"); v != "" {
		return v
	}
	return defaultGethImage
}

// freeTCPPort asks the kernel for an available TCP port. The returned
// port is briefly bound and then released — there's a small race window
// before docker -p binds it back, but in practice this is the standard
// trick for picking parallel-test-safe ports.
func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("freeTCPPort: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

// TestE2ESuite — see client/besu/e2e_test.go for the full phase
// description. geth-specific bits:
//   - --fork=osaka (the latest mainnet fork; geth's default).
//   - 60M gas matches mainnet-current.
//   - geth runs in --dev mode (PoA + self-emulated CL); --dev.period=1
//     for 1s blocks; --dev.gaslimit=60000000 to match the genesis
//     ceiling. No engine-API mock — geth's --dev mode handles consensus
//     internally.
//   - No DinD; geth runs with -p host-port mapping (geth image is
//     amd64+arm64 so no platform override needed for ubuntu CI).
func TestE2ESuite(t *testing.T) {
	runE2ESuite(t, "osaka")
}

// TestE2ESuiteAmsterdam runs the same suite on an Amsterdam genesis
// (geth's MaxForkForClient ceiling, Sepolia spec). On top of the Osaka
// suite it proves that geth accepts the Amsterdam header fields
// (blockAccessListHash, slotNumber) and the Amsterdam system contracts,
// then builds and imports Amsterdam blocks on top.
func TestE2ESuiteAmsterdam(t *testing.T) {
	// The cross-client aggregator compares geth-result.json with the
	// Osaka roots of the other clients. The Amsterdam system contracts
	// change the root, so this run must not write that file (CI's
	// `-run TestE2ESuite` filter matches both tests).
	t.Setenv("RESULT_PATH", "")
	runE2ESuite(t, "amsterdam")
}

func runE2ESuite(t *testing.T, fork string) {
	if testing.Short() {
		t.Skip("e2e suite skipped in short mode")
	}

	const (
		seed = int64(42)
		// e2eBudget targets ~100 MB of synthetic trie state (matching the
		// pre-rewrite NumContracts=15_000 × ~27 slots × 240 B/entry warmup).
		e2eBudget uint64 = 100 << 20
	)

	// 60M gas matches mainnet-current.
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

	plan, err := autofill.PlanForBudget(e2eBudget)
	if err != nil {
		t.Fatalf("PlanForBudget: %v", err)
	}

	// Datadir layout: state-actor writes to <datadir>/geth/chaindata; geth
	// itself takes --datadir=<datadir> and looks for geth/chaindata under
	// it. We mount the parent into the container at /data.
	datadir := t.TempDir()
	cfg := generator.Config{
		DBPath:     filepath.Join(datadir, "geth", "chaindata"),
		AutoFill:   plan,
		Seed:       seed,
		Verbose:    true,
		TrieMode:   generator.TrieModeMPT,
		TargetSize: e2eBudget,
		Genesis:    g,
	}
	// Spec-driven pre-alloc via examples/full-matrix-spec-feature.yaml exercises
	// every schema variant (including the spamoor sender). LoadCISpec
	// uses sizecal.NewFixed so all 4 clients get byte-identical PreAlloc,
	// preserving the cross-client genesis-root invariant. The Spec
	// document is also handed to RunSuitePhases so Phase 4 verifies every
	// erc20 template field via eth_call.
	specDoc, preAlloc := e2e.LoadCISpec(t, "../../examples/full-matrix-spec-feature.yaml", "geth")
	cfg.PreAlloc = preAlloc
	// Deploy EIP-4788/2935/7002/7251 system contracts at their canonical
	// addresses — required for the cross-client genesis-root invariant
	// (besu refuses to boot without them; geth/neth/reth tolerate but
	// would compute a different state root than besu without them).
	syscontracts.AddCanonicalSystemContracts(&cfg)
	if stategenesis.ForkAtLeast(fork, "amsterdam") {
		syscontracts.AddAmsterdamSystemContracts(&cfg)
	}

	if _, err := Populate(context.Background(), cfg, Options{}); err != nil {
		t.Fatalf("Populate: %v", err)
	}

	eoas, contracts := oracle.Reproduce(oracle.ReproduceCfg{
		Seed:     seed,
		AutoFill: plan,
	})

	// Boot upstream geth in --dev mode (PoA, self-emulated CL).
	// --dev.period=1 mines blocks every 1s so spamoor advances quickly.
	// --dev.gaslimit matches the genesis 60M ceiling. --networkid matches
	// the chainID in state-actor's genesis. --db.engine=pebble points
	// geth at our Pebble datadir. --http.api includes txpool so spamoor
	// can monitor pending txs.
	containerName := "state-actor-geth-boot-" + e2e.RandSuffix(8)
	hostPort := freeTCPPort(t)

	// Run geth as the test process's UID/GID so any files it writes to
	// the bind-mounted /data stay owned by the test user. Without this,
	// on native Linux (e.g. GHA runners), geth's default-root container
	// would write root-owned files into datadir, and t.TempDir's cleanup
	// (running as the test user) would fail with "permission denied".
	runArgs := append([]string{"run", "-d"}, e2e.DockerPlatformArgs("GETH_DOCKER_PLATFORM")...)
	runArgs = append(runArgs,
		"--name", containerName,
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"-v", datadir+":/data",
		"-p", fmt.Sprintf("127.0.0.1:%d:8545", hostPort),
		gethImageRef(),
		"--datadir", "/data",
		"--db.engine", "pebble",
		"--networkid", "1337",
		"--dev",
		"--dev.period", "1",
		"--dev.gaslimit", "60000000",
		"--http",
		"--http.addr", "0.0.0.0",
		"--http.port", "8545",
		"--http.api", "eth,net,web3,txpool",
		"--http.corsdomain", "*",
		"--http.vhosts", "*",
		"--verbosity", "3",
	)
	runOut, err := exec.Command("docker", runArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %s\n%v", runOut, err)
	}
	t.Logf("geth container started: %s", strings.TrimSpace(string(runOut)))

	t.Cleanup(func() {
		logs, _ := exec.Command("docker", "logs", containerName).CombinedOutput()
		t.Logf("geth container logs:\n%s", logs)
		exec.Command("docker", "stop", containerName).Run()     //nolint:errcheck
		exec.Command("docker", "rm", "-f", containerName).Run() //nolint:errcheck
	})

	rpcURL := fmt.Sprintf("http://127.0.0.1:%d", hostPort)
	t.Logf("geth JSON-RPC: %s", rpcURL)

	// Geth typically takes 5–10 s to come up; allow 60 s.
	if err := rpcprobe.WaitForRPC(rpcURL, 60*time.Second); err != nil {
		t.Fatalf("RPC never came up (logs captured in t.Cleanup): %v", err)
	}

	// Phases 3-7: shared via internal/e2e.RunSuitePhases.
	e2e.RunSuitePhases(t, e2e.SuitePhasesCfg{
		ClientName:      "geth",
		RPCURL:          rpcURL,
		EOAs:            eoas,
		Contracts:       contracts,
		GeneratorConfig: &cfg,
		Spec:            specDoc,
		SpecSeed:        e2e.CISpecSeed,
	})
}
