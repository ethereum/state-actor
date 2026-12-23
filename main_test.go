package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/ethereum/state-actor/client/artifact"
	"github.com/ethereum/state-actor/client/geth"
	"github.com/ethereum/state-actor/generator"
	"github.com/ethereum/state-actor/genesis"
	"github.com/ethereum/state-actor/internal/e2e_testing"
	"github.com/ethereum/state-actor/internal/genesisartifact"
	"github.com/ethereum/state-actor/internal/genesisheader"
	"github.com/ethereum/state-actor/internal/syscontracts"
)

// TestMainBenchmarkPrintsStats verifies the --benchmark flag's stdout
// path end-to-end:
//   - the flag is wired (main.go's `if *benchmark { ... }` branch runs)
//   - every writer populates non-zero AccountBytes / StorageBytes /
//     CodeBytes (otherwise the printed stats are silently zero — the
//     class of bug issue #70 was filed for)
//
// Runs against --client=geth (the default; no Docker dependency, in-
// process Populate). 10 EOAs + 3 contracts with at least 1 slot each is
// enough to make all three byte counts strictly positive.
//
// The test invokes `go build` to compile state-actor once into a temp
// binary, then runs that binary with `--benchmark`. Geth is the default
// client and the only one that builds without `cgo_neth`/`cgo_reth` tags
// (Docker-only writers), so the geth path is what's exercised here. The
// nethermind/reth equivalents are pinned at writer-unit level in
// client/{nethermind,reth}/run_cgo_stats_test.go and
// client/reth/{data,contracts}_writer_cgo_test.go.
func TestMainBenchmarkPrintsStats(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping benchmark e2e in short mode")
	}

	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "state-actor")
	build := exec.Command("go", "build", "-o", binPath, ".")
	build.Dir = "."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build state-actor: %v\n%s", err, out)
	}

	dbDir := filepath.Join(binDir, "chaindata")
	run := exec.Command(binPath,
		"--db", dbDir,
		"--target-size", "2MB",
		"--seed", "42",
		"--benchmark",
	)
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("state-actor --benchmark exited: %v\n%s", err, out)
	}
	stdout := string(out)

	// Section header must appear (proves the `if *benchmark { ... }` branch fired).
	if !strings.Contains(stdout, "=== Detailed Stats ===") {
		t.Fatalf("--benchmark output missing '=== Detailed Stats ===' section header.\nFull stdout:\n%s", stdout)
	}

	// Per-category byte counts must be strictly positive — a writer that
	// doesn't populate stats.{Account,Storage,Code}Bytes would print 0.
	for _, category := range []string{"Account Bytes", "Storage Bytes", "Code Bytes"} {
		if got := parseByteRow(t, stdout, category); got == 0 {
			t.Errorf("--benchmark reports %q == 0 (writer didn't populate the corresponding Stats field). Full stdout:\n%s", category, stdout)
		}
	}
}

// parseByteRow extracts the numeric byte count from a "Category: N.NN MB"
// row in state-actor's stdout. Returns 0 if the row is absent OR the value
// is "0 B". formatBytes (main.go) emits one of the SI scales so this matches
// "N B", "N KB", "N MB", "N GB", "N TB" — any non-empty number scales to
// non-zero, and "0 B" returns 0.
func parseByteRow(t *testing.T, stdout, category string) uint64 {
	t.Helper()
	// e.g. "Account Bytes:     1.23 KB" or "Account Bytes:     0 B"
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(category) + `:\s+([0-9.]+)\s+([KMGT]?B)$`)
	m := re.FindStringSubmatch(stdout)
	if m == nil {
		t.Errorf("could not find %q row in stdout", category)
		return 0
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		t.Errorf("parse %q value %q: %v", category, m[1], err)
		return 0
	}
	// Any non-zero numeric is fine — we just need to detect zero.
	mult := uint64(1)
	switch m[2] {
	case "B":
		mult = 1
	case "KB":
		mult = 1024
	case "MB":
		mult = 1024 * 1024
	case "GB":
		mult = 1024 * 1024 * 1024
	case "TB":
		mult = 1024 * 1024 * 1024 * 1024
	}
	return uint64(val * float64(mult))
}

