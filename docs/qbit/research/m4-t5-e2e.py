#!/usr/bin/env python3
"""M4 T5 manual end-to-end check with the REAL model, in a temp HOME (never real data).

Prepare (Linux, temp directories only):
  export HOME=$T USERPROFILE=$T QBIT_JAY_DATA_DIR=$T/data PI_CODING_AGENT_DIR=$T/pi QBIT_JAY_NO_IMPORT=1 QBIT_JAY_NO_UPDATE_CHECK=1
  qbit-jay semantic install            # downloads the pinned model into $T/data/semantic (about 531 MB)
usage: m4-t5-e2e.py <binary> seed|auto
  seed: server with QBIT_JAY_SEMANTIC unset: 12 target memories + 400 noise memories, save latency
  auto: server with QBIT_JAY_SEMANTIC=auto: 400 more, save latency with the worker running, wait for the
        backfill, RSS, 12 Spanish queries through the server and the one-shot CLI (lexical vs auto),
        search latency, clean shutdown, integrity check.
A smoke test of the whole chain, not a measurement of recall: the targets and queries are hand-written here.
"""
import json
import os
import random
import signal
import sqlite3
import statistics
import subprocess
import sys
import time
import urllib.parse
import urllib.request

BIN, PHASE = sys.argv[1], sys.argv[2]
DATA = os.environ["QBIT_JAY_DATA_DIR"]
PORT = 17437
BASE = f"http://127.0.0.1:{PORT}"

TARGETS = [
    ("Retry policy for webhook delivery", "Failed webhook deliveries are retried with exponential backoff and jitter, capped at five minutes.", "reintentar envíos fallidos con espera creciente"),
    ("Cache invalidation after deploy", "The session cache is purged after every release so users never see stale pages.", "limpiar la memoria temporal después de publicar una versión"),
    ("SQLite WAL checkpoint stalls", "Long readers prevent the WAL from being checkpointed, so the file grows; close idle connections.", "el archivo de la base de datos crece sin parar por lectores lentos"),
    ("Rotate API tokens quarterly", "Service tokens are rotated every three months and the old ones revoked after a grace period.", "cambiar las claves de acceso cada trimestre"),
    ("Dark mode contrast bug", "The sidebar text had insufficient contrast in dark theme; fixed by using the surface-2 token.", "texto ilegible en el tema oscuro de la barra lateral"),
    ("Migration to Postgres 16", "Upgrade plan: dump with pg_dump, restore on 16, verify row counts, then switch the connection string.", "actualizar el motor de datos a la nueva versión mayor"),
    ("Rate limiting at the gateway", "The gateway allows 100 requests per minute per key and answers 429 with Retry-After.", "limitar la cantidad de peticiones por minuto"),
    ("Search latency regression", "p95 of search doubled after adding the wide index; reverted and compacted segments.", "la búsqueda se volvió lenta tras agregar un índice"),
    ("Flaky integration test", "The test depended on wall-clock time; replaced with a fake clock.", "prueba inestable que dependía del reloj"),
    ("Docker image size", "Multi-stage build cut the image from 1.2 GB to 80 MB by copying only the static binary.", "reducir el tamaño del contenedor"),
    ("Backup restore drill", "Restoring last night's snapshot into staging took 14 minutes; documented the runbook.", "ensayo de recuperación de copias de seguridad"),
    ("Feature flag cleanup", "Removed the old checkout flag after two weeks at 100 percent.", "eliminar interruptores de funcionalidades obsoletas"),
]
COMP = ["billing", "auth", "search", "notifications", "export", "import", "scheduler", "gateway", "dashboard", "metrics", "mailer", "uploader", "profile", "audit", "quota"]
NOUN = ["handler", "worker", "queue", "client", "parser", "report", "widget", "adapter", "policy", "template"]
VERB = ["refactored", "split", "documented", "benchmarked", "simplified", "renamed", "typed", "logged", "validated", "paginated"]
EXTRA = ["to make reviews easier", "after a customer report", "because the tests were slow", "so the team can onboard faster", "following the incident review", "to cut memory use", "before the next release"]


def call(method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method, headers={"Content-Type": "application/json"})
    t = time.perf_counter()
    with urllib.request.urlopen(req, timeout=60) as r:
        out = r.read()
    return (json.loads(out) if out else None), (time.perf_counter() - t) * 1000


def start(env_extra):
    env = dict(os.environ, **env_extra)
    log = open(os.path.join(os.environ["HOME"], f"server-{PHASE}.log"), "wb")
    p = subprocess.Popen([BIN, "serve", str(PORT)], env=env, stdout=log, stderr=subprocess.STDOUT)
    for _ in range(100):
        try:
            call("GET", "/health")
            return p
        except Exception:
            time.sleep(0.1)
    raise SystemExit("server did not start")


