#!/usr/bin/env python3
"""Counts the daemon connections `docbank daemon status --json` opens.

  status_connections.py --bin PATH

Starts a daemon on a scratch vault, runs `daemon status --json`, and reads the
daemon's request log for the lines that status added. A "proven connection"
is one remote address that read a status endpoint after an ownership proof.
Prints JSON: proven connections used for the two status reads, and the
status output so before and after runs can be compared byte for byte.
"""
import argparse, glob, json, os, shutil, subprocess, sys, tempfile

API_KEY = "synthetic-eval-key-0123456789abcdefghij"
READS = ("/api/v1/processing/local/status", "/api/v1/substrate")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--bin", required=True)
    a = ap.parse_args()
    root = tempfile.mkdtemp(prefix="status-eval-")
    home = os.path.join(root, "vault")
    os.makedirs(home, mode=0o700)
    env = dict(os.environ, DOCBANK_HOME=home, DOCBANK_API_KEY=API_KEY, DOCBANK_API_PORT="0", HOME=root)
    run = lambda *c: subprocess.run([a.bin, *c], env=env, capture_output=True, text=True, timeout=60)
    try:
        started = run("daemon", "start")
        if started.returncode != 0:
            sys.exit("daemon start failed")
        log = glob.glob(os.path.join(home, "logs", "docbank-*.log"))[0]
        before = len(open(log).read().splitlines())
        status = run("daemon", "status", "--json")
        lines = open(log).read().splitlines()[before:]
        reqs = [json.loads(l) for l in lines if '"msg":"request"' in l]
        remotes = {r["remote"] for r in reqs if r["path"] in READS}
        out = json.loads(status.stdout)
        out.pop("address", None), out.pop("pid", None), out.pop("started_at", None)
        json.dump({"status_reads": sum(1 for r in reqs if r["path"] in READS),
                   "proven_connections_for_reads": len(remotes), "status": out},
                  sys.stdout, indent=2, sort_keys=True)
        print()
    finally:
        run("daemon", "stop")
        shutil.rmtree(root, ignore_errors=True)


main()
