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
	Kind                                  string
	Available, Reserved, Consumed, Wasted int
	At                                    time.Time
}

func movement(ctx context.Context, tx *sql.Tx, key, kind string, order any, a, r, c, w int) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO stock_movements(request_key,order_id,kind,available_delta,reserved_delta,consumed_delta,wasted_delta) VALUES($1,$2,$3,$4,$5,$6,$7)`, key, order, kind, a, r, c, w)
	return err
}

func (s *store) adjustStock(ctx context.Context, key, kind string, qty int) (int, error) {
	if strings.TrimSpace(key) == "" || len(key) > 100 || qty < 1 || qty > 100 || (kind != "restock" && kind != "waste") {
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
	var savedKind string
	var a, w int
	err = tx.QueryRowContext(ctx, `SELECT kind,available_delta,wasted_delta FROM stock_movements WHERE request_key=$1`, key).Scan(&savedKind, &a, &w)
	if err == nil {
		if savedKind != kind || (kind == "restock" && a != qty) || (kind == "waste" && w != qty) {
			return 409, nil
		}
		return 200, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 503, err
	}
	var available int
	if err = tx.QueryRowContext(ctx, `SELECT available FROM inventory WHERE id=1`).Scan(&available); err != nil {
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
	return movement(ctx, tx, fmt.Sprintf("%s:%d", kind, id), kind, id, a, r, c, 0)
}
