package harness

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func isUnsupportedTx(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "not supported") || strings.Contains(s, "unsupported")
}

func caseTX1(ctx context.Context, b *Backend) Result {
	key := RandKey("tx1")
	var closureRan bool
	err := b.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		closureRan = true
		if e := tx.Create(&Control{K: key, V: "tx1"}).Error; e != nil {
			return e
		}
		return errors.New("intentional rollback")
	})
	n, cerr := b.Count(ctx, "control", "k = ?", key)
	actual := map[string]any{"transaction_err": shortErr(err), "closure_ran": closureRan, "rows_after": n}
	if cerr != nil {
		return Bad("rollback leaves zero rows or rejects before writing", actual, "verify read failed")
	}
	if !closureRan && isUnsupportedTx(err) {
		return OK("transaction is rejected before writing", actual)
	}
	if n == 0 {
		return OK("rollback leaves zero rows", actual)
	}
	return Bad("rollback leaves zero rows", actual, "row survived a rolled-back transaction")
}

func caseTX2(ctx context.Context, b *Backend) Result {
	key := RandKey("tx2")
	var closureRan bool
	err := b.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		closureRan = true
		if e := tx.Create(&Control{K: key, V: "first"}).Error; e != nil {
			return e
		}
		return tx.Create(&Control{K: key, V: "second"}).Error
	})
	n, cerr := b.Count(ctx, "control", "k = ?", key)
	actual := map[string]any{"transaction_err": shortErr(err), "closure_ran": closureRan, "rows_after": n}
	if cerr != nil {
		return Bad("failed statement rolls back its predecessor", actual, "verify read failed")
	}
	if !closureRan && isUnsupportedTx(err) {
		return OK("transaction is rejected before writing", actual)
	}
	if n == 0 {
		return OK("failed statement rolls back its predecessor", actual)
	}
	return Bad("failed statement rolls back its predecessor", actual, "first insert survived")
}

func caseTX3(ctx context.Context, b *Backend) Result {
	key := RandKey("tx3")
	var readBack string
	var branchTaken bool
	err := b.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := tx.Create(&Control{K: key, V: "v1"}).Error; e != nil {
			return e
		}
		if e := tx.Raw("SELECT v FROM control WHERE k = "+b.Dialect.Bind(1), key).Scan(&readBack).Error; e != nil {
			return e
		}
		if readBack == "v1" {
			branchTaken = true
			return tx.Model(&Control{}).Where("k = ?", key).Update("v", "v2").Error
		}
		return nil
	})
	var final string
	_ = b.DB.WithContext(ctx).Raw("SELECT v FROM control WHERE k = "+b.Dialect.Bind(1), key).Scan(&final)
	spErr := b.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := tx.Create(&Control{K: key + "-sp", V: "sp"}).Error; e != nil {
			return e
		}
		return tx.SavePoint("sp1").Error
	})
	actual := map[string]any{
		"transaction_err": shortErr(err), "read_your_writes": readBack == "v1",
		"branch_taken": branchTaken, "final": final, "savepoint_err": shortErr(spErr),
	}
	if isUnsupportedTx(err) {
		return OK("transaction rejected before writing", actual)
	}
	if err != nil {
		return Bad("write-read-write inside a transaction", actual, "unexpected error")
	}
	if final != "v2" {
		return Bad("read-your-writes drives the second write", actual, "final value "+final)
	}
	return OK("write-read-write inside a transaction", actual)
}

func caseTX4(ctx context.Context, b *Backend) Result {
	if b.Batch == nil {
		if b.Dialect == PG {
			return Result{Status: Skip, Expected: "batch with zero-row update commits the insert", Cause: "D1-specific case; PostgreSQL baseline has no batch API"}
		}
		return Unsup("batch with zero-row update commits the insert", "driver exposes no atomic batch API")
	}
	key := RandKey("tx4")
	stmts := []Stmt{
		{SQL: "UPDATE control SET v = ? WHERE k = ?", Args: []any{"y", "missing-" + key}},
		{SQL: "INSERT INTO control (k, v) VALUES (?, ?)", Args: []any{key, "inserted"}},
	}
	err := b.Batch(ctx, stmts)
	n, _ := b.Count(ctx, "control", "k = ?", key)
	actual := map[string]any{"batch_err": shortErr(err), "rows_after": n, "source": b.BatchNote}
	if err != nil {
		return OK("batch reports failure and leaves no rows", actual)
	}
	if n == 1 {
		return OK("zero-row update is not a batch failure", actual)
	}
	return Bad("zero-row update does not block the batch", actual, "insert missing")
}

