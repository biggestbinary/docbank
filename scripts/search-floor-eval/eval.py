#!/usr/bin/env python3
"""Before/after eval for per-lane raw scores, the similarity floor and actual mode.

Black-box: drives a built `docbank` binary over its CLI and HTTP API against a
scratch vault of synthetic documents. A stand-in embedding server (made-up
pseudo-words, hash vectors, no model) replaces the shared per-user embedding
server, so the run needs no network and no download. Every word, document and
query comes from fixture.json; the script reads no other data.

  eval.py run --bin PATH [--label NAME] > result.json
  eval.py compare before.json after.json
  python3 -m unittest            # metric checks, in this directory

`run` measures, for one binary:
  * absent-topic accuracy: queries with no matching document must return no hit;
  * present-topic recall@10 and MRR for lexical, semantic and hybrid search;
  * a sweep of `min_similarity` floors over the same queries;
  * the share of hits that carry the raw score of each lane that returned them;
  * requests whose actual mode differs from the requested mode, and the
    degradation reasons the response gives, for document search and for a
    media-source search, with the index ready and while it rebuilds;
  * the error text an invalid `min_similarity` gets on the CLI, MCP and HTTP.
A binary without the floor reports the sweep rows as `unsupported`.
"""
import argparse, hashlib, http.client, json, math, os, random, re, shutil, subprocess, sys
import tempfile, threading, time, uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

API_KEY = "synthetic-eval-key-0123456789abcdefghij"
PROFILE = "local-text"
NO_EMBEDDING_PROFILE = "docbank-pdf-text"
EMBED_MODEL = "bartowski/granite-embedding-30m-english-GGUF:F16"
EMBED_DIMENSIONS = 384
FLOORS = [None, 0.05, 0.1, 0.15, 0.2, 0.3, 0.4, 0.5]
MODES = ["lexical", "semantic", "hybrid"]
RECALL_TOLERANCE = 0.05
HERE = os.path.dirname(os.path.abspath(__file__))


# ---- metrics (pure; covered by test_metrics.py) -----------------------------

def recall_at_k(names, relevant, k):
    return len(set(names[:k]) & set(relevant)) / len(relevant)


def reciprocal_rank(names, relevant):
    for position, name in enumerate(names, 1):
        if name in relevant:
            return 1 / position
    return 0.0


def absent_accuracy(result_lists):
    """Share of absent-topic queries that returned no hit; None without queries."""
    if not result_lists:
        return None
    return sum(1 for names in result_lists if not names) / len(result_lists)


def score_presence(hits):
    """For each lane, [hits with the lane's raw score, hits the lane returned]."""
    out = {}
    for lane in ("lexical", "semantic"):
        returned = [h for h in hits if h.get(lane + "_rank", 0) > 0]
        out[lane] = [sum(1 for h in returned if h.get(lane + "_score") is not None), len(returned)]
    return out


def choose_floor(rows, tolerance=RECALL_TOLERANCE):
    """Lowest floor that rejects every absent query and keeps recall within
    `tolerance` of the unfloored row. rows[0] is the unfloored row."""
    base = rows[0]["recall"]
    for row in rows[1:]:
        if row["absent"] == 1.0 and row["recall"] >= base - tolerance:
            return row["floor"]
    return None


# ---- stand-in embedding server ---------------------------------------------

