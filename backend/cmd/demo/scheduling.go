package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type FutureOrder struct {
	ID                  int64
	Kind, State, Reason string
	Quantity            int
	Due                 time.Time
	OrderID             int64
}
type Group struct {
	Owner                  string
	ID                     int64
	State                  string
	Cutoff                 time.Time
	Quantity, Participants int
	OrderID                int64
}
type Recurring struct {
	Owner              string
	ID                 int64
	Quantity, Interval int
	Next               time.Time
	Active             bool
}

func validPlan(key string, qty, delay int) bool {
	return strings.TrimSpace(key) != "" && len(key) <= 100 && qty >= 1 && qty <= 10 && delay >= 1 && delay <= 10080
}

func (s *store) schedule(ctx context.Context, key string, qty, delay int) (int, error) {
	if !validPlan(key, qty, delay) {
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
	key = "schedule:" + scopedKey(ctx, key)
	var old int
	err = tx.QueryRowContext(ctx, `SELECT quantity FROM future_orders WHERE request_key=$1`, key).Scan(&old)
	if err == nil {
		if old != qty {
			return 409, nil
		}
		return 200, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 503, err
	}
	due := time.Now().Add(time.Duration(delay) * time.Minute)
	var booked, capacity int
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(quantity),0),(SELECT capacity FROM kitchen_config WHERE id=1) FROM future_orders WHERE kind='scheduled' AND state='Pending' AND due_at >= $1 AND due_at < $2`, due.UTC().Truncate(time.Hour), due.UTC().Truncate(time.Hour).Add(time.Hour)).Scan(&booked, &capacity); err != nil {
		return 503, err
	}
	if booked+qty > capacity*10 {
		return 409, nil
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO future_orders(request_key,kind,quantity,due_at,owner_id) VALUES($1,'scheduled',$2,$3,NULLIF($4,''))`, key, qty, due, owner(ctx)); err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 201, nil
}

func (s *store) createGroup(ctx context.Context, key string, delay int) (int, error) {
	if !validPlan(key, 1, delay) {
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
	if _, err = tx.ExecContext(ctx, `INSERT INTO group_orders(request_key,cutoff_at,owner_id) VALUES($1,$2,NULLIF($3,'')) ON CONFLICT(request_key) DO NOTHING`, scopedKey(ctx, key), time.Now().Add(time.Duration(delay)*time.Minute), owner(ctx)); err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 201, nil
}

func (s *store) contribute(ctx context.Context, id int64, name string, qty int) (int, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 40 || qty < 0 || qty > 10 {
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
	var state string
	var cutoff time.Time
	err = tx.QueryRowContext(ctx, `SELECT state,cutoff_at FROM group_orders WHERE id=$1`, id).Scan(&state, &cutoff)
	if errors.Is(err, sql.ErrNoRows) {
		return 404, nil
	}
	if err != nil {
		return 503, err
	}
	if state != "Open" || !time.Now().Before(cutoff) {
		return 409, nil
	}
	var others int
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(quantity),0) FROM group_participants WHERE group_id=$1 AND participant<>$2`, id, name).Scan(&others); err != nil {
		return 503, err
	}
	if others+qty > 10 {
		return 409, nil
	}
	if qty == 0 {
		_, err = tx.ExecContext(ctx, `DELETE FROM group_participants WHERE group_id=$1 AND participant=$2`, id, name)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO group_participants(group_id,participant,quantity) VALUES($1,$2,$3) ON CONFLICT(group_id,participant) DO UPDATE SET quantity=excluded.quantity`, id, name, qty)
	}
	if err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 200, nil
}

