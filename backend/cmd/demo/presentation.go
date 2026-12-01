package main

import (
	"fmt"
	"strconv"
	"strings"
)

// Translate internal state names only at the presentation boundary.
func presentationLabel(value string) string {
	labels := map[string]string{"opening": "Opening Balance", "reserve": "Reserved", "release": "Released", "consume": "Consumed", "restock": "Restocked", "waste": "Waste", "scheduled": "Scheduled", "recurring": "Recurring", "group": "Group", "PickedUp": "Picked Up", "Confirmed": "Confirmed", "Preparing": "Preparing", "Ready": "Ready", "Assigned": "Rider Assigned", "Delivered": "Delivered", "Cancelled": "Cancelled", "Pending": "Pending", "Released": "Released", "Unavailable": "Unavailable", "Open": "Open", "Closing": "Closing", "Finalized": "Finalised"}
	if label, ok := labels[value]; ok {
		return label
	}
	return value
}

func portionLabel(n int) string {
	if n == 1 {
		return "1 portion"
	}
	return fmt.Sprintf("%d portions", n)
}

func orderTitle(summary string) string {
	if summary == "" {
		return "Tandoori Paneer Bowl"
	}
	return strings.NewReplacer("Tandoori paneer bowl", "Tandoori Paneer Bowl", "Hyderabadi veg dum biryani", "Hyderabadi Veg Dum Biryani", "Amritsari chole kulcha", "Amritsari Chole Kulcha", "Paneer kathi roll", "Paneer Kathi Roll", "(mild)", "(Mild)", "(medium)", "(Medium)", "(hot)", "(Teekha)").Replace(summary)
}

func formatIndianInteger(n int64) string {
	s := strconv.FormatInt(n, 10)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign = "-"
		s = s[1:]
	}
	if len(s) <= 3 {
		return sign + s
	}
	last := s[len(s)-3:]
	s = s[:len(s)-3]
	for len(s) > 2 {
		last = s[len(s)-2:] + "," + last
		s = s[:len(s)-2]
	}
	return sign + s + "," + last
}

func formatRupees(n int64) string {
	whole, cents := n/100, n%100
	sign := ""
	if n < 0 {
		sign = "-"
		whole = -whole
		cents = -cents
	}
	return sign + formatIndianInteger(whole) + fmt.Sprintf(".%02d", cents)
}
