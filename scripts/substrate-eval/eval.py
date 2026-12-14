#!/usr/bin/env python3
"""Before/after eval for substrate mode.

Black-box: drives a built `docbank` binary over its CLI, HTTP API and stdio MCP
server against a scratch vault seeded with synthetic documents only.

  eval.py run --bin PATH --mode default|substrate [--label NAME] > result.json
  eval.py compare before.json after.json

`run` measures, for one binary and mode:
  * the MCP tools listed by `docbank mcp` (count and names);
  * how each built-in intake endpoint responds (accepted, refused with the
    typed `intake_disabled` error, or reached its handler and failed validation);
  * the results of fixed search queries over the HTTP API and the MCP
    `search_documents` tool.
A binary that predates substrate mode rejects the `[substrate]` table, so its
substrate run reports `supported: false`.
"""
import argparse, hashlib, http.client, json, os, shutil, subprocess, sys, tempfile, time, uuid

API_KEY = "synthetic-eval-key-0123456789abcdefghij"
ALLOWLIST = ["search_documents", "get_document", "get_vault_info"]

# Synthetic corpus: name -> text. Words are made up for this eval.
CORPUS = {
    "alpha-notes.txt": "zephyr quillon marble garden notes about the quillon index",
    "beta-report.txt": "marble orchard report; the zephyr team met on a synthetic date",
    "gamma-list.txt": "grocery list: apples pears plums and one quillon",
    "delta-memo.txt": "memo without any of the distinctive words",
}
QUERIES = ["quillon", "zephyr", "marble", "apples", "nonexistentword"]


def run(cmd, env, timeout=60, stdin=None):
    return subprocess.run(cmd, env=env, input=stdin, capture_output=True, text=True, timeout=timeout)


class Vault:
    def __init__(self, binary, mode):
        self.bin, self.mode = binary, mode
        self.dir = tempfile.mkdtemp(prefix="substrate-eval-")
        os.chmod(self.dir, 0o700)
        self.home = os.path.join(self.dir, "vault")
        os.makedirs(self.home, mode=0o700)
        self.inbox = os.path.join(self.dir, "inbox")
        os.makedirs(self.inbox)
        with open(os.path.join(self.inbox, "probe.txt"), "w") as f:
            f.write("synthetic ingest probe")
        if mode == "substrate":
            with open(os.path.join(self.home, "config.toml"), "w") as f:
                f.write('[substrate]\nenabled = true\nmcp_tools = %s\n' % json.dumps(ALLOWLIST))
        self.env = dict(os.environ, DOCBANK_HOME=self.home, DOCBANK_API_KEY=API_KEY,
                        DOCBANK_API_PORT="0", HOME=self.dir)
        self.addr = None

    def start(self):
        p = run([self.bin, "daemon", "start"], self.env)
        if p.returncode != 0:
            return (p.stderr or p.stdout).strip().splitlines()[0] if (p.stderr or p.stdout).strip() else "start failed"
        s = run([self.bin, "daemon", "status", "--json"], self.env)
        self.addr = json.loads(s.stdout)["address"]
        return None

    def stop(self):
        run([self.bin, "daemon", "stop"], self.env)
        shutil.rmtree(self.dir, ignore_errors=True)

    def http(self, method, path, body=None, headers=None):
        conn = http.client.HTTPConnection(self.addr, timeout=30)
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

    def upload(self, name, text, extra_headers=None):
        content = text.encode()
        boundary = "b" + uuid.uuid4().hex
        body = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\n"
                "Content-Type: text/plain\r\n\r\n").encode() + content + f"\r\n--{boundary}--\r\n".encode()
        h = {"Content-Type": f"multipart/form-data; boundary={boundary}",
             "X-Docbank-Blob-Hash": hashlib.sha256(content).hexdigest(),
             "X-Docbank-Blob-Size": str(len(content))}
        h.update(extra_headers or {})
        return self.http("POST", f"/api/v1/uploads?parent_path=/eval&name={name}", body, h)