class StandInEmbedder:
    """Deterministic hash vectors. Each word has a fixed pseudo-random unit
    direction; a text is the normalised sum of its words. Synonym pairs share
    one direction, so a query written in synonyms still reaches its documents."""

    def __init__(self, synonyms):
        self.canonical = {synonym: word for word, synonym in synonyms}
        self.cache = {}
        self.hold = threading.Event()  # set: embedding requests wait until cleared
        self.requests = 0

    def word(self, w):
        w = self.canonical.get(w, w)
        if w not in self.cache:
            rng = random.Random(hashlib.sha256(w.encode()).digest())
            self.cache[w] = [rng.gauss(0, 1) for _ in range(EMBED_DIMENSIONS)]
        return self.cache[w]

    def vector(self, text):
        total = [0.0] * EMBED_DIMENSIONS
        for w in re.findall(r"[a-z]+", re.sub(r"^search_(document|query): ", "", text.lower())):
            total = [a + b for a, b in zip(total, self.word(w))]
        norm = math.sqrt(sum(x * x for x in total)) or 1.0
        return [x / norm for x in total]

    def serve(self):
        embedder = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def reply(self, obj):
                body = json.dumps(obj).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def do_GET(self):
                if self.path == "/api/ping":
                    self.reply({"ok": True, "service": "kit-embed", "version": "2", "pid": os.getpid()})
                elif self.path == "/v1/models":
                    self.reply({"models": ["nomic-embed-text", EMBED_MODEL]})
                else:
                    self.send_error(404)

            def do_POST(self):
                request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                embedder.requests += 1
                while embedder.hold.is_set():
                    time.sleep(0.05)
                data = [{"object": "embedding", "index": i, "embedding": embedder.vector(t)}
                        for i, t in enumerate(request["input"])]
                try:
                    self.reply({"object": "list", "model": EMBED_MODEL, "data": data})
                except OSError:
                    pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        server.daemon_threads = True
        threading.Thread(target=server.serve_forever, daemon=True).start()
        return server


# ---- scratch vault ----------------------------------------------------------

def run_cli(cmd, env, timeout=180):
    return subprocess.run(cmd, env=env, capture_output=True, text=True, timeout=timeout)


class Vault:
    def __init__(self, binary, embedder):
        self.bin, self.embedder = binary, embedder
        self.dir = tempfile.mkdtemp(prefix="search-floor-eval-")
        os.chmod(self.dir, 0o700)
        self.home = os.path.join(self.dir, "vault")
        os.makedirs(self.home, mode=0o700)
        self.user_home = os.path.join(self.dir, "home")
        embeddings = os.path.join(self.user_home, ".kenn", "embeddings")
        os.makedirs(embeddings)
        self.server = embedder.serve()
        record = {"pid": os.getpid(), "network": "tcp", "address": "127.0.0.1:%d" % self.server.server_port,
                  "service": "kit-embed", "version": "2", "started_at": "2026-01-01T00:00:00Z"}
        with open(os.path.join(embeddings, "kit-embed.%d.json" % os.getpid()), "w") as f:
            json.dump(record, f)
        # Keep the owner's own daemon settings out of the scratch daemon.
        parent = {k: val for k, val in os.environ.items() if not k.startswith("DOCBANK_")}
        self.env = dict(parent, DOCBANK_HOME=self.home, DOCBANK_API_KEY=API_KEY, DOCBANK_API_PORT="0",
                        HOME=self.user_home, USERPROFILE=self.user_home, DO_NOT_TRACK="1")
        self.addr = None

    def cli(self, *args, timeout=180):
        return run_cli([self.bin, *args], self.env, timeout)

    def start(self):
        p = self.cli("daemon", "start")
        if p.returncode != 0:
            raise RuntimeError("daemon start failed: " + (p.stderr or p.stdout).strip()[:200])
        self.refresh()

    def refresh(self):
        self.addr = json.loads(self.cli("daemon", "status", "--json").stdout)["address"]

    def stop(self):
        self.cli("daemon", "stop")

    def close(self):
        self.embedder.hold.clear()
        self.stop()
        self.server.shutdown()
        shutil.rmtree(self.dir, ignore_errors=True)

    def http(self, method, path, body=None, headers=None):
        conn = http.client.HTTPConnection(self.addr, timeout=60)
        h = {"X-Api-Key": API_KEY}
        h.update(headers or {})
        data = body
        if isinstance(body, (dict, list)):
            data, h["Content-Type"] = json.dumps(body), "application/json"
        conn.request(method, path, data, h)
        r = conn.getresponse()
        raw = r.read().decode("utf-8", "replace")
        conn.close()
        return r.status, raw

    def upload(self, name, text):
        content = text.encode()
        boundary = "b" + uuid.uuid4().hex
        body = (f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{name}"\r\n'
                "Content-Type: text/plain\r\n\r\n").encode() + content + f"\r\n--{boundary}--\r\n".encode()
        status, raw = self.http("POST", f"/api/v1/uploads?parent_path=/eval&name={name}", body, {
            "Content-Type": f"multipart/form-data; boundary={boundary}",
            "X-Docbank-Blob-Hash": hashlib.sha256(content).hexdigest(),
            "X-Docbank-Blob-Size": str(len(content))})
        if status not in (200, 201):
            raise RuntimeError(f"upload {name}: {status} {raw[:200]}")

    def covered_path(self):
        return os.path.join(self.home, "local-text.covered")

    def search(self, query, mode, profile=PROFILE, floor=None, limit=10, **extra):
        body = {"query": query, "mode": mode, "profile": profile, "limit": limit}
        body.update(extra or {"scope": {"kind": "all_live"}})
        if floor is not None:
            body["min_similarity"] = floor
        status, raw = self.http("POST", "/api/v1/search", body)
        try:
            report = json.loads(raw)
        except ValueError:
            report = {}
        return status, report

    def version_id(self, name):
        p = self.cli("document", "stat", "/eval/" + name, "--json")
        return json.loads(p.stdout)["current_version_id"]

    def media_search(self, query, mode, version_id):
        """Search one media source selector whose transcript is not ready."""
        status, raw = self.http("POST", "/api/v1/processing/source-fences/resolve", {"content_version_ids": [version_id]})
        fence = json.loads(raw)["fence"]
        source = {"source_id": "eval-source", "source_version_id": "eval-source-version", "content_version_id": version_id}
        return self.search(query, mode, fence=fence, media_sources=[source])


