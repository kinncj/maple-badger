# A pretend companion for the website's live demo. It runs inside the browser
# simulator next to the real badge app and speaks the badge wire protocol
# (docs/protocol.md): it sends "sync" and "res" lines and reads the badge's
# "@B" lines. Nothing here ships to a badge; the app picks it up because the
# demo page defines BADGER_LINK = DemoLink before running the app.
import json
import sys

# The simulator's MicroPython has no cryptolib; the badge app needs it only for
# the encrypted wireless link, which the demo replaces.
if "cryptolib" not in sys.modules:
    try:
        import cryptolib  # noqa: F401
    except ImportError:
        class _NoCrypto:
            def __getattr__(self, name):
                raise OSError("not in the web demo")

        sys.modules["cryptolib"] = _NoCrypto()

SYNC_MS = 3000

# The story the demo plays, by seconds since the badge connected. Each step
# changes agents ("st" state, "tx" text) or asks a question.
SCRIPT = (
    (0, "agent", "claude", "working", "Refactoring the request store", "herdr"),
    (0, "agent", "copilot", "working", "Running the integration tests", "herdr"),
    (0, "agent", "rex-deploy", "working", "Deploying staging", "rex"),
    (0, "pr", "web#412", "blocked", "Review for you: Move session cache to Redis", "web"),
    (0, "agent", "codex", "done", "Docs updated", "api"),
    (5, "ask", "claude", "Which migration strategy should I use for the orders table?",
     ["Online, batched", "Shadow table", "Maintenance window", "Answer at the computer"], 90),
    (14, "agent", "rex-deploy", "done", "Staging is live", "rex"),
    (22, "ask", "copilot", "All 214 tests pass. Open a pull request?",
     ["Yes, open it", "Not yet", "Answer at the computer"], 60),
    (40, "pr", "api#57", "done", "Checks passed, ready to merge", "api"),
)
# What an answer changes, by the agent that asked.
AFTER = {
    "claude": ("working", "Migrating: %s"),
    "copilot": ("working", "Opening the pull request"),
}
LOOP_S = 75  # then the story starts over with fresh ids


