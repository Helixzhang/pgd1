interface Env {
  DB: D1Database;
  LAB_CLIENT_ID?: string;
  LAB_CLIENT_SECRET?: string;
}

function authorized(req: Request, env: Env): boolean {
  if (!env.LAB_CLIENT_ID || !env.LAB_CLIENT_SECRET) return false;
  return req.headers.get("cf-access-client-id") === env.LAB_CLIENT_ID &&
    req.headers.get("cf-access-client-secret") === env.LAB_CLIENT_SECRET;
}

function json(data: unknown, status = 200): Response {
  return Response.json(data, { status });
}

// Hardened go-d1 proxy: fixed binding, shared-secret identity, no caller-chosen database.
export default {
  async fetch(req: Request, env: Env): Promise<Response> {
    if (new URL(req.url).pathname === "/healthz") return new Response("ok");
    if (!authorized(req, env)) return json({ error: "forbidden" }, 403);
    if (req.method !== "POST") return json({ error: "method_not_allowed" }, 405);

    let body: { sql: string; args?: unknown[]; isExec?: boolean };
    try {
      body = (await req.json()) as any;
    } catch {
      return json({ error: "bad_json" }, 400);
    }
    if (typeof body.sql !== "string" || body.sql.length > 100_000) {
      return json({ error: "bad_sql" }, 400);
    }
    const stmt = env.DB.prepare(body.sql);
    const bound = body.args && body.args.length ? stmt.bind(...body.args) : stmt;
    try {
      if (body.isExec) {
        const r = await bound.run();
        return json({ changes: r.meta?.changes ?? 0, last_row_id: r.meta?.last_row_id ?? 0 });
      }
      const raw = (await bound.raw({ columnNames: true })) as unknown[][];
      const [columns = [], ...rows] = raw;
      return json({ columns, rows });
    } catch (e: any) {
      return json({ error: e?.message ?? String(e) }, 500);
    }
  },
};
