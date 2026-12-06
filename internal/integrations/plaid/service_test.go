package plaid

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestAmountToCentsUsesDecimalPrecision(t *testing.T) {
	for _, test := range []struct {
		amount string
		want   int64
	}{{"12.34", 1234}, {"-4.01", -401}, {"0", 0}} {
		amount, err := decimal.NewFromString(test.amount)
		if err != nil {
			t.Fatal(err)
		}
		got, err := amountToCents(amount)
		if err != nil || got != test.want {
			t.Fatalf("amountToCents(%v) = %d, %v; want %d", test.amount, got, err, test.want)
		}
	}
	for _, raw := range []string{"12.345", "999999999999999999999999999999.99"} {
		amount, err := decimal.NewFromString(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := amountToCents(amount); err == nil {
			t.Fatalf("expected invalid amount %v to be rejected", raw)
		}
	}
}
