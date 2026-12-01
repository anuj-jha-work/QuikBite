package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	_ "github.com/lib/pq"
)

//go:embed migrations/*.sql
var migrations embed.FS

type store struct{ db *sql.DB }
type snapshot struct {
	SignedIn, Staff                     bool
	UserName                            string
	Loading                             bool
	Stock, Reserved, Consumed           int
	Wasted, InventoryIssues             int
	Movements                           []Movement
	DishInventory                       []DishStock
	FutureOrders                        []FutureOrder
	Groups                              []Group
	Rules                               []Recurring
	Capacity, Active, Queued            int
	Orders                              []Order
	Couriers                            []Courier
	Captured, Refunded, NetCash         int64
	ReconcileIssues, Evaluated, Covered int
	MeanError                           float64
	Key                                 string
}

func (v snapshot) AvailableFor(id string) int {
	for _, d := range v.DishInventory {
		if d.ID == id {
			return d.Available
		}
	}
	return 0
}

func openStore(ctx context.Context, raw string) (*store, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Query().Get("sslmode") != "verify-full" {
		return nil, errors.New("DATABASE_URL must be a PostgreSQL URL with sslmode=verify-full")
	}
	db, err := sql.Open("postgres", raw)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}
	db.SetMaxOpenConns(5)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(time.Minute)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, errors.New("database connection failed; check credentials, TLS and network")
	}
	return &store{db}, nil
}