// TestMainSpecFlagSmoke verifies the --spec end-to-end happy path: a YAML
// spec file loads, parses, validates, expands, and the writer produces a
// non-empty datadir without erroring. Runs against --client=geth (the
// only no-Docker writer) so it lives in the default CI job.
//
// This is the per-feature companion to TestMainBenchmarkPrintsStats — it
// pins the wiring from CLI flag → spec parser → templates registry →
// specbuild translator → Config.PreAlloc → writer. A regression in any
// of those layers fails this test.
func TestMainSpecFlagSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping --spec smoke test in short mode")
	}

	// Build state-actor.
	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "state-actor")
	build := exec.Command("go", "build", "-o", binPath, ".")
	build.Dir = "."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	// Write a minimal spec file inline — exercises raw contract + 7702
	// EOA + plain EOA, all three address resolution modes.
	specPath := filepath.Join(binDir, "spec.yaml")
	const specYAML = `entities:
  - kind: contract
    name: my-contract
    code: "0x6080"
  - kind: eoa
    address: 0x1111111111111111111111111111111111111111
    balance: "1000000000000000000"
  - kind: eoa
    name: delegator
    code: "0xef0100aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
`
	if err := os.WriteFile(specPath, []byte(specYAML), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	dbDir := filepath.Join(binDir, "chaindata")
	cmd := exec.Command(binPath,
		"--db", dbDir,
		"--spec", specPath,
		"--seed", "42",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("state-actor --spec exited: %v\n%s", err, out)
	}

	// Validate the writer actually produced files. We don't pin a specific
	// subdir layout (geth's path discipline can evolve); just that the db
	// directory exists and is non-empty after the run.
	entries, err := os.ReadDir(dbDir)
	if err != nil {
		t.Fatalf("read db dir: %v\n--- state-actor stdout ---\n%s", err, out)
	}
	if len(entries) == 0 {
		t.Errorf("db dir empty after --spec run; spec entities were not persisted\n--- state-actor stdout ---\n%s", out)
	}
}

// TestMainInjectAccountsFlagRemoved confirms the --inject-accounts flag
// is not accepted. Users who pass it should hit Go's "flag provided but
// not defined" error rather than the flag being silently ignored.
// Pinpoints the absence at CLI level so a future PR can't accidentally
// add it back.
func TestMainInjectAccountsFlagRemoved(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping --inject-accounts removal test in short mode")
	}
	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "state-actor")
	build := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	cmd := exec.Command(binPath, "--inject-accounts=0x1111111111111111111111111111111111111111", "--db=/tmp/never")
	out, _ := cmd.CombinedOutput()
	// Exit code must be non-zero AND stderr must mention the unknown flag.
	if cmd.ProcessState.ExitCode() == 0 {
		t.Errorf("expected non-zero exit when passing removed --inject-accounts flag")
	}
	if !strings.Contains(string(out), "inject-accounts") {
		t.Errorf("expected error to mention 'inject-accounts'; got:\n%s", out)
	}
}

// TestMainRemovedSyntheticFillFlags pins the absence of every flag that
// the autofill rewrite (#82 follow-up) removed. Users who still pass any
// of the 6 must hit Go's "flag provided but not defined" error.
func TestMainRemovedSyntheticFillFlags(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping removed-flag regression in short mode")
	}
	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "state-actor")
	build := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	cases := []struct {
		flag string
		val  string
	}{
		{"accounts", "10"},
		{"contracts", "5"},
		{"max-slots", "100"},
		{"min-slots", "1"},
		{"distribution", "power-law"},
		{"code-size", "256"},
	}
	for _, tc := range cases {
		t.Run(tc.flag, func(t *testing.T) {
			cmd := exec.Command(binPath, "--"+tc.flag+"="+tc.val, "--db=/tmp/never")
			out, _ := cmd.CombinedOutput()
			if cmd.ProcessState.ExitCode() == 0 {
				t.Errorf("expected non-zero exit when passing removed --%s flag", tc.flag)
			}
			if !strings.Contains(string(out), tc.flag) {
				t.Errorf("expected error to mention %q; got:\n%s", tc.flag, out)
			}
		})
	}
}

// TestMainRequiresTargetSizeOrSpec confirms that running state-actor with
// neither --spec nor --target-size errors out cleanly.
func TestMainRequiresTargetSizeOrSpec(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping no-spec-no-target regression in short mode")
	}
	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "state-actor")
	build := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	cmd := exec.Command(binPath, "--db="+filepath.Join(binDir, "db"))
	out, _ := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() == 0 {
		t.Errorf("expected non-zero exit when --spec and --target-size are both absent")
	}
	if !strings.Contains(string(out), "target-size") {
		t.Errorf("expected error to mention 'target-size'; got:\n%s", out)
	}
}

