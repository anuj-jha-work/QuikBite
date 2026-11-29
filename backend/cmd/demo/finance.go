package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// A simulated provider callback and its two balancing entries share a transaction.
// Repeated event IDs with identical contents are harmless, including after restart.
func postFinance(ctx context.Context, tx *sql.Tx, id string, order int64, kind string, amount int64) (bool, error) {
	var savedOrder, savedAmount int64
	var savedKind string
	err := tx.QueryRowContext(ctx, `SELECT order_id,kind,amount_minor FROM provider_events WHERE id=$1`, id).Scan(&savedOrder, &savedKind, &savedAmount)
	if err == nil {
		if savedOrder != order || savedKind != kind || savedAmount != amount {
			return false, errors.New("conflicting event identity")
		}
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if amount <= 0 {
		return false, errors.New("invalid amount")
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO provider_events(id,order_id,kind,amount_minor) VALUES($1,$2,$3,$4)`, id, order, kind, amount); err != nil {
		return false, err
	}
	signed := amount
	if kind == "refund" {
		signed = -signed
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ledger_entries(event_id,account,signed_minor) VALUES($1,'provider_cash',$2),($1,'customer_payments',-$2)`, id, signed)
	return true, err
}

func financeTotals(ctx context.Context, tx *sql.Tx, order int64) (captured, refunded int64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount_minor) FILTER(WHERE kind='capture'),0),COALESCE(sum(amount_minor) FILTER(WHERE kind='refund'),0) FROM provider_events WHERE order_id=$1`, order).Scan(&captured, &refunded)
	return
}

func (s *store) refund(ctx context.Context, id int64, key string, amount int64) (int, error) {
	if amount <= 0 || strings.TrimSpace(key) == "" || len(key) > 100 {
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
	err = tx.QueryRowContext(ctx, `SELECT status FROM orders WHERE id=$1`, id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return 404, nil
	}
	if err != nil {
		return 503, err
	}
	eventID := fmt.Sprintf("refund:%d:%s", id, key)
	var existing int64
	err = tx.QueryRowContext(ctx, `SELECT amount_minor FROM provider_events WHERE id=$1`, eventID).Scan(&existing)
	if err == nil {
		if amount != existing {
			return 409, nil
		}
		return 200, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 503, err
	}
	if state != "Delivered" {
		return 409, nil
	}
	captured, refunded, err := financeTotals(ctx, tx, id)
	if err != nil {
		return 503, err
	}
	if amount > captured-refunded {
		return 409, nil
	}
	if _, err = postFinance(ctx, tx, eventID, id, "refund", amount); err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 200, nil
}

func (s *store) replayCapture(ctx context.Context, id int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 503, err
	}
	defer tx.Rollback()
	if err = lockInventory(ctx, tx); err != nil {
		return 503, err
	}
	var total int64
	err = tx.QueryRowContext(ctx, `SELECT total::bigint*100 FROM orders WHERE id=$1`, id).Scan(&total)
	if errors.Is(err, sql.ErrNoRows) {
		return 404, nil
	}
	if err != nil {
		return 503, err
	}
	if _, err = postFinance(ctx, tx, fmt.Sprintf("capture:%d", id), id, "capture", total); err != nil {
		return 503, err
	}
	if err = tx.Commit(); err != nil {
		return 503, err
	}
	return 200, nil
}
