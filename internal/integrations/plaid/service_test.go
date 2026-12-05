package plaid

import (
	"math"
	"testing"
)

func TestAmountToCentsUsesDecimalPrecision(t *testing.T) {
	for _, test := range []struct {
		amount float64
		want   int64
	}{{12.34, 1234}, {-4.01, -401}, {0, 0}} {
		got, err := amountToCents(test.amount)
		if err != nil || got != test.want {
			t.Fatalf("amountToCents(%v) = %d, %v; want %d", test.amount, got, err, test.want)
		}
	}
	for _, amount := range []float64{12.345, math.NaN(), math.Inf(1)} {
		if _, err := amountToCents(amount); err == nil {
			t.Fatalf("expected invalid amount %v to be rejected", amount)
		}
	}
}
