package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
)

const fixtureDir = "internal/genesisartifact/testdata/conformance"

func main() {
	out := flag.String("out", fixtureDir, "fixture directory")
	archive := flag.String("archive", "", "also write the fixture directory as a tar to this file")
	flag.Parse()
	if err := run(*out, *archive, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(out, archive string, w io.Writer) error {
	files := fixture()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		path := filepath.Join(out, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, files[name], 0o644); err != nil {
			return err
		}
	}
	if archive == "" {
		return nil
	}
	raw, err := pack(out)
	if err != nil {
		return err
	}
	if err := os.WriteFile(archive, raw, 0o644); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "keccak256(%s) = %s\n", archive, crypto.Keccak256Hash(raw))
	return err
}

func pack(dir string) ([]byte, error) {
	var names []string
	root := os.DirFS(dir)
	if err := fs.WalkDir(root, ".", func(name string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			names = append(names, name)
		}
		return err
	}); err != nil {
		return nil, err
	}
	slices.Sort(names)

	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, name := range names {
		content, err := fs.ReadFile(root, name)
		if err != nil {
			return nil, err
		}
		header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), ModTime: time.Unix(0, 0), Format: tar.FormatUSTAR}
		if err := w.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := w.Write(content); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func fixture() map[string][]byte {
	files := map[string][]byte{}
	artifacts := map[string]built{}
	for _, p := range positives() {
		b := build(p)
		artifacts[p.name] = b
		for name, content := range b.files {
			files[filepath.Join("artifacts", p.name, name)] = content
		}
		files[filepath.Join("artifacts", p.name+".json")] = document(b.expected())
	}
	files["rejections.json"] = document(rejections(artifacts))
	files["anchors.json"] = document(anchors(artifacts["spec-5.4"]))
	files["producer.json"] = document(producers())
	return files
}

func document(v any) []byte {
	return append(must(json.MarshalIndent(v, "", " ")), '\n')
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
