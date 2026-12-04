"""Runs the badge app's secure Channel under CPython as a fake badge.

Usage: badge_channel.py APP_PATH HOST PORT BADGE_ID KEY_HEX

The channel classes are extracted from the real badge app so this checks the
exact code the badge runs. cryptolib (MicroPython) is shimmed with openssl.
"""

import ast
import json
import os
import socket
import struct
import subprocess
import sys
import types
import hashlib


class _AES:
    def __init__(self, key, mode):
        assert mode == 1 and len(key) == 32
        self.key = key.hex()

    def encrypt(self, block):
        return subprocess.run(
            ["openssl", "enc", "-aes-256-ecb", "-nopad", "-K", self.key],
            input=bytes(block), capture_output=True, check=True,
        ).stdout


def load_channel(path):
    tree = ast.parse(open(path).read())
    keep = {"hmac256", "same", "Half", "Channel"}
    body = [n for n in tree.body if getattr(n, "name", None) in keep]
    mod = types.ModuleType("channel")
    mod.__dict__.update(cryptolib=types.SimpleNamespace(aes=_AES), hashlib=hashlib, os=os, struct=struct)
    exec(compile(ast.Module(body=body, type_ignores=[]), path, "exec"), mod.__dict__)
    return mod.Channel


def main():
    path, host, port, badge_id, key = sys.argv[1:]
    chan = load_channel(path)(badge_id, bytes.fromhex(key))
    s = socket.create_connection((host, int(port)), timeout=20)
    s.sendall(chan.start())
    sent_hello = False
    while True:
        data = s.recv(4096)
        if not data:
            return 1
        reply, lines = chan.feed(data)
        if reply:
            s.sendall(reply)
        if chan.up() and not sent_hello:
            sent_hello = True
            s.sendall(chan.seal('@B {"t":"hello","v":1}\n'))
        for line in lines:
            msg = json.loads(line)
            if msg.get("t") == "sync" and msg["reqs"]:
                r = msg["reqs"][0]
                ans = {"t": "ans", "id": r["id"], "v": r["v"], "s": r["s"], "c": 2}
                s.sendall(chan.seal("@B " + json.dumps(ans) + "\n"))
            if msg.get("t") == "res":
                print("RES", json.dumps(msg))
                return 0 if msg["ok"] else 1


if __name__ == "__main__":
    sys.exit(main())
