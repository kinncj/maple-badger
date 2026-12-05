"""Render the MAPLE Badger badge app on a computer and check its screens.

Stubs the badge firmware (screen, buttons, lights, ticks) with Pillow, drives
the app through a scripted session, writes a contact sheet, and exits non-zero
when a check fails. Run it with: make badge-preview
"""
import json
import gc
import os
import sys
import types

from PIL import Image, ImageDraw, ImageFont

SRC, OUT = sys.argv[1], sys.argv[2]
SCALE = 3
W, H = 320, 240
FONT = os.environ.get("BADGER_SIM_FONT", "")


def font(size):
    try:
        return ImageFont.truetype(FONT, int(size))
    except (OSError, ValueError):
        return ImageFont.load_default(size)


class Color:
    @staticmethod
    def rgb(r, g, b, a=255):
        return (r, g, b, a)


class Screen:
    def __init__(self):
        self.img = Image.new("RGB", (W * SCALE, H * SCALE))
        self.d = ImageDraw.Draw(self.img, "RGBA")
        self.pen = (0, 0, 0, 255)
        self.font = self.antialias = None
        self._f = {}

    def f(self, size):
        if size not in self._f:
            self._f[size] = font(size * SCALE)
        return self._f[size]

    def clear(self):
        self.d.rectangle([0, 0, W * SCALE, H * SCALE], fill=self.pen)

    def rectangle(self, x, y, w, h):
        if w > 0 and h > 0:
            self.d.rectangle([x * SCALE, y * SCALE, (x + w) * SCALE - 1, (y + h) * SCALE - 1], fill=self.pen)

    def circle(self, x, y, r):
        self.d.ellipse([(x - r) * SCALE, (y - r) * SCALE, (x + r) * SCALE, (y + r) * SCALE], fill=self.pen)

    def text(self, t, x, y, size):
        self.d.text((x * SCALE, y * SCALE), t, font=self.f(size), fill=self.pen)

    def measure_text(self, t, font_size=12):
        return (self.f(font_size).getlength(t) / SCALE, font_size)


class Badge:
    ticks = 10000
    held = set()
    leds = [0, 0, 0, 0]

    def mode(self, m):
        pass

    def pressed(self, b):
        return b in self.held

    def caselights(self, *a):
        self.leds = list(a) * 4 if len(a) == 1 else list(a)

    def imu(self):
        return (0, 0, -16000)

    def light_level(self):
        return 220

    def battery_level(self):
        return 64

    def is_charging(self):
        return False


gc.mem_free = lambda: 7482016
screen, badge = Screen(), Badge()
for name in ("missing_details", "cryptolib", "select"):
    sys.modules[name] = types.ModuleType(name)
sys.modules["missing_details"].mona_sans = lambda: "mona"
sys.modules["select"].poll = lambda: None
sys.modules["select"].POLLIN = 1

g = {"__name__": "maple_badger", "screen": screen, "badge": badge, "color": Color,
     "image": types.SimpleNamespace(X2=2, X4=4, X=1), "display": types.SimpleNamespace(update=lambda: None),
     "HIRES": 1, "run": lambda f: None}
for b in ("UP", "DOWN", "LEFT", "RIGHT", "SELECT", "A", "B", "C", "HOME"):
    g["BUTTON_" + b] = b.lower()
exec(compile(open(SRC).read(), SRC, "exec"), g)


def boom(e):
    raise e


g["save_error"] = boom
SENT = []


class FakeUsb(g["UsbLink"]):
    def __init__(self):
        pass

    def tick(self):
        pass

    def poll(self):
        return []

    def send(self, line):
        SENT.append(line.strip())

    def close(self):
        pass


def step(press=None, ms=100):
    badge.ticks += ms
    badge.held = {press} if press else set()
    g["update"]()
    badge.held = set()
    g["update"]()


def handle(msg):
    g["handle"](msg)


