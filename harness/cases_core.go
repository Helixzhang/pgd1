package harness

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ---- shared business helpers -------------------------------------------

type idemRow struct {
	ID          string
	PayloadHash string
	Status      string
}

func seedLawyers(ctx context.Context, b *Backend) error {
	for _, l := range []Lawyer{
		{ID: "L1", Name: "李律师", FirmID: "F1", Enabled: 1},
		{ID: "L2", Name: "王律师", FirmID: "F2", Enabled: 1},
	} {
		if err := b.DB.WithContext(ctx).Create(&l).Error; err != nil {
			return err
		}
	}
	return nil
}

// book executes the slot-conditional insert of the task book.
// inserted=false means the slot was taken (zero rows), not an error.
func book(ctx context.Context, b *Backend, a Appointment) (string, bool, error) {
	row := b.DB.WithContext(ctx).Raw(bookSQL(b.Dialect),
		a.ID, a.LawyerID, a.UserID, a.StartMS, a.IdemKey, a.PayloadHash).Row()
	var id string
	err := row.Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

func findByIdem(ctx context.Context, b *Backend, user, key string) (*idemRow, error) {
	var rows []idemRow
	if err := b.DB.WithContext(ctx).Raw(byIdemSQL(b.Dialect), user, key).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

func cancel(ctx context.Context, b *Backend, id, user string) (int64, error) {
	res := b.DB.WithContext(ctx).Exec(cancelSQL(b.Dialect), id, user)
	return res.RowsAffected, res.Error
}

func activeCount(ctx context.Context, b *Backend, lawyer string, startMS int64) (int64, error) {
	var n int64
	err := b.DB.WithContext(ctx).Raw(activeCountSQL(b.Dialect), lawyer, startMS).Scan(&n).Error
	return n, err
}

func hashOf(parts ...string) string { return sha256Sum(strings.Join(parts, "|")) }

func shortErr(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

// ---- cases --------------------------------------------------------------

func caseF01(ctx context.Context, b *Backend) Result {
	k := RandKey("nonce")
	v := RandHex(16)
	if err := b.DB.WithContext(ctx).Create(&Control{K: k, V: v}).Error; err != nil {
		return Bad("control row persists", nil, "insert: "+err.Error())
	}
	var raw string
	if err := b.DB.WithContext(ctx).Raw("SELECT v FROM control WHERE k = "+b.Dialect.Bind(1), k).Scan(&raw).Error; err != nil {
		return Bad("independent read returns the nonce", nil, "read: "+err.Error())
	}
	if raw != v {
		return Bad("independent read returns the nonce", raw, "value mismatch")
	}
	return OK("independent read returns the nonce", map[string]any{"nonce_sha": hashOf(v)[:16], "value_len": len(raw)})
}

type migProbe struct {
	ID   string  `gorm:"column:id;primaryKey"`
	Note *string `gorm:"column:note"`
	N    int     `gorm:"column:n"`
}

func (migProbe) TableName() string { return "mig_probe" }

type migProbeV2 struct {
	ID    string  `gorm:"column:id;primaryKey"`
	Note  *string `gorm:"column:note"`
	N     int     `gorm:"column:n"`
	Extra string  `gorm:"column:extra;index:idx_migprobe_extra"`
}

func (migProbeV2) TableName() string { return "mig_probe" }

func caseF02(ctx context.Context, b *Backend) Result {
	m := b.DB.WithContext(ctx).Migrator()
	_ = m.DropTable("mig_probe")
	if err := b.DB.WithContext(ctx).AutoMigrate(&migProbe{}); err != nil {
		return Bad("AutoMigrate twice is idempotent", nil, "first: "+err.Error())
	}
	note := "keep"
	if err := b.DB.WithContext(ctx).Create(&migProbe{ID: "m1", Note: &note, N: 7}).Error; err != nil {
		return Bad("AutoMigrate twice is idempotent", nil, "seed: "+err.Error())
	}
	if err := b.DB.WithContext(ctx).AutoMigrate(&migProbe{}); err != nil {
		return Bad("AutoMigrate twice is idempotent", nil, "second: "+err.Error())
	}
	n, err := b.Count(ctx, "mig_probe", "id = ?", "m1")
	if err != nil || n != 1 {
		return Bad("second AutoMigrate keeps rows", n, fmt.Sprintf("count err=%v", err))
	}
	if err := m.AddColumn(&migProbeV2{}, "extra"); err != nil {
		return Unsup("add nullable column via migrator", "AddColumn: "+err.Error())
	}
	if !m.HasColumn(&migProbeV2{}, "extra") {
		return Bad("column visible after AddColumn", false, "HasColumn=false")
	}
	var extra sql.NullString
	if err := b.DB.WithContext(ctx).Raw("SELECT extra FROM mig_probe WHERE id = "+b.Dialect.Bind(1), "m1").Scan(&extra).Error; err != nil {
		return Bad("new column readable on existing row", nil, err.Error())
	}
	idxErr := m.CreateIndex(&migProbeV2{}, "idx_migprobe_extra")
	hasIdx := m.HasIndex(&migProbeV2{}, "idx_migprobe_extra")
	return OK("second migrate keeps data, column applied", map[string]any{
		"rows": n, "index_err": shortErr(idxErr), "has_index": hasIdx, "extra_value": extra.String,
	})
}

func caseF03(ctx context.Context, b *Backend) Result {
	if err := seedLawyers(ctx, b); err != nil {
		return Bad("CRUD matches GORM semantics", nil, "seed: "+err.Error())
	}
	var got Lawyer
	if err := b.DB.WithContext(ctx).First(&got, "id = ?", "L1").Error; err != nil {
		return Bad("First finds seeded row", nil, err.Error())
	}
	if got.Name != "李律师" || got.Enabled != 1 {
		return Bad("First returns stored values", got, "value mismatch")
	}
	list := []Lawyer{}
	if err := b.DB.WithContext(ctx).Where("enabled = ?", 1).Order("id").Find(&list).Error; err != nil || len(list) != 2 {
		return Bad("Find returns both lawyers", len(list), fmt.Sprintf("err=%v", err))
	}
	res := b.DB.WithContext(ctx).Model(&Lawyer{}).Where("id = ?", "L2").Updates(map[string]any{"enabled": 0})
	if res.Error != nil || res.RowsAffected != 1 {
		return Bad("map update writes zero value", res.RowsAffected, fmt.Sprint(res.Error))
	}
	var l2 Lawyer
	if err := b.DB.WithContext(ctx).First(&l2, "id = ?", "L2").Error; err != nil || l2.Enabled != 0 {
		return Bad("false/0 update persisted", l2, fmt.Sprint(err))
	}
	cnt, err := b.Count(ctx, "lawyers", "")
	if err != nil || cnt != 2 {
		return Bad("Count sees two rows", cnt, fmt.Sprint(err))
	}
	if err := b.DB.WithContext(ctx).Delete(&Lawyer{}, "id = ?", "L2").Error; err != nil {
		return Bad("Delete removes row", nil, err.Error())
	}
	var missing Lawyer
	err = b.DB.WithContext(ctx).First(&missing, "id = ?", "L2").Error
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return Bad("First on deleted row is ErrRecordNotFound", fmt.Sprintf("%T %v", err, err), "unexpected error class")
	}
	var empty []Lawyer
	if err := b.DB.WithContext(ctx).Where("id = ?", "nope").Find(&empty).Error; err != nil || len(empty) != 0 {
		return Bad("empty Find is not an error", len(empty), fmt.Sprint(err))
	}
	return OK("CRUD semantics match", map[string]any{"deleted_missing": errors.Is(err, gorm.ErrRecordNotFound)})
}

type typeProbe struct {
	ID        string    `gorm:"column:id;primaryKey"`
	Txt       string    `gorm:"column:txt"`
	JS        string    `gorm:"column:js"`
	Active    bool      `gorm:"column:active"`
	At        time.Time `gorm:"column:at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

func (typeProbe) TableName() string { return "type_probe" }

func caseF04(ctx context.Context, b *Backend) Result {
	if err := b.DB.WithContext(ctx).AutoMigrate(&typeProbe{}); err != nil {
		return Bad("typed values round-trip", nil, "automigrate: "+err.Error())
	}
	at := time.Date(2027, 3, 4, 5, 6, 7, 120000000, time.UTC)
	in := typeProbe{
		ID: RandKey("t"), Txt: "中文🙂 'quote' \"dq\" ?\nline2", JS: `{"a":1,"b":"🙂"}`,
		Active: true, At: at, UpdatedAt: at,
	}
	if err := b.DB.WithContext(ctx).Create(&in).Error; err != nil {
		return Bad("typed values round-trip", nil, "insert: "+err.Error())
	}
	tid := in.ID
	var out typeProbe
	if err := b.DB.WithContext(ctx).First(&out, "id = ?", tid).Error; err != nil {
		return Bad("typed values round-trip", nil, "read: "+err.Error())
	}
	diffs := []string{}
	if out.Txt != in.Txt {
		diffs = append(diffs, fmt.Sprintf("txt %q != %q", out.Txt, in.Txt))
	}
	if out.JS != in.JS {
		diffs = append(diffs, "json mismatch")
	}
	if out.Active != in.Active {
		diffs = append(diffs, "bool mismatch")
	}
	if !out.At.Equal(at) {
		diffs = append(diffs, "time "+out.At.Format(time.RFC3339Nano)+" != "+at.Format(time.RFC3339Nano))
	}
	if len(diffs) > 0 {
		return Bad("typed values round-trip", diffs, "fidelity loss")
	}
	return OK("typed values round-trip", map[string]any{"at": out.At.Format(time.RFC3339Nano)})
}

type intProbe struct {
	ID string `gorm:"column:id;primaryKey"`
	V  int64  `gorm:"column:v"`
}

func (intProbe) TableName() string { return "int_probe" }

func caseF05(ctx context.Context, b *Backend) Result {
	if err := b.DB.WithContext(ctx).AutoMigrate(&intProbe{}); err != nil {
		return Bad("int64 boundaries survive", nil, "automigrate: "+err.Error())
	}
	vals := map[string]int64{
		"i53m1": 1<<53 - 1,
		"i53":   1 << 53,
		"i53p1": 1<<53 + 1,
		"imax":  math.MaxInt64,
	}
	bad := map[string]any{}
	for name, v := range vals {
		id := name + "-" + RandHex(4)
		err := b.DB.WithContext(ctx).Create(&intProbe{ID: id, V: v}).Error
		if err != nil {
			bad[id] = "insert rejected: " + shortErr(err)
			continue
		}
		var got intProbe
		if err := b.DB.WithContext(ctx).First(&got, "id = ?", id).Error; err != nil {
			bad[id] = "read: " + shortErr(err)
			continue
		}
		if got.V != v {
			bad[id] = fmt.Sprintf("round-trip %d -> %d", v, got.V)
		}
	}
	if len(bad) > 0 {
		return Bad("all int64 boundaries exact", bad, "precision or rejection")
	}
	return OK("all int64 boundaries exact", map[string]any{"max": math.MaxInt64})
}



func caseF06(ctx context.Context, b *Backend) Result {
	if err := seedF06(ctx, b); err != nil {
		return Bad("query semantics match", nil, "seed: "+err.Error())
	}
	lawyers := []Lawyer{}
	if err := b.DB.WithContext(ctx).Find(&lawyers).Error; err != nil {
		return Bad("query semantics match", nil, err.Error())
	}
	page := []Appointment{}
	if err := b.DB.WithContext(ctx).Order("start_ms asc, id asc").Limit(5).Offset(2).Find(&page).Error; err != nil {
		return Bad("stable pagination", nil, err.Error())
	}
	like := []Lawyer{}
	if err := b.DB.WithContext(ctx).Where("name LIKE ?", "%李%").Find(&like).Error; err != nil || len(like) == 0 {
		return Bad("LIKE on Chinese text", len(like), fmt.Sprint(err))
	}
	in := []Appointment{}
	if err := b.DB.WithContext(ctx).Where("status IN ?", []string{StatusConfirmed}).Limit(7).Find(&in).Error; err != nil {
		return Bad("IN binding", nil, err.Error())
	}
	type groupRow struct {
		LawyerID string
		N        int64
	}
	groups := []groupRow{}
	if err := b.DB.WithContext(ctx).Model(&Appointment{}).
		Select("lawyer_id, COUNT(*) AS n").Group("lawyer_id").Order("lawyer_id").Scan(&groups).Error; err != nil {
		return Bad("GROUP BY count", nil, err.Error())
	}
	preloaded := []Lawyer{}
	if err := b.DB.WithContext(ctx).Preload("Appointments").Find(&preloaded).Error; err != nil {
		return Bad("Preload associations", "preload failed: "+err.Error(), "association load")
	}
	joined := []struct {
		ID   string
		Name string
	}{}
	if err := b.DB.WithContext(ctx).Table("appointments a").
		Select("a.id AS id, l.name AS name").
		Joins("JOIN lawyers l ON l.id = a.lawyer_id").Limit(5).Scan(&joined).Error; err != nil {
		return Bad("explicit join", nil, err.Error())
	}
	return OK("query semantics match", map[string]any{
		"page_len": len(page), "like_len": len(like), "in_len": len(in),
		"groups": groups, "preloaded_lawyers": len(preloaded), "join_len": len(joined),
	})
}

func errClass(err error) string {
	switch {
	case err == nil:
		return "nil"
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return "duplicated_key"
	case errors.Is(err, gorm.ErrForeignKeyViolated):
		return "fk_violated"
	case errors.Is(err, gorm.ErrCheckConstraintViolated):
		return "check_violated"
	case errors.Is(err, gorm.ErrRecordNotFound):
		return "not_found"
	default:
		return "other"
	}
}

func caseF07(ctx context.Context, b *Backend) Result {
	if err := seedLawyers(ctx, b); err != nil {
		return Bad("constraint errors are distinguishable", nil, "seed: "+err.Error())
	}
	classes := map[string]string{}
	err := b.DB.WithContext(ctx).Create(&Lawyer{ID: "L1", Name: "dup", FirmID: "F1", Enabled: 1}).Error
	classes["pk_duplicate"] = errClass(err) + ": " + shortErr(err)

	_, _, err = book(ctx, b, Appointment{
		ID: RandKey("a"), LawyerID: "L1", UserID: "u-constraint", StartMS: 1767225600000,
		IdemKey: "constraint-key", PayloadHash: "h1",
	})
	classes["seed_book"] = errClass(err) + ": " + shortErr(err)
	_, _, err = book(ctx, b, Appointment{
		ID: RandKey("a"), LawyerID: "L1", UserID: "u-constraint", StartMS: 1767225600000 + 1800000,
		IdemKey: "constraint-key", PayloadHash: "h2",
	})
	classes["unique_idem"] = errClass(err) + ": " + shortErr(err)

	_, _, err = book(ctx, b, Appointment{
		ID: RandKey("a"), LawyerID: "L-ghost", UserID: "u-fk", StartMS: 1767225600000 + 3600000,
		IdemKey: "fk-key", PayloadHash: "h3",
	})
	classes["fk_violation"] = errClass(err) + ": " + shortErr(err)

	err = b.DB.WithContext(ctx).Exec("INSERT INTO control (k, v) VALUES (?, NULL)", "null-"+RandHex(3)).Error
	classes["not_null"] = errClass(err) + ": " + shortErr(err)

	distinct := map[string]bool{}
	for k, v := range classes {
		if k == "seed_book" {
			continue
		}
		distinct[v] = true
	}
	actual := map[string]any{"classes": classes, "distinct_classes": len(distinct)}
	if len(distinct) < 4 {
		return Bad("constraint errors are distinguishable", actual, "constraints collapse into one indistinguishable error")
	}
	return OK("constraint errors are distinguishable", actual)
}

func caseF08(ctx context.Context, b *Backend) Result {
	out := map[string]any{}
	for _, n := range []int{99, 100, 101} {
		phs := make([]string, n)
		args := make([]any, n)
		for i := range phs {
			phs[i] = b.Dialect.Bind(i + 1)
			args[i] = fmt.Sprintf("k-%d", i)
		}
		q := "SELECT COUNT(*) FROM control WHERE k IN (" + strings.Join(phs, ",") + ")"
		var cnt int64
		err := b.DB.WithContext(ctx).Raw(q, args...).Scan(&cnt).Error
		out[fmt.Sprint(n)] = map[string]any{"err": shortErr(err), "count": cnt}
	}
	return OK("parameter limits observable", out)
}

func caseF09(ctx context.Context, b *Backend) Result {
	if err := seedLawyers(ctx, b); err != nil {
		return Bad("first booking succeeds", nil, "seed: "+err.Error())
	}
	lawyer := "L1"
	slot := SlotStart(time.Date(2027, 5, 6, 0, 0, 0, 0, time.UTC), 9, 0).UnixMilli()
	user := "u-" + RandHex(4)
	key := RandKey("idem")
	steps := map[string]any{}

	mk := func(id, uname, k, payload string) Appointment {
		return Appointment{ID: id, LawyerID: lawyer, UserID: uname, StartMS: slot, IdemKey: k, PayloadHash: payload}
	}

	id1, ins, err := book(ctx, b, mk(RandKey("a"), user, key, "p1"))
	steps["book"] = map[string]any{"inserted": ins, "id": id1, "err": shortErr(err)}
	if err != nil || !ins {
		return Bad("first booking succeeds", steps, "booking failed")
	}

	found, err := findByIdem(ctx, b, user, key)
	steps["idem_lookup"] = map[string]any{"found": found != nil, "err": shortErr(err)}
	if err != nil || found == nil || found.ID != id1 {
		return Bad("idempotent replay finds original row", steps, "lookup mismatch")
	}

	againID, againIns, err := book(ctx, b, mk(RandKey("a"), user, key, "p1"))
	steps["replay"] = map[string]any{"inserted": againIns, "id": againID, "err": shortErr(err)}
	afterReplay, _ := findByIdem(ctx, b, user, key)
	if againIns {
		return Bad("replay does not insert", steps, "duplicate row inserted")
	}
	if afterReplay == nil || afterReplay.ID != id1 {
		return Bad("replay resolves to original", steps, "original row missing")
	}

	diffID, diffIns, diffErr := book(ctx, b, mk(RandKey("a"), user, key, "p2"))
	steps["same_key_other_payload"] = map[string]any{"inserted": diffIns, "id": diffID, "err": shortErr(diffErr)}
	conflict, _ := findByIdem(ctx, b, user, key)
	if conflict != nil && conflict.PayloadHash != "p1" {
		return Bad("different payload does not overwrite", steps, "payload hash changed")
	}

	cnt, _ := cancel(ctx, b, id1, "intruder")
	steps["cancel_by_other_user"] = cnt
	if cnt != 0 {
		return Bad("foreign user cannot cancel", steps, "cancel changed rows")
	}

	cnt, err = cancel(ctx, b, id1, user)
	steps["cancel_owner"] = cnt
	if err != nil || cnt != 1 {
		return Bad("owner cancels active booking", steps, "cancel failed")
	}

	active, _ := activeCount(ctx, b, lawyer, slot)
	steps["active_after_cancel"] = active
	if active != 0 {
		return Bad("cancel frees the slot", steps, "slot still occupied")
	}

	rebookID, rebookIns, rebookErr := book(ctx, b, mk(RandKey("a"), user, "rebook-"+RandHex(3), "p3"))
	steps["rebook_new_key"] = map[string]any{"inserted": rebookIns, "id": rebookID, "err": shortErr(rebookErr)}
	if rebookErr != nil || !rebookIns {
		return Bad("new key can rebook cancelled slot", steps, "rebook failed")
	}

	oldReplayID, oldReplayIns, oldReplayErr := book(ctx, b, mk(RandKey("a"), user, key, "p1"))
	steps["old_key_replay_after_cancel"] = map[string]any{"inserted": oldReplayIns, "id": oldReplayID, "err": shortErr(oldReplayErr)}
	if oldReplayIns && oldReplayID != "" {
		return Bad("old cancelled key does not revive", steps, "cancelled key created a row")
	}

	otherLawyerID, otherIns, otherErr := book(ctx, b, Appointment{
		ID: RandKey("a"), LawyerID: "L2", UserID: "u-other", StartMS: slot, IdemKey: "other-" + RandHex(3), PayloadHash: "p4",
	})
	steps["same_slot_other_lawyer"] = map[string]any{"inserted": otherIns, "id": otherLawyerID, "err": shortErr(otherErr)}
	if otherErr != nil || !otherIns {
		return Bad("other lawyer can take the same wall-clock slot", steps, "cross-lawyer booking failed")
	}

	finalActive, _ := activeCount(ctx, b, lawyer, slot)
	steps["final_active"] = finalActive
	return OK("business flow holds: one active row per lawyer slot", steps)
}

func seedF06(ctx context.Context, b *Backend) error {
	if err := seedLawyers(ctx, b); err != nil {
		return err
	}
	base := SlotStart(time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC), 9, 0).UnixMilli()
	for i := 0; i < 12; i++ {
		a := Appointment{
			ID: fmt.Sprintf("f06-%02d", i), LawyerID: "L1", UserID: fmt.Sprintf("u-%02d", i),
			StartMS: base + int64(i)*1800000, Status: StatusConfirmed,
			IdemKey: fmt.Sprintf("k-%02d", i), PayloadHash: "p",
		}
		if i%4 == 3 {
			a.LawyerID = "L2"
		}
		if err := b.DB.WithContext(ctx).Create(&a).Error; err != nil {
			return err
		}
	}
	return nil
}
