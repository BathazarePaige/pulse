package analytics

// Monthly is what a subscription adds to Pulse's monthly recurring revenue,
// in minor units: what the customer has committed to pay each month. Usage
// overage isn't in it, because nobody committed to it.
func Monthly(status, every string, amount int64) int64 {
	switch status {
	case "active", "past_due":
		// Paid for, or owed and being chased: it counts until it's canceled.
	default:
		return 0 // a trial hasn't paid yet, and a canceled one has stopped
	}
	if every == "year" {
		return (amount + 6) / 12 // a twelfth, to the nearest cent
	}
	return amount
}
