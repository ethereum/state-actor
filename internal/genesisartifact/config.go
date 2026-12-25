package genesisartifact

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
)

type Config map[string]any

func fixedZero(name string) rule { return rule{name: name, kind: ruleInteger, fixed: []byte{}} }

func forkTime(name string) rule {
	return rule{name: name, kind: ruleInteger, width: 64, optional: true}
}

var configRules = []rule{
	{name: "chainId", kind: ruleInteger, width: 256, min: 1},
	fixedZero("homesteadBlock"),
	fixedZero("eip150Block"),
	fixedZero("eip155Block"),
	fixedZero("eip158Block"),
	fixedZero("byzantiumBlock"),
	fixedZero("constantinopleBlock"),
	fixedZero("petersburgBlock"),
	fixedZero("istanbulBlock"),
	fixedZero("berlinBlock"),
	fixedZero("londonBlock"),
	fixedZero("terminalTotalDifficulty"),
	fixedZero("shanghaiTime"),
	fixedZero("cancunTime"),
	fixedZero("pragueTime"),
	forkTime("osakaTime"),
	forkTime("bpo1Time"),
	forkTime("bpo2Time"),
	forkTime("amsterdamTime"),
	forkTime("bpo3Time"),
	forkTime("bpo4Time"),
	forkTime("bpo5Time"),
	{name: "depositContractAddress", kind: ruleData, width: 20},
	{name: "blobSchedule", kind: ruleNested},
}

var blobRules = []rule{
	{name: "target", kind: ruleInteger, width: 32, min: 1},
	{name: "max", kind: ruleInteger, width: 32, min: 1},
	{name: "baseFeeUpdateFraction", kind: ruleInteger, width: 64, min: 1},
}

func ConfigFromChain(c *params.ChainConfig, depositContract common.Address) (Config, error) {
	m, err := jsonObject(c)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"arrowGlacierBlock", "grayGlacierBlock", "mergeNetsplitBlock"} {
		if m[name] == json.Number("0") {
			delete(m, name)
		}
	}
	deposit := hexutil.Encode(depositContract[:])
	if v := m["depositContractAddress"]; v != deposit && v != hexutil.Encode(make([]byte, common.AddressLength)) {
		return nil, fmt.Errorf("config.depositContractAddress: %s is neither zero nor %s", show(v), deposit)
	}
	m["depositContractAddress"] = deposit
	if err := checkConfig(m); err != nil {
		return nil, err
	}
	return m, nil
}

func (c Config) Digest() common.Hash {
	canonical, _ := json.Marshal(c)
	return crypto.Keccak256Hash(canonical)
}

func checkConfig(v any) error {
	c, err := object("config", v, configRules)
	if err != nil {
		return err
	}
	var last *big.Int
	var lastName string
	schedule := []rule{{name: "cancun"}, {name: "prague"}}
	for _, r := range configRules {
		v, ok := c[r.name]
		if !ok || r.kind == ruleNested {
			continue
		}
		b, err := r.decode(v)
		if err != nil {
			return fmt.Errorf("config.%s: %w", r.name, err)
		}
		if r.kind == ruleData && v != hexutil.Encode(b) {
			return fmt.Errorf("config.%s: %s is not lowercase", r.name, show(v))
		}
		if !r.optional {
			continue
		}
		t := new(big.Int).SetBytes(b)
		if _, ok := c["osakaTime"]; !ok {
			return fmt.Errorf("config.%s: %s requires osakaTime", r.name, t)
		}
		if last != nil && t.Cmp(last) < 0 {
			return fmt.Errorf("config.%s: %s is before %s %s", r.name, t, lastName, last)
		}
		last, lastName = t, r.name
		if fork := strings.TrimSuffix(r.name, "Time"); strings.HasPrefix(fork, "bpo") {
			schedule = append(schedule, rule{name: fork})
		}
	}
	return checkSchedule(c["blobSchedule"], schedule)
}

func checkSchedule(v any, forks []rule) error {
	schedule, err := object("config.blobSchedule", v, forks)
	if err != nil {
		return err
	}
	for _, fork := range forks {
		path := "config.blobSchedule." + fork.name
		entry, err := object(path, schedule[fork.name], blobRules)
		if err != nil {
			return err
		}
		values := map[string]*big.Int{}
		for _, r := range blobRules {
			b, err := r.decode(entry[r.name])
			if err != nil {
				return fmt.Errorf("%s.%s: %w", path, r.name, err)
			}
			values[r.name] = new(big.Int).SetBytes(b)
		}
		if values["target"].Cmp(values["max"]) > 0 {
			return fmt.Errorf("%s.target: %s is above max %s", path, values["target"], values["max"])
		}
	}
	return nil
}
