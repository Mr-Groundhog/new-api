package coincapture

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMultiplierStacksDoubleGemOverComboTier(t *testing.T) {
	tests := []struct {
		name       string
		combo      int
		multT      float64
		multiplier float64
	}{
		{name: "no combo", combo: 0, multiplier: 1},
		{name: "five combo", combo: 5, multiplier: 1.5},
		{name: "ten combo", combo: 10, multiplier: 2},
		{name: "twenty combo", combo: 20, multiplier: 3},
		{name: "double gem alone", combo: 4, multT: 6, multiplier: 2},
		{name: "double gem doubles twenty combo", combo: 20, multT: 6, multiplier: 6},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			game := &Game{Combo: test.combo, MultT: test.multT}
			assert.Equal(t, test.multiplier, game.Multiplier())
		})
	}
}
