package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) { loadLocalEnv(); os.Exit(m.Run()) }

func TestTransitionRules(t *testing.T) {
	if !validTransition("Confirmed", "Preparing") || !validTransition("Confirmed", "Cancelled") || validTransition("Confirmed", "Delivered") || validTransition("Delivered", "Cancelled") {
		t.Fatal("invalid rules")
	}
}

func TestTLSRequired(t *testing.T) {
	for _, raw := range []string{"", "postgresql://localhost/test?sslmode=disable", "postgresql://localhost/test?sslmode=require"} {
		if s, err := openStore(context.Background(), raw); err == nil {
			s.db.Close()
			t.Fatal("accepted insecure connection")
		}
	}
}

func integrationStore(t *testing.T) (*store, string) {
	t.Helper()
	raw := os.Getenv("DATABASE_TEST_URL")
	if raw == "" {
		t.Skip("set DATABASE_TEST_URL to a separate managed test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	base, err := openStore(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("qb_test_%d", time.Now().UnixNano())
	if _, err = base.db.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		base.db.Close()
		t.Fatal("create isolated test schema failed")
	}
	t.Cleanup(func() {
		defer base.db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := base.db.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("cleanup failed")
		}
	})
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	s, err := openStore(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Close() })
	if err = s.migrate(ctx); err != nil {
		t.Fatal("migration failed")
	}
	return s, u.String()
}

func TestPostgresPersistenceAndConcurrency(t *testing.T) {
	s, raw := integrationStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, status, err := s.checkout(ctx, fmt.Sprint(i), 1)
			if err != nil || (status != 201 && status != 409) {
				t.Errorf("unexpected checkout result: %d", status)
			}
		}(i)
	}
	wg.Wait()
	v, err := s.snapshot(ctx)
	if err != nil || v.Stock != 15 || v.AvailableFor("paneer") != 0 || v.Reserved != 10 || len(v.Orders) != 10 {
		t.Fatalf("stock=%d reserved=%d orders=%d", v.Stock, v.Reserved, len(v.Orders))
	}
	o := v.Orders[0]
	if status, err := s.advance(ctx, o.ID, "Confirmed", "Cancelled"); err != nil || status != 200 {
		t.Fatal("cancel failed", status)
	}
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, status, err := s.checkout(ctx, "same", 1)
			if err != nil || (status != 200 && status != 201) {
				t.Error("duplicate checkout failed", status)
			}
		}()
	}
	wg.Wait()
	if _, status, _ := s.checkout(ctx, "same", 2); status != 409 {
		t.Fatal("mismatched idempotency key", status)
	}
	var count int
	if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM orders WHERE request_key='same'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate order")
	}
	o = v.Orders[1]
	if status, _ := s.advance(ctx, o.ID, "Confirmed", "Delivered"); status != 409 {
		t.Fatal("invalid transition")
	}
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if status, err := s.advance(ctx, o.ID, "Confirmed", "Preparing"); err != nil || status != 200 {
				t.Error("prepare retry failed")
			}
		}()
	}
	wg.Wait()
	// A fresh pool and migration pass must not reset stock or orders.
	reopened, err := openStore(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.db.Close()
	if err = reopened.migrate(ctx); err != nil {
		t.Fatal("migration replay failed")
	}
	v, err = reopened.snapshot(ctx)
	if err != nil || v.Stock != 15 || v.AvailableFor("paneer") != 0 || v.Reserved != 9 || v.Consumed != 1 || len(v.Orders) != 11 {
		t.Fatalf("unexpected persisted counters: %+v", v)
	}
}

func TestPostgresHTTPFlow(t *testing.T) {
	s, _ := integrationStore(t)
	h := s.routes()
	post := func(path, form string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if post("/checkout", "key=demo&quantity=1") != 303 {
		t.Fatal("checkout failed")
	}
	v, err := s.snapshot(context.Background())
	if err != nil || len(v.Orders) != 1 {
		t.Fatal("missing order")
	}
	id := v.Orders[0].ID
	for _, steps := range [][2]string{{"Confirmed", "Preparing"}, {"Preparing", "Ready"}, {"Assigned", "PickedUp"}, {"PickedUp", "Delivered"}} {
		if post("/advance", fmt.Sprintf("id=%d&expected=%s&next=%s", id, steps[0], steps[1])) != 303 {
			t.Fatal(steps)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Delivered") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestKitchenEstimate(t *testing.T) {
	if prepMinutes(3) != 11 {
		t.Fatal("quantity workload")
	}
	for _, tc := range []struct {
		cap             int
		running, queued []int
		want            int
	}{{2, nil, nil, 0}, {1, []int{4}, []int{7, 9}, 20}, {2, []int{4, 8}, []int{7, 9}, 11}, {2, nil, []int{7, 7, 7}, 7}} {
		if got := kitchenWait(tc.cap, tc.running, tc.queued); got != tc.want {
			t.Errorf("wait = %d, want %d", got, tc.want)
		}
	}
}

func TestOperationsPage(t *testing.T) {
	var b bytes.Buffer
	v := snapshot{Staff: true, Stock: 6, Reserved: 2, Consumed: 2, Capacity: 2, Active: 1, Queued: 1, Key: "test", Couriers: []Courier{{ID: 1, Name: "Asha", PickupMinutes: 3, Available: true, Busy: true}}, Orders: []Order{{ID: 1, Quantity: 2, Total: 498, Status: "Assigned", Courier: "Asha", PrepMinutes: 9, PromisedAt: time.Now(), PickupMinutes: 3, DeliveryMinutes: 12}}}
	if err := page.Execute(&b, v); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Kitchen Capacity", "Simulated Couriers", "Asha", "Simulate Pickup", "Stations Busy", "promised ready at"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %s", want)
		}
	}
}

