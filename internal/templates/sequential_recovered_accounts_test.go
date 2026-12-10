package templates

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

// TestSequentialRecoveredAccountsMatchesEELS pins the addresses against the
// execution-specs keyless ecrecover signers: signer i is what
// (msg_hash, v, r, 1 + i) recovers to.
func TestSequentialRecoveredAccountsMatchesEELS(t *testing.T) {
	cases := []struct {
		name      string
		params    map[string]any
		addresses []string
		wantCode  []byte // nil for funded accounts without code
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
			wantCode: common.FromHex("0xef01015b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b"),
		},
		{
			// The code does not change the recovered address, so the eoa
			// signature recovers the same signers here.
			name: "max_same_pattern",
			params: map[string]any{
				"msg_hash":     "0xacd9ebb616bdc91f339e8b31bb2330bd46172fb7a449418e42cced1ff1dcff82",
				"v":            27,
				"r":            "0x6fac49a79f4e19a90624d778da7abdcf5833b3f6363a941fd8edf7622cb70432",
				"code_pattern": CodePatternMaxSame,
				"code_size":    0x100,
			},
			addresses: []string{
				"0x9aef1230b769e2550d59f8eb88ac4bcb8201e761",
				"0x651998ac2ec77fd86bf1cbc36867c1b024291d8b",
			},
			wantCode: BuildMaxSameRuntime(0x100),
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
				if c.wantCode != nil {
					acct := out[i].Account
					if !bytes.Equal(out[i].CodeBytes(), c.wantCode) ||
						common.BytesToHash(acct.CodeHash) != crypto.Keccak256Hash(c.wantCode) {
						t.Errorf("i=%d: code or code hash differs from the wanted code", i)
					}
					if acct.Nonce != 1 || !acct.Balance.IsZero() {
						t.Errorf("i=%d: got nonce %d balance %s, want nonce 1 balance 0", i, acct.Nonce, acct.Balance)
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
	cases := []struct {
		name    string
		mutate  func(map[string]any)
		wantErr string
	}{
		{"bad v", func(p map[string]any) { p["v"] = 29 }, "v must be 27 or 28"},
		{"zero start_s", func(p map[string]any) { p["start_s"] = 0 }, "start_s must be a positive"},
		{"eoa zero balance", func(p map[string]any) { p["balance"] = "0" }, "needs a balance > 0"},
		{"code and pattern", func(p map[string]any) { p["code"] = "0x5b"; p["code_pattern"] = CodePatternMaxSame }, "at most one"},
		// A malformed value reports why it does not parse, not only the length rule.
		{"non-hex msg_hash", func(p map[string]any) { p["msg_hash"] = "0xzz" }, "msg_hash decode"},
		{"short r", func(p map[string]any) { p["r"] = "0x01" }, "r must be 32 bytes (got 1)"},
		{"unquoted code", func(p map[string]any) { p["code"] = 5 }, "code must be a quoted hex string"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := base()
			c.mutate(p)
			err := (&sequentialRecoveredAccountsTemplate{}).ValidateParameters(p)
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("err = %v, want containing %q", err, c.wantErr)
			}
		})
	}
	if err := (&sequentialRecoveredAccountsTemplate{}).ValidateParameters(base()); err != nil {
		t.Errorf("valid params rejected: %v", err)
	}
}
