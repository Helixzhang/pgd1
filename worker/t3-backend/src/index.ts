import { DurableObject, WorkerEntrypoint } from "cloudflare:workers";

// The booking backend (backend/) runs unmodified inside one Lite container. It
// reaches D1 the only way the swap allows: the D1 REST surface it already speaks
// for driver A, pointed at http://d1.internal, which this Worker intercepts and
// serves from a real D1 binding. Nothing is exposed to the public internet.
interface Env {
  DB: D1Database;
  D1_GATEWAY_TOKEN: string;
  APP_TOKENS: string;
  CONTAINER_APP: DurableObjectNamespace;
  INACTIVITY_MS: string;
  SLOT_OPEN_HOUR: string;
  SLOT_CLOSE_HOUR: string;
  SLOT_MINUTES: string;
  BOOK_WINDOW_DAYS: string;
}

type Stmt = { sql: string; params?: unknown[] };

// Mirrors worker/lab-d1: a statement that returns rows uses raw(), everything
// else uses run() so DDL and writes report changes instead of an empty grid.
function readLike(sql: string): boolean {
  const s = sql.replace(/^\s*--.*$/gm, "").trim().toUpperCase();
  return /^(SELECT|WITH|PRAGMA|EXPLAIN|VALUES)\b/.test(s) || /\bRETURNING\b/.test(s);
}

async function runOne(db: D1Database, s: Stmt) {
  const stmt = db.prepare(s.sql);
  const bound = s.params && s.params.length ? stmt.bind(...s.params) : stmt;
  if (readLike(s.sql)) {
    const raw = (await bound.raw({ columnNames: true })) as unknown[][];
    const [columns = [], ...rows] = raw;
    return { success: true, results: { columns, rows }, meta: {} };
  }
  const r = await bound.run();
  return { success: true, results: { columns: [], rows: [] }, meta: r.meta ?? {} };
}

// The container talks to this entrypoint; it is not a public route. It answers
// with Cloudflare's /raw envelope, because that is the contract d1sql decodes.
export class D1Gateway extends WorkerEntrypoint<Env> {
  async fetch(request: Request): Promise<Response> {
    if (request.method !== "POST") return new Response("method not allowed", { status: 405 });
    if (request.headers.get("authorization") !== `Bearer ${this.env.D1_GATEWAY_TOKEN}`) {
      return new Response("forbidden", { status: 403 });
    }
    const body = (await request.json()) as { batch?: Stmt[]; sql?: string; params?: unknown[] };
    const stmts: Stmt[] = body.batch ?? [body as Stmt];
    if (!stmts.length || stmts.some((s) => !s || typeof s.sql !== "string" || !s.sql.trim())) {
      return Response.json(
        { success: false, errors: [{ code: 7501, message: "no statement" }], result: [] },
        { status: 400 },
      );
    }
    try {
      let results: unknown[];
      if (stmts.length === 1) {
        results = [await runOne(this.env.DB, stmts[0])];
      } else {
        // One D1 batch is one server-side transaction: this is the atomicity the
        // store's Book/Cancel depend on, so the gateway must not loop instead.
        const prepared = stmts.map((s) => {
          const stmt = this.env.DB.prepare(s.sql);
          return s.params && s.params.length ? stmt.bind(...s.params) : stmt;
        });
        const rs = await this.env.DB.batch(prepared);
        results = rs.map((r) => {
          const rows = (r.results ?? []) as Record<string, unknown>[];
          const columns = rows.length ? Object.keys(rows[0]) : [];
          return {
            success: r.success !== false,
            results: { columns, rows: rows.map((row) => columns.map((c) => row[c])) },
            meta: r.meta ?? {},
          };
        });
      }
      return Response.json({ success: true, errors: [], result: results });
    } catch (e) {
      // 400 + code 7500 is how D1 reports a SQL execution error; d1sql turns it
      // into D1Error and keeps the SQLite message text the store reads.
      const message = e instanceof Error ? e.message : String(e);
      return Response.json(
        { success: false, errors: [{ code: 7500, message: "SQL error: " + message }], result: [] },
        { status: 400 },
      );
    }
  }
}

