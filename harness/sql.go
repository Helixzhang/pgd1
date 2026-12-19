package harness

import "fmt"

type Dialect string

const (
	PG   Dialect = "pg"
	Lite Dialect = "sqlite"
)

func (d Dialect) Bind(n int) string {
	if d == PG {
		return fmt.Sprintf("$%d", n)
	}
	return "?"
}

// bookSQL is the slot-conflict insert from the task book: it only resolves
// slot collisions, idempotency is a separate read path.
func bookSQL(d Dialect) string {
	return fmt.Sprintf(`INSERT INTO appointments
 (id,lawyer_id,user_id,start_ms,status,idem_key,payload_hash)
VALUES (%s,%s,%s,%s,'confirmed',%s,%s)
ON CONFLICT (lawyer_id,start_ms)
WHERE status IN ('pending','confirmed')
DO NOTHING RETURNING id`,
		d.Bind(1), d.Bind(2), d.Bind(3), d.Bind(4), d.Bind(5), d.Bind(6))
}

func cancelSQL(d Dialect) string {
	return fmt.Sprintf(`UPDATE appointments SET status='cancelled'
WHERE id=%s AND user_id=%s AND status IN ('pending','confirmed')`,
		d.Bind(1), d.Bind(2))
}

func byIdemSQL(d Dialect) string {
	return fmt.Sprintf(`SELECT id,payload_hash,status FROM appointments
WHERE user_id=%s AND idem_key=%s`, d.Bind(1), d.Bind(2))
}

func activeCountSQL(d Dialect) string {
	return fmt.Sprintf(`SELECT COUNT(*) FROM appointments
WHERE lawyer_id=%s AND start_ms=%s AND status IN ('pending','confirmed')`,
		d.Bind(1), d.Bind(2))
}
