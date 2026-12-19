import { DurableObject, WorkerEntrypoint } from "cloudflare:workers";

interface Env {
  DB: D1Database;
  APP_TOKEN: string;
  CONTAINER_APP: DurableObjectNamespace;
  INACTIVITY_MS: string;
}

// Runs inside the Workers runtime with every binding available. The container
// speaks plain HTTP to http://d1.internal, which the Durable Object intercepts
// and routes here; nothing is exposed to the public internet.
export class D1Gateway extends WorkerEntrypoint<Env> {
  async fetch(request: Request): Promise<Response> {
    if (request.method !== "POST") return new Response("method not allowed", { status: 405 });
    if (request.headers.get("x-container-token") !== this.env.APP_TOKEN) {
      return new Response("forbidden", { status: 403 });
    }
    const body = (await request.json()) as { sql?: string; params?: unknown[] };
    const sql = (body.sql ?? "").trim();
    if (!/^(SELECT|INSERT|UPDATE|WITH)\b/i.test(sql)) {
      return new Response("statement not allowed", { status: 400 });
    }
    const stmt = this.env.DB.prepare(sql);
    const bound = body.params && body.params.length ? stmt.bind(...body.params) : stmt;
    const result = await bound.all();
    return Response.json({ rows: result.results ?? [], changes: result.meta?.changes ?? 0 });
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
          D1_URL: "http://d1.internal",
          APP_TOKEN: this.env.APP_TOKEN,
          INSTANCE_ID: this.ctx.id.toString(),
        },
      });
    }
    await container.setInactivityTimeout(Number(this.env.INACTIVITY_MS ?? "60000"));
    const port = container.getTcpPort(8080);
    for (let attempt = 0; attempt < 100; attempt++) {
      try {
        const res = await port.fetch("http://container/healthz", { signal: AbortSignal.timeout(1000) });
        if (res.ok) return;
      } catch {
        // server not listening yet
      }
      await new Promise((resolve) => setTimeout(resolve, 200));
    }
    throw new Error("container did not become ready");
  }
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    const url = new URL(request.url);
    // /healthz stays public so an uptime check works; everything that touches
    // data needs the caller token. No raw SQL is exposed on any route.
    if (url.pathname !== "/healthz") {
      const auth = request.headers.get("authorization") ?? "";
      if (auth !== `Bearer ${env.APP_TOKEN}`) {
        return new Response("unauthorized", { status: 401 });
      }
    }
    // One stable object ID: every request reuses the same container instance.
    const stub = env.CONTAINER_APP.get(env.CONTAINER_APP.idFromName("pgd1-app"));
    return stub.fetch(request);
  },
};