def wait_for(condition, what, timeout=90):
    deadline = time.time() + timeout
    while time.time() < deadline:
        if condition():
            return
        time.sleep(0.25)
    raise RuntimeError("timed out waiting for " + what)


def names(report):
    return [os.path.basename(r.get("path", "")) for r in report.get("results", [])]


# ---- measurement ------------------------------------------------------------

def measure_quality(v, queries, limit):
    """Per-mode, per-floor absent accuracy and present recall@k and MRR."""
    present = [q for q in queries if q["kind"] == "present"]
    absent = [q for q in queries if q["kind"] == "absent"]
    out = {}
    for mode in MODES:
        rows = []
        for floor in FLOORS if mode != "lexical" else [None]:
            statuses, absent_lists = set(), []
            recalls, rrs = [], []
            for q in absent:
                status, report = v.search(q["text"], mode, floor=floor, limit=limit)
                statuses.add(status)
                absent_lists.append(names(report))
            for q in present:
                status, report = v.search(q["text"], mode, floor=floor, limit=limit)
                statuses.add(status)
                n = names(report)
                recalls.append(recall_at_k(n, q["relevant"], limit))
                rrs.append(reciprocal_rank(n, q["relevant"]))
            if statuses != {200}:
                rows.append({"floor": floor, "unsupported": "HTTP " + "/".join(str(s) for s in sorted(statuses))})
                continue
            rows.append({"floor": floor, "absent": absent_accuracy(absent_lists),
                         "recall": sum(recalls) / len(recalls), "mrr": sum(rrs) / len(rrs),
                         "absent_hits": sum(len(x) for x in absent_lists)})
        out[mode] = rows
    return out


def measure_scores(v, queries, limit):
    out = {}
    for mode in MODES:
        hits = []
        for q in queries:
            status, report = v.search(q["text"], mode, limit=limit)
            hits += report.get("results", []) if status == 200 else []
        presence = score_presence(hits)
        out[mode] = {"hits": len(hits), **presence}
    return out


def mode_row(requested, status, report):
    return {"requested": requested, "status": status, "code": report.get("code"),
            "actual": report.get("actual_mode"),
            "reported_requested": report.get("requested_mode"),
            "degradations": report.get("degradations") or []}


