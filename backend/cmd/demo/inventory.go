package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Movement struct {
	Kind, DishName                        string
	Available, Reserved, Consumed, Wasted int
	At                                    time.Time
}

type DishStock struct {
	ID, Name                              string
	Available, Reserved, Consumed, Wasted int
}

func dishName(id string) string {
	for _, d := range menu {
		if d.ID == id {
			return d.Name
		}
	}
	return ""
}

func loadDishStock(ctx context.Context, tx *sql.Tx, v *snapshot) error {
	rows, err := tx.QueryContext(ctx, `SELECT dish_id,available,reserved,consumed,wasted FROM dish_inventory ORDER BY CASE dish_id WHEN 'paneer' THEN 1 WHEN 'biryani' THEN 2 WHEN 'chole' THEN 3 ELSE 4 END`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d DishStock
		if err = rows.Scan(&d.ID, &d.Available, &d.Reserved, &d.Consumed, &d.Wasted); err != nil {
			return err
		}
		d.Name = dishName(d.ID)
		v.DishInventory = append(v.DishInventory, d)
	}
	return rows.Err()
}

func dishMovement(ctx context.Context, tx *sql.Tx, key, id, kind string, order any, a, r, c, w int) error {
	if _, err := tx.ExecContext(ctx, `UPDATE dish_inventory SET available=available+$2,reserved=reserved+$3,consumed=consumed+$4,wasted=wasted+$5 WHERE dish_id=$1`, id, a, r, c, w); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO dish_stock_movements(request_key,dish_id,order_id,kind,available_delta,reserved_delta,consumed_delta,wasted_delta) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, key, id, order, kind, a, r, c, w)
	return err
}

func movement(ctx context.Context, tx *sql.Tx, key, kind string, order any, a, r, c, w int) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO stock_movements(request_key,order_id,kind,available_delta,reserved_delta,consumed_delta,wasted_delta) VALUES($1,$2,$3,$4,$5,$6,$7)`, key, order, kind, a, r, c, w)
	return err
}

func (s *store) adjustStock(ctx context.Context, key, kind string, qty int) (int, error) {
	return s.adjustDishStock(ctx, key, kind, "paneer", qty)
}

func (s *store) adjustDishStock(ctx context.Context, key, kind, id string, qty int) (int, error) {
	if strings.TrimSpace(key) == "" || len(key) > 100 || qty < 1 || qty > 100 || (kind != "restock" && kind != "waste") {
		return 400, nil
	}
	if dishName(id) == "" {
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
	key = "adjust:" + key
	var savedKind, savedDish string
	var a, w int
	err = tx.QueryRowContext(ctx, `SELECT m.kind,m.available_delta,m.wasted_delta,COALESCE(d.dish_id,'paneer') FROM stock_movements m LEFT JOIN dish_stock_movements d ON d.request_key=m.request_key WHERE m.request_key=$1`, key).Scan(&savedKind, &a, &w, &savedDish)
	if err == nil {
		if savedKind != kind || savedDish != id || (kind == "restock" && a != qty) || (kind == "waste" && w != qty) {
			return 409, nil
		}
		return 200, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 503, err
	}
	var available int
	if err = tx.QueryRowContext(ctx, `SELECT available FROM dish_inventory WHERE dish_id=$1`, id).Scan(&available); err != nil {
		return 503, err
	}
	if kind == "waste" {
		if available < qty {
			return 409, nil
		}
		a, w = -qty, qty
	} else {
		if available+qty > 1000 {
			return 409, nil
		}
		a, w = qty, 0
	}
	if _, err = tx.ExecContext(ctx, `UPDATE inventory SET available=available+$1,wasted=wasted+$2 WHERE id=1`, a, w); err != nil {
		return 503, err
	}
	if err = movement(ctx, tx, key, kind, nil, a, 0, 0, w); err != nil {
		return 503, err
	}
	if err = dishMovement(ctx, tx, key, id, kind, nil, a, 0, 0, w); err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 200, nil
}

func orderMovement(ctx context.Context, tx *sql.Tx, id int64, kind string, qty int) error {
	a, r, c := 0, 0, 0
	switch kind {
	case "reserve":
		a, r = -qty, qty
	case "release":
		a, r = qty, -qty
	case "consume":
		r, c = -qty, qty
	default:
		return errors.New("unknown movement")
	}
	if err := movement(ctx, tx, fmt.Sprintf("%s:%d", kind, id), kind, id, a, r, c, 0); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT dish_id,quantity FROM order_dishes WHERE order_id=$1 ORDER BY dish_id`, id)
	if err != nil {
		return err
	}
	type line struct {
		id  string
		qty int
	}
	var lines []line
	sum := 0
	for rows.Next() {
		var l line
		if err = rows.Scan(&l.id, &l.qty); err != nil {
			rows.Close()
			return err
		}
		lines = append(lines, l)
		sum += l.qty
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if sum != qty {
		return errors.New("order dish quantity mismatch")
	}
	for _, l := range lines {
		da, dr, dc := a*l.qty/qty, r*l.qty/qty, c*l.qty/qty
		if err = dishMovement(ctx, tx, fmt.Sprintf("%s:%d:%s", kind, id, l.id), l.id, kind, id, da, dr, dc, 0); err != nil {
			return err
		}
	}
	return nil
}