func (s *store) createRecurring(ctx context.Context, key string, qty, delay, interval int) (int, error) {
	if !validPlan(key, qty, delay) || (interval != 1440 && interval != 10080) {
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
	if _, err = tx.ExecContext(ctx, `INSERT INTO recurring_rules(request_key,quantity,next_at,interval_minutes,owner_id) VALUES($1,$2,$3,$4,NULLIF($5,'')) ON CONFLICT(request_key) DO NOTHING`, scopedKey(ctx, key), qty, time.Now().Add(time.Duration(delay)*time.Minute), interval, owner(ctx)); err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 201, nil
}

func (s *store) cancelPlan(ctx context.Context, kind string, id int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 503, err
	}
	defer tx.Rollback()
	if err = lockInventory(ctx, tx); err != nil {
		return 503, err
	}
	var query string
	switch kind {
	case "scheduled":
		query = `UPDATE future_orders SET state='Cancelled',reason='Cancelled before release' WHERE id=$1 AND kind='scheduled' AND state IN ('Pending','Cancelled')`
	case "group":
		query = `UPDATE group_orders SET state='Cancelled' WHERE id=$1 AND state IN ('Open','Cancelled')`
	case "recurring":
		query = `UPDATE recurring_rules SET active=false WHERE id=$1`
	default:
		return 400, nil
	}
	r, err := tx.ExecContext(ctx, query, id)
	if err != nil {
		return 503, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return 503, err
	}
	if n == 0 {
		return 409, nil
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 200, nil
}

// One transaction, one occurrence per recurring rule per tick. A worker can safely retry.
// The synthetic clock is only for eligibility: order/payment timestamps remain real.
func (s *store) runScheduler(ctx context.Context, advanceMinutes int) (int, error) {
	if advanceMinutes < 0 || advanceMinutes > 10080 {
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
	asOf := time.Now().Add(time.Duration(advanceMinutes) * time.Minute)
	rows, err := tx.QueryContext(ctx, `SELECT id,quantity,next_at,interval_minutes,COALESCE(owner_id,'') FROM recurring_rules WHERE active AND next_at<=$1 ORDER BY next_at LIMIT 10`, asOf)
	if err != nil {
		return 503, err
	}
	var rules []Recurring
	for rows.Next() {
		var r Recurring
		if err = rows.Scan(&r.ID, &r.Quantity, &r.Next, &r.Interval, &r.Owner); err != nil {
			rows.Close()
			return 503, err
		}
		rules = append(rules, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 503, err
	}
	for _, r := range rules {
		key := fmt.Sprintf("recurring:%d:%d", r.ID, r.Next.UnixMicro())
		if _, err = tx.ExecContext(ctx, `INSERT INTO future_orders(request_key,kind,quantity,due_at,owner_id) VALUES($1,'recurring',$2,$3,NULLIF($4,'')) ON CONFLICT(request_key) DO NOTHING`, key, r.Quantity, r.Next, r.Owner); err != nil {
			return 503, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE recurring_rules SET next_at=$1 WHERE id=$2`, r.Next.Add(time.Duration(r.Interval)*time.Minute), r.ID); err != nil {
			return 503, err
		}
	}
	rows, err = tx.QueryContext(ctx, `SELECT g.id,g.cutoff_at,COALESCE(sum(p.quantity),0),COALESCE(g.owner_id,'') FROM group_orders g LEFT JOIN group_participants p ON p.group_id=g.id WHERE g.state='Open' AND g.cutoff_at<=$1 GROUP BY g.id,g.cutoff_at,g.owner_id ORDER BY g.cutoff_at LIMIT 10`, asOf)
	if err != nil {
		return 503, err
	}
	var groups []Group
	for rows.Next() {
		var g Group
		if err = rows.Scan(&g.ID, &g.Cutoff, &g.Quantity, &g.Owner); err != nil {
			rows.Close()
			return 503, err
		}
		groups = append(groups, g)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 503, err
	}
	for _, g := range groups {
		if g.Quantity == 0 {
			if _, err = tx.ExecContext(ctx, `UPDATE group_orders SET state='Unavailable' WHERE id=$1`, g.ID); err != nil {
				return 503, err
			}
			continue
		}
		key := fmt.Sprintf("group:%d", g.ID)
		if _, err = tx.ExecContext(ctx, `INSERT INTO future_orders(request_key,kind,quantity,due_at,owner_id) VALUES($1,'group',$2,$3,NULLIF($4,'')) ON CONFLICT(request_key) DO NOTHING`, key, g.Quantity, g.Cutoff, g.Owner); err != nil {
			return 503, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE group_orders SET state='Closing' WHERE id=$1`, g.ID); err != nil {
			return 503, err
		}
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,request_key,quantity,kind,COALESCE(owner_id,'') FROM future_orders WHERE state='Pending' AND due_at<=$1 ORDER BY due_at,id LIMIT 20`, asOf)
	if err != nil {
		return 503, err
	}
	type due struct {
		owner string
		id    int64
		key   string
		qty   int
		kind  string
	}
	var pending []due
	for rows.Next() {
		var d due
		if err = rows.Scan(&d.id, &d.key, &d.qty, &d.kind, &d.owner); err != nil {
			rows.Close()
			return 503, err
		}
		pending = append(pending, d)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 503, err
	}
	for _, d := range pending {
		o, status, e := checkoutTx(ctx, tx, fmt.Sprintf("future:%d", d.id), d.qty, d.owner)
		if e != nil {
			return 503, e
		}
		state, reason := "Released", ""
		var order any = o.ID
		if status == 409 {
			state, reason, order = "Unavailable", "Stock unavailable at release", nil
		} else if status >= 400 {
			return 503, errors.New("unexpected scheduled checkout result")
		}
		if _, err = tx.ExecContext(ctx, `UPDATE future_orders SET state=$1,reason=$2,order_id=$3 WHERE id=$4`, state, reason, order, d.id); err != nil {
			return 503, err
		}
		if d.kind == "group" {
			gstate := "Finalized"
			if state == "Unavailable" {
				gstate = "Unavailable"
			}
			if _, err = tx.ExecContext(ctx, `UPDATE group_orders SET state=$1,order_id=$2 WHERE 'group:'||id=$3`, gstate, order, d.key); err != nil {
				return 503, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 200, nil
}

func loadPlanning(ctx context.Context, tx *sql.Tx, v *snapshot) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,kind,quantity,due_at,state,COALESCE(order_id,0),reason FROM future_orders WHERE ($1 OR owner_id=$2) ORDER BY id DESC LIMIT 30`, staffScope(ctx), owner(ctx))
	if err != nil {
		return err
	}
	for rows.Next() {
		var x FutureOrder
		if err = rows.Scan(&x.ID, &x.Kind, &x.Quantity, &x.Due, &x.State, &x.OrderID, &x.Reason); err != nil {
			rows.Close()
			return err
		}
		v.FutureOrders = append(v.FutureOrders, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, `SELECT g.id,g.cutoff_at,g.state,COALESCE(g.order_id,0),COALESCE(sum(p.quantity),0),count(p.participant) FROM group_orders g LEFT JOIN group_participants p ON p.group_id=g.id WHERE ($1 OR g.owner_id=$2) GROUP BY g.id ORDER BY g.id DESC LIMIT 20`, staffScope(ctx), owner(ctx))
	if err != nil {
		return err
	}
	for rows.Next() {
		var x Group
		if err = rows.Scan(&x.ID, &x.Cutoff, &x.State, &x.OrderID, &x.Quantity, &x.Participants); err != nil {
			rows.Close()
			return err
		}
		v.Groups = append(v.Groups, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,quantity,interval_minutes,next_at,active FROM recurring_rules WHERE ($1 OR owner_id=$2) ORDER BY id DESC LIMIT 20`, staffScope(ctx), owner(ctx))
	if err != nil {
		return err
	}
	for rows.Next() {
		var x Recurring
		if err = rows.Scan(&x.ID, &x.Quantity, &x.Interval, &x.Next, &x.Active); err != nil {
			rows.Close()
			return err
		}
		v.Rules = append(v.Rules, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, `SELECT kind,dish_id,available_delta,reserved_delta,consumed_delta,wasted_delta,recorded_at FROM dish_stock_movements ORDER BY id DESC LIMIT 20`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var x Movement
		var dishID string
		if err = rows.Scan(&x.Kind, &dishID, &x.Available, &x.Reserved, &x.Consumed, &x.Wasted, &x.At); err != nil {
			rows.Close()
			return err
		}
		x.DishName = dishName(dishID)
		v.Movements = append(v.Movements, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	return tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM inventory i CROSS JOIN (SELECT COALESCE(sum(available_delta),0) a,COALESCE(sum(reserved_delta),0) r,COALESCE(sum(consumed_delta),0) c,COALESCE(sum(wasted_delta),0) w FROM stock_movements) m WHERE i.available<>m.a OR i.reserved<>m.r OR i.consumed<>m.c OR i.wasted<>m.w) + (SELECT count(*) FROM dish_inventory d LEFT JOIN (SELECT dish_id,sum(available_delta) a,sum(reserved_delta) r,sum(consumed_delta) c,sum(wasted_delta) w FROM dish_stock_movements GROUP BY dish_id) m USING(dish_id) WHERE d.available<>COALESCE(m.a,0) OR d.reserved<>COALESCE(m.r,0) OR d.consumed<>COALESCE(m.c,0) OR d.wasted<>COALESCE(m.w,0)) + (SELECT count(*) FROM inventory i CROSS JOIN (SELECT sum(available) a,sum(reserved) r,sum(consumed) c,sum(wasted) w FROM dish_inventory) d WHERE i.available<>d.a OR i.reserved<>d.r OR i.consumed<>d.c OR i.wasted<>d.w)`).Scan(&v.InventoryIssues)
}
