import { WorkerEntrypoint } from "cloudflare:workers";

interface Env {
  DB: D1Database;
  APP_TOKEN: string;
}

// The same gateway the platform intercept would run: only the container's
// token is accepted, and only SELECT/INSERT/UPDATE/WITH statements run.
async function handleQuery(request: Request, env: Env): Promise<Response> {
  if (request.method !== "POST" || new URL(request.url).pathname !== "/query") {
    return new Response("not found", { status: 404 });
  }
  if (request.headers.get("x-container-token") !== env.APP_TOKEN) {
    return new Response("forbidden", { status: 403 });
  }
  const body = (await request.json()) as { sql?: string; params?: unknown[] };
  const sql = (body.sql ?? "").trim();
  if (!/^(SELECT|INSERT|UPDATE|WITH)\b/i.test(sql)) {
    return new Response("statement not allowed", { status: 400 });
  }
  try {
    const stmt = env.DB.prepare(sql);
    const bound = body.params && body.params.length ? stmt.bind(...body.params) : stmt;
    const result = await bound.all();
    return Response.json({ rows: result.results ?? [], changes: result.meta?.changes ?? 0 });
  } catch (e) {
    return Response.json({ error: e instanceof Error ? e.message : String(e) }, { status: 400 });
  }
}

export class D1Gateway extends WorkerEntrypoint<Env> {
  fetch(request: Request): Promise<Response> {
    return handleQuery(request, this.env);
  }
}

export default {
  fetch(request: Request, env: Env): Promise<Response> {
    return handleQuery(request, env);
  },
};
