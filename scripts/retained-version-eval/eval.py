#!/usr/bin/env python3
"""Before/after eval for fenced reads of a retained, non-current version.

Black-box: drives a built `docbank` binary over its HTTP API and stdio MCP
server against a scratch vault of synthetic documents. Each document is
processed as version 1 ("reviewed"), then replaced by version 2 ("unreviewed").
The eval then reads version 1 through every fenced operation. It reuses the
scratch vault and stand-in embedding server of ../search-floor-eval, so it
needs no network, model or private data; all words come from this file.

  eval.py run --bin PATH [--label NAME] [--docs N] > result.json
  eval.py compare before.json after.json
  python3 -m unittest            # percentile check, in this directory

`run` measures, for one binary:
  * per-operation failures when reading version 1 after version 2 exists
    (fence resolution, fenced search, coverage, as-of validity, rendition
    select/window/text, document summary, MCP search_documents,
    answer_question and get_document);
  * leaks: unfenced search results that name version 1 (must be 0);
  * fenced-search latency p50 and p95 in milliseconds.
"""
import argparse, hashlib, importlib.util, json, os, subprocess, sys, time, urllib.parse

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("floor_eval", os.path.join(HERE, "..", "search-floor-eval", "eval.py"))
floor = importlib.util.module_from_spec(spec)
spec.loader.exec_module(floor)

PROFILE = floor.PROFILE
OPERATIONS = ["fence_resolve", "search", "coverage", "as_of_validity", "rendition_select", "rendition_window",
              "rendition_text", "document_summary", "mcp_search_documents", "mcp_answer_question", "mcp_get_document"]
SYLLABLES = ["bar", "dol", "fen", "gar", "hul", "jin", "kep", "lom", "nar", "pel", "qui", "ros", "sul", "tam", "vor", "wex"]


