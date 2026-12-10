package templates

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// TestSequentialRecoveredAccountsMatchesEELS pins the addresses against the
// execution-specs keyless ecrecover signers: signer i is what
// (msg_hash, v, r, 1 + i) recovers to.
func TestSequentialRecoveredAccountsMatchesEELS(t *testing.T) {
	cases := []struct {
		name      string
		params    map[string]any
		addresses []string
		withCode  bool
	}{
		{
			name: "eoa",
			params: map[string]any{
				"msg_hash": "0xacd9ebb616bdc91f339e8b31bb2330bd46172fb7a449418e42cced1ff1dcff82",
				"v":        27,
				"r":        "0x6fac49a79f4e19a90624d778da7abdcf5833b3f6363a941fd8edf7622cb70432",
			},
			addresses: []string{
				"0x9aef1230b769e2550d59f8eb88ac4bcb8201e761",
				"0x651998ac2ec77fd86bf1cbc36867c1b024291d8b",
			},
		},
		{
			name: "ecdsa_disabled_delegation",
			params: map[string]any{
				"msg_hash": "0x1771a2e475ced232cf2b19ec853f8ec7eb1107f0358be364be03dd252c4d73e1",
				"v":        28,
				"r":        "0x14b569641f679a98fd1fcff95ae86c51e5400a98152368dae8ea5ece5866958a",
				"code":     "0xef01015b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b",
			},
			addresses: []string{
				"0x821dacedd405aa9178c7c9c6e43cebfbb01381f9",
				"0x9cc1de4274af70b8ec5a2a386f63dcf797ac2736",
			},
			withCode: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.params["start_s"] = 1
			c.params["count"] = len(c.addresses)
			ent := mkContractEntity(TemplateNameSequentialRecoveredAccounts, c.params)
			out, err := (&sequentialRecoveredAccountsTemplate{}).Expand(Context{}, ent)
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			for i, addr := range c.addresses {
				if out[i].Address != common.HexToAddress(addr) {
					t.Errorf("i=%d address: got %s want EELS %s", i, out[i].Address.Hex(), addr)
				}
				if c.withCode {
					if out[i].Account.Nonce != 1 || len(out[i].CodeBytes()) == 0 {
						t.Errorf("i=%d: want nonce 1 and code", i)
					}
				} else if common.BytesToHash(out[i].Account.CodeHash) != types.EmptyCodeHash ||
					out[i].Account.Balance.IsZero() {
					t.Errorf("i=%d: want a funded account without code", i)
				}
			}
		})
	}
}

func TestSequentialRecoveredAccountsValidation(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"msg_hash": "0xacd9ebb616bdc91f339e8b31bb2330bd46172fb7a449418e42cced1ff1dcff82",
			"v":        27,
			"r":        "0x6fac49a79f4e19a90624d778da7abdcf5833b3f6363a941fd8edf7622cb70432",
			"start_s":  1,
			"count":    1,
		}
	}
	cases := map[string]func(map[string]any){
		"bad v":            func(p map[string]any) { p["v"] = 29 },
		"zero start_s":     func(p map[string]any) { p["start_s"] = 0 },
		"eoa zero balance": func(p map[string]any) { p["balance"] = "0" },
		"code and pattern": func(p map[string]any) { p["code"] = "0x5b"; p["code_pattern"] = CodePatternMaxSame },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := base()
			mutate(p)
			if err := (&sequentialRecoveredAccountsTemplate{}).ValidateParameters(p); err == nil {
				t.Error("want an error")
			}
		})
	}
	if err := (&sequentialRecoveredAccountsTemplate{}).ValidateParameters(base()); err != nil {
		t.Errorf("valid params rejected: %v", err)
	}
}
