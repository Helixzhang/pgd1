import type { D1Database } from "@cloudflare/workers-types";

interface Env {
  DB: D1Database;
  DB2?: D1Database;
  LAB_TOKEN?: string;
  BINDING_NAME?: string;
}

function authed(req: Request, env: Env): boolean {
  if (!env.LAB_TOKEN) return true;
  return req.headers.get("authorization") === `Bearer ${env.LAB_TOKEN}`;
}

function readLike(sql: string): boolean {
  const s = sql.replace(/^\s*--.*$/gm, "").trim().toUpperCase();
  return /^(SELECT|WITH|PRAGMA|EXPLAIN|VALUES)\b/.test(s) || /\bRETURNING\b/.test(s);
}

async function execA(db: D1Database, body: { sql: string; params?: unknown[] }) {
  const stmt = db.prepare(body.sql);
  const bound = body.params && body.params.length ? stmt.bind(...body.params) : stmt;
  if (readLike(body.sql)) {
    const raw = (await bound.raw({ columnNames: true })) as unknown[][];
    const [columns = [], ...rows] = raw;
    return { success: true, results: { columns, rows }, meta: {} };
  }
  const r = await bound.run();
  return { success: true, results: { columns: [], rows: [] }, meta: r.meta ?? {} };
}

async function handleA(req: Request, env: Env, db: D1Database): Promise<Response> {
  const body = (await req.json()) as any;
  const stmts: { sql: string; params?: unknown[] }[] = body.batch ?? [body];
  const prepared = stmts.map((s) => {
    const st = db.prepare(s.sql);
    return s.params && s.params.length ? st.bind(...s.params) : st;
  });
  try {
    let results: unknown[];
    if (prepared.length === 1) {
      results = [await execA(db, stmts[0])];
    } else {
      const rs = await db.batch(prepared as any[]);
      results = rs.map((r: any) => ({
        success: r.success !== false,
        results: { columns: [], rows: r.results ?? [] },
        meta: r.meta ?? {},
      }));
    }
    return Response.json({ success: true, errors: [], result: results });
  } catch (e: any) {
    return Response.json(
      { success: false, errors: [{ code: 7500, message: "SQL error: " + (e?.message ?? String(e)) }], result: [] },
      { status: 400 },
    );
  }
}

async function handleB(req: Request, env: Env, binding: string): Promise<Response> {
  const dbs: Record<string, D1Database | undefined> = { DB: env.DB, DB2: env.DB2 };
  const db = dbs[binding];
  if (!db) {
    return Response.json({ error: "unknown binding" }, { status: 404 });
  }
  let body: { sql: string; args?: unknown[]; isExec?: boolean };
  try {
    body = (await req.json()) as any;
  } catch {
    return Response.json({ error: "bad json" }, { status: 400 });
  }
  const stmt = db.prepare(body.sql);
  const bound = body.args && body.args.length ? stmt.bind(...body.args) : stmt;
  try {
    if (body.isExec) {
      const r = await bound.run();
      return Response.json({ changes: r.meta?.changes ?? 0, last_row_id: r.meta?.last_row_id ?? 0 });
    }
    const raw = (await bound.raw({ columnNames: true })) as unknown[][];
    const [columns = [], ...rows] = raw;
    return Response.json({ columns, rows });
  } catch (e: any) {
    return Response.json({ error: e?.message ?? String(e) }, { status: 500 });
  }
}

export default {
  async fetch(req: Request, env: Env): Promise<Response> {
    const url = new URL(req.url);
    if (url.pathname === "/healthz") return new Response("ok");
    if (!authed(req, env)) return new Response("Forbidden", { status: 403 });
    if (req.method !== "POST") return new Response("Method Not Allowed", { status: 405 });
    if (url.pathname.startsWith("/accounts/") && url.pathname.endsWith("/raw")) {
      const parts = url.pathname.split("/");
      const dbid = parts[5] ?? "";
      return handleA(req, env, dbid === "B" ? (env.DB2 ?? env.DB) : env.DB);
    }
    const binding = url.pathname.slice(1);
    if (binding) return handleB(req, env, binding);
    return new Response("Not Found", { status: 404 });
  },
};
