package tax

import "testing"

func TestCalculateUsesConfiguredComponentsAndRounding(t *testing.T) {
	components, total, err := Calculate(101, []Component{{Code: "configured_a", Label: "Configured component A", RateBasisPoints: 5000}, {Code: "configured_b", Label: "Configured component B", RateBasisPoints: 5000}}, "half_up")
	if err != nil || total != 102 || len(components) != 2 || components[0].Amount != 51 || components[1].Amount != 51 {
		t.Fatalf("unexpected configurable tax calculation: %#v total=%d err=%v", components, total, err)
	}
	_, down, err := Calculate(101, []Component{{Code: "unit", Label: "Unit", RateBasisPoints: 5000}}, "down")
	if err != nil || down != 50 {
		t.Fatalf("down rounding: got %d, err=%v", down, err)
	}
}

func TestCalculateRejectsInvalidRulesAndOverflow(t *testing.T) {
	if _, _, err := Calculate(-1, []Component{{Code: "x", Label: "X", RateBasisPoints: 1}}, "half_up"); err == nil {
		t.Fatal("expected negative taxable amount to be rejected")
	}
	if _, _, err := Calculate(1, []Component{{Code: "x", Label: "X", RateBasisPoints: 1}}, "unknown"); err == nil {
		t.Fatal("expected unknown rounding mode to be rejected")
	}
	if _, _, err := Calculate(int64(^uint64(0)>>1), []Component{{Code: "x", Label: "X", RateBasisPoints: 100000}}, "half_up"); err == nil {
		t.Fatal("expected overflowing tax component to be rejected")
	}
}
