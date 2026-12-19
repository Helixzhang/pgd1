package main

import (
	"database/sql"
	"os"

	"github.com/Helixzhang/pgd1/harness"
	"github.com/glebarez/sqlite"
	god1 "github.com/mdmourao/go-d1"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() {
	open := func(dsn string) (*harness.Backend, error) {
		var sqlDB *sql.DB
		id := os.Getenv("LAB_CF_ACCESS_ID")
		secret := os.Getenv("LAB_CF_ACCESS_SECRET")
		if id != "" || secret != "" {
			connector, err := god1.NewConnector(dsn, god1.WithCloudflareAccess(id, secret))
			if err != nil {
				return nil, err
			}
			sqlDB = sql.OpenDB(connector)
		} else {
			var err error
			sqlDB, err = sql.Open("god1", dsn)
			if err != nil {
				return nil, err
			}
		}
		sqlDB.SetMaxOpenConns(20)
		db, err := gorm.Open(sqlite.Dialector{Conn: sqlDB, DriverName: "god1"}, &gorm.Config{
			SkipDefaultTransaction: true,
			TranslateError:         true,
			Logger:                 logger.Default.LogMode(logger.Silent),
		})
		if err != nil {
			return nil, err
		}
		return &harness.Backend{Name: "go-d1", Dialect: harness.Lite, DB: db}, nil
	}
	harness.CLI(harness.Meta{
		RunID: os.Getenv("RUN_ID"), Candidate: "B-go-d1", Version: "v0.0.14",
		Variant: "upstream", Path: "T2B", DBAlias: "B",
	}, open)
}