def sync(reqs=(), ag=(), mu=(), pk=0):
    m = {"t": "sync", "reqs": [dict(r) for r in reqs], "ag": list(ag), "lt": "all"}
    if mu:
        m["mu"] = list(mu)
    if pk:
        m["pk"] = pk
    handle(m)


SHOTS = []
FAILS = []


def shot(cap):
    SHOTS.append((screen.img.copy(), list(badge.leds), cap))


def check(ok, what):
    if not ok:
        FAILS.append(what)


def it(a, st, tx, src, ag, pr=False):
    d = {"a": a, "st": st, "tx": tx, "src": src, "id": a, "ag": ag,
         "mu": ("repo " + a.split("#")[0]) if pr else ("agent " + a)}
    if pr:
        d.update(k="pr", o=1)
    return d


AG = [
    it("claude", "blocked", "Waiting on you: which migration strategy?", "api", 240),
    it("web#412", "blocked", "Review for @mona: Move session cache to Redis", "github", 3 * 3600, True),
    it("badger#88", "blocked", "Checks failing: Add GitHub mirror", "github", 1500, True),
    it("copilot", "working", "Running make ci", "api", 90),
    it("rex-deploy", "working", "Deploying build 412 to staging", "rex", 600),
    it("api#57", "working", "Checks running: Bump Go to 1.25", "github", 300, True),
    it("codex", "done", "Opened PR #91", "herdr", 1200),
    it("core#19", "done", "Ready to merge: Retry flaky webhooks", "github", 7200, True),
]
QC = {"id": "rc", "v": 1, "s": "claude-1", "a": "claude", "q": "Which migration strategy should I use for the orders table?",
      "c": ["Online, batched", "Shadow table", "Maintenance window", "Answer at the computer"], "ttl": 280, "tot": 300}
QP = {"id": "rp", "v": 1, "s": "copilot-1", "a": "copilot", "q": "Harness check: which of these is a mutable type in Python?",
      "c": ["A) tuple", "B) str", "C) list", "Answer at the computer"], "ttl": 17, "tot": 20}


def without(*names, src=AG):
    return [x for x in src if x["a"] not in names]


# --- scripted session -------------------------------------------------------
g["link"] = FakeUsb()
badge.ticks += 10
g["update"]()
start = badge.ticks
for at, cap in ((418, "Starting: MAPLE turns, edge on"), (555, "Back of the sign, mirrored"),
                (1011, "Front again: perspective and shade"), (2000, "Settled: b · a · d · g · e · r")):
    badge.ticks = start + at
    g["update"]()
    shot(cap)
check(g["splash"](), "splash still showing before it ends")
badge.ticks = start + g["SPLASH_MS"] + 50
sync(ag=AG)
step()
check(not g["splash"](), "splash ends on its own")
shot("Now: agents and PRs, blocked first")
step("down")
step("select")
shot("PR detail: age, source and actions")
step("down")
shot("UP/DOWN picks an action")
step("select")
shot("SELECT runs it on the computer")
handle({"t": "res", "id": "web#412", "ok": True, "act": "snooze"})
AG2 = without("web#412")
sync(ag=AG2, pk=1)
step()
shot("Snoozed: off the list for an hour")
step("up")
step("select")
step("down")
step("down")
shot("Agent detail: mute agent claude")
step("select")
handle({"t": "res", "id": "claude", "ok": True, "act": "mute"})
AG3 = without("claude", src=AG2)
MU = [{"id": "a1b2c3d4", "l": "agent claude"}]
sync(ag=AG3, mu=MU, pk=1)
step()
for _ in range(len(AG3)):
    step("down")
shot("Muted and snoozed: N hidden, last row")
step("select")
shot("Hidden: show again or unmute")
step("select")
handle({"t": "res", "id": "~pk", "ok": True, "act": "unpark"})
sync(ag=without("claude"), mu=MU)
step()
shot("Show again: snoozed PR is back")