def measure_modes(v, embedder, fixture, query):
    scenarios = {}
    version = v.version_id(fixture["docs"][0]["name"])
    # Embedded index ready: every request runs as asked.
    ready = {}
    for mode in ("lexical", "semantic", "hybrid"):
        ready[mode] = mode_row(mode, *v.search(query, mode))
    ready["hybrid (media sources)"] = mode_row("hybrid", *v.media_search(query, "hybrid", version))
    scenarios["index ready"] = ready
    # A profile with no embedding binding: hybrid has no vector lane to run.
    scenarios["profile without embeddings"] = {
        "hybrid": mode_row("hybrid", *v.search(query, "hybrid", profile=NO_EMBEDDING_PROFILE))}
    # Built-in index rebuilding: hold embedding, queue a new document, restart.
    embedder.hold.set()
    v.upload("late-doc.txt", fixture["docs"][0]["text"])
    v.stop()
    if os.path.exists(v.covered_path()):
        os.remove(v.covered_path())
    v.start()
    building = {}
    for mode in ("hybrid", "semantic"):
        building[mode] = mode_row(mode, *v.search(query, mode))
    building["hybrid (media sources)"] = mode_row("hybrid", *v.media_search(query, "hybrid", version))
    building["auto (media sources)"] = mode_row("auto", *v.media_search(query, "auto", version))
    scenarios["index rebuilding"] = building
    embedder.hold.clear()
    wait_for(lambda: os.path.exists(v.covered_path()), "index rebuild")
    return scenarios