def classify(status, raw):
    try:
        code = json.loads(raw).get("code", "")
    except ValueError:
        code = ""
    if status == 403 and code == "intake_disabled":
        return "refused:intake_disabled"
    if 200 <= status < 300:
        return "accepted"
    return f"reached:{status}"


def intake_probes(v):
    fetch = json.dumps({"version": 1, "requested_url": "https://example.test/a.txt",
                        "final_url": "https://example.test/a.txt", "fetched_at": "2026-01-01T00:00:00Z"})
    probes = [
        ("ingest", "POST", "/api/v1/ingest", {"paths": [v.inbox + "/probe.txt"], "dest": "/ingested"}),
        ("ingest_preflight", "POST", "/api/v1/ingest/preflight", {"paths": [v.inbox]}),
        ("ingest_stream", "POST", "/api/v1/ingest/stream", {"paths": [v.inbox], "dest": "/ingested-stream"}),
        ("push_sources", "GET", "/api/v1/push/sources?push_name=eval", None),
        ("push_upload", "POST", "/api/v1/push/uploads", b""),
        ("mailbox_container", "POST", "/api/v1/mailbox/containers",
         {"id": "eval-container", "sha256": "0" * 64, "size": 1, "format": "mbox"}),
        ("mailbox_transfer", "POST", "/api/v1/mailbox/transfers", b""),
        ("package_container", "POST", "/api/v1/packages/containers",
         {"id": "eval-package", "sha256": "0" * 64, "size": 1, "format": "zip"}),
        ("package_preflight", "POST", "/api/v1/packages/preflights", {}),
        ("package_import", "POST", "/api/v1/packages/imports", {}),
        ("photo_import", "POST", "/api/v1/photos/imports", {}),
        ("photo_checkout", "POST", "/api/v1/photos/checkouts", {}),
        ("web_upload_socket", "GET", "/api/daemon/web-upload", None),
        ("watch_add", "POST", "/api/v1/settings/watches", {"name": "eval", "source": v.inbox, "destination": "/w"}),
        ("watch_remove", "DELETE", "/api/v1/settings/watches", {"name": "eval"}),
    ]
    out = {}
    for name, method, path, body in probes:
        out[name] = classify(*v.http(method, path, body))
    fetched = v.upload("fetched.txt", "synthetic fetched text", {"X-Docbank-Url-Fetch": fetch})
    out["upload_url_fetch"] = classify(*fetched)
    plain = v.upload("plain.txt", "synthetic published text")
    out["upload_plain"] = classify(*plain)
    return out


class MCP:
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
            msg = json.loads(line)
            if msg.get("id") == self.id:
                return msg

    def close(self):
        self.p.stdin.close()
        try:
            self.p.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.p.kill()


def http_search(v):
    out = {}
    for q in QUERIES:
        status, raw = v.http("GET", "/api/v1/search?q=" + q)
        hits = json.loads(raw).get("hits", []) if status == 200 else []
        out[q] = [h.get("path", "") for h in hits]
    return out


def mcp_search(m):
    out = {}
    for q in QUERIES:
        r = m.call("tools/call", {"name": "search_documents", "arguments": {"query": q, "filters": {}}})
        res = r.get("result") or {}
        if "error" in r or res.get("isError"):
            out[q] = "error"
            continue
        content = res.get("structuredContent") or {}
        out[q] = [i.get("path", "") for i in content.get("results", [])]
    return out


