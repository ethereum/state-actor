package genesisartifact

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common/hexutil"
)

const (
	ruleInteger byte = iota
	ruleQuantity
	ruleData
	ruleBounded
	ruleNested
)

type rule struct {
	name     string
	kind     byte
	width    int
	min      uint64
	fixed    []byte
	optional bool
}

func (r rule) decode(v any) ([]byte, error) {
	switch r.kind {
	case ruleInteger:
		n, ok := integer(v)
		if !ok {
			return nil, fmt.Errorf("%s is not a non-negative integer", show(v))
		}
		return r.number(n)
	case ruleQuantity:
		s, _ := v.(string)
		n, err := hexutil.DecodeBig(s)
		if err != nil || !strings.HasPrefix(s, "0x") {
			return nil, fmt.Errorf("%s is not a quantity of at most 256 bits", show(v))
		}
		return r.number(n)
	}
	s, _ := v.(string)
	digits, ok := strings.CutPrefix(s, "0x")
	b, err := hex.DecodeString(digits)
	switch {
	case !ok || err != nil:
		return nil, fmt.Errorf("%s is not data", show(v))
	case r.kind == ruleData && len(b) != r.width:
		return nil, fmt.Errorf("%s is not %d bytes", show(v), r.width)
	case len(b) > r.width:
		return nil, fmt.Errorf("%s is above %d bytes", show(v), r.width)
	case r.fixed != nil && !bytes.Equal(b, r.fixed):
		return nil, fmt.Errorf("%s is not the fixed value %#x", show(v), r.fixed)
	}
	return b, nil
}

func (r rule) number(n *big.Int) ([]byte, error) {
	switch {
	case r.fixed != nil && !bytes.Equal(n.Bytes(), r.fixed):
		return nil, fmt.Errorf("%s is not the fixed value %s", n, new(big.Int).SetBytes(r.fixed))
	case r.fixed != nil:
	case n.BitLen() > r.width:
		return nil, fmt.Errorf("%s does not fit %d bits", n, r.width)
	case n.Cmp(new(big.Int).SetUint64(r.min)) < 0:
		return nil, fmt.Errorf("%s is below %d", n, r.min)
	}
	return n.Bytes(), nil
}

func integer(v any) (*big.Int, bool) {
	s, ok := v.(json.Number)
	if !ok {
		return nil, false
	}
	n, ok := new(big.Int).SetString(string(s), 10)
	return n, ok && n.Sign() >= 0
}

func show(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func object(path string, v any, rules []rule) (map[string]any, error) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: %s is not an object", path, show(v))
	}
	for _, name := range slices.Sorted(maps.Keys(obj)) {
		if !slices.ContainsFunc(rules, func(r rule) bool { return r.name == name }) {
			quoted := strconv.Quote(name)
			return nil, fmt.Errorf("%s.%s: unknown member with value %s", path, quoted[1:len(quoted)-1], show(obj[name]))
		}
	}
	for _, r := range rules {
		if _, ok := obj[r.name]; !ok && !r.optional {
			return nil, fmt.Errorf("%s.%s: missing", path, r.name)
		}
	}
	return obj, nil
}

func jsonObject(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	err = dec.Decode(&m)
	return m, err
}