func (s *store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(724251); CREATE TABLE IF NOT EXISTS demo_migrations (name text PRIMARY KEY)`); err != nil {
		return err
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		var exists bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM demo_migrations WHERE name=$1)`, name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, string(body)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO demo_migrations(name) VALUES($1)`, name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *store) checkout(ctx context.Context, key string, qty int) (Order, int, error) {
	c, ok := makeCart("", qty)
	if !ok {
		return Order{}, 400, nil
	}
	return s.checkoutCart(ctx, key, c)
}

func (s *store) checkoutCart(ctx context.Context, key string, c cart) (Order, int, error) {
	if strings.TrimSpace(key) != key || key == "" || strings.HasPrefix(key, "future:") || len(key) > 100 || c.Quantity < 1 || c.Quantity > 10 {
		return Order{}, 400, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Order{}, 503, err
	}
	defer tx.Rollback()
	if err = lockInventory(ctx, tx); err != nil {
		return Order{}, 503, err
	}
	o, status, err := checkoutCartTx(ctx, tx, scopedKey(ctx, key), c, owner(ctx))
	if err != nil || status >= 400 {
		return o, status, err
	}
	if err = tx.Commit(); err != nil {
		return Order{}, 503, err
	}
	return o, status, nil
}

// Caller holds the inventory lock. Ordinary and scheduled checkout share one atomic path.
func checkoutTx(ctx context.Context, tx *sql.Tx, key string, qty int, user string) (Order, int, error) {
	c, ok := makeCart("", qty)
	if !ok {
		return Order{}, 400, nil
	}
	return checkoutCartTx(ctx, tx, key, c, user)
}

func checkoutCartTx(ctx context.Context, tx *sql.Tx, key string, c cart, user string) (Order, int, error) {
	qty := c.Quantity
	var available int
	if err := tx.QueryRowContext(ctx, `SELECT available FROM inventory WHERE id=1`).Scan(&available); err != nil {
		return Order{}, 503, err
	}
	var o Order
	var previous string
	err := tx.QueryRowContext(ctx, `SELECT id,quantity,total,status,prep_minutes,promised_at,cart_key,menu_summary FROM orders WHERE request_key=$1`, key).Scan(&o.ID, &o.Quantity, &o.Total, &o.Status, &o.PrepMinutes, &o.PromisedAt, &previous, &o.MenuSummary)
	if err == nil {
		if previous == "" {
			legacy, _ := makeCart("", o.Quantity)
			previous = legacy.Key
		}
		if o.Quantity != qty || previous != c.Key || o.Total != c.Total {
			return Order{}, 409, nil
		}
		return o, 200, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Order{}, 503, err
	}
	if qty > available {
		return Order{}, 409, nil
	}
	for _, d := range menu {
		if q := c.DishQuantities[d.ID]; q > 0 {
			var stock int
			if err = tx.QueryRowContext(ctx, `SELECT available FROM dish_inventory WHERE dish_id=$1`, d.ID).Scan(&stock); err != nil {
				return Order{}, 503, err
			}
			if q > stock {
				return Order{}, 409, nil
			}
		}
	}
	promise, err := kitchenEstimate(ctx, tx, qty)
	if err != nil {
		return Order{}, 503, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE inventory SET available=available-$1,reserved=reserved+$1 WHERE id=1`, qty); err != nil {
		return Order{}, 503, err
	}
	if err = tx.QueryRowContext(ctx, `INSERT INTO orders(request_key,quantity,total,status,prep_minutes,promised_at,owner_id,cart_key,menu_summary) VALUES($1,$2,$3,'Confirmed',$4,$5,NULLIF($6,''),$7,$8) RETURNING id,quantity,total,status,prep_minutes,promised_at,menu_summary`, key, qty, c.Total, prepMinutes(qty), promise, user, c.Key, c.Summary).Scan(&o.ID, &o.Quantity, &o.Total, &o.Status, &o.PrepMinutes, &o.PromisedAt, &o.MenuSummary); err != nil {
		return Order{}, 503, err
	}
	for _, d := range menu {
		if q := c.DishQuantities[d.ID]; q > 0 {
			if _, err = tx.ExecContext(ctx, `INSERT INTO order_dishes(order_id,dish_id,quantity) VALUES($1,$2,$3)`, o.ID, d.ID, q); err != nil {
				return Order{}, 503, err
			}
		}
	}
	if err = orderMovement(ctx, tx, o.ID, "reserve", qty); err != nil {
		return Order{}, 503, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO order_events(order_id,status) VALUES($1,$2)`, o.ID, o.Status); err != nil {
		return Order{}, 503, err
	}
	if _, err = postFinance(ctx, tx, fmt.Sprintf("capture:%d", o.ID), o.ID, "capture", int64(o.Total)*100); err != nil {
		return Order{}, 503, err
	}
	if err = refreshETAs(ctx, tx); err != nil {
		return Order{}, 503, err
	}
	return o, 201, nil
}

func validTransition(from, to string) bool {
	return (from == "Confirmed" && (to == "Preparing" || to == "Cancelled")) || (from == "Preparing" && to == "Ready") || (from == "Assigned" && to == "PickedUp") || (from == "PickedUp" && to == "Delivered")
}

func (s *store) advance(ctx context.Context, id int64, expected, next string) (int, error) {
	if !validTransition(expected, next) {
		return 409, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 503, err
	}
	defer tx.Rollback()
	var available int
	if err = tx.QueryRowContext(ctx, `SELECT available FROM inventory WHERE id=1 FOR UPDATE`).Scan(&available); err != nil {
		return 503, err
	}
	var status string
	var qty int
	err = tx.QueryRowContext(ctx, `SELECT status,quantity FROM orders WHERE id=$1 FOR UPDATE`, id).Scan(&status, &qty)
	if errors.Is(err, sql.ErrNoRows) {
		return 404, nil
	}
	if err != nil {
		return 503, err
	}
	if status == next {
		return 200, nil
	}
	if status != expected {
		if expected == "Preparing" && next == "Ready" && (status == "Assigned" || status == "PickedUp" || status == "Delivered") {
			return 200, nil
		}
		return 409, nil
	}
	if next == "Cancelled" {
		_, err = tx.ExecContext(ctx, `UPDATE inventory SET reserved=reserved-$1,available=available+$1 WHERE id=1`, qty)
		if err == nil {
			var captured, refunded int64
			captured, refunded, err = financeTotals(ctx, tx, id)
			if err == nil && captured > refunded {
				_, err = postFinance(ctx, tx, fmt.Sprintf("cancel:%d", id), id, "refund", captured-refunded)
			}
		}
	}
	if next == "Preparing" {
		ok, e := canStart(ctx, tx, id)
		if e != nil {
			return 503, e
		}
		if !ok {
			return 409, nil
		}
		_, err = tx.ExecContext(ctx, `UPDATE inventory SET reserved=reserved-$1,consumed=consumed+$1 WHERE id=1`, qty)
	}
	if err != nil {
		return 503, err
	}
	if next == "Cancelled" {
		if err = orderMovement(ctx, tx, id, "release", qty); err != nil {
			return 503, err
		}
	}
	if next == "Preparing" {
		if err = orderMovement(ctx, tx, id, "consume", qty); err != nil {
			return 503, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE orders SET status=$1,started_at=CASE WHEN $1='Preparing' THEN now() ELSE started_at END WHERE id=$2`, next, id); err != nil {
		return 503, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO order_events(order_id,status) VALUES($1,$2)`, id, next); err != nil {
		return 503, err
	}
	if next == "PickedUp" || next == "Delivered" {
		r, e := tx.ExecContext(ctx, `UPDATE assignments SET status=$1,ended_at=CASE WHEN $1='Delivered' THEN now() ELSE ended_at END WHERE order_id=$2 AND status=$3`, next, id, expected)
		if e != nil {
			return 503, e
		}
		n, e := r.RowsAffected()
		if e != nil {
			return 503, e
		}
		if n != 1 {
			return 409, nil
		}
	}
	if next == "Ready" || next == "Delivered" {
		if err = assignWaiting(ctx, tx); err != nil {
			return 503, err
		}
	}
	if err = refreshETAs(ctx, tx); err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 200, nil
}

func (s *store) snapshot(ctx context.Context) (snapshot, error) {
	var v snapshot
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return v, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, `SELECT available,reserved,consumed,wasted FROM inventory WHERE id=1`).Scan(&v.Stock, &v.Reserved, &v.Consumed, &v.Wasted); err != nil {
		return v, err
	}
	if err = loadDishStock(ctx, tx, &v); err != nil {
		return v, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT capacity,(SELECT count(*) FROM orders WHERE status='Preparing'),(SELECT count(*) FROM orders WHERE status='Confirmed') FROM kitchen_config WHERE id=1`).Scan(&v.Capacity, &v.Active, &v.Queued); err != nil {
		return v, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.id,o.quantity,o.total,o.status,o.prep_minutes,o.promised_at,COALESCE(c.name,''),COALESCE(a.pickup_minutes,0),COALESCE(a.delivery_minutes,0),e.central_at,e.lower_at,e.upper_at,COALESCE(e.explanation,''),COALESCE(p.captured,0),COALESCE(p.refunded,0),o.menu_summary FROM orders o LEFT JOIN assignments a ON a.order_id=o.id AND a.status IN ('Assigned','PickedUp') LEFT JOIN couriers c ON c.id=a.courier_id LEFT JOIN LATERAL (SELECT central_at,lower_at,upper_at,explanation FROM eta_estimates WHERE order_id=o.id ORDER BY id DESC LIMIT 1) e ON true LEFT JOIN LATERAL (SELECT sum(amount_minor) FILTER(WHERE kind='capture') captured,sum(amount_minor) FILTER(WHERE kind='refund') refunded FROM provider_events WHERE order_id=o.id) p ON true WHERE ($1 OR o.owner_id=$2) ORDER BY o.id ASC LIMIT 50`, staffScope(ctx), owner(ctx))
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var o Order
		var central, lower, upper sql.NullTime
		if err = rows.Scan(&o.ID, &o.Quantity, &o.Total, &o.Status, &o.PrepMinutes, &o.PromisedAt, &o.Courier, &o.PickupMinutes, &o.DeliveryMinutes, &central, &lower, &upper, &o.ETA.Reason, &o.Captured, &o.Refunded, &o.MenuSummary); err != nil {
			return v, err
		}
		o.ETA.Central = central.Time
		o.ETA.Lower = lower.Time
		o.ETA.Upper = upper.Time
		o.Refundable = o.Captured - o.Refunded
		v.Orders = append(v.Orders, o)
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	rows.Close()
	rows, err = tx.QueryContext(ctx, `SELECT c.id,c.name,c.pickup_minutes,c.available,EXISTS(SELECT 1 FROM assignments a WHERE a.courier_id=c.id AND a.status IN ('Assigned','PickedUp')) FROM couriers c ORDER BY c.id`)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Courier
		if err = rows.Scan(&c.ID, &c.Name, &c.PickupMinutes, &c.Available, &c.Busy); err != nil {
			return v, err
		}
		v.Couriers = append(v.Couriers, c)
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	rows.Close()
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount_minor) FILTER(WHERE kind='capture'),0),COALESCE(sum(amount_minor) FILTER(WHERE kind='refund'),0),(SELECT COALESCE(sum(signed_minor),0) FROM ledger_entries WHERE account='provider_cash') FROM provider_events`).Scan(&v.Captured, &v.Refunded, &v.NetCash); err != nil {
		return v, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM provider_events p LEFT JOIN LATERAL (SELECT count(*) entries,COALESCE(sum(signed_minor),0) balance,COALESCE(sum(signed_minor) FILTER(WHERE account='provider_cash'),0) cash FROM ledger_entries WHERE event_id=p.id) l ON true WHERE l.entries<>2 OR l.balance<>0 OR l.cash<>CASE WHEN p.kind='capture' THEN p.amount_minor ELSE -p.amount_minor END`).Scan(&v.ReconcileIssues); err != nil {
		return v, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE actual.recorded_at BETWEEN e.lower_at AND e.upper_at),COALESCE(avg(abs(extract(epoch FROM actual.recorded_at-e.central_at))/60),0)::float8 FROM orders o JOIN LATERAL (SELECT recorded_at FROM order_events WHERE order_id=o.id AND status='Delivered' ORDER BY id DESC LIMIT 1) actual ON true JOIN LATERAL (SELECT central_at,lower_at,upper_at FROM eta_estimates WHERE order_id=o.id ORDER BY id DESC LIMIT 1) e ON true WHERE o.status='Delivered'`).Scan(&v.Evaluated, &v.Covered, &v.MeanError); err != nil {
		return v, err
	}
	if err = loadPlanning(ctx, tx, &v); err != nil {
		return v, err
	}
	return v, tx.Commit()
}