class DemoLink:
    label = "Demo"
    waiting = "connecting"

    def __init__(self):
        self.out = []
        self.start = None
        self.step = 0
        self.round = 0
        self.seq = 0
        self.last_sync = 0
        self.items = {}  # id -> agent or PR dict, in the wire format
        self.reqs = []
        self.parked = {}  # id -> item hidden by snooze or dismiss
        self.mutes = {}  # mute id -> (label, [items])
        self.dirty = False

    # --- the link interface the app uses ---

    def send(self, line):
        if not line.startswith("@B "):
            return
        try:
            msg = json.loads(line[3:])
        except ValueError:
            return
        kind = msg.get("t")
        if kind == "ans":
            self.answer(msg)
        elif kind == "act":
            self.act(msg)

    def tick(self):
        now = badge.ticks
        if self.start is None:
            self.start = now + 1200  # a moment of "connecting", like a real link
            return
        if now < self.start:
            return
        t = (now - self.start) // 1000
        while self.step < len(SCRIPT) and SCRIPT[self.step][0] <= t:
            self.play(SCRIPT[self.step])
            self.step += 1
        if t >= LOOP_S and not self.reqs:
            self.restart(now)
        for r in list(self.reqs):
            if now >= r["_end"]:
                self.reqs.remove(r)
                self.dirty = True
        if self.dirty or now - self.last_sync >= SYNC_MS:
            self.sync(now)

    def poll(self):
        out, self.out = self.out, []
        return out

    def close(self):
        pass

    # --- the pretend companion ---

    def restart(self, now):
        self.start, self.step, self.round = now, 0, self.round + 1
        self.items, self.reqs, self.parked, self.mutes = {}, [], {}, {}
        self.dirty = True

    def uid(self, name):
        return "%s-%d" % (name.replace("#", "-"), self.round)

    def play(self, step):
        now = badge.ticks
        kind = step[1]
        if kind in ("agent", "pr"):
            _, _, name, st, tx, src = step
            key = self.uid(name)
            item = {"a": name, "st": st, "tx": tx, "id": key, "_since": now}
            if kind == "pr":
                item.update({"src": "github", "k": "pr", "o": 1, "mu": "repo " + src})
            else:
                item.update({"src": src, "mu": "agent " + name})
            if key in self.parked:
                self.parked[key] = item
            else:
                self.items[key] = item
        else:
            _, _, agent, q, choices, ttl = step
            self.reqs = [r for r in self.reqs if r["a"] != agent]
            self.reqs.append({"id": self.uid("q-" + agent), "v": 1, "s": "demo:" + agent,
                              "a": agent, "q": q, "c": choices, "tot": ttl,
                              "_end": now + ttl * 1000})
            item = self.items.get(self.uid(agent))
            if item:
                item.update({"st": "blocked", "tx": "Waiting on you", "_since": now})
        self.dirty = True

    def answer(self, msg):
        r = next((r for r in self.reqs if r["id"] == msg.get("id")), None)
        if r is None:
            why = "expired"
        elif msg.get("v") != r["v"]:
            why = "changed"
        elif not 0 <= msg.get("c", -1) < len(r["c"]):
            why = "invalid"
        else:
            why = ""
        self.reply({"t": "res", "id": msg.get("id"), "ok": not why, "why": why})
        if why:
            return
        self.reqs.remove(r)
        choice = r["c"][msg["c"]]
        st, tx = AFTER.get(r["a"], ("working", "Carrying on"))
        item = self.items.get(self.uid(r["a"]))
        if item:
            item.update({"st": st, "tx": tx % choice if "%s" in tx else tx, "_since": badge.ticks})
        self.dirty = True

    def act(self, msg):
        verb, key = msg.get("a"), msg.get("id")
        ok = True
        if verb == "unmute":
            label, hidden = self.mutes.pop(key, (None, []))
            ok = label is not None
            for item in hidden:
                self.items[item["id"]] = item
        elif verb == "unpark":
            self.items.update(self.parked)
            self.parked = {}
        elif verb == "open":
            ok = key in self.items
        elif verb in ("snooze", "dismiss"):
            item = self.items.pop(key, None)
            ok = item is not None
            if ok:
                self.parked[key] = item
        elif verb == "mute":
            item = self.items.get(key)
            ok = item is not None
            if ok:
                scope = item["mu"]
                hidden = [i for i in self.items.values() if i["mu"] == scope]
                for i in hidden:
                    del self.items[i["id"]]
                self.mutes["m%d" % len(self.mutes)] = (scope, hidden)
        else:
            ok = False
        res = {"t": "res", "id": key, "ok": ok, "act": verb}
        if not ok:
            res["why"] = "gone"
        self.reply(res)
        self.dirty = True

    def reply(self, msg):
        self.out.append(json.dumps(msg))

    def sync(self, now):
        order = {"blocked": 0, "working": 1, "done": 2}
        ag = []
        for item in sorted(self.items.values(), key=lambda i: (order.get(i["st"], 3), i["a"])):
            wire = {k: v for k, v in item.items() if not k.startswith("_")}
            wire["ag"] = (now - item["_since"]) // 1000
            ag.append(wire)
        reqs = []
        for r in self.reqs:
            wire = {k: v for k, v in r.items() if not k.startswith("_")}
            wire["ttl"] = max(0, (r["_end"] - now) // 1000)
            reqs.append(wire)
        self.seq += 1
        msg = {"t": "sync", "seq": self.seq, "reqs": reqs[:5], "ag": ag[:8], "lt": "all"}
        if self.mutes:
            msg["mu"] = [{"id": k, "l": v[0]} for k, v in self.mutes.items()]
        if self.parked:
            msg["pk"] = len(self.parked)
        self.out.append(json.dumps(msg))
        self.last_sync, self.dirty = now, False


BADGER_LINK = DemoLink