func TestETABaseline(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	a := estimate(now, now.Add(10*time.Minute), "Confirmed", 0, 0, true)
	b := estimate(now, now.Add(10*time.Minute), "Confirmed", 0, 0, false)
	c := estimate(now, now, "Assigned", 3, 12, true)
	d := estimate(now, now, "PickedUp", 0, 12, true)
	if !a.Central.Equal(now.Add(28*time.Minute)) || !b.Central.After(a.Central) || !b.Upper.After(a.Upper) || !c.Central.Equal(now.Add(15*time.Minute)) || !d.Central.Equal(now.Add(12*time.Minute)) {
		t.Fatal("unexpected ETA baseline")
	}
	for _, v := range []Estimate{a, b, c, d} {
		if v.Lower.After(v.Central) || v.Upper.Before(v.Central) || v.Reason == "" {
			t.Fatal("invalid interval")
		}
	}
}

func TestPlanningValidation(t *testing.T) {
	if !validPlan("demo", 2, 5) || validPlan("", 2, 5) || validPlan("demo", 11, 5) || validPlan("demo", 2, 0) || validPlan("demo", 2, 10081) {
		t.Fatal("invalid planning bounds")
	}
}

func TestPostgresSchedulingAndInventory(t *testing.T) {
	s, _ := integrationStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if status, e := s.adjustStock(ctx, "restock", "restock", 5); status != 200 || e != nil {
		t.Fatal("restock", status)
	}
	if status, e := s.adjustStock(ctx, "restock", "restock", 5); status != 200 || e != nil {
		t.Fatal("restock replay", status)
	}
	if status, _ := s.adjustStock(ctx, "restock", "waste", 5); status != 409 {
		t.Fatal("conflicting movement accepted")
	}
	if status, e := s.adjustStock(ctx, "waste", "waste", 2); status != 200 || e != nil {
		t.Fatal("waste", status)
	}
	if status, _ := s.adjustStock(ctx, "oversize", "waste", 20); status != 409 {
		t.Fatal("negative stock allowed")
	}
	if status, e := s.schedule(ctx, "scheduled", 2, 1); status != 201 || e != nil {
		t.Fatal("schedule", status)
	}
	if status, e := s.schedule(ctx, "scheduled", 2, 1); status != 200 || e != nil {
		t.Fatal("schedule replay", status)
	}
	if status, e := s.createGroup(ctx, "group", 1); status != 201 || e != nil {
		t.Fatal("group", status)
	}
	v, e := s.snapshot(ctx)
	if e != nil || len(v.Groups) != 1 || v.Stock != 28 || v.AvailableFor("paneer") != 13 || v.Wasted != 2 || v.InventoryIssues != 0 {
		t.Fatalf("unexpected initial state %+v", v)
	}
	g := v.Groups[0].ID
	if status, _ := s.contribute(ctx, g, "Alex", 2); status != 200 {
		t.Fatal("contribution")
	}
	if status, _ := s.contribute(ctx, g, "Sam", 1); status != 200 {
		t.Fatal("contribution")
	}
	if status, _ := s.createRecurring(ctx, "repeat", 1, 1, 1440); status != 201 {
		t.Fatal("recurrence")
	}
	if status, e := s.runScheduler(ctx, 5); status != 200 || e != nil {
		t.Fatal("scheduler", status)
	}
	if status, e := s.runScheduler(ctx, 5); status != 200 || e != nil {
		t.Fatal("scheduler retry", status)
	}
	v, e = s.snapshot(ctx)
	if e != nil || len(v.Orders) != 3 || v.Stock != 22 || v.AvailableFor("paneer") != 7 || v.Reserved != 6 || v.Groups[0].State != "Finalized" || v.InventoryIssues != 0 {
		t.Fatalf("unexpected released state %+v", v)
	}
	if status, _ := s.contribute(ctx, g, "Alex", 3); status != 409 {
		t.Fatal("post-cutoff edit allowed")
	}
	if status, _ := s.schedule(ctx, "unavailable", 10, 1); status != 201 {
		t.Fatal("unavailable booking")
	}
	if status, e := s.runScheduler(ctx, 5); status != 200 || e != nil {
		t.Fatal("second release", status)
	}
	v, e = s.snapshot(ctx)
	if e != nil || v.FutureOrders[0].State != "Unavailable" || len(v.Orders) != 3 || v.InventoryIssues != 0 {
		t.Fatal("unavailable plan incorrectly released")
	}
	if status, _ := s.advance(ctx, v.Orders[0].ID, "Confirmed", "Cancelled"); status != 200 {
		t.Fatal("cancel release movement")
	}
	v, e = s.snapshot(ctx)
	if e != nil || v.InventoryIssues != 0 {
		t.Fatal("inventory mismatch")
	}
}

