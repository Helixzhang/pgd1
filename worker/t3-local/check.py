import json, os, statistics, subprocess, sys, time, urllib.error, urllib.parse, urllib.request
from concurrent.futures import ThreadPoolExecutor

GATEWAY = os.environ.get("GATEWAY_URL", "http://127.0.0.1:8788")

AUTH = os.environ.get("T3_AUTH_TOKEN")
SKIP_GATEWAY = os.environ.get("T3_SKIP_GATEWAY") == "1"

BASE = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:8080"


def _is_local(url):
    host = (urllib.parse.urlparse(url).hostname or "")
    return host in ("127.0.0.1", "localhost", "::1") or host.startswith("10.")


# Local targets (docker bridge, loopback) must bypass the host proxy; a deployed
# worker only answers through it.
OPENER = urllib.request.build_opener(
    urllib.request.ProxyHandler({}) if _is_local(BASE) else urllib.request.ProxyHandler()
)
OUT = sys.argv[2] if len(sys.argv) > 2 else "/dev/null"
TOKEN = "local-container-token"

def call(path, method="GET", body=None, timeout=60):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        req.add_header("content-type", "application/json")
    if AUTH:
        req.add_header("authorization", "Bearer " + AUTH)
    # Cloudflare rejects the default urllib user agent (error 1010).
    req.add_header("user-agent", "pgd1-t3-check/1.0")
    t0 = time.time()
    try:
        with OPENER.open(req, timeout=timeout) as r:
            return r.status, json.loads(r.read() or b"{}"), (time.time() - t0) * 1000
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"{}"), (time.time() - t0) * 1000

def gateway(path, body=None, token=TOKEN):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(GATEWAY + path, data=data, method="POST" if data else "GET")
    if data is not None:
        req.add_header("content-type", "application/json")
    if token:
        req.add_header("x-container-token", token)
    def decode(raw):
        try:
            return json.loads(raw or b"{}")
        except json.JSONDecodeError:
            return {"raw": (raw or b"").decode(errors="replace")}

    try:
        with OPENER.open(req, timeout=30) as r:
            return r.status, decode(r.read())
    except urllib.error.HTTPError as e:
        return e.code, decode(e.read())

records = []
def record(case, **fields):
    fields.update({"case": case})
    records.append(fields)
    print(case, fields.get("status"), fields.get("detail", ""))

def sql(sql_text, params=None):
    code, body = gateway("/query", {"sql": sql_text, "params": params or []})
    if code != 200:
        raise RuntimeError(f"gateway {code}: {body}")
    return body

# 0) gateway auth (skipped when the gateway is not reachable from the test host)
if SKIP_GATEWAY:
    record("G_gateway_internal_only", status="INFO", detail="gateway not exposed; container uses it internally")
else:
    code, _ = gateway("/query", {"sql": "SELECT 1 AS one"}, token=None)
    record("G1_gateway_rejects_unauth", status="PASS" if code == 403 else "FAIL", http=code)
    code, body = gateway("/query", {"sql": "SELECT 1 AS one"})
    record("G2_gateway_select", status="PASS" if code == 200 and body["rows"][0]["one"] == 1 else "FAIL", rows=body.get("rows"))
    code, body = gateway("/query", {"sql": "DELETE FROM control"})
    record("G3_gateway_blocks_delete", status="PASS" if code == 400 else "FAIL", http=code)

# 1) fixture: on the local run the gateway seeds it, on the cloud run the caller
#    seeds it with wrangler d1 execute before starting this script.
if not SKIP_GATEWAY:
    sql("INSERT OR REPLACE INTO lawyers (id,name,firm_id,enabled) VALUES (?,?,?,?)", ["L1", "李律师", "F1", 1])
    sql("INSERT OR REPLACE INTO lawyers (id,name,firm_id,enabled) VALUES (?,?,?,?)", ["L2", "王律师", "F2", 1])

# 2) container liveness
code, body, ms = call("/healthz")
boot1 = body.get("boot_id")
record("F15a_container_health", status="PASS" if code == 200 and boot1 else "FAIL", boot_id=boot1, ms=round(ms, 1))

# 3) business flow through the container
slot = 1800000000000
appt = {"id": "ct-1", "lawyer_id": "L1", "user_id": "u1", "start_ms": slot,
        "idem_key": "k1", "payload_hash": "p1"}