class MCP:
    """Minimal stdio client for `docbank mcp`."""

    def __init__(self, v):
        self.p = subprocess.Popen([v.bin, "mcp"], env=v.env, stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
        self.id = 0
        self.call("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                 "clientInfo": {"name": "eval", "version": "1"}})
        self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized"}) + "\n")
        self.p.stdin.flush()

    def call(self, method, params=None):
        self.id += 1
        self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": self.id, "method": method, "params": params or {}}) + "\n")
        self.p.stdin.flush()
        while True:
            line = self.p.stdout.readline()
            if not line:
                raise RuntimeError("mcp closed")
            message = json.loads(line)
            if message.get("id") == self.id:
                return message

    def close(self):
        self.p.stdin.close()
        try:
            self.p.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.p.kill()


def measure_floor_errors(v, query, version):
    """Error text for each invalid min_similarity, per boundary.
    HTTP cannot carry NaN (JSON has no such number), so it has only the mode case."""
    cases = [("lexical mode with a floor", "lexical", "0.4"), ("auto mode with a floor", "auto", "0.4"),
             ("hybrid mode with a NaN floor", "hybrid", "NaN")]
    out = {}
    mcp = MCP(v)
    try:
        for label, mode, floor in cases:
            row = {}
            p = v.cli("search", query, "--mode", mode, "--profile", PROFILE, "--source-version", version,
                      "--min-similarity", floor)
            row["cli"] = "exit %d: %s" % (p.returncode, (p.stderr or p.stdout).strip().splitlines()[0][:160])
            if floor != "NaN":
                status, report = v.search(query, mode, floor=float(floor))
                row["http"] = "HTTP %d: %s" % (status, report.get("detail") or report.get("title") or "")[:160]
                reply = mcp.call("tools/call", {"name": "search_documents", "arguments": {
                    "query": query, "mode": mode, "profile": PROFILE, "min_similarity": float(floor), "filters": {}}})
                err = reply.get("error") or {}
                row["mcp"] = "error %s: %s" % (err.get("code"), err.get("message", "")[:160]) if err else "accepted"
            else:
                row["http"] = row["mcp"] = "n/a"
            out[label] = row
    finally:
        mcp.close()
    return out


def measure(binary, fixture):
    embedder = StandInEmbedder(fixture["synonyms"])
    v = Vault(binary, embedder)
    try:
        v.start()
        for doc in fixture["docs"]:
            v.upload(doc["name"], doc["text"])
        setup = v.cli("processing", "local", "--server", "local", timeout=300)
        if setup.returncode != 0:
            return {"supported": False, "error": (setup.stderr or setup.stdout).strip()[:200]}
        v.refresh()
        wait_for(lambda: os.path.exists(v.covered_path()), "index build")

        def ready():
            s, r = v.search(fixture["queries"][0]["text"], "semantic")
            return s == 200 and r.get("results")
        wait_for(ready, "semantic results")
        limit = fixture["limit"]
        result = {"supported": True, "limit": limit,
                  "queries": {k: sum(1 for q in fixture["queries"] if q["kind"] == k) for k in ("present", "absent")},
                  "documents": len(fixture["docs"])}
        result["quality"] = measure_quality(v, fixture["queries"], limit)
        result["scores"] = measure_scores(v, fixture["queries"], limit)
        result["floor_errors"] = measure_floor_errors(v, fixture["queries"][0]["text"], v.version_id(fixture["docs"][0]["name"]))
        result["modes"] = measure_modes(v, embedder, fixture, fixture["queries"][0]["text"])
        semantic_rows = result["quality"]["semantic"]
        usable = [r for r in semantic_rows if "unsupported" not in r]
        result["chosen_floor"] = choose_floor(usable) if len(usable) == len(semantic_rows) else None
        return result
    finally:
        v.close()


# ---- commands ---------------------------------------------------------------

def cmd_run(a):
    with open(os.path.join(HERE, "fixture.json")) as f:
        fixture = json.load(f)
    json.dump({"label": a.label or os.path.basename(a.bin), **measure(a.bin, fixture)},
              sys.stdout, indent=2, sort_keys=True)
    print()


def fmt(x, digits=3):
    return "n/a" if x is None else ("%.*f" % (digits, x) if isinstance(x, float) else str(x))


def pct(pair):
    return "n/a" if not pair[1] else "%d%% (%d/%d)" % (round(100 * pair[0] / pair[1]), pair[0], pair[1])


def cmd_compare(a):
    before, after = (json.load(open(p)) for p in (a.before, a.after))
    for name, r in (("before", before), ("after", after)):
        if not r.get("supported"):
            print(f"{name}: unsupported ({r.get('error', '')})")
            return
    q = after["quality"]
    print("Set: %d documents, %d present-topic and %d absent-topic queries.\n" % (
        after["documents"], after["queries"]["present"], after["queries"]["absent"]))

    print("### Absent-topic accuracy (share of absent-topic queries with no hit)\n")
    print("| Mode | Before | After, no floor | After, chosen floor | Delta (no floor to chosen) |")
    print("| --- | --- | --- | --- | --- |")
    chosen = after.get("chosen_floor")
    for mode in ("semantic", "hybrid"):
        b0 = before["quality"][mode][0]["absent"]
        a0 = q[mode][0]["absent"]
        row = next((r for r in q[mode] if r["floor"] == chosen), None) if chosen is not None else None
        a1 = row["absent"] if row else None
        delta = "n/a" if a1 is None else "%+.3f" % (a1 - a0)
        print(f"| {mode} | {fmt(b0)} | {fmt(a0)} | {fmt(a1)} | {delta} |")
    print(f"\nChosen floor for this stand-in embedder: {fmt(chosen)} "
          "(lowest floor that rejects every absent query with semantic recall within %.2f of unfloored)." % RECALL_TOLERANCE)

    print("\n### Present-topic recall@%d and MRR\n" % after["limit"])
    print("| Mode | Before recall | Before MRR | After recall (no floor) | After MRR (no floor) | After recall (chosen) | After MRR (chosen) |")
    print("| --- | --- | --- | --- | --- | --- | --- |")
    for mode in MODES:
        b, a0 = before["quality"][mode][0], q[mode][0]
        row = next((r for r in q[mode] if r["floor"] == chosen), a0) if chosen is not None and mode != "lexical" else a0
        print(f"| {mode} | {fmt(b['recall'])} | {fmt(b['mrr'])} | {fmt(a0['recall'])} | {fmt(a0['mrr'])} | {fmt(row['recall'])} | {fmt(row['mrr'])} |")

    print("\n### Floor sweep (after)\n")
    print("| Floor | semantic absent | semantic recall | semantic MRR | hybrid absent | hybrid recall | hybrid MRR |")
    print("| --- | --- | --- | --- | --- | --- | --- |")
    for s, h in zip(q["semantic"], q["hybrid"]):
        label = "none" if s["floor"] is None else fmt(s["floor"], 2)
        if "unsupported" in s:
            print(f"| {label} | {s['unsupported']} | | | {h['unsupported']} | | |")
        else:
            print(f"| {label} | {fmt(s['absent'])} | {fmt(s['recall'])} | {fmt(s['mrr'])} | {fmt(h['absent'])} | {fmt(h['recall'])} | {fmt(h['mrr'])} |")
    print("\nBefore, floors above `none`: " + "; ".join(
        "%s %s" % (m, next((r["unsupported"] for r in before["quality"][m] if "unsupported" in r), "accepted"))
        for m in ("semantic", "hybrid")))

    print("\n### Hits carrying the raw score of each lane that returned them\n")
    print("| Mode | Lane | Before | After |")
    print("| --- | --- | --- | --- |")
    for mode in MODES:
        for lane in ("lexical", "semantic"):
            if after["scores"][mode][lane][1] or before["scores"][mode][lane][1]:
                print(f"| {mode} | {lane} | {pct(before['scores'][mode][lane])} | {pct(after['scores'][mode][lane])} |")

    print("\n### Requests where the actual mode differs from the requested mode\n")
    print("| Scenario | Request | Before: actual (reasons) | After: actual (reasons) |")
    print("| --- | --- | --- | --- |")
    differs = {"before": 0, "after": 0}
    unreported = {"before": 0, "after": 0}
    total = 0
    for scenario, rows in after["modes"].items():
        for mode, row in rows.items():
            b = before["modes"].get(scenario, {}).get(mode)
            total += 1
            cells = []
            for side, r in (("before", b), ("after", row)):
                if r is None:
                    cells.append("n/a")
                    continue
                if r["status"] != 200:
                    cells.append("refused: HTTP %d %s" % (r["status"], r.get("code") or ""))
                    continue
                if r["actual"] is None:
                    unreported[side] += 1
                    cells.append("not reported")
                    continue
                if r["actual"] != r["requested"]:
                    differs[side] += 1
                cells.append("%s (%s)" % (r["actual"], ", ".join(r["degradations"]) or "no reason given"))
            print(f"| {scenario} | {mode} | {cells[0]} | {cells[1]} |")
    print(f"\nRequests run: {total}. Actual mode differs: before {differs['before']}, after {differs['after']}.")
    if unreported["before"] or unreported["after"]:
        print(f"Responses without an actual mode: before {unreported['before']}, after {unreported['after']} (not counted above).")
    print("\n### Error text for an invalid `min_similarity`\n")
    print("| Case | Boundary | Before | After |")
    print("| --- | --- | --- | --- |")
    for case, row in after.get("floor_errors", {}).items():
        for boundary in ("cli", "mcp", "http"):
            old = before.get("floor_errors", {}).get(case, {}).get(boundary, "n/a")
            print(f"| {case} | {boundary.upper()} | {old} | {row[boundary]} |")
    named = lambda r: sum(1 for rows in r["modes"].values() for x in rows.values()
                          if x["status"] == 200 and x["actual"] not in (None, x["requested"]) and x["degradations"])
    print(f"Of those, with a named reason: before {named(before)}, after {named(after)}.")


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(required=True)
    r = sub.add_parser("run", help="measure one binary")
    r.add_argument("--bin", required=True)
    r.add_argument("--label")
    r.set_defaults(fn=cmd_run)
    c = sub.add_parser("compare")
    c.add_argument("before"), c.add_argument("after")
    c.set_defaults(fn=cmd_compare)
    a = ap.parse_args()
    a.fn(a)