func TestPostgresFinanceAndETA(t *testing.T) {
	s, _ := integrationStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	o, status, err := s.checkout(ctx, "finance", 1)
	if status != 201 || err != nil {
		t.Fatal("checkout", status)
	}
	v, err := s.snapshot(ctx)
	if err != nil || v.Captured != 24900 || v.NetCash != 24900 || v.ReconcileIssues != 0 || v.Orders[0].ETA.Central.IsZero() {
		t.Fatal("capture or ETA missing")
	}
	for i := 0; i < 3; i++ {
		if status, err = s.replayCapture(ctx, o.ID); status != 200 || err != nil {
			t.Fatal("callback replay", status)
		}
	}
	for _, p := range [][2]string{{"Confirmed", "Preparing"}, {"Preparing", "Ready"}, {"Assigned", "PickedUp"}, {"PickedUp", "Delivered"}} {
		if status, err = s.advance(ctx, o.ID, p[0], p[1]); status != 200 || err != nil {
			t.Fatal("transition", p, status)
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if status, err := s.refund(ctx, o.ID, "same", 5000); status != 200 || err != nil {
				t.Errorf("refund retry %d", status)
			}
		}()
	}
	wg.Wait()
	if status, _ := s.refund(ctx, o.ID, "too-big", 20000); status != 409 {
		t.Fatal("overrefund allowed")
	}
	if status, _ := s.refund(ctx, o.ID, "same", 6000); status != 409 {
		t.Fatal("mismatched refund accepted")
	}
	other, status, err := s.checkout(ctx, "cancel", 1)
	if status != 201 || err != nil {
		t.Fatal("second checkout")
	}
	if status, _ = s.advance(ctx, other.ID, "Confirmed", "Cancelled"); status != 200 {
		t.Fatal("cancel failed")
	}
	v, err = s.snapshot(ctx)
	if err != nil || v.Captured != 49800 || v.Refunded != 29900 || v.NetCash != 19900 || v.ReconcileIssues != 0 || v.Evaluated != 1 {
		t.Fatalf("unexpected finance/ETA totals: %+v", v)
	}
}

func TestPostgresKitchenAndDispatch(t *testing.T) {
	s, _ := integrationStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if status, err := s.setCapacity(ctx, 1); status != 200 || err != nil {
		t.Fatal("capacity", status)
	}
	a, sa, ea := s.checkout(ctx, "a", 1)
	b, sb, eb := s.checkout(ctx, "b", 1)
	if ea != nil || eb != nil || sa != 201 || sb != 201 {
		t.Fatal("checkout failed")
	}
	if !b.PromisedAt.After(a.PromisedAt) {
		t.Fatal("overload not reflected in promise")
	}
	if status, _ := s.advance(ctx, b.ID, "Confirmed", "Preparing"); status != 409 {
		t.Fatal("FIFO violated")
	}
	if status, _ := s.advance(ctx, a.ID, "Confirmed", "Preparing"); status != 200 {
		t.Fatal("prepare", status)
	}
	if status, _ := s.advance(ctx, b.ID, "Confirmed", "Preparing"); status != 409 {
		t.Fatal("capacity exceeded")
	}
	if status, _ := s.advance(ctx, a.ID, "Preparing", "Ready"); status != 200 {
		t.Fatal("ready", status)
	}
	v, err := s.snapshot(ctx)
	if err != nil || v.Orders[0].Courier != "Asha" || v.Orders[0].Status != "Assigned" {
		t.Fatal("nearest courier not assigned")
	}
	if status, _ := s.setCourier(ctx, 1, false); status != 200 {
		t.Fatal("offline", status)
	}
	v, err = s.snapshot(ctx)
	if err != nil || v.Orders[0].Courier != "Ravi" {
		t.Fatal("reassignment failed")
	}
	if status, _ := s.advance(ctx, b.ID, "Confirmed", "Preparing"); status != 200 {
		t.Fatal("station not released")
	}
	if status, _ := s.advance(ctx, b.ID, "Preparing", "Ready"); status != 200 {
		t.Fatal("ready b")
	}
	v, err = s.snapshot(ctx)
	if err != nil || v.Orders[1].Courier != "Meera" {
		t.Fatal("busy courier double-assigned")
	}
	if status, _ := s.advance(ctx, a.ID, "Assigned", "PickedUp"); status != 200 {
		t.Fatal("pickup")
	}
	if status, _ := s.advance(ctx, a.ID, "PickedUp", "Delivered"); status != 200 {
		t.Fatal("delivery")
	}
	var n int
	if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM assignments WHERE order_id=$1 AND status='Revoked'`, a.ID).Scan(&n); err != nil || n != 1 {
		t.Fatal("missing revocation history")
	}
}