def measure(binary, mode):
    v = Vault(binary, mode)
    try:
        failure = v.start()
        if failure:
            return {"supported": False, "start_error": failure}
        for name, text in CORPUS.items():
            status, raw = v.upload(name, text)
            assert status in (200, 201), (name, status, raw)
        for _ in range(50):  # wait for the plain-text index to cover the corpus
            if all(http_search(v)[q] for q in ("quillon", "zephyr", "marble", "apples")):
                break
            time.sleep(0.2)
        result = {"supported": True}
        m = MCP(v)
        try:
            tools = [t["name"] for t in m.call("tools/list")["result"]["tools"]]
            result["mcp_tools"] = {"count": len(tools), "names": sorted(tools)}
            result["mcp_search"] = mcp_search(m) if "search_documents" in tools else "tool-not-listed"
        finally:
            m.close()
        result["http_search"] = http_search(v)
        result["intake"] = intake_probes(v)
        result["intake_accepted"] = sum(1 for s in result["intake"].values() if s == "accepted")
        result["intake_refused"] = sum(1 for s in result["intake"].values() if s.startswith("refused:"))
        return result
    finally:
        v.stop()


def cmd_run(a):
    json.dump({"label": a.label or os.path.basename(a.bin), "mode": a.mode, **measure(a.bin, a.mode)},
              sys.stdout, indent=2, sort_keys=True)
    print()


def cmd_compare(a):
    before, after = (json.load(open(p)) for p in (a.before, a.after))
    rows = []
    def row(measure, b, c, ok=None):
        rows.append((measure, b, c, "" if ok is None else ("same" if ok else "CHANGED")))
    for mode in ("default", "substrate"):
        b, c = before[mode], after[mode]
        if not b.get("supported"):
            row(f"{mode}: supported", "no (%s)" % b.get("start_error", "")[:60], "yes" if c.get("supported") else "no")
            if not c.get("supported"):
                continue
            row(f"{mode}: MCP tools listed", "n/a", c["mcp_tools"]["count"])
            row(f"{mode}: intake probes accepted", "n/a", c["intake_accepted"])
            row(f"{mode}: intake probes refused (intake_disabled)", "n/a", c["intake_refused"])
            row(f"{mode}: search results vs default", "n/a",
                "same" if c["http_search"] == after["default"]["http_search"] else "CHANGED")
            continue
        row(f"{mode}: MCP tools listed", b["mcp_tools"]["count"], c["mcp_tools"]["count"], b["mcp_tools"]["names"] == c["mcp_tools"]["names"])
        row(f"{mode}: intake probes accepted", b["intake_accepted"], c["intake_accepted"], b["intake"] == c["intake"])
        row(f"{mode}: intake probes refused (intake_disabled)", b["intake_refused"], c["intake_refused"])
        row(f"{mode}: HTTP search results", "queries=%d" % len(b["http_search"]), "queries=%d" % len(c["http_search"]),
            b["http_search"] == c["http_search"])
        row(f"{mode}: MCP search results", "-", "-", b["mcp_search"] == c["mcp_search"])
    d, s = after["default"], after["substrate"]
    row("substrate vs default: search results (same queries)", "", "", s["http_search"] == d["http_search"] and s["mcp_search"] == d["mcp_search"])
    row("substrate: only allowlist listed", "", sorted(ALLOWLIST) == s["mcp_tools"]["names"], True if sorted(ALLOWLIST) == s["mcp_tools"]["names"] else False)
    print("| Measure | Before | After | Default parity |")
    print("| --- | --- | --- | --- |")
    for r in rows:
        print("| " + " | ".join(str(x) for x in r) + " |")
    print("\nPer-probe intake status (default / substrate, after):")
    for name in sorted(d["intake"]):
        print(f"- {name}: {d['intake'][name]} / {s['intake'][name]}")


def cmd_full(a):
    out = {}
    for mode in ("default", "substrate"):
        out[mode] = measure(a.bin, mode)
    json.dump({"label": a.label or os.path.basename(a.bin), **out}, sys.stdout, indent=2, sort_keys=True)
    print()


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(required=True)
    r = sub.add_parser("run", help="measure default and substrate mode for one binary")
    r.add_argument("--bin", required=True)
    r.add_argument("--label")
    r.set_defaults(fn=cmd_full)
    c = sub.add_parser("compare")
    c.add_argument("before"), c.add_argument("after")
    c.set_defaults(fn=cmd_compare)
    a = ap.parse_args()
    a.fn(a)