// TestMainBaseFeeZero pins that --base-fee=0 is honored rather than read as
// "unset": geth's genesis file and the run manifest both carry 0, so a
// reproduction rebuilds the same genesis. Client boots with a zero base fee
// are covered by each client's TestE2ESuiteAmsterdam.
func TestMainBaseFeeZero(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping --base-fee smoke test in short mode")
	}

	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "state-actor")
	build := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	datadir := filepath.Join(binDir, "datadir")
	cmd := exec.Command(binPath,
		"--db", filepath.Join(datadir, "geth", "chaindata"),
		"--target-size", "1MB",
		"--seed", "42",
		"--base-fee", "0",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("state-actor --base-fee=0 exited: %v\n%s", err, out)
	}

	var gen struct {
		BaseFee *string `json:"baseFeePerGas"`
	}
	readJSON(t, filepath.Join(datadir, "geth-genesis.json"), &gen)
	if gen.BaseFee == nil || *gen.BaseFee != "0x0" {
		t.Errorf("geth-genesis.json baseFeePerGas = %v; want \"0x0\"", gen.BaseFee)
	}

	var man struct {
		SchemaVersion int `json:"schema_version"`
		Flags         struct {
			BaseFee *uint64 `json:"base_fee"`
		} `json:"flags"`
	}
	readJSON(t, filepath.Join(datadir, "state-actor-manifest.json"), &man)
	if man.Flags.BaseFee == nil || *man.Flags.BaseFee != 0 {
		t.Errorf("manifest flags.base_fee = %v; want 0", man.Flags.BaseFee)
	}
	if man.SchemaVersion != 2 {
		t.Errorf("manifest schema_version = %d; want 2 for a non-default base fee", man.SchemaVersion)
	}

	// reproduce must restore the base fee. Its own check compares only the
	// state root, which the base fee doesn't change, so read the genesis file.
	redir := filepath.Join(binDir, "reproduced")
	rep := exec.Command(binPath, "reproduce",
		"--manifest", filepath.Join(datadir, "state-actor-manifest.json"),
		"--db", filepath.Join(redir, "geth", "chaindata"),
	)
	if out, err := rep.CombinedOutput(); err != nil {
		t.Fatalf("state-actor reproduce exited: %v\n%s", err, out)
	}
	gen.BaseFee = nil
	readJSON(t, filepath.Join(redir, "geth-genesis.json"), &gen)
	if gen.BaseFee == nil || *gen.BaseFee != "0x0" {
		t.Errorf("reproduced geth-genesis.json baseFeePerGas = %v; want \"0x0\"", gen.BaseFee)
	}
}

func readJSON(t *testing.T, path string, out any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
}

