package main

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"
)

type Courier struct {
	ID              int
	Name            string
	PickupMinutes   int
	Available, Busy bool
}

func prepMinutes(quantity int) int { return 5 + 2*quantity }

// List scheduling: put the next FIFO job on the earliest available preparation station.
func kitchenWait(capacity int, running, queued []int) int {
	if capacity < 1 {
		return 0
	}
	lanes := make([]int, capacity)
	for i, remaining := range running {
		if i < capacity {
			lanes[i] = remaining
		} else {
			sort.Ints(lanes)
			lanes[0] += remaining
		}
	}
	for _, duration := range queued {
		sort.Ints(lanes)
		lanes[0] += duration
	}
	sort.Ints(lanes)
	return lanes[0]
}

func kitchenEstimate(ctx context.Context, tx *sql.Tx, qty int) (time.Time, error) {
	var cap int
	if err := tx.QueryRowContext(ctx, `SELECT capacity FROM kitchen_config WHERE id=1`).Scan(&cap); err != nil {
		return time.Time{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT status,prep_minutes,started_at FROM orders WHERE status IN ('Confirmed','Preparing') ORDER BY id`)
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	now := time.Now()
	var running, queued []int
	for rows.Next() {
		var state string
		var minutes int
		var start sql.NullTime
		if err := rows.Scan(&state, &minutes, &start); err != nil {
			return time.Time{}, err
		}
		if state == "Preparing" {
			if start.Valid {
				minutes -= int(now.Sub(start.Time).Minutes())
			}
			if minutes < 1 {
				minutes = 1
			}
			running = append(running, minutes)
		} else {
			queued = append(queued, minutes)
		}
	}
	if err := rows.Err(); err != nil {
		return time.Time{}, err
	}
	return now.Add(time.Duration(kitchenWait(cap, running, queued)+prepMinutes(qty)) * time.Minute), nil
}

func canStart(ctx context.Context, tx *sql.Tx, id int64) (bool, error) {
	var cap, active, ahead int
	err := tx.QueryRowContext(ctx, `SELECT capacity,(SELECT count(*) FROM orders WHERE status='Preparing'),(SELECT count(*) FROM orders WHERE status='Confirmed' AND id<$1) FROM kitchen_config WHERE id=1`, id).Scan(&cap, &active, &ahead)
	return active < cap && ahead == 0, err
}

func (s *store) setCapacity(ctx context.Context, capacity int) (int, error) {
	if capacity < 1 || capacity > 4 {
		return 400, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 503, err
	}
	defer tx.Rollback()
	if err = lockInventory(ctx, tx); err != nil {
		return 503, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE kitchen_config SET capacity=$1 WHERE id=1`, capacity); err != nil {
		return 503, err
	}
	if err = refreshETAs(ctx, tx); err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 200, nil
}

func lockInventory(ctx context.Context, tx *sql.Tx) error {
	var ignored int
	return tx.QueryRowContext(ctx, `SELECT available FROM inventory WHERE id=1 FOR UPDATE`).Scan(&ignored)
}

// Dispatch uses earliest promised deadline first and chooses the quickest eligible
// courier. Each simulated courier carries a single order; database indexes enforce it.
func assignWaiting(ctx context.Context, tx *sql.Tx) error {
	for {
		var order int64
		var courier, pickup int
		err := tx.QueryRowContext(ctx, `SELECT id FROM orders WHERE status='Ready' ORDER BY promised_at,id LIMIT 1`).Scan(&order)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT c.id,c.pickup_minutes FROM couriers c WHERE c.available AND NOT EXISTS(SELECT 1 FROM assignments a WHERE a.courier_id=c.id AND a.status IN ('Assigned','PickedUp')) ORDER BY c.pickup_minutes,c.id LIMIT 1`).Scan(&courier, &pickup)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO assignments(order_id,courier_id,status,pickup_minutes,delivery_minutes) VALUES($1,$2,'Assigned',$3,12)`, order, courier, pickup); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE orders SET status='Assigned' WHERE id=$1`, order); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO order_events(order_id,status) VALUES($1,'Assigned')`, order); err != nil {
			return err
		}
	}
}

func (s *store) setCourier(ctx context.Context, id int, available bool) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 503, err
	}
	defer tx.Rollback()
	if err = lockInventory(ctx, tx); err != nil {
		return 503, err
	}
	r, err := tx.ExecContext(ctx, `UPDATE couriers SET available=$1 WHERE id=$2`, available, id)
	if err != nil {
		return 503, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return 503, err
	}
	if n == 0 {
		return 404, nil
	}
	if !available {
		var order int64
		err = tx.QueryRowContext(ctx, `UPDATE assignments SET status='Revoked',ended_at=now() WHERE courier_id=$1 AND status='Assigned' RETURNING order_id`, id).Scan(&order)
		if err == nil {
			if _, err = tx.ExecContext(ctx, `UPDATE orders SET status='Ready' WHERE id=$1`, order); err != nil {
				return 503, err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO order_events(order_id,status) VALUES($1,'Ready')`, order); err != nil {
				return 503, err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return 503, err
		}
	}
	if err = assignWaiting(ctx, tx); err != nil {
		return 503, err
	}
	if err = refreshETAs(ctx, tx); err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 200, nil
}
