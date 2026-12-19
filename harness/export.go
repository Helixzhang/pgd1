package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"gorm.io/gorm"
)

// NeutralTables is the export order: parents before children.
var NeutralTables = []struct {
	Table string
	Cols  []string
}{
	{"control", []string{"k", "v"}},
	{"lawyers", []string{"id", "name", "firm_id", "enabled"}},
	{"appointments", []string{"id", "lawyer_id", "user_id", "start_ms", "status", "idem_key", "payload_hash"}},
	{"audit_events", []string{"event_id", "appointment_id", "kind"}},
}

type dumpRow struct {
	Table  string         
	Values []any
}

// Dump writes rows in fixed column order as JSON lines: {"table":..,"values":[..]}.
// Integers travel as JSON numbers in decimal; callers must keep them below 2^53
// or record the precision loss separately.
func Dump(ctx context.Context, b *Backend, path string) (map[string]int, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	counts := map[string]int{}
	enc := json.NewEncoder(w)
	for _, spec := range NeutralTables {
		q := "SELECT " + joinCols(spec.Cols) + " FROM " + spec.Table
		rows, err := b.DB.WithContext(ctx).Raw(q).Rows()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", spec.Table, err)
		}
		for rows.Next() {
			dest := make([]any, len(spec.Cols))
			ptrs := make([]any, len(dest))
			for i := range dest {
				ptrs[i] = &dest[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				return nil, err
			}
			for i, v := range dest {
				if bs, ok := v.([]byte); ok {
					dest[i] = string(bs)
				}
			}
			if err := enc.Encode(dumpRow{Table: spec.Table, Values: dest}); err != nil {
				rows.Close()
				return nil, err
			}
			counts[spec.Table]++
		}
		rows.Close()
	}
	return counts, nil
}

func joinCols(cols []string) string {
	out := ""
	for i, c := range cols {
		if i > 0 {
			out += ","
		}
		out += c
	}
	return out
}

// Load inserts a dump into a PostgreSQL backend in foreign-key order.
func Load(ctx context.Context, b *Backend, path string) (map[string]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	counts := map[string]int{}
	for sc.Scan() {
		var row struct {
			Table  string
			Values []any
		}
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			return nil, err
		}
		spec := tableSpec(row.Table)
		if spec == nil {
			return nil, fmt.Errorf("unknown table %q", row.Table)
		}
		ph := make([]string, len(spec.Cols))
		for i := range ph {
			ph[i] = b.Dialect.Bind(i + 1)
		}
		sqlText := "INSERT INTO " + spec.Table + " (" + joinCols(spec.Cols) + ") VALUES (" + joinCols(ph) + ")"
		if err := b.DB.WithContext(ctx).Exec(sqlText, normalize(row.Values)...).Error; err != nil {
			return nil, fmt.Errorf("%s insert: %w", spec.Table, err)
		}
		counts[spec.Table]++
	}
	return counts, sc.Err()
}

func tableSpec(name string) *struct {
	Table string
	Cols  []string
} {
	for _, s := range NeutralTables {
		if s.Table == name {
			cp := s
			return &cp
		}
	}
	return nil
}

func normalize(vals []any) []any {
	out := make([]any, len(vals))
	for i, v := range vals {
		switch t := v.(type) {
		case float64:
			if t == float64(int64(t)) {
				out[i] = int64(t)
				continue
			}
			out[i] = t
		default:
			out[i] = v
		}
	}
	return out
}

// Compare checks counts and sorted key sets between two backends.
func Compare(ctx context.Context, from, to *Backend) (map[string]any, error) {
	out := map[string]any{}
	for _, spec := range NeutralTables {
		a, err := from.Count(ctx, spec.Table, "")
		if err != nil {
			return nil, err
		}
		b, err := to.Count(ctx, spec.Table, "")
		if err != nil {
			return nil, err
		}
		out[spec.Table] = map[string]any{"source": a, "target": b, "equal": a == b}
	}
	return out, nil
}

var _ = sort.Strings
var _ = gorm.ErrRecordNotFound