# Many mutes: every one reaches the Hidden view and the list scrolls to it.
many = [{"id": "m%02d" % i, "l": "repo r%02d" % i} for i in range(12)]
sync(ag=AG3, mu=many)
step()
check(len(g["hidden_rows"]()) == 12, "12 mutes give 12 hidden rows")
for _ in range(11):
    step("down")
shot("12 mutes: the Hidden list scrolls")
check(g["mute_sel"] == 11, "can select the 12th mute (at %s)" % g["mute_sel"])
step("select")
check(any('"m11"' in s and "unmute" in s for s in SENT), "SELECT on the 12th mute sends unmute")
handle({"t": "res", "id": "m11", "ok": True, "act": "unmute"})
sync(ag=AG)
for _ in range(10):
    step("up")

badge.ticks += 3000
sync([QC], AG)
step()
shot("Claude asks: answer here or at the terminal")

# Motion: sample the selection bar every 20 ms after one DOWN press.
bar_y = []
badge.held = {"down"}
badge.ticks += 20
g["update"]()
badge.held = set()
for _ in range(8):
    badge.ticks += 20
    g["update"]()
    bar_y.append(round(g["anim"]["q"][0], 1))
    if len(bar_y) == 2:
        shot("Motion: the bar glides to the next choice")
check(bar_y[0] < bar_y[-1] and len(set(bar_y)) > 2, "selection bar glides, not jumps: %s" % bar_y)
step()
shot("Pick with UP/DOWN, SELECT sends")

sync([QC, QP], AG)
step("right")
shot("Copilot: 20 s on the badge, then the terminal")
badge.ticks += 3000
step()
shot("Low time: lights blink fast")
step("right")
shot("Now with questions waiting")
step("right")
shot("Desk: battery, light, face-down")
step("left")
step("left")
step("left")
step("select")
shot("Sending the answer")
check(g["sending"], "answer is pending")
badge.ticks += 9000
step()
shot("Lost reply: buttons free again after 8 s")
check(not g["sending"], "reply timeout frees the buttons")
step("select")
handle({"t": "res", "id": g["sending"], "ok": True})
sync([QP], AG)
step()
shot("Answer landed: lights flash twice")

# Multi-select: SELECT ticks, the Send row sends every tick.
QM = {"id": "rm", "v": 1, "s": "claude-2", "a": "claude", "q": "Which checks should run before I push?", "m": 1,
      "c": ["Lint", "Unit tests", "Integration tests", "Build", "Answer at the computer"], "ttl": 280, "tot": 300}
handle({"t": "res", "id": g["sending"], "ok": True}) if g["sending"] else None
sync([QM], AG)
step()
step("select")
step("down")
step("down")
step("select")
step("down")
shot("Multi-select: SELECT ticks, Send sends them all")
check(g["ticked"] == [0, 2], "ticks: %s" % g["ticked"])
del SENT[:]
step("down")
step("down")
step("select")
shot("Multi-select: Send row")
sent = [json.loads(x.split(" ", 1)[1]) for x in SENT if "\"ans\"" in x]
check(sent and sent[-1].get("cs") == [0, 2], "multi answer sends every tick: %s" % sent)
handle({"t": "res", "id": "rm", "ok": True})
sync([], AG)
step()

# --- agent news -------------------------------------------------------------
news = g["news"]
check(news(None, AG) is None, "the first sync is not news")
old = {a["id"]: a["st"] for a in AG}
check(news(old, AG) is None, "an unchanged list is not news")
moved = lambda **st: [dict(a, st=st.get(a["id"], a["st"])) for a in AG]
check((news(old, moved(**{"api#57": "done"})) or ("",))[0] == "api#57 ready to merge", "a PR going green reads ready to merge")
check((news(old, AG + [it("runner", "blocked", "Approve deploy?", "rex", 1)]) or ("",))[0] == "runner needs you",
      "a new item that needs you is news")
