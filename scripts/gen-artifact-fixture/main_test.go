package main

import (
	"archive/tar"
	"bytes"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
)

func tree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	root := os.DirFS(dir)
	require.NoError(t, fs.WalkDir(root, ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		files[name], err = fs.ReadFile(root, name)
		return err
	}))
	return files
}

const changed = "The system contract code comes from go-ethereum constants, so a dependency update can change the " +
	"fixture. A changed vector changes published test data for format version 1: that needs a decision, not only a " +
	"new run of go run ./scripts/gen-artifact-fixture."

func TestFixtureIsCurrent(t *testing.T) {
	out := t.TempDir()
	require.NoError(t, run(out, "", io.Discard))
	got := tree(t, out)
	want := tree(t, filepath.Join("..", "..", fixtureDir))
	delete(want, "README.md")
	require.Equal(t, slices.Sorted(maps.Keys(want)), slices.Sorted(maps.Keys(got)), changed)
	for name, content := range want {
		require.True(t, bytes.Equal(content, got[name]), "%s differs. %s", name, changed)
	}
}

func TestArchive(t *testing.T) {
	var archives [2][]byte
	for i := range archives {
		out, archive := t.TempDir(), filepath.Join(t.TempDir(), "fixture.tar")
		require.NoError(t, os.WriteFile(filepath.Join(out, "README.md"), []byte("readme"), 0o600))
		require.NoError(t, os.Chtimes(filepath.Join(out, "README.md"), time.Time{}, time.Unix(int64(i)*1000, 0)))
		var printed bytes.Buffer
		require.NoError(t, run(out, archive, &printed))
		raw, err := os.ReadFile(archive)
		require.NoError(t, err)
		require.Equal(t, "keccak256("+archive+") = "+crypto.Keccak256Hash(raw).Hex()+"\n", printed.String())
		archives[i] = raw
	}
	require.True(t, bytes.Equal(archives[0], archives[1]), "two archives differ")

	var names []string
	r := tar.NewReader(bytes.NewReader(archives[0]))
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		require.Equal(t, int64(0o644), h.Mode, h.Name)
		require.Zero(t, h.ModTime.Unix(), h.Name)
		require.Zero(t, h.Uid+h.Gid, h.Name)
		require.Empty(t, h.Uname+h.Gname, h.Name)
		require.Equal(t, byte(tar.TypeReg), h.Typeflag, h.Name)
		names = append(names, h.Name)
	}
	require.True(t, slices.IsSorted(names))
	require.Contains(t, names, "README.md")
	require.Contains(t, names, "rejections.json")
	require.Contains(t, names, "artifacts/spec-5.4/manifest.json")
}

func TestArchiveHoldsOnlyTheFixture(t *testing.T) {
	out, archive := t.TempDir(), filepath.Join(t.TempDir(), "fixture.tar")
	require.NoError(t, os.WriteFile(filepath.Join(out, ".DS_Store"), []byte("finder"), 0o600))
	require.NoError(t, run(out, archive, io.Discard))
	raw, err := os.ReadFile(archive)
	require.NoError(t, err)
	r := tar.NewReader(bytes.NewReader(raw))
	for {
		h, err := r.Next()
		if err == io.EOF {
			return
		}
		require.NoError(t, err)
		require.NotEqual(t, ".DS_Store", h.Name, "the archive packs a file that is not in the fixture")
	}
}

func TestBuildRefusesADuplicateAddress(t *testing.T) {
	p := positives()[0]
	p.accounts = append(p.accounts, p.accounts[1])
	require.PanicsWithValue(t, "spec-5.4: 3 accounts have 2 addresses", func() { build(p) })
}
