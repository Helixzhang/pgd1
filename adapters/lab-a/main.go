package main

import (
	"context"
	"os"

	d1 "cnb.cool/114514n/D1Driver"
	"cnb.cool/114514n/D1Driver/d1sql"
	"github.com/Helixzhang/pgd1/harness"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() {
	open := func(dsn string) (*harness.Backend, error) {
		cfg := &d1sql.Config{
			AccountID:  os.Getenv("LAB_ACCOUNT"),
			APIToken:   os.Getenv("LAB_TOKEN"),
			DatabaseID: os.Getenv("LAB_DB"),
			APIURL:     os.Getenv("LAB_API_URL"),
			Retries:    -1,
		}
		db, err := gorm.Open(d1.New(d1.Config{DBConfig: cfg}), &gorm.Config{
			SkipDefaultTransaction: true,
			TranslateError:         true,
			Logger:                 logger.Default.LogMode(logger.Silent),
		})
		if err != nil {
			return nil, err
		}
		client := d1sql.NewClient(cfg)
		return &harness.Backend{
			Name: "d1driver", Dialect: harness.Lite, DB: db,
			BatchNote: "d1sql.Client.Batch",
			Batch: func(ctx context.Context, stmts []harness.Stmt) error {
				converted := make([]d1sql.Statement, len(stmts))
				for i, s := range stmts {
					converted[i] = d1sql.Statement{SQL: s.SQL, Params: s.Args}
				}
				return client.Batch(ctx, converted)
			},
		}, nil
	}
	harness.CLI(harness.Meta{
		RunID: os.Getenv("RUN_ID"), Candidate: "A-d1driver", Version: "v0.4.0",
		Variant: "upstream", Path: "T2A", DBAlias: "A",
	}, open)
}
