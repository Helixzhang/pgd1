# Versions

Recorded 2026-12-19 (UTC) on Linux 6.1.0-18-amd64, x64.

| Component | Version | Notes |
|---|---|---|
| Go (system) | 1.27.1 | toolchain auto-upgrade to go1.27.5 through GOTOOLCHAIN |
| Go (pinned) | 1.27.5 | official toolchain module; required by candidate A |
| Node | 24.22.3 | nvm path pinned in scripts (system default node 18 is too old for wrangler 4) |
| npm | 11.19.1 | |
| Wrangler | 4.176.0 | pinned in package.json/package-lock.json |
| workerd | 1.20261216.1 | installed by wrangler; local D1 engine for L1 runs |
| Docker | 29.5.3 | |
| PostgreSQL | 16-alpine | container pgd1-pg, host port 127.0.0.1:55432 |
| GORM | 1.31.2 | |
| Driver A | cnb.cool/114514n/D1Driver v0.4.0 | MIT (LICENSE in module root), Go >= 1.27.3 |
| Driver B | github.com/mdmourao/go-d1 v0.0.14 | BSD-3-Clause (LICENSE.md); requires Worker proxy |
| Proxy B | github.com/mdmourao/go-d1-proxy @ main | see source audit; upstream proxy only checks header presence |
| Candidate C | github.com/intmian/gorm-d1-adapter | no license found (LICENSE_PENDING) -> source review only |
| Candidate D | github.com/SyneHQ/d1_go_sql | see audit notes |

Module checksums live in each module's go.sum; candidate origins are recorded in
`state/candidates` fetches and in the audit notes under `results/`.