def rss_mb(pid):
    with open(f"/proc/{pid}/status") as f:
        for line in f:
            if line.startswith("VmRSS"):
                return int(line.split()[1]) / 1024


def dbpath():
    for n in os.listdir(DATA):
        if n.endswith(".db") and n != "telemetry.db":
            return os.path.join(DATA, n)


def ro():
    return sqlite3.connect("file:" + dbpath() + "?mode=ro", uri=True)


def embedded():
    con = ro()
    try:
        return (con.execute("select count(*) from observations where deleted_at is null and embedding_model like 'qbit:%' and embedding_created_at is updated_at").fetchone()[0],
                con.execute("select count(*) from observations where deleted_at is null").fetchone()[0])
    finally:
        con.close()


def noise(rng, n, start_at):
    out = []
    for i in range(n):
        c, nn, v = rng.choice(COMP), rng.choice(NOUN), rng.choice(VERB)
        out.append((f"{c} {nn} {start_at + i}", f"We {v} the {c} {nn} {rng.choice(EXTRA)}; see ticket {rng.randint(1000, 9999)}. {rng.choice(EXTRA).capitalize()}.", None))
    return out


def save_all(items):
    lat = []
    for title, content, _ in items:
        _, ms = call("POST", "/observations", {"session_id": "e2e", "type": "decision", "title": title, "content": content, "project": "e2e", "scope": "project"})
        lat.append(ms)
    return lat


def stats(xs):
    xs = sorted(xs)
    return f"n={len(xs)} mean={statistics.mean(xs):.1f}ms p50={xs[len(xs) // 2]:.1f}ms p95={xs[int(len(xs) * .95) - 1]:.1f}ms"


def cli_search(q, sem):
    env = dict(os.environ)
    env.pop("QBIT_JAY_SEMANTIC", None)
    if sem:
        env["QBIT_JAY_SEMANTIC"] = "auto"
    t = time.perf_counter()
    out = subprocess.run([BIN, "search", q, "--project", "e2e", "--limit", "5"], env=env, capture_output=True, text=True).stdout
    return out, (time.perf_counter() - t) * 1000


rng = random.Random(20261204)
if PHASE == "seed":
    p = start({})
    call("POST", "/sessions", {"id": "e2e", "project": "e2e", "directory": "/tmp/e2e"})
    save_all(TARGETS)
    lat = save_all(noise(rng, 400, 0))
    print("seed (semantic off) save latency:", stats(lat))
    p.send_signal(signal.SIGTERM)
    print("exit", p.wait(20))
else:
    p = start({"QBIT_JAY_SEMANTIC": "auto"})
    t0 = time.perf_counter()
    print("server up; rss after start %.0f MB" % rss_mb(p.pid))
    lat = save_all(noise(rng, 400, 1000))
    print("auto save latency (worker running):", stats(lat))
    while True:
        e, n = embedded()
        if e == n:
            break
        time.sleep(0.5)
        if time.perf_counter() - t0 > 600:
            raise SystemExit("backfill did not finish: %d of %d" % (e, n))
    print("backfill complete: %d of %d memories in %.1f s since start (rss %.0f MB)" % (e, n, time.perf_counter() - t0, rss_mb(p.pid)))
    time.sleep(1.5)  # the index refreshes after the last batch
    hit_srv = hit_off = hit_cli = 0
    srv_ms = []
    for title, _, q in TARGETS:
        res, ms = call("GET", "/search?q=" + urllib.parse.quote(q) + "&project=e2e&limit=5")
        srv_ms.append(ms)
        titles = [r["title"] for r in res]
        marks = [r.get("match", "-") for r in res]
        hit_srv += title in titles
        off, _ = cli_search(q, False)
        hit_off += title in off
        on, _ = cli_search(q, True)
        hit_cli += title in on
        print(f"  {q[:52]:52} server:{'HIT ' if title in titles else 'miss'} {marks}  cli-off:{'HIT ' if title in off else 'miss'} cli-auto:{'HIT ' if title in on else 'miss'}")
    print(f"recall@5 over {len(TARGETS)} Spanish queries: lexical (cli off) {hit_off}, server auto {hit_srv}, cli auto {hit_cli}")
    print("server search latency (auto):", stats(srv_ms))
    _, cli_ms = cli_search(TARGETS[0][2], True)
    _, off_ms = cli_search(TARGETS[0][2], False)
    print("one-shot CLI search: auto %.0f ms (loads the model), off %.0f ms" % (cli_ms, off_ms))
    t = time.perf_counter()
    p.send_signal(signal.SIGTERM)
    print("shutdown exit code", p.wait(30), "in %.2f s" % (time.perf_counter() - t))
    con = ro()
    print("integrity_check:", con.execute("pragma integrity_check").fetchone()[0])
    con.close()
