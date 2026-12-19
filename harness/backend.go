package harness

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"gorm.io/gorm"
)

// Stmt is one SQL statement with positional parameters.
type Stmt struct {
	SQL  string
	Args []any
}

// Backend is one opened target: a GORM handle plus transport capabilities.
type Backend struct {
	Name    string
	Dialect Dialect
	DB      *gorm.DB
	// Batch runs statements atomically when the transport offers it.
	// Nil means the driver exposes no atomic multi-statement API.
	Batch func(ctx context.Context, stmts []Stmt) error
	// BatchNote documents where Batch comes from, e.g. "d1sql.Client.Batch".
	BatchNote string
	// SchemaFile is the DDL file applied by ApplySchema.
	SchemaFile string
	// TxReject reports whether Begin is refused before the closure runs.
	TxReject bool
}

func (b *Backend) ApplySchema(ctx context.Context) error {
	data, err := os.ReadFile(b.SchemaFile)
	if err != nil {
		return fmt.Errorf("read schema: %w", err)
	}
	for _, stmt := range SplitSQL(string(data)) {
		if err := b.DB.WithContext(ctx).Exec(stmt).Error; err != nil {
			return fmt.Errorf("ddl failed: %.120s: %w", stmt, err)
		}
	}
	return nil
}

// SplitSQL splits a script on semicolons outside of single quotes.
func SplitSQL(script string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(script); i++ {
		c := script[i]
		switch {
		case c == '\'':
			if inQuote && i+1 < len(script) && script[i+1] == '\'' {
				cur.WriteByte(c)
				cur.WriteByte('\'')
				i++
				continue
			}
			inQuote = !inQuote
			cur.WriteByte(c)
		case c == ';' && !inQuote:
			s := strings.TrimSpace(cur.String())
			for strings.HasPrefix(s, "--") {
				if i := strings.IndexByte(s, '\n'); i >= 0 {
					s = strings.TrimSpace(s[i+1:])
				} else {
					s = ""
				}
			}
			if s != "" {
				out = append(out, s)
			}
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

func (b *Backend) Reset(ctx context.Context) error {
	for _, stmt := range []string{
		"DELETE FROM audit_events",
		"DELETE FROM appointments",
		"DELETE FROM lawyers",
		"DELETE FROM control",
	} {
		if err := b.DB.WithContext(ctx).Exec(stmt).Error; err != nil {
			return err
		}
	}
	for _, t := range []string{"type_probe", "int_probe", "mig_probe"} {
		_ = b.DB.WithContext(ctx).Exec("DELETE FROM " + t).Error
	}
	return nil
}

func (b *Backend) Count(ctx context.Context, table, where string, args ...any) (int64, error) {
	q := "SELECT COUNT(*) FROM " + table
	if where != "" {
		q += " WHERE " + where
	}
	var n int64
	err := b.DB.WithContext(ctx).Raw(q, args...).Scan(&n).Error
	return n, err
}

func RandHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buf)
}

func RandKey(prefix string) string { return prefix + "-" + RandHex(6) }