code, body, ms = call("/appointments", "POST", appt)
record("F15b_book", status="PASS" if code == 201 and body.get("inserted") else "FAIL", http=code, body=body, ms=round(ms, 1))

code, body, _ = call("/slots?lawyer_id=L1&start_ms=%d" % slot)
record("F15c_slots_after_book", status="PASS" if body.get("active") == 1 else "FAIL", body=body)

code, body, _ = call("/appointments", "POST", {**appt, "id": "ct-dup"})
record("F15d_idempotent_replay", status="PASS" if body.get("conflict") == "IDEMPOTENT_REPLAY" and body.get("id") == "ct-1" else "FAIL", body=body)

code, body, _ = call("/appointments", "POST", {**appt, "id": "ct-x", "payload_hash": "p2"})
record("F15e_idempotent_conflict", status="PASS" if code == 409 and body.get("conflict") == "IDEMPOTENT_CONFLICT" else "FAIL", http=code, body=body)

other = {"id": "ct-2", "lawyer_id": "L1", "user_id": "u2", "start_ms": slot,
         "idem_key": "k2", "payload_hash": "p2"}
code, body, _ = call("/appointments", "POST", other)
record("F15f_slot_taken", status="PASS" if code == 409 and body.get("conflict") == "SLOT_TAKEN" else "FAIL", http=code, body=body)

# 4) 20-way race for a fresh slot
race_slot = slot + 1800000
def racer(i):
    a = {"id": f"race-{i}", "lawyer_id": "L1", "user_id": f"u-race-{i}", "start_ms": race_slot,
         "idem_key": f"k-race-{i}", "payload_hash": "p"}
    return call("/appointments", "POST", a)[0]
with ThreadPoolExecutor(max_workers=20) as pool:
    codes = list(pool.map(racer, range(20)))
inserted = codes.count(201)
conflicts = codes.count(409)
_, slot_body, _ = call("/slots?lawyer_id=L1&start_ms=%d" % race_slot)
active = slot_body.get("active")
record("F15g_race_20", status="PASS" if inserted == 1 and conflicts == 19 and active == 1 else "FAIL",
       inserted=inserted, conflicts=conflicts, active=active, codes=sorted(set(codes)))

# 5) cancel + foreign-user denial
code, body, _ = call("/appointments/ct-1/cancel?user_id=intruder", "POST")
record("F15h_cancel_foreign", status="PASS" if body.get("changes") == 0 else "FAIL", body=body)
code, body, _ = call("/appointments/ct-1/cancel?user_id=u1", "POST")
record("F15i_cancel_owner", status="PASS" if body.get("changes") == 1 else "FAIL", body=body)
code, body, _ = call("/slots?lawyer_id=L1&start_ms=%d" % slot)
record("F15j_slot_freed", status="PASS" if body.get("active") == 0 else "FAIL", body=body)
code, body, _ = call("/appointments", "POST", {**appt, "id": "ct-3", "idem_key": "k3"})
record("F15k_rebook_after_cancel", status="PASS" if code == 201 else "FAIL", http=code, body=body)

# 6) latency of a container round trip that touches D1
samples = []
for _ in range(30):
    t0 = time.time()
    call("/slots?lawyer_id=L1&start_ms=%d" % race_slot)
    samples.append((time.time() - t0) * 1000)
samples.sort()
record("F15l_latency", status="PASS",
       n=len(samples), p50=round(statistics.median(samples), 1),
       p95=round(samples[int(0.95 * (len(samples) - 1))], 1), max=round(max(samples), 1))

if SKIP_GATEWAY:
    record("F15m_row_total", status="INFO", detail="counted from D1 by the caller after this script")
else:
    rows = sql("SELECT COUNT(*) AS n FROM appointments")["rows"][0]["n"]
    record("F15m_row_total", status="PASS" if rows == 3 else "FAIL", rows=rows)

with open(OUT, "a") as f:
    for r in records:
        f.write(json.dumps(r, ensure_ascii=False) + "\n")

failed = [r for r in records if r.get("status") not in ("PASS", "INFO")]
print(f"== T3-local: {len(records) - len(failed)} PASS, {len(failed)} FAIL")
sys.exit(0 if not failed else 1)