def percentile(values, fraction):
    """Nearest-rank percentile of a non-empty list."""
    ordered = sorted(values)
    rank = -(-len(ordered) * fraction // 1)  # ceil
    return ordered[max(0, min(len(ordered) - 1, int(rank) - 1))]


def word(prefix, index):
    return prefix + SYLLABLES[index % 16] + SYLLABLES[(index // 16 + index) % 16] + SYLLABLES[(index * 7 + 3) % 16]


def documents(count):
    """(name, version-1 word, version-2 word, version-1 text, version-2 text)."""
    out = []
    for i in range(count):
        one, two = word("rev", i), word("new", i)
        out.append((f"doc-{i:03d}.txt", one, two,
                    f"reviewed synthetic note {one} about topic {i}", f"unreviewed synthetic draft {two} about topic {i}"))
    return out


class MCP:
    def __init__(self, v):
        self.p = subprocess.Popen([v.bin, "mcp"], env=v.env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                  stderr=subprocess.DEVNULL, text=True)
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

    def tool(self, name, arguments, wait=30):
        """Call a tool; retry while the embedded index rebuilds after a replacement."""
        deadline = time.time() + wait
        while True:
            message = self.call("tools/call", {"name": name, "arguments": arguments})
            result = message.get("result") or {}
            content = result.get("structuredContent") or {}
            if result.get("isError") and content.get("code") in ("index_unavailable", "stale_index") and time.time() < deadline:
                time.sleep(1)
                continue
            if "error" in message or result.get("isError"):
                print("tool %s failed: %s" % (name, json.dumps(content)[:200]), file=sys.stderr)
                return None
            return content

    def close(self):
        self.p.stdin.close()
        try:
            self.p.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.p.kill()


def ok(status):
    return 200 <= status < 300


def body(raw):
    try:
        return json.loads(raw)
    except ValueError:
        return {}


def replace_content(v, node, text):
    content = text.encode()
    status, raw = v.http("PUT", f"/api/v1/nodes/{node['id']}/content", content, {
        "If-Match": str(node["revision"]), "Content-Type": "text/plain",
        "X-Docbank-Blob-Hash": hashlib.sha256(content).hexdigest(), "X-Docbank-Blob-Size": str(len(content))})
    if not ok(status):
        raise RuntimeError(f"replace {node['name']}: {status} {raw[:200]}")
    return body(raw)["version"]["id"]


def prepare(v, docs):
    for name, _, _, text, _ in docs:
        v.upload(name, text)
    setup = v.cli("processing", "local", "--server", "local", timeout=300)
    if setup.returncode != 0:
        raise RuntimeError("processing setup failed: " + (setup.stderr or setup.stdout).strip()[:200])
    v.refresh()
    floor.wait_for(lambda: os.path.exists(v.covered_path()), "index build")
    for name, one, *_ in docs:
        floor.wait_for(lambda: ok(v.search(one, "lexical")[0]) and v.search(one, "lexical")[1].get("results"),
                       "version 1 of " + name)
    # The embedded semantic index builds after the lexical one; wait for it so
    # semantic-capable tools see version 1 before it is replaced.
    first = docs[0][1]
    floor.wait_for(lambda: ok(v.search(first, "semantic")[0]) and v.search(first, "semantic")[1].get("results"),
                   "semantic index")
    nodes = []
    for name, one, two, _, new_text in docs:
        status, raw = v.http("GET", "/api/v1/path?path=" + urllib.parse.quote("/eval/" + name))
        node = body(raw)
        before = {"id": node["id"], "name": name, "revision": node["revision"], "path": "/eval/" + name,
                  "v1": node["current_version_id"], "blob_hash": node["blob_hash"], "size": node["size"]}
        before["v2"] = replace_content(v, before, new_text)
        status, raw = v.http("GET", f"/api/v1/nodes/{node['id']}/versions")
        revisions = {item["id"]: item["node_revision"] for item in body(raw).get("items", [])}
        before["v1_revision"] = revisions.get(before["v1"], 0)
        nodes.append((before, one, two))
    return nodes


def vault_id(v):
    return body(v.http("GET", "/api/v1/vault")[1]).get("vault_id", "")


def measure_node(v, mcp, vault, node, one):
    """Return {operation: bool} for reading version 1; one entry per OPERATIONS."""
    v1 = node["v1"]
    fence = {"vault_uid": vault, "content_version_ids": [v1]}
    result = dict.fromkeys(OPERATIONS, False)
    status, raw = v.http("POST", "/api/v1/processing/source-fences/resolve", {"content_version_ids": [v1]})
    result["fence_resolve"] = ok(status)
    started = time.perf_counter()
    status, raw = v.http("POST", "/api/v1/search", {"query": one, "mode": "lexical", "profile": PROFILE, "limit": 10, "fence": fence})
    elapsed = (time.perf_counter() - started) * 1000
    result["search"] = ok(status) and any(r.get("content_version_id") == v1 for r in body(raw).get("results", []))
    status, raw = v.http("POST", "/api/v1/search", {"query": one, "mode": "lexical", "profile": PROFILE, "limit": 10,
                                                    "fence": fence, "as_of": "2026-01-01"})
    result["as_of_validity"] = ok(status) and any(r.get("content_version_id") == v1 for r in body(raw).get("results", []))
    status, raw = v.http("GET", f"/api/v1/coverage?profile={PROFILE}&vault_uid={vault}&content_version_id={v1}")
    result["coverage"] = ok(status) and body(raw).get("renditions", {}).get("complete") == 1
    status, raw = v.http("POST", "/api/v1/renditions/select", {"selector": {"node_id": node["id"], "content_version_id": v1, "profile": PROFILE}, "max_bytes": 1 << 20})
    result["rendition_select"] = ok(status) and one in raw
    status, raw = v.http("POST", "/api/v1/documents/resolve", {"identities": [{"node_id": node["id"], "content_version_id": v1, "path": node["path"]}]})
    items = body(raw).get("items", []) if ok(status) else []
    result["document_summary"] = bool(items)
    attachment = (items[0].get("active_renditions") or [{}])[0].get("attachment_id", "") if items else ""
    if attachment:
        status, raw = v.http("POST", "/api/v1/renditions/windows", {"vault_id": vault, "node_id": node["id"], "content_version_id": v1,
                                                                    "attachment_id": attachment, "max_chars": 2000})
        result["rendition_window"] = ok(status) and one in body(raw).get("text", "")
    status, raw = v.http("POST", "/api/v1/renditions/text", {"node_id": node["id"], "revision": node["v1_revision"], "version_id": v1,
                                                             "blob_hash": node["blob_hash"], "size": node["size"], "profile": PROFILE})
    result["rendition_text"] = ok(status) and body(raw).get("state") == "ready"
    found = mcp.tool("search_documents", {"query": one, "content_version_ids": [v1], "profile": PROFILE, "mode": "lexical"})
    result["mcp_search_documents"] = bool(found) and any(r.get("content_version_id") == v1 for r in found.get("results", []))
    answer = mcp.tool("answer_question", {"question": one, "content_version_ids": [v1], "profile": PROFILE})
    result["mcp_answer_question"] = bool(answer) and bool(answer.get("passages"))
    document = mcp.tool("get_document", {"node_id": node["id"], "content_version_id": v1})
    result["mcp_get_document"] = bool(document) and document.get("content_version_id") == v1
    result["_latency_ms"] = elapsed
    return result


def measure(binary, count):
    docs = documents(count)
    embedder = floor.StandInEmbedder([])
    v = floor.Vault(binary, embedder)
    try:
        v.start()
        nodes = prepare(v, docs)
        vault = vault_id(v)
        for node, one, two in nodes:  # let the index catch up with every replacement
            floor.wait_for(lambda: any(r.get("content_version_id") == node["v2"] for r in
                                       body(v.http("POST", "/api/v1/search", {"query": two, "mode": "lexical", "profile": PROFILE,
                                                                              "limit": 10, "scope": {"kind": "all_live"}})[1]).get("results", [])),
                           "version 2 of " + node["name"])
        mcp = MCP(v)
        try:
            failures = dict.fromkeys(OPERATIONS, 0)
            latencies, leaks, current_found = [], 0, 0
            for node, one, two in nodes:
                row = measure_node(v, mcp, vault, node, one)
                latencies.append(row.pop("_latency_ms"))
                for name in OPERATIONS:
                    failures[name] += 0 if row[name] else 1
                status, raw = v.http("POST", "/api/v1/search", {"query": one, "mode": "lexical", "profile": PROFILE, "limit": 10,
                                                                "scope": {"kind": "all_live"}})
                leaks += sum(1 for r in body(raw).get("results", []) if r.get("content_version_id") == node["v1"])
                status, raw = v.http("POST", "/api/v1/search", {"query": two, "mode": "lexical", "profile": PROFILE, "limit": 10,
                                                                "scope": {"kind": "all_live"}})
                current_found += sum(1 for r in body(raw).get("results", []) if r.get("content_version_id") == node["v2"])
        finally:
            mcp.close()
        return {"supported": True, "documents": count, "operations": OPERATIONS, "failures": failures,
                "failed_total": sum(failures.values()), "leaks": leaks, "current_version_hits": current_found,
                "fenced_search_ms": {"p50": round(percentile(latencies, 0.5), 2), "p95": round(percentile(latencies, 0.95), 2)}}
    finally:
        v.close()


def cmd_run(a):
    json.dump({"label": a.label or os.path.basename(a.bin), **measure(a.bin, a.docs)}, sys.stdout, indent=2, sort_keys=True)
    print()


def cmd_compare(a):
    before, after = (json.load(open(p)) for p in (a.before, a.after))
    print("Set: %d synthetic documents, each replaced by a newer unreviewed version.\n" % after["documents"])
    print("### Failed reads of version 1 (out of %d documents)\n" % after["documents"])
    print("| Operation | Before | After |")
    print("| --- | ---: | ---: |")
    for name in after["operations"]:
        print(f"| {name} | {before['failures'][name]} | {after['failures'][name]} |")
    print(f"| **total** | **{before['failed_total']}** | **{after['failed_total']}** |")
    print("\n### Unfenced search and latency\n")
    print("| Measure | Before | After |")
    print("| --- | ---: | ---: |")
    print(f"| unfenced results naming version 1 (leaks) | {before['leaks']} | {after['leaks']} |")
    print(f"| unfenced results naming version 2 | {before['current_version_hits']} | {after['current_version_hits']} |")
    for key in ("p50", "p95"):
        print(f"| fenced search {key} (ms) | {before['fenced_search_ms'][key]} | {after['fenced_search_ms'][key]} |")
    if after["failed_total"] or after["leaks"]:
        print("\nFAIL: the after run must have 0 failures and 0 leaks.")
        sys.exit(1)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest="command", required=True)
    run = sub.add_parser("run")
    run.add_argument("--bin", required=True)
    run.add_argument("--label")
    run.add_argument("--docs", type=int, default=24)
    run.set_defaults(func=cmd_run)
    compare = sub.add_parser("compare")
    compare.add_argument("before")
    compare.add_argument("after")
    compare.set_defaults(func=cmd_compare)
    args = parser.parse_args()
    args.func(args)


if __name__ == "__main__":
    main()
