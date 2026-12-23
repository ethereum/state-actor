package genesisartifact

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ethereum/go-ethereum/common"
)

const (
	ManifestName   = "manifest.json"
	manifestFormat = "eth-genesis-state"
)

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

var manifestRules = []rule{
	{name: "format"},
	{name: "version"},
	{name: "trie"},
	{name: "config"},
	{name: "configDigest"},
	{name: "header"},
	{name: "code"},
	{name: "parts"},
	{name: "generator", optional: true},
}

var fileRules = []rule{
	{name: "bytes", kind: ruleInteger, width: 63, min: 32},
	{name: "digest", kind: ruleData, width: 32},
}

type Violation struct {
	Check  int
	File   string
	Offset int64
	Reason string
}

func (v *Violation) Error() string {
	at := ""
	if v.Offset >= 0 {
		at = fmt.Sprintf(" at byte %d", v.Offset)
	}
	return fmt.Sprintf("check %d: %s%s: %s", v.Check, v.File, at, v.Reason)
}

func badManifest(offset int64, reason string) *Violation {
	return &Violation{Check: 1, File: ManifestName, Offset: offset, Reason: reason}
}

type Manifest struct {
	Config    Config
	Header    Header
	Code      FileSum
	Parts     [16]FileSum
	Generator map[string]any
}

func (m Manifest) Encode() ([]byte, error) {
	raw, err := json.Marshal(struct {
		Format       string         `json:"format"`
		Version      int            `json:"version"`
		Trie         string         `json:"trie"`
		Config       Config         `json:"config"`
		ConfigDigest common.Hash    `json:"configDigest"`
		Header       Header         `json:"header"`
		Code         FileSum        `json:"code"`
		Parts        [16]FileSum    `json:"parts"`
		Generator    map[string]any `json:"generator,omitzero"`
	}{manifestFormat, 1, "mpt", m.Config, m.Config.Digest(), m.Header, m.Code, m.Parts, m.Generator})
	if err != nil {
		return nil, err
	}
	if !validText(reflect.ValueOf(m.Generator)) {
		return nil, errors.New("generator: a string or member name is not valid UTF-8")
	}
	if _, err := ParseManifest(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func validText(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return utf8.ValidString(v.String())
	case reflect.Interface, reflect.Pointer:
		return validText(v.Elem())
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if !validText(v.Index(i)) {
				return false
			}
		}
	case reflect.Map:
		for i := v.MapRange(); i.Next(); {
			if !validText(i.Key()) || !validText(i.Value()) {
				return false
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if !validText(v.Field(i)) {
				return false
			}
		}
	}
	return true
}

func ParseManifest(raw []byte) (*Manifest, error) {
	v, err := parseJSON(raw)
	if err != nil {
		return nil, err
	}
	m, err := decodeManifest(v)
	if err != nil {
		return nil, badManifest(-1, err.Error())
	}
	return m, nil
}

func decodeManifest(v any) (*Manifest, error) {
	obj, err := object("manifest", v, manifestRules)
	if err != nil {
		return nil, err
	}
	for _, c := range []struct {
		name string
		want any
	}{
		{"format", manifestFormat},
		{"version", json.Number("1")},
		{"trie", "mpt"},
	} {
		if obj[c.name] != c.want {
			return nil, fmt.Errorf("%s: %s is not %s", c.name, show(obj[c.name]), show(c.want))
		}
	}
	if err := checkConfig(obj["config"]); err != nil {
		return nil, err
	}
	m := &Manifest{Config: obj["config"].(map[string]any)}
	claimed, err := hashRule.decode(obj["configDigest"])
	if err != nil {
		return nil, fmt.Errorf("configDigest: %w", err)
	}
	if digest := m.Config.Digest(); common.BytesToHash(claimed) != digest {
		return nil, fmt.Errorf("configDigest: %#x is not the digest %s of config", claimed, digest)
	}

	if m.Header, err = parseHeader(obj["header"]); err != nil {
		return nil, err
	}
	activation, ok := integer(m.Config["amsterdamTime"])
	active := ok && activation.Cmp(new(big.Int).SetBytes(m.Header.fields["timestamp"])) <= 0
	if _, present := m.Header.fields["blockAccessListHash"]; present != active {
		return nil, fmt.Errorf("header: blockAccessListHash and slotNumber present is %t, Amsterdam active at block 0 is %t", present, active)
	}

	if m.Code, err = decodeSum("code", obj["code"]); err != nil {
		return nil, err
	}
	parts, ok := obj["parts"].([]any)
	if !ok || len(parts) != len(m.Parts) {
		return nil, fmt.Errorf("parts: not an array of %d objects", len(m.Parts))
	}
	for i, part := range parts {
		if m.Parts[i], err = decodeSum("parts["+strconv.Itoa(i)+"]", part); err != nil {
			return nil, err
		}
	}
	if g, present := obj["generator"]; present {
		if m.Generator, ok = g.(map[string]any); !ok {
			return nil, fmt.Errorf("generator: %s is not an object", show(g))
		}
	}
	return m, nil
}

func decodeSum(path string, v any) (FileSum, error) {
	obj, err := object(path, v, fileRules)
	if err != nil {
		return FileSum{}, err
	}
	values := make([][]byte, len(fileRules))
	for i, r := range fileRules {
		if values[i], err = r.decode(obj[r.name]); err != nil {
			return FileSum{}, fmt.Errorf("%s.%s: %w", path, r.name, err)
		}
	}
	return FileSum{Bytes: new(big.Int).SetBytes(values[0]).Uint64(), Digest: common.BytesToHash(values[1])}, nil
}

func parseJSON(raw []byte) (any, error) {
	if bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		return nil, badManifest(0, "byte order mark")
	}
	var whole json.RawMessage
	if err := json.Unmarshal(raw, &whole); err != nil {
		if strings.HasSuffix(err.Error(), "exceeded max depth") {
			return nil, fmt.Errorf("%s: %w", ManifestName, err)
		}
		offset := int64(-1)
		if syntax := new(json.SyntaxError); errors.As(err, &syntax) {
			offset = syntax.Offset - 1
		}
		return nil, badManifest(offset, "not one JSON value: "+err.Error())
	}
	if err := checkText(raw); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return walk(dec, raw, true, false)
}

