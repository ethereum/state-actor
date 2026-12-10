package templates

import (
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// TestSequentialPkeyCodeMatchesEELS pins the addresses against the
// execution-specs EIP-8151 ecrecover benchmarks, which sign with
// EOA(key=code_signer_base_key(code) + i), where code_signer_base_key is
// keccak256("gas-repricings-code-signer" ++ keccak256(code)). The code
// starting with 0xEF is planted although no transaction could deploy it.
func TestSequentialPkeyCodeMatchesEELS(t *testing.T) {
	cases := []struct {
		name      string
		startPkey string
		code      string
		addresses []string
	}{
		{
			name:      "small_code",
			startPkey: "0xbd2c3b1d354efd67ee31f44690332752b7c911606c054fe404904186b472be1a",
			code:      "0x5b",
			addresses: []string{
				"0x6146bfce2a804a65e63bebed84b68e6a54920329",
				"0x684f71d46c0da3844eeb2a1ce5eac408d218f930",
			},
		},
		{
			name:      "ecdsa_disabled_delegation",
			startPkey: "0x41df5d2f1e5782ce805dc7583f8deb6e8ffc9612d634fe971832bb19282dc836",
			code:      "0xef01015b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b",
			addresses: []string{
				"0x8a37873030556b960b8d82335e1ae3f4c97ccfa9",
				"0x6fbdc484792bcf1dc5b7f83f2229792177d2439b",
			},
		},
		{
			name:      "malformed_delegation",
			startPkey: "0x7fd2c6a60fbf87c7cbb688efa7622cc95711ee24a0f2aee93719c0f757ce006e",
			code:      "0xef01005b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b",
			addresses: []string{
				"0x8e2250ed99fdf35d4e4c25a8036a178c64937e13",
				"0x28561f52a7210f54f9c1d033fe05a7528d36a457",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ent := mkContractEntity(TemplateNameSequentialPkeyCode, map[string]any{
				"start_pkey": c.startPkey,
				"count":      len(c.addresses),
				"code":       c.code,
			})
			out, err := (&sequentialPkeyCodeTemplate{}).Expand(Context{}, ent)
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			if len(out) != len(c.addresses) {
				t.Fatalf("count: got %d want %d", len(out), len(c.addresses))
			}
			wantCode := common.FromHex(c.code)
			for i, addr := range c.addresses {
				if out[i].Address != common.HexToAddress(addr) {
					t.Errorf("i=%d address: got %s want EELS %s", i, out[i].Address.Hex(), addr)
				}
				gotCode := out[i].CodeBytes()
				if !strings.EqualFold(common.Bytes2Hex(gotCode), common.Bytes2Hex(wantCode)) {
					t.Errorf("i=%d code: got 0x%x want %s", i, gotCode, c.code)
				}
				if common.BytesToHash(out[i].Account.CodeHash) != crypto.Keccak256Hash(wantCode) {
					t.Errorf("i=%d code hash does not match the code", i)
				}
				if out[i].Account.Nonce != 1 {
					t.Errorf("i=%d nonce: got %d want 1", i, out[i].Account.Nonce)
				}
				if !out[i].Account.Balance.IsZero() {
					t.Errorf("i=%d balance: got %s want 0", i, out[i].Account.Balance)
				}
			}
		})
	}
}

// TestSequentialPkeyCodePattern checks that a code_pattern plants the
// pattern's runtime at the EELS addresses, here the 64 KiB max_same code
// of the execution-specs MAX_SIZE_CODE signers.
func TestSequentialPkeyCodePattern(t *testing.T) {
	ent := mkContractEntity(TemplateNameSequentialPkeyCode, map[string]any{
		"start_pkey":   "0xf3b23a4432ac7b04d0691ac1c665e51d82df00caa460489ce940c16fa6a7a4cb",
		"count":        2,
		"code_pattern": CodePatternMaxSame,
		"code_size":    65536,
	})
	out, err := (&sequentialPkeyCodeTemplate{}).Expand(Context{}, ent)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	addresses := []string{
		"0xe2803ef2573751a5d70cc2b905522df1a243e234",
		"0xb12ec90adaa38dbf079a3314abe30454ecc9251e",
	}
	want := BuildMaxSameRuntime(65536)
	for i := range out {
		if out[i].Address != common.HexToAddress(addresses[i]) {
			t.Errorf("i=%d address: got %s want EELS %s", i, out[i].Address.Hex(), addresses[i])
		}
		got := out[i].CodeBytes()
		if string(got) != string(want) {
			t.Errorf("i=%d: code is not the 64 KiB max_same runtime (len %d)", i, len(got))
		}
		if common.BytesToHash(out[i].Account.CodeHash) != crypto.Keccak256Hash(want) {
			t.Errorf("i=%d code hash does not match the code", i)
		}
	}
}

func TestSequentialPkeyCodeValidation(t *testing.T) {
	const pkey = "0xbd2c3b1d354efd67ee31f44690332752b7c911606c054fe404904186b472be1a"
	cases := []struct {
		name    string
		params  map[string]any
		wantErr string
	}{
		{"missing code", map[string]any{"start_pkey": pkey, "count": 1}, "missing code"},
		{"code and pattern", map[string]any{
			"start_pkey": pkey, "count": 1, "code": "0x5b", "code_pattern": CodePatternMaxSame,
		}, "exactly one"},
		{"empty code", map[string]any{"start_pkey": pkey, "count": 1, "code": "0x"}, "non-empty"},
		{"code_size without pattern", map[string]any{
			"start_pkey": pkey, "count": 1, "code": "0x5b", "code_size": 32,
		}, "only valid together"},
		{"zero count", map[string]any{"start_pkey": pkey, "count": 0, "code": "0x5b"}, "count must be >= 1"},
		{"zero pkey", map[string]any{
			"start_pkey": "0x0000000000000000000000000000000000000000000000000000000000000000",
			"count":      1, "code": "0x5b",
		}, "non-zero"},
		{"unknown key", map[string]any{"start_pkey": pkey, "count": 1, "code": "0x5b", "nonce": 1}, "nonce"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := (&sequentialPkeyCodeTemplate{}).ValidateParameters(c.params)
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("err = %v, want containing %q", err, c.wantErr)
			}
		})
	}
}
