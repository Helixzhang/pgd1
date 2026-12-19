// Package store is the only place in this service that writes SQL.
//
// It encodes the rules measured in the repository's AGENTS.md:
//
//   - the D1 backend has no interactive transactions, so a group of statements
//     that must land together goes through d1sql.Client.Batch, which is one
//     server-side transaction; GORM's Transaction is a no-op there;
//   - on PostgreSQL the same group runs inside a real transaction, so business
//     atomicity is identical on both backends;
//   - conflict outcomes are decided from the rows read back, never from driver
//     error types (D1 reports only some constraint kinds, and the message text
//     is backend specific);
//   - every statement is authored once with '?' placeholders; only the
//     placeholder style differs between backends.
package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	d1 "cnb.cool/114514n/D1Driver"
	"cnb.cool/114514n/D1Driver/d1sql"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Statuses are the two states an appointment can hold. There is no "pending":
// this service confirms a booking immediately, so a third state would be a
// branch nobody writes.
const (
	StatusConfirmed = "confirmed"
	StatusCancelled = "cancelled"
)

// Quote and newline byte values, named so the splitter below needs no escape
// sequences.
const (
	byteQuote   byte = 39
	byteNewline byte = 10
)

// Stmt is one statement with positional parameters.
type Stmt struct {
	SQL  string
	Args []any
}

// Batch runs statements so that either all of them take effect or none does.
type Batch func(ctx context.Context, stmts []Stmt) error

// Store owns the connection and the atomic-write primitive.
type Store struct {
	db    *gorm.DB
	batch Batch
	pg    bool
}

// Config selects a backend. D1 wins when both are set.
type Config struct {
	// PGDSN is the PostgreSQL DSN, used when D1 is nil.
	PGDSN string
	// D1 selects Cloudflare D1 through driver A (cnb.cool/114514n/D1Driver).
	D1 *d1sql.Config
	// Debug logs every statement.
	Debug bool
}

// Open connects without pinging: a D1 config is validated when the first
// connection is created, so callers that care should call Ping.
func Open(ctx context.Context, cfg Config) (*Store, error) {
	mode := logger.Silent
	if cfg.Debug {
		mode = logger.Info
	}
	gcfg := &gorm.Config{
		// Not a preference. Driver A's BeginTx returns a handle whose Commit and
		// Rollback both succeed without doing anything (measured: TX1, TX2), so
		// an implicit transaction looks atomic and is not. Statements that must
		// be atomic go through Batch.
		SkipDefaultTransaction: true,
		TranslateError:         true,
		Logger:                 logger.Default.LogMode(mode),
	}
	if cfg.D1 == nil {
		if cfg.PGDSN == "" {
			return nil, errors.New("store: PGDSN is required for the postgres backend")
		}
		db, err := gorm.Open(postgres.Open(cfg.PGDSN), gcfg)
		if err != nil {
			return nil, fmt.Errorf("store: open postgres: %w", err)
		}
		return &Store{db: db, pg: true, batch: pgBatch(db)}, nil
	}
	db, err := gorm.Open(d1.New(d1.Config{DBConfig: cfg.D1}), gcfg)
	if err != nil {
		return nil, fmt.Errorf("store: open d1: %w", err)
	}
	return &Store{db: db, batch: d1Batch(d1sql.NewClient(cfg.D1))}, nil
}

// d1Batch is one half of the two-code-point swap: one D1 batch is one
// server-side transaction (measured: TX4), which is the only multi-statement
// atomicity D1 offers.
func d1Batch(c *d1sql.Client) Batch {
	return func(ctx context.Context, stmts []Stmt) error {
		out := make([]d1sql.Statement, len(stmts))
		for i, s := range stmts {
			out[i] = d1sql.Statement{SQL: s.SQL, Params: s.Args}
		}
		return c.Batch(ctx, out)
	}
}

// pgBatch is the other half: the same statements inside a real PostgreSQL
// transaction, with the same rollback behaviour.
func pgBatch(db *gorm.DB) Batch {
	return func(ctx context.Context, stmts []Stmt) error {
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			for _, s := range stmts {
				if err := tx.Exec(s.SQL, s.Args...).Error; err != nil {
					return err
				}
			}
			return nil
		})
	}
}

// Backend names the active backend: "d1" or "pg".
func (s *Store) Backend() string {
	if s.pg {
		return "pg"
	}
	return "d1"
}

// Bind rewrites '?' placeholders to the backend's style. Statements in this
// package never contain a '?' inside a string literal, so a byte scan is exact.
func (s *Store) Bind(sql string) string {
	if !s.pg || !strings.Contains(sql, "?") {
		return sql
	}
	var b strings.Builder
	b.Grow(len(sql) + 8)
	n := 0
	for i := 0; i < len(sql); i++ {
		if sql[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteByte(sql[i])
	}
	return b.String()
}

// scan reads every row of one statement into dest.
func (s *Store) scan(ctx context.Context, stmt Stmt, dest any) error {
	return s.db.WithContext(ctx).Raw(s.Bind(stmt.SQL), stmt.Args...).Scan(dest).Error
}

// Ping checks that the backend is reachable.
func (s *Store) Ping(ctx context.Context) error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

// Close releases the pool.
func (s *Store) Close() error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// ApplySchema executes a DDL script statement by statement.
func (s *Store) ApplySchema(ctx context.Context, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("store: read schema: %w", err)
	}
	for _, stmt := range SplitSQL(string(data)) {
		if err := s.db.WithContext(ctx).Exec(s.Bind(stmt)).Error; err != nil {
			return fmt.Errorf("store: ddl failed: %.120s: %w", stmt, err)
		}
	}
	return nil
}

// SplitSQL splits a script on semicolons outside single quotes, dropping the
// empty pieces that trailing comments leave behind.
func SplitSQL(script string) []string {
	out := make([]string, 0, 8)
	start := 0
	inQuote := false
	for i := 0; i < len(script); i++ {
		c := script[i]
		switch {
		case c == byteQuote:
			inQuote = !inQuote
		case c == ';' && !inQuote:
			if s := trimStatement(script[start:i]); s != "" {
				out = append(out, s)
			}
			start = i + 1
		}
	}
	if s := trimStatement(script[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

// trimStatement drops surrounding space and leading comment lines, which
// drivers reject when they are sent as the statement body.
func trimStatement(s string) string {
	s = strings.TrimSpace(s)
	for strings.HasPrefix(s, "--") {
		i := strings.IndexByte(s, byteNewline)
		if i < 0 {
			return ""
		}
		s = strings.TrimSpace(s[i+1:])
	}
	return s
}

// isUniqueViolation reports whether err is a duplicate-key violation. It only
// chooses a fallback read path, never the business outcome.
func isUniqueViolation(err error) bool {
	var d1err *d1sql.D1Error
	if errors.As(err, &d1err) {
		return d1err.ConstraintKind() == d1sql.ConstraintUnique
	}
	var pgerr *pgconn.PgError
	if errors.As(err, &pgerr) {
		return pgerr.Code == "23505"
	}
	return false
}
