package harness

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OpenFunc turns a DSN into a Backend. Adapters supply it.
type OpenFunc func(dsn string) (*Backend, error)

func CLI(defaults Meta, open OpenFunc) {
	dsn := flag.String("dsn", "", "target DSN")
	schema := flag.String("schema", envOr("PGD1_SCHEMA", "../migrations/d1.sql"), "DDL file applied with --apply")
	only := flag.String("only", "", "comma separated case IDs")
	out := flag.String("out", "", "cases.jsonl path")
	apply := flag.Bool("apply", true, "apply the schema before running")
	dumpPath := flag.String("dump", "", "export the neutral tables to this JSONL file and exit")
	loadPath := flag.String("load", "", "load this JSONL dump into the target and exit")
	timeout := flag.Duration("timeout", 10*time.Minute, "overall deadline")
	runID := flag.String("run-id", defaults.RunID, "run id")
	candidate := flag.String("candidate", defaults.Candidate, "candidate alias")
	version := flag.String("version", defaults.Version, "candidate version")
	variant := flag.String("variant", defaults.Variant, "upstream or patched")
	path := flag.String("path", defaults.Path, "T0/T1/T2A/T2B/T3")
	dbAlias := flag.String("db", defaults.DBAlias, "database alias A/B/pg")
	remote := flag.Bool("remote", defaults.Remote, "evidence comes from a real remote target")
	flag.Parse()

	meta := Meta{RunID: *runID, Candidate: *candidate, Version: *version,
		Variant: *variant, Path: *path, DBAlias: *dbAlias, Remote: *remote}

	if strings.TrimSpace(*dsn) == "" {
		fmt.Fprintln(os.Stderr, "pgd1: --dsn is required")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	b, err := open(*dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pgd1: open:", err)
		os.Exit(1)
	}
	if b.SchemaFile == "" {
		b.SchemaFile = *schema
	}
	if *apply {
		if err := b.ApplySchema(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "pgd1: schema:", err)
			os.Exit(1)
		}
	}

	if *dumpPath != "" {
		counts, err := Dump(ctx, b, *dumpPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "pgd1: dump:", err)
			os.Exit(1)
		}
		j, _ := json.Marshal(counts)
		fmt.Println("dump:", string(j))
		return
	}
	if *loadPath != "" {
		counts, err := Load(ctx, b, *loadPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "pgd1: load:", err)
			os.Exit(1)
		}
		j, _ := json.Marshal(counts)
		fmt.Println("load:", string(j))
		return
	}

	onlySet := map[string]bool{}
	for _, id := range strings.Split(*only, ",") {
		if id = strings.TrimSpace(id); id != "" {
			onlySet[id] = true
		}
	}
	recs := RunAll(ctx, b, onlySet)
	for i := range recs {
		recs[i].Meta = meta
	}

	target := *out
	if target == "" {
		target = filepath.Join("results", meta.RunID,
			fmt.Sprintf("cases-%s-%s.jsonl", meta.Candidate, meta.DBAlias))
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "pgd1: mkdir:", err)
		os.Exit(1)
	}
	f, err := os.Create(target)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pgd1: create:", err)
		os.Exit(1)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	counts := map[string]int{}
	for i := range recs {
		recs[i].EvidenceFile = target
		if err := enc.Encode(&recs[i]); err != nil {
			fmt.Fprintln(os.Stderr, "pgd1: encode:", err)
			os.Exit(1)
		}
		counts[recs[i].Status]++
		fmt.Printf("%-4s %-6s %6.1fms  %s\n", recs[i].CaseID, recs[i].Status, recs[i].DurationMS, oneLine(recs[i].Cause))
	}
	fmt.Printf("== %s %s %s/%s: %v -> %s\n", meta.Candidate, meta.Version, meta.Path, meta.DBAlias, counts, target)
	for _, s := range []string{Pass, Fail, Unsupported, Blocked, Skip, NotRun} {
		if counts[s] > 0 && (s == Fail || s == Blocked) {
			os.Exit(1)
		}
	}
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 100 {
		s = s[:100] + "..."
	}
	return s
}
