package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestMixedCart(t *testing.T) {
	a, ok := makeCart(`[{"id":"biryani","quantity":2,"spice":"hot"},{"id":"roll","quantity":1,"spice":"mild"}]`, 0)
	if !ok || a.Quantity != 3 || a.Total != 727 || !strings.Contains(a.Summary, "Hyderabadi") {
		t.Fatalf("bad cart: %+v", a)
	}
	b, ok := makeCart(`[{"id":"roll","quantity":1,"spice":"mild"},{"id":"biryani","quantity":1,"spice":"hot"},{"id":"biryani","quantity":1,"spice":"hot"}]`, 0)
	if !ok || b.Key != a.Key || b.Total != a.Total {
		t.Fatal("cart must be canonical")
	}
	for _, raw := range []string{`[]`, `[{"id":"fake","quantity":1,"spice":"mild"}]`, `[{"id":"paneer","quantity":11,"spice":"medium"}]`, `[{"id":"paneer","quantity":5,"spice":"bad"}]`, `[{"id":"paneer","quantity":-1,"spice":"medium"}]`} {
		if _, ok := makeCart(raw, 0); ok {
			t.Errorf("invalid accepted: %s", raw)
		}
	}
	legacy, ok := makeCart("", 2)
	if !ok || legacy.Total != 498 {
		t.Fatal("legacy price changed")
	}
}

func TestMenuRendering(t *testing.T) {
	var b bytes.Buffer
	if err := page.Execute(&b, snapshot{Stock: 5, Key: "key", SignedIn: true}); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"Hyderabadi veg dum biryani", "Amritsari chole kulcha", "Paneer kathi roll", "data-cart-form", "₹279", "/assets/brand.css"} {
		if !strings.Contains(b.String(), word) {
			t.Errorf("missing %s", word)
		}
	}
}

func TestPostgresMixedCart(t *testing.T) {
	s, _ := integrationStore(t)
	ctx := context.Background()
	c, _ := makeCart(`[{"id":"roll","quantity":1,"spice":"mild"},{"id":"chole","quantity":1,"spice":"hot"}]`, 0)
	o, status, err := s.checkoutCart(ctx, "mixed", c)
	if err != nil || status != 201 || o.Total != 358 {
		t.Fatalf("checkout: %d %v %+v", status, err, o)
	}
	replay, status, err := s.checkoutCart(ctx, "mixed", c)
	if err != nil || status != 200 || replay.ID != o.ID {
		t.Fatal("retry not idempotent")
	}
	different, _ := makeCart(`[{"id":"paneer","quantity":2,"spice":"medium"}]`, 0)
	if _, status, _ = s.checkoutCart(ctx, "mixed", different); status != 409 {
		t.Fatal("conflicting dish selection accepted")
	}
	v, err := s.snapshot(ctx)
	if err != nil || v.Captured != 35800 || len(v.Orders) != 1 || v.Orders[0].MenuSummary != c.Summary {
		t.Fatalf("snapshot: %v %+v", err, v)
	}
	if status, err := s.advance(ctx, o.ID, "Confirmed", "Cancelled"); err != nil || status != 200 {
		t.Fatal("cancel failed")
	}
	v, err = s.snapshot(ctx)
	if err != nil || v.NetCash != 0 || v.Refunded != 35800 {
		t.Fatal("refund incorrect")
	}
}
