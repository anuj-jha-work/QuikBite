package main

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Estimate struct {
	Central, Lower, Upper time.Time
	Reason                string
}

// A deliberately transparent baseline with wider bounds before courier assignment.
func estimate(now, ready time.Time, state string, pickup, travel int, available bool) Estimate {
	if ready.Before(now) {
		ready = now
	}
	var center time.Time
	var spread int
	var reason string
	switch state {
	case "Confirmed", "Preparing":
		center = ready.Add(18 * time.Minute)
		spread = 8
		reason = "Kitchen workload + estimated 6 min pickup + 12 min travel"
		if !available {
			center = center.Add(10 * time.Minute)
			spread = 15
			reason += "; no free courier"
		}
	case "Ready":
		center = now.Add(28 * time.Minute)
		spread = 15
		reason = "Ready, awaiting available courier; provisional pickup delay"
	case "Assigned":
		center = now.Add(time.Duration(pickup+travel) * time.Minute)
		spread = 5
		reason = fmt.Sprintf("Assigned courier: %d min pickup + %d min delivery", pickup, travel)
	case "PickedUp":
		center = now.Add(time.Duration(travel) * time.Minute)
		spread = 3
		reason = "Picked up; remaining simulated delivery travel"
	default:
		return Estimate{}
	}
	lower := center.Add(-time.Duration(spread) * time.Minute)
	if lower.Before(now) {
		lower = now
	}
	return Estimate{center, lower, center.Add(time.Duration(spread) * time.Minute), reason}
}

func refreshETAs(ctx context.Context, tx *sql.Tx) error {
	var capacity int
	var available bool
	if err := tx.QueryRowContext(ctx, `SELECT capacity,EXISTS(SELECT 1 FROM couriers c WHERE c.available AND NOT EXISTS(SELECT 1 FROM assignments a WHERE a.courier_id=c.id AND a.status IN ('Assigned','PickedUp'))) FROM kitchen_config WHERE id=1`).Scan(&capacity, &available); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.id,o.status,o.prep_minutes,o.started_at,COALESCE(a.pickup_minutes,0),COALESCE(a.delivery_minutes,0) FROM orders o LEFT JOIN assignments a ON a.order_id=o.id AND a.status IN ('Assigned','PickedUp') WHERE o.status NOT IN ('Delivered','Cancelled') ORDER BY o.id`)
	if err != nil {
		return err
	}
	type item struct {
		id                   int64
		state                string
		prep, pickup, travel int
		start                sql.NullTime
	}
	var items []item
	var running []int
	now := time.Now()
	for rows.Next() {
		var x item
		if err = rows.Scan(&x.id, &x.state, &x.prep, &x.start, &x.pickup, &x.travel); err != nil {
			rows.Close()
			return err
		}
		if x.state == "Preparing" && x.start.Valid {
			x.prep -= int(now.Sub(x.start.Time).Minutes())
			if x.prep < 1 {
				x.prep = 1
			}
		}
		if x.state == "Preparing" {
			running = append(running, x.prep)
		}
		items = append(items, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var queued []int
	for _, x := range items {
		ready := now
		if x.state == "Confirmed" {
			ready = now.Add(time.Duration(kitchenWait(capacity, running, queued)+x.prep) * time.Minute)
			queued = append(queued, x.prep)
		} else if x.state == "Preparing" {
			ready = now.Add(time.Duration(x.prep) * time.Minute)
		}
		e := estimate(now, ready, x.state, x.pickup, x.travel, available)
		if _, err = tx.ExecContext(ctx, `INSERT INTO eta_estimates(order_id,state,central_at,lower_at,upper_at,explanation) VALUES($1,$2,$3,$4,$5,$6)`, x.id, x.state, e.Central, e.Lower, e.Upper, e.Reason); err != nil {
			return err
		}
	}
	return nil
}
