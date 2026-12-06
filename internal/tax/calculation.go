package tax

import (
	"errors"
	"fmt"
	"math/big"
)

var ErrInvalidRule = errors.New("invalid tax rule")

type Component struct {
	Code string `json:"code"`
	Label string `json:"label"`
	RateBasisPoints int64 `json:"rate_basis_points"`
}

type AppliedComponent struct {
	Code string `json:"code"`
	Label string `json:"label"`
	RateBasisPoints int64 `json:"rate_basis_points"`
	Amount int64 `json:"amount_cents"`
}

// Calculate applies only configured integer basis-point components. It uses
// big integers for intermediates so large monetary amounts cannot overflow.
func Calculate(taxableAmount int64, components []Component, rounding string) ([]AppliedComponent, int64, error) {
	if taxableAmount < 0 || len(components) == 0 {
		return nil, 0, ErrInvalidRule
	}
	if rounding != "half_up" && rounding != "half_even" && rounding != "down" {
		return nil, 0, ErrInvalidRule
	}
	result := make([]AppliedComponent, 0, len(components))
	var total int64
	for _, item := range components {
		if item.Code == "" || item.Label == "" || item.RateBasisPoints < 0 || item.RateBasisPoints > 100000 {
			return nil, 0, ErrInvalidRule
		}
		amount, err := calculateComponent(taxableAmount, item.RateBasisPoints, rounding)
		if err != nil || total > int64(^uint64(0)>>1)-amount {
			return nil, 0, fmt.Errorf("tax amount exceeds supported integer range")
		}
		total += amount
		result = append(result, AppliedComponent{Code: item.Code, Label: item.Label, RateBasisPoints: item.RateBasisPoints, Amount: amount})
	}
	return result, total, nil
}

func calculateComponent(amount, rate int64, rounding string) (int64, error) {
	numerator := new(big.Int).Mul(big.NewInt(amount), big.NewInt(rate))
	denominator := big.NewInt(10000)
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, denominator, remainder)
	if remainder.Sign() != 0 {
		switch rounding {
		case "half_up":
			if new(big.Int).Mul(remainder, big.NewInt(2)).Cmp(denominator) >= 0 {
				quotient.Add(quotient, big.NewInt(1))
			}
		case "half_even":
			cmp := new(big.Int).Mul(remainder, big.NewInt(2)).Cmp(denominator)
			if cmp > 0 || (cmp == 0 && quotient.Bit(0) == 1) {
				quotient.Add(quotient, big.NewInt(1))
			}
		}
	}
	if !quotient.IsInt64() {
		return 0, fmt.Errorf("tax amount exceeds supported integer range")
	}
	return quotient.Int64(), nil
}
