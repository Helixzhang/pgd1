package harness

import (
	"context"
	"time"
)

// Status values used in cases.jsonl.
const (
	Pass        = "PASS"
	Fail        = "FAIL"
	Unsupported = "UNSUPPORTED"
	Blocked     = "BLOCKED"
	Skip        = "SKIP"
	NotRun      = "NOT_RUN"
)

type Result struct {
	Status     string
	Expected   string
	Actual     any
	Cause      string
	RowsBefore *int64
	RowsAfter  *int64
	Attempts   *int
	Extra      map[string]any
}

func OK(expected string, actual any) Result {
	return Result{Status: Pass, Expected: expected, Actual: actual}
}

func Bad(expected string, actual any, cause string) Result {
	return Result{Status: Fail, Expected: expected, Actual: actual, Cause: cause}
}

func Unsup(expected, cause string) Result {
	return Result{Status: Unsupported, Expected: expected, Cause: cause}
}

func BlockedBy(cause string) Result { return Result{Status: Blocked, Cause: cause} }

type Case struct {
	ID    string
	Title string
	Run   func(ctx context.Context, b *Backend) Result
}

type Meta struct {
	RunID     string `json:"run_id"`
	Candidate string `json:"candidate"`
	Version   string `json:"version"`
	Variant   string `json:"variant"`
	Path      string `json:"path"`
	DBAlias   string `json:"db_alias"`
	Remote    bool   `json:"remote_verified"`
}

type Record struct {
	Meta
	CaseID       string         `json:"case_id"`
	Expected     string         `json:"expected"`
	Actual       any            `json:"actual"`
	RowsBefore   *int64         `json:"observed_rows_before"`
	RowsAfter    *int64         `json:"observed_rows_after"`
	DurationMS   float64        `json:"duration_ms"`
	Attempts     *int           `json:"attempts"`
	Status       string         `json:"status"`
	EvidenceFile string         `json:"evidence_file"`
	Cause        string         `json:"cause"`
	Extra        map[string]any `json:"extra,omitempty"`
	When         string         `json:"when"`
}

func RunAll(ctx context.Context, b *Backend, only map[string]bool) []Record {
	var recs []Record
	for _, c := range allCases() {
		if len(only) > 0 && !only[c.ID] {
			continue
		}
		if err := b.Reset(ctx); err != nil {
			// isolation is best effort: cases create their own fixtures
			_ = err
		}
		start := time.Now()
		res := c.Run(ctx, b)
		recs = append(recs, Record{
			CaseID: c.ID, Expected: res.Expected, Actual: res.Actual,
			RowsBefore: res.RowsBefore, RowsAfter: res.RowsAfter,
			DurationMS: float64(time.Since(start).Microseconds()) / 1000,
			Attempts: res.Attempts, Status: res.Status, Cause: res.Cause,
			Extra: res.Extra, When: time.Now().UTC().Format(time.RFC3339),
		})
	}
	return recs
}

func allCases() []Case {
	return []Case{
		{"F01", "control nonce round-trip", caseF01},
		{"F02", "AutoMigrate twice plus column/index", caseF02},
		{"F03", "GORM CRUD semantics", caseF03},
		{"F04", "type fidelity round-trip", caseF04},
		{"F05", "int64 boundaries", caseF05},
		{"F06", "queries: join/preload/page/like/in", caseF06},
		{"F07", "constraint error classes", caseF07},
		{"F08", "bind parameter limits", caseF08},
		{"F09", "appointment business flow", caseF09},
		{"F11", "50-way slot race and idempotency", caseF11},
		{"TX1", "transaction rollback", caseTX1},
		{"TX2", "transaction partial failure", caseTX2},
		{"TX3", "read-your-writes in tx", caseTX3},
		{"TX4", "batch with zero-row update", caseTX4},
		{"TX5", "locking clause and association", caseTX5},
		{"F13", "lost write response and retry", caseF13},
	}
}