func writeArtifact(t *testing.T) (dir string, block, digest common.Hash) {
	t.Helper()
	dir = t.TempDir()
	g, err := genesis.BuildSynthetic("osaka", nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	config, err := genesisartifact.ConfigFromChain(g.Config, common.Address{})
	if err != nil {
		t.Fatal(err)
	}
	header, err := genesisartifact.HeaderFrom(genesisheader.Build(g, 0, common.Hash{}, types.EmptyRootHash))
	if err != nil {
		t.Fatal(err)
	}
	m := genesisartifact.Manifest{Config: config, Header: header}
	save := func(name string, buf *bytes.Buffer, w interface {
		Close() (genesisartifact.FileSum, error)
	}, err error) genesisartifact.FileSum {
		if err != nil {
			t.Fatal(err)
		}
		sum, err := w.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return sum
	}
	var code bytes.Buffer
	cw, err := genesisartifact.NewCodeWriter(&code)
	m.Code = save("code.bin", &code, cw, err)
	for i := range m.Parts {
		var part bytes.Buffer
		pw, err := genesisartifact.NewPartWriter(&part, byte(i))
		m.Parts[i] = save(fmt.Sprintf("state.%x.bin", i), &part, pw, err)
	}
	raw, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, header.BlockHash(common.Hash{}), config.Digest()
}

func TestMainVerifyArtifactExitCodes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping verify-artifact e2e in short mode")
	}
	bin := buildStateActor(t)
	dir, block, digest := writeArtifact(t)
	broken, _, _ := writeArtifact(t)
	part := filepath.Join(broken, "state.3.bin")
	content, err := os.ReadFile(part)
	if err != nil {
		t.Fatal(err)
	}
	content[len(content)-1] ^= 1
	if err := os.WriteFile(part, content, 0o600); err != nil {
		t.Fatal(err)
	}
	other := common.Hash{1}.Hex()

	for _, tc := range []struct {
		name string
		args []string
		code int
		want []string
	}{
		{"valid", []string{"--dir", dir}, 0, []string{
			"Verdict:           valid",
			"State Root:        " + types.EmptyRootHash.Hex(),
			"Block Hash:        " + block.Hex(),
			"Config Digest:     " + digest.Hex(),
			"Anchor:            unanchored",
		}},
		{"anchored", []string{"--dir", dir, "--block-hash", block.Hex(), "--config-digest", digest.Hex(), "--require-anchor"}, 0,
			[]string{"Anchor:            anchored"}},
		{"refused", []string{"--dir", dir, "--block-hash", block.Hex(), "--require-anchor"}, 1,
			[]string{"Verdict:           valid", "Anchor:            unanchored", "Import:            refused"}},
		{"other block hash", []string{"--dir", dir, "--block-hash", other}, 1,
			[]string{"Verdict:           invalid", "Check:             8", "File:              manifest.json"}},
		{"other digest", []string{"--dir", dir, "--config-digest", other}, 1, []string{"Check:             8"}},
		{"broken part", []string{"--dir", broken}, 1,
			[]string{"Verdict:           invalid", "Check:             4", "File:              state.3.bin", "Offset:            28", "Reason:            crc "}},
		{"no directory", []string{"--dir", filepath.Join(dir, "none")}, 2, []string{"verify-artifact: "}},
		{"no --dir", nil, 2, []string{"Usage: state-actor verify-artifact"}},
		{"extra argument", []string{"--dir", dir, "extra"}, 2, []string{"Usage: state-actor verify-artifact"}},
		{"unknown flag", []string{"--dir", dir, "--anchor"}, 2, []string{"-anchor"}},
		{"short block hash", []string{"--dir", dir, "--block-hash", "0x00"}, 2, []string{"hex string has length 2, want 64"}},
		{"long digest", []string{"--dir", dir, "--config-digest", digest.Hex() + "00"}, 2, []string{"hex string has length 66, want 64"}},
		{"not hex", []string{"--dir", dir, "--block-hash", "0x" + strings.Repeat("z", 64)}, 2, []string{"invalid hex string"}},
		{"no 0x", []string{"--dir", dir, "--block-hash", block.Hex()[2:]}, 2, []string{"hex string without 0x prefix"}},
		{"empty digest", []string{"--dir", dir, "--config-digest="}, 2, []string{"hex string has length 0, want 64"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := exec.Command(bin, append([]string{"verify-artifact"}, tc.args...)...).CombinedOutput()
			code := 0
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if code != tc.code {
				t.Fatalf("exit code %d, want %d\n%s", code, tc.code, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(string(out), want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

func runStateActor(t *testing.T, bin string, args ...string) string {
	t.Helper()
	out, err := exec.Command(bin, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("state-actor %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func readArtifact(t *testing.T, dir string) (files map[string]string, generatorMember map[string]any) {
	t.Helper()
	files = map[string]string{}
	for _, name := range genesisartifact.DataNames() {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(raw)
	}
	var m map[string]any
	readJSON(t, filepath.Join(dir, genesisartifact.ManifestName), &m)
	generatorMember, _ = m["generator"].(map[string]any)
	delete(m, "generator")
	rest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	files[genesisartifact.ManifestName] = string(rest)
	return files, generatorMember
}

func TestMainArtifactReproduce(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping artifact e2e in short mode")
	}
	bin := buildStateActor(t)
	first := filepath.Join(t.TempDir(), "artifact")
	second := filepath.Join(t.TempDir(), "reproduced")
	args := []string{"--client", "artifact", "--db", first, "--spec", "examples/spec-minimal.yaml", "--target-size", "2MB", "--seed", "42"}

	generated := runStateActor(t, bin, args...)
	root := extractField(t, generated, "State Root:")
	if got := extractField(t, generated, "Genesis:"); got != "in manifest.json (a client needs an importer to boot from it)" {
		t.Errorf("Genesis line: %q", got)
	}
	verified := runStateActor(t, bin, "verify-artifact", "--dir", first)
	if got := extractField(t, verified, "State Root:"); got != root {
		t.Fatalf("verify-artifact state root %s, generate %s", got, root)
	}

	reproduced := runStateActor(t, bin, "reproduce", "--manifest", extractField(t, generated, "Manifest:"), "--db", second)
	if !strings.Contains(reproduced, "Reproduction: PASS") {
		t.Fatalf("reproduce did not pass:\n%s", reproduced)
	}
	again := runStateActor(t, bin, "verify-artifact", "--dir", second)
	for _, label := range []string{"State Root:", "Block Hash:", "Config Digest:", "Accounts:", "Storage Slots:", "Codes:"} {
		if a, b := extractField(t, verified, label), extractField(t, again, label); a != b {
			t.Errorf("%s %s, after reproduce %s", label, a, b)
		}
	}

	firstFiles, firstGenerator := readArtifact(t, first)
	secondFiles, _ := readArtifact(t, second)
	for name, content := range firstFiles {
		if content != secondFiles[name] {
			t.Errorf("%s differs after reproduce", name)
		}
	}

	var run struct {
		StateActor struct {
			Version string `json:"version"`
		} `json:"state_actor"`
	}
	readJSON(t, filepath.Join(first, "state-actor-manifest.json"), &run)
	var passed []any
	for _, a := range args {
		passed = append(passed, a)
	}
	if run.StateActor.Version == "" || firstGenerator["version"] != run.StateActor.Version {
		t.Errorf("generator.version %v, run manifest %q", firstGenerator["version"], run.StateActor.Version)
	}
	if !reflect.DeepEqual(firstGenerator["args"], passed) {
		t.Errorf("generator.args %v, want %v", firstGenerator["args"], passed)
	}
}

func TestMainArtifactFlags(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping artifact e2e in short mode")
	}
	bin := buildStateActor(t)
	dir := filepath.Join(t.TempDir(), "artifact")
	base := []string{"--client", "artifact", "--db", dir, "--target-size", "1MB"}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--binary-trie"}, "--binary-trie is not supported with --client=artifact (artifact format version 1"},
		{[]string{"--archive"}, "--archive is only supported on geth, reth, and erigon (no-op for erigon); got --client=artifact"},
		{[]string{"--mdbx-fill-profile", "migrated"}, "only supported with --client=reth; got --client=artifact"},
		{[]string{"--mdbx-fill", "HashedAccounts=0.6"}, "only supported with --client=reth; got --client=artifact"},
	} {
		out, err := exec.Command(bin, append(slices.Clone(base), tc.args...)...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), tc.want) {
			t.Errorf("%v: err %v, output lacks %q:\n%s", tc.args, err, tc.want, out)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("%v: the artifact directory was created", tc.args)
		}
	}

	runStateActor(t, bin, append(slices.Clone(base), "--fork", "amsterdam")...)
	runStateActor(t, bin, "verify-artifact", "--dir", dir)
	config, err := os.ReadFile(filepath.Join(dir, genesisartifact.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), `"amsterdamTime":0`) {
		t.Errorf("--fork amsterdam is not in the manifest:\n%s", config)
	}

	out, err := exec.Command(bin, base...).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "file already exists") {
		t.Errorf("a second run into the same directory: err %v\n%s", err, out)
	}
}

func TestMainArtifactStateRootEqualsGeth(t *testing.T) {
	writers := map[string]func(generator.Config) (*generator.Stats, error){
		"geth": func(cfg generator.Config) (*generator.Stats, error) {
			return geth.Populate(context.Background(), cfg, geth.Options{})
		},
		"artifact": func(cfg generator.Config) (*generator.Stats, error) {
			return artifact.Populate(context.Background(), cfg, artifact.Options{})
		},
	}
	stats := map[string]*generator.Stats{}
	for client, populate := range writers {
		g, err := genesis.BuildSynthetic("osaka", nil, 0, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		cfg := generator.Config{
			DBPath:   filepath.Join(t.TempDir(), client, "chaindata"),
			Seed:     e2e_testing.CISpecSeed,
			Genesis:  g,
			PreAlloc: e2e_testing.LoadCISpecPreAlloc(t, "examples/full-matrix-spec-feature.yaml", client),
		}
		syscontracts.AddCanonicalSystemContracts(&cfg)
		if stats[client], err = populate(cfg); err != nil {
			t.Fatalf("%s: %v", client, err)
		}
	}
	if got, want := stats["artifact"].StateRoot, stats["geth"].StateRoot; got != want {
		t.Fatalf("state root of artifact %s, of geth %s", got, want)
	}
}
