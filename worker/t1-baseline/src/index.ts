interface Env {
  DB: D1Database;
  LAB_TOKEN?: string;
}

function authed(req: Request, env: Env): boolean {
  if (!env.LAB_TOKEN) return false;
  return req.headers.get("authorization") === `Bearer ${env.LAB_TOKEN}`;
}

function json(data: unknown, status = 200): Response {
  return Response.json(data, { status });
}

const BOOK = `INSERT INTO appointments
 (id,lawyer_id,user_id,start_ms,status,idem_key,payload_hash)
VALUES (?,?,?,?, 'confirmed', ?,?)
ON CONFLICT (lawyer_id,start_ms)
WHERE status IN ('pending','confirmed')
DO NOTHING RETURNING id`;

export default {
  async fetch(req: Request, env: Env): Promise<Response> {
    const url = new URL(req.url);
    if (url.pathname === "/healthz") return new Response("ok");

    if (!authed(req, env)) return json({ error: "unauthorized" }, 401);

    try {
      if (url.pathname === "/meta") {
        const v = await env.DB.prepare("SELECT sqlite_version() AS engine").first();
        return json({ engine: v });
      }
      if (url.pathname === "/control") {
        if (req.method === "POST") {
          const b = (await req.json()) as { k: string; v: string };
          await env.DB.prepare("INSERT OR REPLACE INTO control (k,v) VALUES (?,?)").bind(b.k, b.v).run();
          return json({ ok: true });
        }
        const k = url.searchParams.get("k") ?? "";
        const row = await env.DB.prepare("SELECT v FROM control WHERE k = ?").bind(k).first();
        return json({ v: row?.v ?? null });
      }
      if (url.pathname === "/book" && req.method === "POST") {
        const b = (await req.json()) as Record<string, any>;
        const r = await env.DB.prepare(BOOK)
          .bind(b.id, b.lawyer_id, b.user_id, b.start_ms, b.idem_key, b.payload_hash)
          .all();
        const inserted = (r.results ?? []).length > 0;
        return json({ inserted, id: inserted ? b.id : null, meta: r.meta ?? {} });
      }
      if (url.pathname === "/cancel" && req.method === "POST") {
        const b = (await req.json()) as Record<string, any>;
        const r = await env.DB.prepare(
          "UPDATE appointments SET status='cancelled' WHERE id=? AND user_id=? AND status IN ('pending','confirmed')",
        ).bind(b.id, b.user_id).run();
        return json({ changes: r.meta?.changes ?? 0 });
      }
      if (url.pathname === "/active") {
        const lawyer = url.searchParams.get("lawyer_id") ?? "";
        const start = Number(url.searchParams.get("start_ms") ?? 0);
        const r = await env.DB.prepare(
          "SELECT COUNT(*) AS n FROM appointments WHERE lawyer_id=? AND start_ms=? AND status IN ('pending','confirmed')",
        ).bind(lawyer, start).first();
        return json({ n: Number(r?.n ?? 0) });
      }
      if (url.pathname === "/batch" && req.method === "POST") {
        const b = (await req.json()) as { k: string };
        const stmts = [
          env.DB.prepare("UPDATE control SET v='updated' WHERE k='missing'"),
          env.DB.prepare("INSERT INTO control (k,v) VALUES (?, 'inserted')").bind(b.k),
        ];
        let err: string | null = null;
        try {
          await env.DB.batch(stmts);
        } catch (e: any) {
          err = e?.message ?? String(e);
        }
        const row = await env.DB.prepare("SELECT COUNT(*) AS n FROM control WHERE k=?").bind(b.k).first();
        return json({ batch_error: err, rows: Number(row?.n ?? 0) });
      }
      return json({ error: "not_found" }, 404);
    } catch (e: any) {
      return json({ error: e?.message ?? String(e) }, 500);
    }
  },
};
