package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
)

func TestDishStockMenu(t *testing.T) {
	var b bytes.Buffer
	v := snapshot{Staff: true, Stock: 4, DishInventory: []DishStock{{ID: "paneer", Name: "Tandoori Paneer Bowl", Available: 4}, {ID: "biryani", Name: "Hyderabadi Veg Dum Biryani"}}}
	if err := page.Execute(&b, v); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-dish="paneer" data-name="Tandoori Paneer Bowl" data-price="249" data-available="4"`, `data-dish="biryani" data-name="Hyderabadi Veg Dum Biryani" data-price="279" data-available="0"`, "Sold Out", "Dish-wise Inventory", `name="dish" value="paneer"`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestPostgresDishInventory(t *testing.T) {
	s, _ := integrationStore(t)
	ctx := context.Background()
	c, _ := makeCart(`[{"id":"biryani","quantity":2,"spice":"medium"},{"id":"roll","quantity":1,"spice":"hot"}]`, 0)
	if c.DishQuantities["biryani"] != 2 || c.DishQuantities["roll"] != 1 {
		t.Fatal("incorrect item counts")
	}
	o, status, err := s.checkoutCart(ctx, "dish-test", c)
	if status != 201 || err != nil {
		t.Fatalf("checkout: %d %v", status, err)
	}
	v, err := s.snapshot(ctx)
	if err != nil || v.AvailableFor("biryani") != 3 || v.AvailableFor("roll") != 4 || v.AvailableFor("paneer") != 10 || v.InventoryIssues != 0 {
		t.Fatalf("reservation mismatch: %+v %v", v.DishInventory, err)
	}
	if status, err = s.advance(ctx, o.ID, "Confirmed", "Cancelled"); status != 200 || err != nil {
		t.Fatal("cancel failed")
	}
	v, err = s.snapshot(ctx)
	if err != nil || v.AvailableFor("biryani") != 5 || v.AvailableFor("roll") != 5 || v.InventoryIssues != 0 {
		t.Fatal("stock not restored")
	}
	if status, err = s.adjustDishStock(ctx, "dish-adjust", "waste", "biryani", 4); status != 200 || err != nil {
		t.Fatal("waste failed")
	}
	if status, _ = s.adjustDishStock(ctx, "dish-adjust", "waste", "roll", 4); status != 409 {
		t.Fatal("dish mismatch accepted")
	}
	if status, _ = s.adjustDishStock(ctx, "dish-adjust", "waste", "biryani", 4); status != 200 {
		t.Fatal("idempotent waste failed")
	}
	if _, status, _ = s.checkoutCart(ctx, "oversell", c); status != 409 {
		t.Fatal("sold out dish accepted")
	}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			single, _ := makeCart(`[{"id":"biryani","quantity":1,"spice":"mild"}]`, 0)
			_, status, e := s.checkoutCart(ctx, []string{"race-a", "race-b"}[i], single)
			if e != nil || (status != 201 && status != 409) {
				t.Errorf("unexpected checkout: %d", status)
			}
		}(i)
	}
	wg.Wait()
	v, err = s.snapshot(ctx)
	if err != nil || v.AvailableFor("biryani") != 0 || v.AvailableFor("roll") != 5 || v.InventoryIssues != 0 {
		t.Fatalf("dish stock mismatch: %+v %v", v.DishInventory, err)
	}
	for _, order := range v.Orders {
		if order.Status == "Confirmed" {
			if st, e := s.advance(ctx, order.ID, "Confirmed", "Preparing"); st != 200 || e != nil {
				t.Fatalf("prepare: %d %v", st, e)
			}
		}
	}
	v, err = s.snapshot(ctx)
	if err != nil || v.InventoryIssues != 0 || v.Consumed != 1 {
		t.Fatal("consumption mismatch")
	}
}
