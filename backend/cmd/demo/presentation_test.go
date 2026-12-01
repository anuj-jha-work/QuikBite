package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestPresentationLabels(t *testing.T) {
	if presentationLabel("waste") != "Waste" || presentationLabel("scheduled") != "Scheduled" || presentationLabel("PickedUp") != "Picked Up" {
		t.Fatal("unfriendly display label")
	}
	if portionLabel(1) != "1 portion" || portionLabel(2) != "2 portions" {
		t.Fatal("incorrect portion label")
	}
	if formatRupees(12345678) != "1,23,456.78" || formatRupees(-50) != "-0.50" || formatIndianInteger(1000) != "1,000" {
		t.Fatal("incorrect Indian currency format")
	}
	if orderTitle("2× Tandoori paneer bowl (hot)") != "2× Tandoori Paneer Bowl (Teekha)" {
		t.Fatal("incorrect meal title")
	}
}

func TestOrderPresentation(t *testing.T) {
	var b bytes.Buffer
	v := snapshot{SignedIn: true, Staff: true, Orders: []Order{{ID: 7, Quantity: 1, Total: 249, Status: "Confirmed", MenuSummary: "Tandoori paneer bowl"}}, FutureOrders: []FutureOrder{{ID: 4, Kind: "scheduled", State: "Pending", Quantity: 1}}, Movements: []Movement{{Kind: "waste", DishName: "Tandoori Paneer Bowl"}}}
	if err := page.Execute(&b, v); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<h3>Tandoori Paneer Bowl</h3>", "Order #7", "Scheduled Order</h3>", "Booking #4", "<strong>Waste · Tandoori Paneer Bowl</strong>", "1 portion · ₹249"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(b.String(), "QB-7") {
		t.Fatal("opaque reference still displayed as title")
	}
}