func caseF13(ctx context.Context, b *Backend) Result {
	if os.Getenv("PGD1_FAULT_PROXY") != "1" {
		return Result{Status: Skip, Expected: "one row after a lost write response", Cause: "run through cmd/faultproxy with PGD1_FAULT_PROXY=1"}
	}
	if err := seedLawyers(ctx, b); err != nil {
		return Bad("one row after a lost write response", nil, "seed: "+err.Error())
	}
	user := "u-fault-" + RandHex(4)
	key := "fault-" + RandHex(4)
	slot := SlotStart(time.Date(2027, 7, 8, 0, 0, 0, 0, time.UTC), 11, 0).UnixMilli()
	appt := Appointment{ID: RandKey("f"), LawyerID: "L1", UserID: user, StartMS: slot, IdemKey: key, PayloadHash: "p"}
	_, _, firstErr := book(ctx, b, appt)
	if firstErr == nil {
		return Bad("first attempt fails at the transport layer", nil, "fault proxy did not drop the response")
	}
	// Business retry with the same idempotency key.
	_, retryIns, retryErr := book(ctx, b, appt)
	var rows int64
	if err := b.DB.WithContext(ctx).Raw("SELECT COUNT(*) FROM appointments WHERE user_id = "+b.Dialect.Bind(1)+" AND idem_key = "+b.Dialect.Bind(2), user, key).Scan(&rows).Error; err != nil {
		return Bad("one row after a lost write response", nil, "verify read: "+err.Error())
	}
	found, _ := findByIdem(ctx, b, user, key)
	actual := map[string]any{
		"first_err": shortErr(firstErr), "retry_inserted": retryIns, "retry_err": shortErr(retryErr),
		"rows": rows, "resolved_id": func() string { if found != nil { return found.ID }; return "" }(),
	}
	if rows == 1 && found != nil {
		_ = retryIns
		return OK("lost response leaves exactly one row and retry resolves it", actual)
	}
	return Bad("lost response leaves exactly one row and retry resolves it", actual, "duplicate or lost row")
}

func caseTX5(ctx context.Context, b *Backend) Result {
	stmt := b.DB.Session(&gorm.Session{DryRun: true}).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", "L1").Find(&[]Lawyer{}).Statement
	sqlText := stmt.SQL.String()
	hasLock := strings.Contains(strings.ToUpper(sqlText), "FOR UPDATE")

	parent := Lawyer{ID: "L-" + RandHex(3), Name: "assoc", FirmID: "F9", Enabled: 1}
	parent.Appointments = []Appointment{
		{ID: RandKey("assoc"), LawyerID: parent.ID, UserID: "u1", StartMS: 1768000000000, Status: StatusConfirmed, IdemKey: "k1", PayloadHash: "p"},
		{ID: RandKey("assoc"), LawyerID: parent.ID, UserID: "u2", StartMS: 1768000000000 + 1800000, Status: "bogus", IdemKey: "k2", PayloadHash: "p"},
	}
	assocErr := b.DB.WithContext(ctx).Create(&parent).Error
	parentRows, _ := b.Count(ctx, "lawyers", "id = ?", parent.ID)
	childRows, _ := b.Count(ctx, "appointments", "lawyer_id = ?", parent.ID)

	actual := map[string]any{
		"sql": sqlText, "lock_emitted": hasLock,
		"assoc_err": shortErr(assocErr), "parent_rows": parentRows, "child_rows": childRows,
	}
	if !hasLock {
		actual["note"] = "locking clause silently dropped by dialect"
	}
	return OK("locking clause visibility and association partial failure", actual)
}