check((news(old, moved(copilot="blocked", **{"rex-deploy": "blocked"})) or ("",))[0] == "2 need you", "several become a count")
check((news(old, moved(copilot="blocked", **{"rex-deploy": "done"})) or ("",))[0] == "copilot needs you",
      "needing you beats finishing")
badge.ticks += 3000
g["toast"] = None
sync(ag=AG)
sync(ag=moved(copilot="done"))
step()
step(ms=200)  # the toast rises in
shot("Agent finished: toast and one sweep of the lights")
check(g["toast"] and g["toast"][0] == "copilot finished", "an agent finishing shows a toast")
check(g["sweep_until"] > badge.ticks and sum(1 for v in badge.leds if v) == 1, "finishing sweeps the case lights")
badge.ticks += 3000
g["toast"] = None
g["acted_at"] = badge.ticks
sync(ag=AG)
step()
check(g["toast"] is None, "your own action's sync is not news")
badge.ticks += 3000
step()
sync(ag=moved(codex="done"))
g["desk"].dnd = True
sync(ag=moved(codex="blocked"))
check(g["toast"] is None, "face-down: no news toasts")
g["desk"].dnd = False
sync([QP], AG)
step()
g["desk"].dnd = True
badge.ticks += 6200
step()
shot("Face-down: dark screen, lights still pulse")
check(not g.get("errors"), "no frame errors")


# Never paired: no link at all. The hint has to fit between the margins.
hint = "and run maple-badger ui to pair it."
check(g["measure"](hint, 13) <= 296, "not-paired hint fits the screen")
saved = g["link"], g["synced_at"]
g["desk"].dnd = False
g["link"], g["synced_at"], g["view"], g["detail"], g["mute_view"] = None, None, "now", False, False
step()
shot("Never paired: how to pair it")
g["link"], g["synced_at"] = saved


# --- contact sheet ----------------------------------------------------------
def frame(img, leds):
    iw, ih = img.size
    pad, b = 70, 40
    out = Image.new("RGB", (iw + 2 * pad, ih + 2 * pad), (13, 17, 23))
    d = ImageDraw.Draw(out)
    d.rounded_rectangle([b, b, iw + 2 * pad - b, ih + 2 * pad - b], radius=60, fill=(36, 41, 47))
    out.paste(img, (pad, pad))
    ys = [pad + ih * 0.25, pad + ih * 0.75]
    pos = [(b + 15, ys[0]), (iw + 2 * pad - b - 15, ys[0]), (iw + 2 * pad - b - 15, ys[1]), (b + 15, ys[1])]
    for (x, y), v in zip(pos, leds):
        c = int(70 + 185 * max(0.0, min(1.0, float(v))))
        d.ellipse([x - 10, y - 10, x + 10, y + 10], fill=(c, c, c))
    return out


frames = [(frame(im, leds), cap) for im, leds, cap in SHOTS]
fw, fh = frames[0][0].size
cols = 3
rows = (len(frames) + cols - 1) // cols
cap_h = 90
sheet = Image.new("RGB", (cols * fw, 160 + rows * (fh + cap_h)), (13, 17, 23))
d = ImageDraw.Draw(sheet)
d.text((60, 40), "MAPLE Badger: the attention hub", font=font(72), fill=(230, 237, 243))
cf = font(40)
for k, (f, cap) in enumerate(frames):
    x, y = (k % cols) * fw, 160 + (k // cols) * (fh + cap_h)
    sheet.paste(f, (x, y))
    d.text((x + 60, y + fh - 10), cap, font=cf, fill=(139, 148, 158))
os.makedirs(os.path.dirname(OUT) or ".", exist_ok=True)
sheet.save(OUT)
print("wrote %s: %d screens" % (OUT, len(frames)))
for f in FAILS:
    print("FAIL", f)
sys.exit(1 if FAILS else 0)