export class ContainerApp extends DurableObject<Env> {
  private starting: Promise<void> | undefined;

  async fetch(request: Request): Promise<Response> {
    const url = new URL(request.url);
    if (url.pathname === "/_meta") {
      return Response.json({
        object_id: this.ctx.id.toString(),
        running: this.ctx.container?.running ?? false,
      });
    }
    this.starting ??= this.startContainer().finally(() => {
      this.starting = undefined;
    });
    await this.starting;

    const target = new URL(request.url);
    target.protocol = "http:";
    target.host = "container";
    const forwarded = new Request(target, request);
    forwarded.headers.delete("host");
    return this.ctx.container!.getTcpPort(8080).fetch(forwarded);
  }

  private async startContainer(): Promise<void> {
    const container = this.ctx.container;
    if (!container) throw new Error("no container configured");
    if (!container.running) {
      const exportsMap = (this.ctx as unknown as {
        exports: Record<string, Parameters<typeof container.interceptOutboundHttp>[1]>;
      }).exports;
      await container.interceptOutboundHttp("d1.internal", exportsMap.D1Gateway);
      container.start({
        image: container.images.base,
        instance: "lite",
        enableInternet: false,
        env: {
          BACKEND: "d1",
          LISTEN_ADDR: ":8080",
          D1_API_URL: "http://d1.internal",
          D1_ACCOUNT_ID: "local",
          D1_API_TOKEN: this.env.D1_GATEWAY_TOKEN,
          D1_DATABASE_ID: "d1",
          APP_TOKENS: this.env.APP_TOKENS,
          MIGRATE: "1",
          SEED: "1",
          MIGRATIONS_DIR: "/migrations",
          SLOT_OPEN_HOUR: this.env.SLOT_OPEN_HOUR,
          SLOT_CLOSE_HOUR: this.env.SLOT_CLOSE_HOUR,
          SLOT_MINUTES: this.env.SLOT_MINUTES,
          BOOK_WINDOW_DAYS: this.env.BOOK_WINDOW_DAYS,
          TZ_OFFSET_MIN: "480",
          LOG_LEVEL: "info",
        },
      });
    }
    await container.setInactivityTimeout(Number(this.env.INACTIVITY_MS ?? "30000"));
    const port = container.getTcpPort(8080);
    for (let attempt = 0; attempt < 150; attempt++) {
      try {
        const res = await port.fetch("http://container/readyz", { signal: AbortSignal.timeout(2000) });
        if (res.ok) return;
      } catch {
        // not listening yet, or migrations still running
      }
      await new Promise((resolve) => setTimeout(resolve, 200));
    }
    throw new Error("container did not become ready");
  }
}

// The mini-program's H5 target and uni-app's browser dev server are different
// origins from this Worker. Auth is a bearer header (never a cookie), so an open
// origin is the right policy and no credentials are allowed.
const CORS = {
  "access-control-allow-origin": "*",
  "access-control-allow-methods": "GET,POST,OPTIONS",
  "access-control-allow-headers": "authorization,content-type,idempotency-key",
  "access-control-max-age": "86400",
};

function withCors(response: Response): Response {
  const headers = new Headers(response.headers);
  for (const [name, value] of Object.entries(CORS)) headers.set(name, value);
  return new Response(response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    if (request.method === "OPTIONS") return new Response(null, { status: 204, headers: CORS });
    // The container authenticates every data route itself from APP_TOKENS; this
    // Worker adds no second auth layer, so the deployed contract is exactly the
    // one scripts/backend-smoke.sh asserts locally.
    const stub = env.CONTAINER_APP.get(env.CONTAINER_APP.idFromName("pgd1-app"));
    return withCors(await stub.fetch(request));
  },
};
