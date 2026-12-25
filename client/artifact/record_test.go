package artifact

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
)

func TestSortSlotsRefusesRepeatedKey(t *testing.T) {
	key := common.Hash{1}
	for name, values := range map[string][2]common.Hash{
		"two values":      {{31: 1}, {31: 2}},
		"zero then value": {{}, {31: 1}},
		"value then zero": {{31: 1}, {}},
		"two zeros":       {{}, {}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := sortSlots([]slot{{key: key, value: values[0]}, {key: common.Hash{2}}, {key: key, value: values[1]}})
			require.ErrorContains(t, err, "storage key "+key.Hex()+" repeats")
			require.Nil(t, got)
		})
	}
}
