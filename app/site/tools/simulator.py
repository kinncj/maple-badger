#!/usr/bin/env python3
"""Fetch the badge simulator the website's live demo runs. Standard library only.

    python3 app/site/tools/simulator.py fetch [--dest DIR]   # download the locked files, verify, print DIR
    python3 app/site/tools/simulator.py lock COMMIT          # repin to another commit (needs network)

The simulator is MicroPython compiled to WebAssembly with the Universe 2026 badge
firmware API, published by badger/badger.github.io under the MIT licence. It is
not committed here: app/site/try/simulator.lock.json pins a commit and the
SHA-256 of every file, and fetch refuses a file whose hash differs.
"""
import argparse
import hashlib
import json
import os
import sys
import urllib.request

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))
LOCK = os.path.join(ROOT, "app", "site", "try", "simulator.lock.json")
RAW = "https://raw.githubusercontent.com/{repo}/{commit}/{path}/{file}"
API_TREE = "https://api.github.com/repos/{repo}/git/trees/{commit}?recursive=1"
# Only what the demo needs: the runtime, its filesystem and the licences.
SKIP = ("examples/", "editor-examples/", "models/")


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def get(url):
    req = urllib.request.Request(url, headers={"User-Agent": "maple-badger-site"})
    with urllib.request.urlopen(req, timeout=60) as r:
        return r.read()


def fetch(dest):
    lock = json.load(open(LOCK))
    dest = dest or os.path.join(ROOT, ".cache", "simulator", lock["commit"])
    bad = []
    for rel, want in lock["files"].items():
        path = os.path.join(dest, rel)
        if os.path.isfile(path) and sha256(open(path, "rb").read()) == want:
            continue
        data = get(RAW.format(file=rel, **lock))
        if sha256(data) != want:
            bad.append(rel)
            continue
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as f:
            f.write(data)
    if bad:
        sys.exit("simulator: checksum mismatch for %s" % ", ".join(bad))
    print(dest)
    return dest


def lock(commit):
    old = json.load(open(LOCK))
    tree = json.loads(get(API_TREE.format(repo=old["repo"], commit=commit)))
    prefix = old["path"] + "/"
    files = {}
    for entry in tree["tree"]:
        if entry["type"] != "blob" or not entry["path"].startswith(prefix):
            continue
        rel = entry["path"][len(prefix):]
        if rel.startswith(SKIP):
            continue
        files[rel] = sha256(get(RAW.format(repo=old["repo"], commit=commit, path=old["path"], file=rel)))
    old.update(commit=commit, files=dict(sorted(files.items())))
    with open(LOCK, "w") as f:
        json.dump(old, f, indent=1)
    print("locked %d files at %s" % (len(files), commit))


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    sub = ap.add_subparsers(dest="cmd", required=True)
    f = sub.add_parser("fetch")
    f.add_argument("--dest")
    l = sub.add_parser("lock")
    l.add_argument("commit")
    args = ap.parse_args()
    if args.cmd == "fetch":
        fetch(args.dest)
    else:
        lock(args.commit)


if __name__ == "__main__":
    main()