func checkText(raw []byte) error {
	for i := 0; i < len(raw); {
		r, n := utf8.DecodeRune(raw[i:])
		if r == utf8.RuneError && n == 1 {
			return badManifest(int64(i), "invalid UTF-8")
		}
		if r == '\\' {
			r, n = unescape(raw[i:])
		}
		switch {
		case utf16.IsSurrogate(r):
			return badManifest(int64(i), "lone surrogate")
		case r >= 0xfdd0 && r <= 0xfdef, r&0xfffe == 0xfffe:
			return badManifest(int64(i), fmt.Sprintf("noncharacter %U", r))
		}
		i += n
	}
	return nil
}

func unescape(s []byte) (rune, int) {
	if s[1] != 'u' {
		return 0, 2
	}
	high := codeUnit(s[2:])
	if utf16.IsSurrogate(high) && bytes.HasPrefix(s[6:], []byte(`\u`)) {
		if r := utf16.DecodeRune(high, codeUnit(s[8:])); r != utf8.RuneError {
			return r, 12
		}
	}
	return high, 6
}

func codeUnit(digits []byte) rune {
	v, _ := strconv.ParseUint(string(digits[:4]), 16, 16)
	return rune(v)
}

func walk(dec *json.Decoder, raw []byte, top, free bool) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, badManifest(dec.InputOffset(), err.Error())
	}
	switch token := token.(type) {
	case json.Number:
		if !free && !decimal.MatchString(string(token)) {
			return nil, badManifest(dec.InputOffset()-int64(len(token)), "number "+string(token)+" is not a non-negative integer in plain decimal")
		}
	case json.Delim:
		if token == '[' {
			list := []any{}
			for dec.More() {
				v, err := walk(dec, raw, false, free)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err = dec.Token()
			return list, err
		}
		obj := map[string]any{}
		for dec.More() {
			before := dec.InputOffset()
			key, err := dec.Token()
			if err != nil {
				return nil, badManifest(dec.InputOffset(), err.Error())
			}
			name := key.(string)
			if _, ok := obj[name]; ok {
				quote := before + int64(bytes.IndexByte(raw[before:], '"'))
				return nil, badManifest(quote, "repeated member "+strconv.Quote(name))
			}
			if obj[name], err = walk(dec, raw, false, free || top && name == "generator"); err != nil {
				return nil, err
			}
		}
		_, err = dec.Token()
		return obj, err
	}
	return token, nil
}
