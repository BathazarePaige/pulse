package analytics

import "testing"

// The rules the numbers obey, one case each.
func TestMonthly(t *testing.T) {
	tests := []struct {
		name          string
		status, every string
		amount, want  int64
	}{
		{"a monthly price counts in full", "active", "month", 2900, 2900},
		{"a yearly price counts a twelfth", "active", "year", 9000, 750},
		{"a twelfth is rounded to the cent", "active", "year", 29000, 2417},
		{"a trial counts nothing", "trialing", "month", 2900, 0},
		{"past due still counts", "past_due", "month", 2900, 2900},
		{"canceled counts nothing", "canceled", "month", 2900, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Monthly(tt.status, tt.every, tt.amount); got != tt.want {
				t.Errorf("Monthly(%s, %s, %d) = %d, want %d", tt.status, tt.every, tt.amount, got, tt.want)
			}
		})
	}
}
