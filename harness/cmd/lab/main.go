package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/Helixzhang/pgd1/harness"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() {
	dialect := flag.String("dialect", "pg", "pg or sqlite")
	open := func(dsn string) (*harness.Backend, error) {
		cfg := &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)}
		switch *dialect {
		case "pg":
			db, err := gorm.Open(postgres.Open(dsn), cfg)
			if err != nil {
				return nil, err
			}
			return &harness.Backend{Name: "postgres", Dialect: harness.PG, DB: db}, nil
		case "sqlite":
			db, err := gorm.Open(sqlite.Open(dsn), cfg)
			if err != nil {
				return nil, err
			}
			return &harness.Backend{Name: "sqlite", Dialect: harness.Lite, DB: db}, nil
		default:
			return nil, fmt.Errorf("unknown dialect %q", *dialect)
		}
	}
	harness.CLI(harness.Meta{
		RunID:     os.Getenv("RUN_ID"),
		Candidate: "baseline-" + *dialect,
		Version:   "local",
		Variant:   "upstream",
		Path:      "T0",
		DBAlias:   *dialect,
	}, open)
}
