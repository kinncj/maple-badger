"""
Maple Badger badge app: the badge side of MAPLE Badger (the maple-badger companion).

Shows agent questions sent by the host companion and lets you answer with the
buttons. When nothing is waiting, shows what your agents are doing.

Protocol: newline-delimited JSON. Host -> badge: {"t":"sync"} and {"t":"res"}.
Badge -> host: lines prefixed "@B " ({"t":"hello"}, {"t":"ans"}, {"t":"ping"}).
The host is authoritative: the badge only proposes answers.

Links: when the companion launches this app over USB it defines BADGER_LINK =
"usb" and talks over the REPL's stdin/stdout. A host can instead define
BADGER_LINK as a callable returning a link object (send, tick, poll, close,
label, waiting); the website's simulator demo does this. Launched from the badge menu, the
app reads /state/badger.json (written by the companion during pairing) and
connects over Wi-Fi and/or Bluetooth through an encrypted channel; see
docs/protocol.md "Wireless link".

Controls: LEFT/RIGHT move between pages (each question, Now, Desk). On a
question UP/DOWN choose and SELECT sends; on Now UP/DOWN pick an agent and
SELECT shows its status.
"""

import gc
import io
import json
import math
import os
import select
import struct
import sys
import time

import cryptolib
import hashlib

import missing_details

try:
    from badgeware import BACKLIGHT_MIN, get_backlight, set_backlight
except ImportError:  # simulator or older firmware: no dimming
    BACKLIGHT_MIN, get_backlight, set_backlight = 10, None, None

badge.mode(HIRES)
# The menu turns async display on and only clears it in its own exit path; an
# interrupted menu would leave it on and our frames would never reach the panel.
if hasattr(display, "set_async"):
    display.set_async(False)
screen.antialias = image.X2

W = 320
H = 240
LINK_TIMEOUT_MS = 8000
# A USB-launched app that hears nothing this long (cable pulled, companion
# stopped) switches to Bluetooth/Wi-Fi when the badge is paired.
USB_FALLBACK_MS = 10000
TOAST_MS = 1800
FLASH_MS = 480  # two quick flashes
SWEEP_MS = 600  # one pass across the case lights when something finishes
NEWS_QUIET_MS = 1500  # after your own action, its sync is not news
REPLY_MS = 8000  # give up waiting on the computer, so a lost reply cannot lock the buttons
GLIDE_MS = 70  # motion time constant: a highlight settles in about 200 ms

# Maple Harness dark tokens, the same family as the setup page (DESIGN.md).
BG = color.rgb(18, 14, 13)  # --bg
PANEL = color.rgb(28, 22, 20)  # --surface
EDGE = color.rgb(67, 54, 47)  # --line-2
FG = color.rgb(242, 233, 228)  # --ink
MUTED = color.rgb(185, 171, 163)  # --muted
ACCENT = color.rgb(228, 87, 46)  # --accent: needs you
ON_ACCENT = color.rgb(20, 14, 11)
GREEN = color.rgb(111, 207, 138)  # --ok: done
AMBER = color.rgb(242, 165, 65)  # --amber: working
RED = color.rgb(255, 107, 87)  # link lost, errors
STATE_PEN = {"blocked": ACCENT, "working": AMBER, "done": GREEN}
STATE_WORD = {"blocked": "needs you"}

SANS = missing_details.mona_sans()

PING_MS = 5000
SILENT_MS = 12000  # drop a wireless link that stopped syncing
MDNS_MS = 1500  # wait this long for a .local name, then try the next host

# Desk sensing. Accelerometer: 16384 = 1 g; +Z points out of the back, so a
# badge lying face-down reads about +16384 and one on a stand about -7000.
SENSE_MS = 100
FACE_DOWN = 11500  # enter do-not-disturb past ~45 degrees from face-down flat
FACE_UP = 8000  # leave it (hysteresis)
DND_ENTER_MS = 1000
DND_EXIT_MS = 300
# Ambient light (raw badge.light_level()): a lit room reads ~200-300.
LIGHT_FULL = 160  # at or above: the backlight you chose in Settings
LIGHT_DARK = 16  # at or below: the dimmest level
DIM_FLOOR = 0.3  # dimmest screen, as a fraction of your backlight
BATTERY_MS = 2000

reqs = []
agents = []
synced_at = None
idx = 0
sel = 0
current = None  # (id, version) on screen
ticked = []  # multi-select: choice indexes ticked on the question on screen
ticked_for = None  # (id, version) those ticks belong to
sending = None
waiting_until = 0
toast = None  # (text, pen, until)
lights_mode = "all"  # host setting: all, questions, off
dnd_lights = True  # host setting: keep lights on while face-down
flash_until = 0  # answer-accepted flash
sweep_until = 0  # finished sweep
states = None  # id -> state at the last sync; None until the first one
acted_at = -NEWS_QUIET_MS
# Pages form one strip, moved through with LEFT/RIGHT: each waiting question,
# then "now" (agents), then "desk" (readings).
view = "now"
seen = ()  # request ids already shown; a new one jumps to its question
pick = 0  # highlighted agent on "now"
detail = False  # SELECT on "now": the highlighted item's full status and actions
pick_id = None  # id of the highlighted item, so a re-sort keeps the same one
act_sel = 0  # highlighted action in the detail view
acting = None  # (item id, action) waiting for the companion's result
muted = []  # [{id, l}] muted repos and agents, so they can be lifted here
parked = 0  # items snoozed or dismissed, which can all be brought back at once
mute_view = False  # SELECT on the "N hidden" row: mutes to lift, parked items to show
mute_sel = 0


def emit(msg):
    if link:
        link.send("@B " + json.dumps(msg) + "\n")


ERROR_FILE = "/state/maple_badger_error.txt"
ERROR_MAX = 1500  # bytes of traceback kept and reported


def load_error():
    try:
        with open(ERROR_FILE) as f:
            return f.read(ERROR_MAX)
    except OSError:
        return None


def hello():
    # Report an error left by an earlier run once, then forget it.
    global last_error
    msg = {"t": "hello", "v": 1}
    msg.update(desk.report())
    if last_error:
        msg["err"] = last_error
    emit(msg)
    if last_error and link:
        last_error = None
        try:
            os.remove(ERROR_FILE)
        except OSError:
            pass


def ping():
    # Collect on every ping (~10 ms): short pauses instead of one long one when
    # the 8 MB heap fills, and "mf" then tracks live memory so the companion
    # can spot a leak (see docs/protocol.md).
    gc.collect()
    msg = {"t": "ping", "mf": gc.mem_free()}
    msg.update(desk.report())  # battery, do-not-disturb, light (docs/protocol.md)
    emit(msg)


# --- desk sensing ----------------------------------------------------------


class Desk:
    """Face-down do-not-disturb, ambient-light dimming and battery."""

    def __init__(self):
        self.user_bl = get_backlight() if get_backlight else 0
        self.bl = self.user_bl
        self.light = None  # smoothed ambient reading
        self.az = 0
        self.dnd = False
        self.flip_since = None
        self.changed = False
        self.batt = None
        self.charging = False
        self.next = 0
        self.next_batt = 0

    def tick(self, now):
        if now < self.next:
            return
        self.next = now + SENSE_MS
        try:
            self.az = badge.imu()[2]
        except Exception:  # noqa: BLE001
            pass
        down = self.az > (FACE_UP if self.dnd else FACE_DOWN)
        if down == self.dnd:
            self.flip_since = None
        elif self.flip_since is None:
            self.flip_since = now
        elif now - self.flip_since >= (DND_ENTER_MS if down else DND_EXIT_MS):
            self.dnd, self.flip_since, self.changed = down, None, True
        if not self.dnd:  # face-down reads dark; keep the room's level for when it flips back
            try:
                lx = badge.light_level()
                self.light = lx if self.light is None else self.light + (lx - self.light) * 0.05
            except Exception:  # noqa: BLE001
                pass
        if now >= self.next_batt:
            self.next_batt = now + BATTERY_MS
            try:
                self.batt = badge.battery_level()
                self.charging = bool(badge.is_charging())
            except Exception:  # noqa: BLE001
                pass
        self.apply_backlight()

    def brightness(self):
        """0..1 from dark to a lit room (log scale, like the eye)."""
        if self.light is None:
            return 1.0
        lo, hi = math.log(LIGHT_DARK + 1), math.log(LIGHT_FULL + 1)
        f = (math.log(max(self.light, 0) + 1) - lo) / (hi - lo)
        return min(1.0, max(0.0, f))

    def apply_backlight(self):
        if not set_backlight or not self.user_bl:
            return
        floor = max(BACKLIGHT_MIN, round(self.user_bl * DIM_FLOOR))
        if self.dnd:
            want = BACKLIGHT_MIN
        else:
            want = round(floor + (self.user_bl - floor) * self.brightness())
        # Small steps are skipped to avoid flicker, but always land on an end.
        if want != self.bl and (abs(want - self.bl) >= 3 or want in (BACKLIGHT_MIN, floor, self.user_bl)):
            try:
                set_backlight(want)  # not saved: Settings keeps your level
                self.bl = want
            except Exception:  # noqa: BLE001
                pass

    def lights_scale(self):
        return 0.2 + 0.8 * self.brightness()

    def restore(self):
        if set_backlight and self.user_bl:
            try:
                set_backlight(self.user_bl)
            except Exception:  # noqa: BLE001
                pass

    def report(self):
        out = {"dnd": self.dnd, "bl": self.bl}
        if self.batt is not None:
            out["b"] = self.batt
            out["ch"] = self.charging
        if self.light is not None:
            out["lx"] = int(self.light)
        return out


# --- links -----------------------------------------------------------------


class UsbLink:
    """stdin/stdout of the raw REPL the companion launched us from."""

    label = "USB"
    waiting = "offline"

    def __init__(self):
        self.poller = select.poll()
        self.poller.register(sys.stdin, select.POLLIN)
        self.stdin = getattr(sys.stdin, "buffer", sys.stdin)
        self.buf = bytearray()
        self.overflow = False
        self.hello = False
        self.last_ping = 0

    def send(self, line):
        sys.stdout.write(line)

    def tick(self):
        if not self.hello:
            self.hello = True
            hello()
        # Liveness for the companion, which relaunches a silent badge.
        if badge.ticks - self.last_ping > PING_MS:
            self.last_ping = badge.ticks
            ping()

    def poll(self):
        # Bytes, not one str per character: a 4 KB sync used to cost ~80 KB.
        out = []
        budget = 8192
        while budget and self.poller.poll(0):
            ch = self.stdin.read(1)
            budget -= 1
            if isinstance(ch, str):
                ch = ch.encode()
            if ch == b"\n":
                if not self.overflow:
                    out.append(self.buf.decode())
                self.buf = bytearray()
                self.overflow = False
            elif ch != b"\r" and not self.overflow:
                if len(self.buf) >= Channel.MAX_LINE:
                    self.overflow, self.buf = True, bytearray()
                else:
                    self.buf.extend(ch)
        return out

    def close(self):
        pass


# --- secure channel (must match app/companion/core/link/link.go) ---


def hmac256(key, *parts):
    if len(key) > 64:
        key = hashlib.sha256(key).digest()
    key = key + bytes(64 - len(key))
    inner = hashlib.sha256(bytes(b ^ 0x36 for b in key))
    for p in parts:
        inner.update(p)
    outer = hashlib.sha256(bytes(b ^ 0x5C for b in key))
    outer.update(inner.digest())
    return outer.digest()


def same(a, b):
    if len(a) != len(b):
        return False
    d = 0
    for x, y in zip(a, b):
        d |= x ^ y
    return d == 0


class Half:
    def __init__(self, key, nb, nh, direction):
        self.aes = cryptolib.aes(hmac256(key, b"enc" + direction, nb, nh), 1)
        self.mac = hmac256(key, b"mac" + direction, nb, nh)
        self.ctr = 0

    def xor(self, ctr, data):
        out = bytearray(data)
        hi, lo = ctr >> 32, ctr & 0xFFFFFFFF
        for i in range(0, len(out), 16):
            ks = self.aes.encrypt(struct.pack(">IIII", hi, lo, 0, i // 16))
            for j in range(min(16, len(out) - i)):
                out[i + j] ^= ks[j]
        return out


class Channel:
    """Badge side of the handshake and framed AES-CTR + HMAC stream."""

    # Longest host line buffered (here and over USB); a sync is a few KB.
    # Longer input is refused so a missing newline can't grow the heap.
    MAX_LINE = 32768

    def __init__(self, badge_id, key):
        self.id = badge_id
        self.key = key
        self.nb = os.urandom(16)
        self.inbuf = bytearray()
        self.out = None
        self.inp = None
        self.lines = bytearray()

    def start(self):
        return ("BADGER1 %s %s\n" % (self.id, self.nb.hex())).encode()

    def up(self):
        return self.inp is not None

    def feed(self, data):
        """Returns (bytes to send, plaintext lines). Raises ValueError on attack or corruption."""
        self.inbuf.extend(data)
        reply = b""
        lines = []
        if not self.up():
            nl = self.inbuf.find(b"\n")
            if nl < 0:
                if len(self.inbuf) > 256:
                    raise ValueError("handshake")
                return reply, lines
            parts = bytes(self.inbuf[:nl]).decode().split()
            self.inbuf = self.inbuf[nl + 1:]
            if len(parts) != 2:
                raise ValueError("handshake")
            nh = bytes.fromhex(parts[0])
            if not same(bytes.fromhex(parts[1]), hmac256(self.key, b"host", self.nb, nh)):
                raise ValueError("host proof")
            reply = (hmac256(self.key, b"badge", self.nb, nh).hex() + "\n").encode()
            self.out = Half(self.key, self.nb, nh, b"b2h")
            self.inp = Half(self.key, self.nb, nh, b"h2b")
        while len(self.inbuf) >= 2:
            n = (self.inbuf[0] << 8) | self.inbuf[1]
            if n < 24 or n > 8 + 4096 + 16:
                raise ValueError("frame size")
            if len(self.inbuf) < 2 + n:
                break
            body = bytes(self.inbuf[2:2 + n])
            self.inbuf = self.inbuf[2 + n:]
            signed, tag = body[:-16], body[-16:]
            if not same(tag, hmac256(self.inp.mac, signed)[:16]):
                raise ValueError("frame tag")
            hi, lo = struct.unpack(">II", signed[:8])
            ctr = (hi << 32) | lo
            if ctr != self.inp.ctr:
                raise ValueError("frame counter")
            self.inp.ctr += 1
            self.lines.extend(self.inp.xor(ctr, signed[8:]))
            if len(self.lines) > self.MAX_LINE and self.lines.find(b"\n") < 0:
                raise ValueError("line size")
            while True:
                nl = self.lines.find(b"\n")
                if nl < 0:
                    break
                lines.append(bytes(self.lines[:nl]).decode().rstrip("\r"))
                self.lines = self.lines[nl + 1:]
        return reply, lines

    def seal(self, text):
        data = text.encode()
        frames = []
        for i in range(0, len(data), 4096):
            chunk = data[i:i + 4096]
            ctr = self.out.ctr
            self.out.ctr += 1
            signed = struct.pack(">II", ctr >> 32, ctr & 0xFFFFFFFF) + self.out.xor(ctr, chunk)
            tag = hmac256(self.out.mac, signed)[:16]
            frames.append(struct.pack(">H", len(signed) + 16) + signed + tag)
        return b"".join(frames)


# --- wireless transports ---


def mdns_skip(d, i):
    while True:
        n = d[i]
        if n == 0:
            return i + 1
        if n & 0xC0 == 0xC0:
            return i + 2
        i += n + 1


def mdns_a(d):
    """First IPv4 address in a DNS response, or None."""
    if len(d) < 12 or not d[2] & 0x80:
        return None
    i = 12
    for _ in range(d[4] << 8 | d[5]):
        i = mdns_skip(d, i) + 4
    records = (d[6] << 8 | d[7]) + (d[8] << 8 | d[9]) + (d[10] << 8 | d[11])
    for _ in range(records):
        i = mdns_skip(d, i)
        kind, size = d[i] << 8 | d[i + 1], d[i + 8] << 8 | d[i + 9]
        i += 10
        if kind == 1 and size == 4:
            return "%d.%d.%d.%d" % (d[i], d[i + 1], d[i + 2], d[i + 3])
        i += size
    return None


class WifiPipe:
    """Non-blocking TCP to the companion, trying each host address in turn."""

    def __init__(self, cfg):
        import network

        self.cfg = cfg
        self.wlan = network.WLAN(network.STA_IF)
        self.sock = None
        self.state = "idle"
        self.since = 0
        self.host = 0
        self.joined = False
        self.udp = None

    def join(self):
        ssid, password = self.cfg.get("ssid"), self.cfg.get("password")
        if not ssid:
            try:
                import secrets

                ssid, password = secrets.WIFI_SSID, secrets.WIFI_PASSWORD
            except (ImportError, AttributeError):
                return False
        self.wlan.active(True)
        if not self.wlan.isconnected():
            self.wlan.connect(ssid, password)
        return True

    def ready(self, now):
        """Advances the connect state machine; True once the socket is open."""
        import socket

        if self.state == "open":
            return True
        if self.state == "idle":
            if not self.joined:
                self.joined = self.join()
                self.since = now
            if not self.wlan.isconnected():
                return False
            hosts = self.cfg.get("hosts") or []
            if not hosts:
                return False
            host = hosts[self.host % len(hosts)]
            if host.endswith(".local"):
                self.resolve(host, now)
                return False
            self.host += 1
            return self.dial(host, now)
        if self.state == "resolving":
            ip = self.answer()
            if ip or now - self.since > MDNS_MS:
                self.drop_query()
                self.host += 1
                self.state = "idle"
                if ip:
                    return self.dial(ip, now)
            return False
        p = select.poll()
        p.register(self.sock, select.POLLOUT)
        ev = p.poll(0)
        if ev and not ev[0][1] & (select.POLLERR | select.POLLHUP):
            self.state = "open"
            return True
        if ev or now - self.since > 3000:
            self.close()
        return False

    def dial(self, host, now):
        import socket

        s = socket.socket()
        s.setblocking(False)
        try:
            s.connect(socket.getaddrinfo(host, self.cfg.get("port", 7342))[0][-1])
        except OSError as e:
            if e.args[0] not in (115, 119):  # EINPROGRESS, EALREADY
                s.close()
                return False
        self.sock, self.state, self.since = s, "connecting", now
        return False

    def resolve(self, name, now):
        """Asks the LAN for name's address with a one-shot mDNS query; MicroPython
        cannot resolve .local names itself. From a port other than 5353 the
        responder answers by unicast (RFC 6762 6.7), so no group join is needed."""
        import socket

        q = b"\xba\xd6\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00"
        for part in name.split("."):
            p = part.encode()
            q += bytes((len(p),)) + p
        q += b"\x00\x00\x01\x00\x01"  # A, IN
        self.state, self.since = "resolving", now
        try:
            u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            u.setblocking(False)
            u.sendto(q, socket.getaddrinfo("224.0.0.251", 5353)[0][-1])
            self.udp = u
        except OSError as e:
            print("mdns:", e)
            self.drop_query()

    def answer(self):
        if not self.udp:
            return None
        try:
            data = self.udp.recv(512)
        except OSError:
            return None
        try:
            return mdns_a(data)
        except (IndexError, ValueError):
            return None

    def drop_query(self):
        if self.udp:
            try:
                self.udp.close()
            except OSError:
                pass
        self.udp = None

    def read(self):
        try:
            data = self.sock.recv(1024)
        except OSError as e:
            if e.args[0] == 11:  # EAGAIN
                return b""
            raise
        if not data:
            raise OSError("closed")
        return data

    def write(self, data):
        mv = memoryview(data)
        while mv:
            try:
                n = self.sock.send(mv)
            except OSError as e:
                if e.args[0] != 11:
                    raise
                n = 0
            mv = mv[n:]

    def close(self):
        if self.sock:
            try:
                self.sock.close()
            except OSError:
                pass
        self.drop_query()
        self.sock, self.state = None, "idle"


NUS = "6E400001-B5A3-F393-E0A9-E50E24DCCA9E"
NUS_RX = "6E400002-B5A3-F393-E0A9-E50E24DCCA9E"
NUS_TX = "6E400003-B5A3-F393-E0A9-E50E24DCCA9E"


class BlePipe:
    """Nordic UART peripheral; the companion's Bluetooth bridge connects to it.

    The bridge writes one 0x00 byte once it has subscribed to notifications;
    only then does the badge start the handshake, so the first frame isn't
    notified into the void.
    """

    def __init__(self, cfg):
        import bluetooth

        self.bt = bluetooth
        self.shared = None
        self.conn = None
        self.armed = False
        self.mtu = 20
        self.inbuf = bytearray()
        self.outbuf = bytearray()
        self.rx = None
        self.advertising = False
        try:
            # The firmware shares the radio with sparkle (badge-to-badge light
            # shows). The radio keeps the native IRQ and forwards events to the
            # owner passed to open(); claiming it also pauses sparkle.
            from badgeware import radio as shared

            self.ble = shared.radio.open(self.irq)
            self.shared = shared.radio
        except (ImportError, AttributeError):
            self.ble = bluetooth.BLE()
        self.ble.active(True)
        self.name = "badger-" + cfg["badge_id"]
        try:
            self.ble.config(gap_name=self.name)
        except (OSError, ValueError):
            pass
        uuid = bluetooth.UUID
        tx = (uuid(NUS_TX), bluetooth.FLAG_NOTIFY | bluetooth.FLAG_READ)
        rx = (uuid(NUS_RX), bluetooth.FLAG_WRITE | bluetooth.FLAG_WRITE_NO_RESPONSE)
        ((self.tx, self.rx),) = self.ble.gatts_register_services(((uuid(NUS), (tx, rx)),))
        self.ble.gatts_set_buffer(self.rx, 512, True)
        if not self.shared:
            self.ble.irq(self.irq)

    def irq(self, event, data):
        if event == 1:  # central connect
            self.conn, _, _ = data
            self.armed = False
            self.advertising = False
        elif event == 2:  # central disconnect
            self.conn = None
            self.armed = False
            self.outbuf = bytearray()
        elif event == 3:  # write
            if data[1] == self.rx:
                got = self.ble.gatts_read(self.rx)
                if not self.armed:
                    self.armed = True
                    if got[:1] == b"\x00":
                        got = got[1:]
                self.inbuf.extend(got)
        elif event == 21:  # MTU exchanged
            self.mtu = max(20, min(512, data[1] - 3))  # 512: the longest attribute value BLE allows

    def advertise(self, on):
        if on == self.advertising:
            return
        self.advertising = on
        if not on:
            self.ble.gap_advertise(None)
            return
        name = self.name.encode()
        adv = bytes((2, 1, 6, len(name) + 1, 9)) + name
        uuid = bytes(self.bt.UUID(NUS))
        resp = bytes((len(uuid) + 1, 7)) + uuid
        self.ble.gap_advertise(250000, adv_data=adv, resp_data=resp)

    def ready(self, now):
        if self.conn is None:
            self.advertise(True)
            return False
        return self.armed

    def read(self):
        if self.conn is None:
            raise OSError("disconnected")
        data = bytes(self.inbuf)
        self.inbuf = bytearray()
        return data

    def write(self, data):
        self.outbuf.extend(data)
        self.flush()

    def flush(self):
        while self.outbuf and self.conn is not None:
            chunk = bytes(self.outbuf[:self.mtu])
            try:
                self.ble.gatts_notify(self.conn, self.tx, chunk)
            except OSError:
                return  # controller queue full; retry next frame
            self.outbuf = self.outbuf[len(chunk):]

    def close(self):
        if self.conn is not None:
            try:
                self.ble.gap_disconnect(self.conn)
            except OSError:
                pass
        self.conn = None
        self.armed = False
        self.inbuf = bytearray()
        self.outbuf = bytearray()

    def pause(self):
        self.advertise(False)

    def release(self):
        self.pause()
        if self.shared:
            self.shared.close()


class WirelessLink:
    """Runs the secure channel over whichever pipe connects first."""

    waiting = "connecting"

    def __init__(self, cfg):
        self.cfg = cfg
        self.key = bytes.fromhex(cfg["key"])
        self.pipes = []
        if cfg.get("wifi"):
            try:
                self.pipes.append(("Wi-Fi", WifiPipe(cfg)))
            except Exception as e:  # noqa: BLE001
                print("wifi unavailable:", e)
        if cfg.get("ble"):
            try:
                self.pipes.append(("BT", BlePipe(cfg)))
            except Exception as e:  # noqa: BLE001
                print("bluetooth unavailable:", e)
        self.active = None  # (label, pipe)
        self.chan = None
        self.label = "offline"
        self.pending = []
        self.last_rx = 0
        self.last_ping = 0
        if not self.pipes:
            self.waiting = "no link"

    def drop(self, why):
        print("link down:", why)
        if self.active:
            self.active[1].close()
        self.active, self.chan = None, None

    def tick(self):
        now = badge.ticks
        if self.active is None:
            for label, pipe in self.pipes:
                try:
                    if pipe.ready(now):
                        self.active, self.label = (label, pipe), label
                        self.chan = Channel(self.cfg["badge_id"], self.key)
                        pipe.write(self.chan.start())
                        self.last_rx = now
                        break
                except OSError as e:
                    print(label, "connect failed:", e)
                    pipe.close()
            if self.active:
                for label, pipe in self.pipes:
                    if pipe is not self.active[1] and hasattr(pipe, "pause"):
                        pipe.pause()
                    elif pipe is not self.active[1]:
                        pipe.close()
            return
        pipe = self.active[1]
        try:
            data = pipe.read()
            if data:
                self.last_rx = now
                was_up = self.chan.up()
                reply, lines = self.chan.feed(data)
                if reply:
                    pipe.write(reply)
                if self.chan.up() and not was_up:
                    hello()
                self.pending.extend(lines)
            if hasattr(pipe, "flush"):
                pipe.flush()
            if now - self.last_rx > SILENT_MS:
                self.drop("silent")
            elif self.chan.up() and now - self.last_ping > PING_MS:
                self.last_ping = now
                ping()
        except (OSError, ValueError) as e:
            self.drop(e)

    def send(self, line):
        if self.chan and self.chan.up():
            try:
                self.active[1].write(self.chan.seal(line))
            except OSError as e:
                self.drop(e)

    def poll(self):
        out, self.pending = self.pending, []
        return out

    def close(self):
        for _, pipe in self.pipes:
            pipe.close()
            if hasattr(pipe, "release"):
                pipe.release()


def open_link():
    kind = globals().get("BADGER_LINK")
    if kind == "usb":
        return UsbLink()
    if callable(kind):
        # A host supplies its own link object, e.g. the website's demo companion.
        return kind()
    return open_wireless()


def open_wireless():
    try:
        with open("/state/badger.json") as f:
            cfg = json.load(f)
        if cfg.get("badge_id") and cfg.get("key"):
            return WirelessLink(cfg)
    except (OSError, ValueError):
        pass
    return None


def measure(text, size):
    return screen.measure_text(text, font_size=size)[0]


# Layout is recomputed every frame for the same few strings; remember it so
# frames don't churn the heap. Bounded: cleared when it grows past LAYOUT_MAX.
LAYOUT_MAX = 96
layout = {}


def cached(fn, *key):
    hit = layout.get(key)
    if hit is None:
        if len(layout) >= LAYOUT_MAX:
            layout.clear()
        hit = layout[key] = fn(*key[1:])
    return hit


def fit(text, width, size):
    return cached(_fit, "f", text, width, size)


def _fit(text, width, size):
    if measure(text, size) <= width:
        return text
    while text and measure(text + "...", size) > width:
        text = text[:-1]
    return text + "..."


def wrap(text, width, size, max_lines):
    return cached(_wrap, "w", text, width, size, max_lines)


def _wrap(text, width, size, max_lines):
    lines = []
    line = ""
    for word in text.split(" "):
        trial = word if not line else line + " " + word
        if measure(trial, size) <= width:
            line = trial
            continue
        if line:
            lines.append(line)
        line = word
        if len(lines) == max_lines:
            break
    if line and len(lines) < max_lines:
        lines.append(line)
    if len(lines) == max_lines and " ".join(lines) != text:
        lines[-1] = fit(lines[-1] + " ...", width, size)
    return lines


def write(text, x, y, size, pen):
    screen.font = SANS
    screen.pen = pen
    screen.text(text, x, y, size)


def linked():
    return synced_at is not None and badge.ticks - synced_at < LINK_TIMEOUT_MS


def news(old, new):
    # What changed since the last sync that is worth a toast: (text, pen, finished) or None.
    # Something newly needing you beats something finishing; several become a count.
    if old is None:
        return None
    need = [a for a in new if a["st"] == "blocked" and old.get(a.get("id")) != "blocked"]
    done = [a for a in new if a["st"] == "done" and old.get(a.get("id")) not in (None, "done")]
    if need:
        if len(need) == 1:
            return need[0]["a"] + " needs you", ACCENT, False
        return "%d need you" % len(need), ACCENT, False
    if done:
        if len(done) == 1:
            a = done[0]
            return a["a"] + (" ready to merge" if a.get("k") == "pr" else " finished"), GREEN, True
        return "%d finished" % len(done), GREEN, True
    return None


def handle(msg):
    global reqs, agents, synced_at, idx, sel, current, sending, toast, lights_mode, dnd_lights, flash_until
    global view, seen, pick, detail, pick_id, act_sel, acting, muted, parked, mute_view, mute_sel
    global states, sweep_until, acted_at
    kind = msg.get("t")
    if kind == "sync":
        reqs = msg.get("reqs", [])
        agents = msg.get("ag", [])
        n = news(states, agents)
        states = {a.get("id"): a["st"] for a in agents}
        # Your own snooze, unmute or show-again reshuffles the list; that is not news.
        if n and not desk.dnd and not acting and badge.ticks - acted_at >= NEWS_QUIET_MS:
            toast = (n[0], n[1], badge.ticks + TOAST_MS)
            if n[2]:
                sweep_until = badge.ticks + SWEEP_MS
        lights_mode = msg.get("lt", lights_mode)
        dnd_lights = msg.get("dl", dnd_lights)
        synced_at = badge.ticks
        fresh = None
        keep = None
        for i, r in enumerate(reqs):
            r["at"] = synced_at
            if fresh is None and r["id"] not in seen:
                fresh = i
            if current and r["id"] == current[0]:
                keep = i
        seen = tuple(r["id"] for r in reqs)
        if fresh is not None and not sending and (view != "q" or keep is None):
            # A new question takes the screen, unless you are mid-answer on another.
            view, idx, sel, detail = "q", fresh, 0, False
        elif keep is None:
            idx, sel = 0, 0
        else:
            idx = keep
            if reqs[idx]["v"] != current[1]:
                sel = 0
        if reqs:
            current = (reqs[idx]["id"], reqs[idx]["v"])
            sel = min(sel, rows_of(reqs[idx]) - 1)
        else:
            current = None
            if view == "q":
                view = "now"
        muted = msg.get("mu", [])
        parked = msg.get("pk", 0)
        ids = [a.get("id") for a in agents] + (["~mu"] if muted or parked else [])
        if pick_id in ids:
            pick = ids.index(pick_id)
        elif detail:
            # The item left (snoozed, dismissed, muted or resolved): back to the list.
            detail = False
        if mute_view and not (muted or parked):
            mute_view = False
        pick = min(pick, max(0, len(ids) - 1))
        if detail and pick >= len(agents):
            detail = False
        pick_id = ids[pick] if ids else None
        act_sel = min(act_sel, len(actions(agents[pick])) - 1) if pick < len(agents) else 0
        mute_sel = min(mute_sel, len(hidden_rows()))
        if sending and not any(r["id"] == sending for r in reqs):
            sending = None
    elif kind == "res" and msg.get("act"):
        verb = msg["act"]
        acted_at = badge.ticks
        if acting and acting[0] == msg.get("id"):
            acting = None
        if msg.get("ok"):
            label = {"open": "Opened on your computer", "snooze": "Snoozed for 1 hour",
                     "dismiss": "Dismissed until it changes", "mute": "Muted",
                     "unmute": "Unmuted", "unpark": "Back on the list"}.get(verb, "Done")
            toast = (label, GREEN, badge.ticks + TOAST_MS)
            if verb not in ("open", "unmute", "unpark"):
                detail = False
        else:
            toast = ("Could not %s: %s" % (verb, msg.get("why", "rejected")), AMBER, badge.ticks + TOAST_MS)
    elif kind == "res":
        if msg.get("id") == sending:
            sending = None
        if msg.get("ok"):
            toast = ("Answer sent", GREEN, badge.ticks + TOAST_MS)
            flash_until = badge.ticks + FLASH_MS
        else:
            why = msg.get("why", "rejected")
            toast = ("Not sent: question " + why, AMBER, badge.ticks + TOAST_MS)


def read_input():
    if not link:
        return
    for raw in link.poll():
        try:
            handle(json.loads(raw))
        except ValueError:
            pass


def remaining_s(r):
    return max(0, r["ttl"] - (badge.ticks - r["at"]) / 1000)


def pressed(b):
    # Physical buttons or the capacitive touchpad (badge.pad) both work.
    pad = getattr(badge, "pad", None)
    return badge.pressed(b) or (pad is not None and pad.pressed(b))


def page_pos():
    if view == "q":
        return idx
    return len(reqs) + (0 if view == "now" else 1)


def handle_buttons():
    global idx, sel, current, sending, view, pick, detail, pick_id, act_sel, acting, mute_view, mute_sel, waiting_until, toast
    if (sending or acting) and badge.ticks > waiting_until:
        sending = acting = None
        toast = ("No reply from the computer", AMBER, badge.ticks + TOAST_MS)
    if desk.dnd or sending or acting:
        return
    n = len(reqs)
    step = -1 if pressed(BUTTON_LEFT) else 1 if pressed(BUTTON_RIGHT) else 0
    if step:
        p = max(0, min(n + 1, page_pos() + step))
        detail = mute_view = False
        if p < n:
            if view != "q" or p != idx:
                sel = 0
            view, idx = "q", p
            current = (reqs[idx]["id"], reqs[idx]["v"])
        else:
            view = "now" if p == n else "desk"
        return
    if view == "q":
        r = reqs[idx]
        if pressed(BUTTON_UP):
            sel = (sel - 1) % rows_of(r)
        if pressed(BUTTON_DOWN):
            sel = (sel + 1) % rows_of(r)
        if pressed(BUTTON_SELECT) and remaining_s(r) > 0:
            t = ticks(r)
            if r.get("m") and sel < len(r["c"]):
                if sel in t:
                    t.remove(sel)
                else:
                    t.append(sel)
            elif r.get("m") and not t:
                toast = ("Tick at least one first", AMBER, badge.ticks + TOAST_MS)
            elif r.get("m"):
                sending, waiting_until = r["id"], badge.ticks + REPLY_MS
                emit({"t": "ans", "id": r["id"], "v": r["v"], "s": r["s"], "c": min(t), "cs": sorted(t)})
            else:
                sending, waiting_until = r["id"], badge.ticks + REPLY_MS
                emit({"t": "ans", "id": r["id"], "v": r["v"], "s": r["s"], "c": sel})
    elif view == "now" and mute_view:
        hr = hidden_rows()
        rows = len(hr) + 1
        if pressed(BUTTON_UP):
            mute_sel = (mute_sel - 1) % rows
        if pressed(BUTTON_DOWN):
            mute_sel = (mute_sel + 1) % rows
        if pressed(BUTTON_SELECT):
            if mute_sel == len(hr):
                mute_view = False
            else:
                what, hid, _ = hr[mute_sel]
                acting, waiting_until = (hid, what), badge.ticks + REPLY_MS
                emit({"t": "act", "id": hid, "a": what})
    elif view == "now" and detail and pick < len(agents):
        a = agents[pick]
        acts = actions(a)
        if pressed(BUTTON_UP):
            act_sel = (act_sel - 1) % len(acts)
        if pressed(BUTTON_DOWN):
            act_sel = (act_sel + 1) % len(acts)
        if pressed(BUTTON_SELECT):
            what = acts[act_sel][0]
            if what == "back":
                detail = False
            else:
                acting, waiting_until = (a["id"], what), badge.ticks + REPLY_MS
                emit({"t": "act", "id": a["id"], "a": what})
    elif view == "now" and (agents or muted or parked):
        rows = len(agents) + (1 if muted or parked else 0)
        if pressed(BUTTON_UP):
            pick = (pick - 1) % rows
        if pressed(BUTTON_DOWN):
            pick = (pick + 1) % rows
        pick_id = agents[pick].get("id") if pick < len(agents) else "~mu"
        if pressed(BUTTON_SELECT):
            if pick < len(agents):
                detail, act_sel = True, 0
            else:
                mute_view, mute_sel = True, 0


# The maple gradient (setup page --maple) as a 2 px hairline under the header.
# On a question it drains left to right as the time runs out.
STEPS = 40


def _mix(t):
    a, b = (MAPLE_RGB[0], MAPLE_RGB[1]) if t < 0.5 else (MAPLE_RGB[1], MAPLE_RGB[2])
    k = t * 2 if t < 0.5 else t * 2 - 1
    return color.rgb(*[int(a[i] + (b[i] - a[i]) * k) for i in range(3)])


MAPLE_RGB = ((194, 66, 31), (228, 87, 46), (242, 165, 65))
GRAD = [_mix(i / (STEPS - 1)) for i in range(STEPS)]
DIM_ACCENT = color.rgb(110, 46, 28)


anim = {}  # key -> (value, ticks last drawn)


def glide(key, target):
    # Ease toward target, frame-rate independent. A value not drawn last frame
    # (new screen, back from face-down) snaps, so nothing flies in from elsewhere.
    now = badge.ticks
    v = anim.get(key)
    if v is None or now - v[1] > 150:
        cur = target
    else:
        cur = v[0] + (target - v[0]) * min(1, (now - v[1]) / GLIDE_MS)
        if abs(target - cur) < 0.5:
            cur = target
    anim[key] = (cur, now)
    return cur


def bar(key, x, y, w, h, pen):
    # Selection bar that glides between rows; returns where it is now.
    at = int(glide(key, y) + 0.5)
    screen.pen = pen
    screen.rectangle(x, at, w, h)
    return at


def draw_hairline(frac):
    seg = W // STEPS
    lit = STEPS if frac is None else int(STEPS * frac + 0.999)
    low = frac is not None and frac <= 0.2
    for i in range(STEPS):
        screen.pen = EDGE if i >= lit else RED if low else GRAD[i]
        screen.rectangle(i * seg, 26, seg, 2)


def draw_header(frac=None):
    write("MAPLE", 12, 5, 15, ACCENT)
    write("Badger", 18 + measure("MAPLE", 15), 5, 15, FG)
    ok = linked()
    label = link.label if ok else (link.waiting if link else "not paired")
    x = W - 12 - measure(label, 12)
    write(label, x, 7, 12, MUTED)
    screen.pen = pulse_pen() if ok else RED
    screen.circle(x - 11, 13, 5)
    draw_battery(x - 24)
    draw_hairline(frac)


def draw_battery(right):
    b = desk.batt
    if b is None:
        return
    x, y = right - 24, 8
    screen.pen = MUTED
    screen.rectangle(x, y, 22, 11)
    screen.rectangle(x + 22, y + 3, 2, 5)
    screen.pen = BG
    screen.rectangle(x + 1, y + 1, 20, 9)
    if desk.charging:
        # Sweep the fill up from the current level so charging reads at a glance.
        span = max(1, 100 - b)
        b = min(100, b + (badge.ticks // 60) % (span + 20))
    screen.pen = GREEN if b > 40 or desk.charging else AMBER if b > 15 else RED
    screen.rectangle(x + 2, y + 2, max(1, 18 * b // 100), 7)
    text = "%d%%" % desk.batt
    write(text, x - 6 - measure(text, 12), 7, 12, MUTED)


# A slowly breathing link dot shows the app is alive even when nothing else on
# screen changes (an idle "All quiet" screen otherwise looks frozen).
PULSE = [color.rgb(int(111 * k), int(207 * k), int(138 * k)) for k in (0.35, 0.5, 0.65, 0.8, 0.9, 1.0)]


def pulse_pen():
    phase = (badge.ticks // 120) % (2 * len(PULSE) - 2)
    return PULSE[phase if phase < len(PULSE) else 2 * len(PULSE) - 2 - phase]


def draw_footer(hint):
    if hint:
        write(hint, 12, H - 18, 12, MUTED)
    # Page marks, one per page: questions in maple, then Now and Desk.
    n = len(reqs) + 2
    here = page_pos()
    x = W - 12 - n * 12 + 4
    for i in range(n):
        q = i < len(reqs)
        screen.pen = (ACCENT if q else FG) if i == here else DIM_ACCENT if q else EDGE
        screen.rectangle(x + i * 12, H - 11, 8, 3)


def rows_of(r):
    # A multi-select question ends with a Send row after its choices.
    return len(r["c"]) + (1 if r.get("m") else 0)


def ticks(r):
    global ticked, ticked_for
    if ticked_for != (r["id"], r["v"]):
        ticked, ticked_for = [], (r["id"], r["v"])
    return ticked


def countdown(r):
    return remaining_s(r) / r["tot"] if r["tot"] else 0


def draw_request(r):
    left = remaining_s(r)
    write(fit(r["a"], 200, 13), 12, 36, 13, ACCENT)
    meta = "%ds" % int(left)
    if len(reqs) > 1:
        meta = "%d of %d   %s" % (idx + 1, len(reqs), meta)
    write(meta, W - 12 - measure(meta, 12), 37, 12, RED if countdown(r) <= 0.2 else MUTED)

    multi = r.get("m")
    n = rows_of(r)
    t = ticks(r)
    y = 56
    # Many choices: give them the room, so rows stay big enough to read.
    for line in wrap(r["q"], W - 24, 17, 3 if n <= 3 else 2 if n <= 6 else 1):
        write(line, 12, y, 17, FG)
        y += 21

    y += 6
    row = max(18, min(26, (H - 24 - y) // n))
    size = 15 if row >= 22 else 13
    screen.pen = PANEL
    for i in range(n):
        screen.rectangle(10, y + i * row, W - 20, row - 3)
    at = bar("q", 10, y + sel * row, W - 20, row - 3, ACCENT)
    labels = r["c"] + (["Send %d" % len(t) if t else "Send"] if multi else [])
    for i, choice in enumerate(labels):
        chosen = i == sel and at == y
        ink = ON_ACCENT if chosen else FG
        top = y + (row - 3 - size) // 2 - 1
        if not multi:
            write(str(i + 1), 20, top, size, ink if chosen else MUTED)
        elif i < len(r["c"]):
            # A tick box: filled when ticked, hollow when not.
            box, bx, by = size - 4, 20, y + (row - 3 - (size - 4)) // 2
            screen.pen = ink if chosen else (ACCENT if i in t else MUTED)
            screen.rectangle(bx, by, box, box)
            if i not in t:
                screen.pen = ACCENT if chosen else PANEL
                screen.rectangle(bx + 2, by + 2, box - 4, box - 4)
        else:
            ink = ink if chosen or t else MUTED
        write(fit(choice, W - 64, size), 40, top, size, ink)
        y += row

    if sending:
        hint = "Sending..."
    elif multi and sel < len(r["c"]):
        hint = "UP/DOWN choose   SELECT tick"
    elif multi:
        hint = "SELECT send the ticked ones"
    else:
        hint = "UP/DOWN choose   SELECT send"
    draw_footer(hint)


def draw_centered(lines, y):
    for text, size, pen in lines:
        write(text, (W - measure(text, size)) / 2, y, size, pen)
        y += size + 8


def plural(n, one, many):
    return "%d %s" % (n, one if n == 1 else many)


def tally():
    counts = {}
    for a in agents:
        counts[a["st"]] = counts.get(a["st"], 0) + 1
    return counts


def draw_headline(n, pen, label, sub):
    big = str(int(glide("num", n) + 0.5))
    write(big, 12, 34, 34, pen)
    write(label, 20 + measure(big, 34), 48, 15, FG)
    write(sub, 12, 76, 12, MUTED)


def draw_now():
    if not link:
        draw_centered([("Not paired", 17, FG), ("Connect the badge over USB", 13, MUTED),
                       ("and run maple-badger ui to pair it.", 13, MUTED)], 84)
        draw_footer("")
        return
    if not linked() and not agents and not reqs:
        if isinstance(link, WirelessLink):
            dots = "." * (1 + badge.ticks // 400 % 3)
            via = " or ".join("Bluetooth" if l == "BT" else l for l, _ in link.pipes) or "no link"
            draw_centered([("Looking for your computer" + dots, 17, FG), ("over " + via, 13, MUTED),
                           ("Keep maple-badger serve running on it.", 13, MUTED),
                           ("badger-" + link.cfg["badge_id"], 12, MUTED)], 72)
        else:
            draw_centered([("Waiting for companion...", 17, FG), ("Start it with: maple-badger serve", 13, MUTED)], 92)
        draw_footer("")
        return

    c = tally()
    parts = []
    for st, word in (("blocked", "needs you"), ("working", "working"), ("done", "done"), ("idle", "idle")):
        if c.get(st):
            parts.append("%d %s" % (c[st], word))
    prs = sum(1 for a in agents if a.get("k") == "pr")
    if prs and prs < len(agents):
        parts.append(plural(len(agents) - prs, "agent", "agents") + ", " + plural(prs, "PR", "PRs"))
    sub = "   ".join(parts) if parts else "Nothing reporting yet"
    if reqs:
        draw_headline(len(reqs), ACCENT, "question waiting" if len(reqs) == 1 else "questions waiting", sub)
    elif c.get("blocked"):
        draw_headline(c["blocked"], ACCENT, "needs you" if c["blocked"] == 1 else "need you", sub)
    elif c.get("working"):
        draw_headline(c["working"], AMBER, "working", sub)
    else:
        write("All quiet" if not agents else "All clear", 12, 38, 24, FG)
        write(sub if agents else "Agents show up here when they post a status.", 12, 76, 12, MUTED)

    screen.pen = EDGE
    screen.rectangle(12, 96, W - 24, 1)
    rows = 5
    total = len(agents) + (1 if muted or parked else 0)
    top = max(0, min(pick - rows + 1, total - rows)) if pick >= rows else 0
    y = 101
    if total:
        bar("now", 6, y + 23 * (pick - top), W - 12, 22, PANEL)
    breath = badge.ticks % 1600 < 800
    for i in range(top, min(total, top + rows)):
        if i == len(agents):
            screen.pen = EDGE
            screen.circle(19, y + 11, 4)
            write("%d hidden" % (len(muted) + parked), 31, y + 3, 14, MUTED)
            write("show", W - 14 - measure("show", 12), y + 5, 12, MUTED)
            y += 23
            continue
        a = agents[i]
        pen = STATE_PEN.get(a["st"], MUTED)
        state = STATE_WORD.get(a["st"], a["st"])
        sw = measure(state, 12)
        screen.pen = pen
        screen.circle(19, y + 11, 5 if a["st"] == "blocked" and breath else 4)
        x = 31
        if a.get("k") == "pr":
            screen.pen = EDGE
            screen.rectangle(x, y + 5, 22, 13)
            write("PR", x + 4, y + 5, 11, MUTED)
            x += 28
        write(fit(a["a"], W - 33 - x - sw, 14), x, y + 3, 14, FG)
        write(state, W - 14 - sw, y + 5, 12, pen)
        y += 23
    if reqs:
        hint = "LEFT answer"
    elif agents or muted or parked:
        hint = "UP/DOWN pick   SELECT open"
    else:
        hint = ""
    draw_footer(hint)


SOURCE = {"herdr": "Herdr", "rex": "Rex", "github": "GitHub", "api": "CLI"}


def actions(a):
    out = []
    if a.get("o"):
        out.append(("open", "Open on computer"))
    out.append(("snooze", "Snooze 1 hour"))
    out.append(("dismiss", "Dismiss until it changes"))
    if a.get("mu"):
        out.append(("mute", "Mute " + a["mu"]))
    out.append(("back", "Back"))
    return out


def age(a):
    s = a.get("ag", 0) + max(0, badge.ticks - (synced_at or badge.ticks)) // 1000
    if s < 60:
        return "just now"
    if s < 3600:
        return "%dm ago" % (s // 60)
    if s < 86400:
        return "%dh ago" % (s // 3600)
    return "%dd ago" % (s // 86400)


def kind_word(a):
    return "Pull request" if a.get("k") == "pr" else "Agent"


def draw_detail(a):
    pen = STATE_PEN.get(a["st"], MUTED)
    screen.pen = pen
    screen.circle(18, 45, 5)
    write(fit(a["a"], W - 44, 17), 32, 35, 17, FG)
    state = STATE_WORD.get(a["st"], a["st"])
    write(state, 32, 57, 12, pen)
    meta = kind_word(a)
    src = SOURCE.get(a.get("src"))
    if src and src != "GitHub":
        meta += " via " + src
    meta += "   " + age(a)
    write(fit(meta, W - 56 - measure(state, 12), 12), 44 + measure(state, 12), 57, 12, MUTED)
    y = 76
    text = a.get("tx")
    for line in wrap(text, W - 44, 14, 2) if text else ["No status text."]:
        write(line, 32, y, 14, FG if text else MUTED)
        y += 18
    acts = actions(a)
    y = 116
    row = min(20, (H - 26 - y) // len(acts))
    at = bar("act", 10, y + act_sel * row, W - 20, row - 2, ACCENT)
    for i, (what, label) in enumerate(acts):
        on = i == act_sel and at == y
        ink = ON_ACCENT if on else (MUTED if what == "back" else FG)
        write(fit(label, W - 44, 13), 22, y + (row - 2 - 13) // 2 - 3, 13, ink)
        y += row
    draw_footer("Working..." if acting else "UP/DOWN choose   SELECT do")


def hidden_rows():
    # (action, id, label) for the hidden view; parked items first, they return in one go.
    rows = []
    if parked:
        rows.append(("unpark", "~pk", "Show %d snoozed or dismissed" % parked))
    return rows + [("unmute", m["id"], "Unmute " + m.get("l", "?")) for m in muted]


def draw_muted():
    write("Hidden", 12, 35, 17, FG)
    write("Muted, snoozed or dismissed items.", 12, 57, 12, MUTED)
    rows = [(what, label) for what, _, label in hidden_rows()] + [("back", "Back")]
    y = 80
    row = 20
    top = max(0, mute_sel - (H - 26 - y) // row + 1)
    at = bar("hid", 10, y + (mute_sel - top) * row, W - 20, row - 2, ACCENT)
    for i in range(top, len(rows)):
        if y + row > H - 24:
            break
        what, label = rows[i]
        on = i == mute_sel and at == y
        ink = ON_ACCENT if on else (MUTED if what == "back" else FG)
        write(fit(label, W - 44, 13), 22, y + (row - 2 - 13) // 2 - 3, 13, ink)
        y += row
    draw_footer("Working..." if acting else "UP/DOWN choose   SELECT do")


def draw_dnd():
    # A crescent: one disc, then a background disc offset over it.
    screen.pen = MUTED
    screen.circle(W // 2, 92, 22)
    screen.pen = BG
    screen.circle(W // 2 + 11, 84, 20)
    draw_centered([("Do not disturb", 17, FG), ("Turn the badge over to resume", 13, MUTED)], 132)
    waiting = len(reqs)
    if waiting:
        text = plural(waiting, "question", "questions") + " waiting"
        write(text, (W - measure(text, 13)) / 2, 186, 13, ACCENT)


def draw_desk():
    rows = (
        ("Battery", "-" if desk.batt is None else "%d%%%s" % (desk.batt, " charging" if desk.charging else "")),
        ("Room light", "-" if desk.light is None else "%d (%d%% bright)" % (int(desk.light), int(desk.brightness() * 100))),
        ("Backlight", "%d of %d" % (desk.bl, desk.user_bl) if desk.user_bl else "fixed"),
        ("Tilt (z)", "%d" % int(desk.az)),
        ("Face-down", "on" if desk.dnd else "off"),
        ("Free memory", "%d KB" % (gc.mem_free() // 1024)),
    )
    write("Desk", 12, 36, 17, FG)
    y = 66
    for k, v in rows:
        write(k, 12, y, 13, MUTED)
        write(v, W - 12 - measure(v, 13), y, 13, FG)
        y += 22
    draw_footer("Face down for do not disturb")


def draw_toast():
    global toast
    if not toast:
        return
    text, pen, until = toast
    if badge.ticks > until:
        toast = None
        return
    if anim.get("toast-id") is not toast:
        # A new toast rises from below the screen edge; it sinks away as it ends.
        anim["toast-id"] = toast
        anim["toast"] = (26, badge.ticks)
    dy = int(glide("toast", 26 if until - badge.ticks < 200 else 0) + 0.5)
    screen.pen = PANEL
    screen.rectangle(0, H - 26 + dy, W, 26)
    screen.pen = pen
    screen.circle(18, H - 13 + dy, 5)
    write(fit(text, W - 44, 14), 32, H - 21 + dy, 14, FG)


def case(*levels):
    # Case LEDs follow the room: full in daylight, dimmer at night.
    k = desk.lights_scale()
    badge.caselights(*[v * k for v in levels])


def lights():
    # Four single-colour case LEDs. Priority: answer flash, waiting question,
    # then (mode "all" only) link lost and blocked agents. Otherwise off.
    # Face-down silences the screen, not the lights, unless the host says so.
    t = badge.ticks
    if lights_mode == "off" or (desk.dnd and not dnd_lights):
        badge.caselights(0)
        return
    if t < flash_until:
        case(1 if (flash_until - t) % 240 >= 120 else 0)
        return
    if t < sweep_until and lights_mode == "all":
        head = 3 - (sweep_until - t) * 4 // SWEEP_MS
        case(*[1 if i == head else 0 for i in range(4)])
        return
    if reqs and linked():
        r = reqs[idx]
        if r["tot"] and remaining_s(r) / r["tot"] <= 0.2:
            case(1 if t % 300 < 150 else 0)
        else:
            phase = (t // 6) % 200
            case((phase if phase < 100 else 200 - phase) / 100)
        return
    if lights_mode == "all":
        if link and synced_at is not None and not linked():
            case(1 if t % 1500 < 200 else 0, 0, 0, 0)
            return
        if linked() and any(a["st"] == "blocked" for a in agents):
            head = (t // 150) % 4
            case(*[1 if i == head else 0.25 if i == (head - 1) % 4 else 0 for i in range(4)])
            return
    badge.caselights(0)


def fall_back():
    global link, synced_at, link_since, usb_left
    if link_since is None:
        # badge.ticks is only current once run() has drawn a frame; timing
        # from the value at import made a fresh USB launch fall back at once.
        link_since = badge.ticks
        return
    quiet = badge.ticks - (synced_at if synced_at is not None else link_since)
    if quiet < USB_FALLBACK_MS:
        return
    link_since = badge.ticks
    wireless = open_wireless()
    if wireless:
        link.close()
        usb_left = link
        link, synced_at = wireless, None


SPIN_MS = 1500  # two turns, easing out to face front
SPLASH_MS = 2300  # then the subtitle types in and holds a moment
SHADES = 6
# BEGIN LOGO (generated by app/badge/tools/assets.py)
# MAPLE wordmark (ui/static/logo.svg): (x0, x1, (y0, y1, ...)) per column, in SVG units.
LOGO_BOX = (12, 12, 781, 148)
LOGO = (
    (12, 17, (12, 132,)),
    (17, 20, (12, 148,)),
    (20, 22, (12, 132, 145, 148,)),
    (22, 25, (12, 143, 145, 148,)),
    (25, 48, (12, 132, 140, 143, 145, 148,)),
    (48, 53, (12, 60, 140, 143, 145, 148,)),
    (53, 56, (12, 60, 68, 143, 145, 148,)),
    (56, 58, (12, 60, 68, 71, 145, 148,)),
    (58, 61, (12, 60, 68, 71, 73, 148,)),
    (61, 66, (12, 60, 68, 71, 73, 76,)),
    (66, 71, (20, 23, 25, 28, 36, 84,)),
    (71, 74, (20, 23, 25, 100,)),
    (74, 76, (20, 23, 36, 84, 97, 100,)),
    (76, 79, (20, 95, 97, 100,)),
    (79, 84, (36, 84, 92, 95, 97, 100,)),
    (84, 89, (44, 47, 49, 52, 60, 108,)),
    (89, 92, (44, 47, 49, 124,)),
    (92, 94, (44, 47, 60, 108, 121, 124,)),
    (94, 97, (44, 119, 121, 124,)),
    (97, 120, (60, 108, 116, 119, 121, 124,)),
    (120, 125, (36, 84, 116, 119, 121, 124,)),
    (125, 128, (36, 84, 92, 119, 121, 124,)),
    (128, 130, (36, 84, 92, 95, 121, 124,)),
    (130, 133, (36, 84, 92, 95, 97, 124,)),
    (133, 138, (36, 84, 92, 95, 97, 100,)),
    (138, 143, (12, 60, 92, 95, 97, 100,)),
    (143, 146, (12, 60, 68, 95, 97, 100,)),
    (146, 148, (12, 60, 68, 71, 97, 100,)),
    (148, 151, (12, 60, 68, 71, 73, 100,)),
    (151, 156, (12, 60, 68, 71, 73, 76,)),
    (156, 161, (12, 132,)),
    (161, 164, (12, 148,)),
    (164, 166, (12, 132, 145, 148,)),
    (166, 169, (12, 143, 145, 148,)),
    (169, 192, (12, 132, 140, 143, 145, 148,)),
    (192, 197, (20, 23, 25, 28, 140, 143, 145, 148,)),
    (197, 200, (20, 23, 25, 143, 145, 148,)),
    (200, 202, (20, 23, 145, 148,)),
    (202, 205, (20, 148,)),
    (210, 215, (36, 132,)),
    (215, 218, (36, 148,)),
    (218, 220, (36, 132, 145, 148,)),
    (220, 223, (36, 143, 145, 148,)),
    (223, 228, (36, 132, 140, 143, 145, 148,)),
    (228, 246, (12, 132, 140, 143, 145, 148,)),
    (246, 251, (12, 36, 60, 84, 140, 143, 145, 148,)),
    (251, 254, (12, 36, 44, 84, 92, 143, 145, 148,)),
    (254, 256, (12, 36, 44, 47, 60, 84, 92, 95, 145, 148,)),
    (256, 259, (12, 36, 44, 47, 49, 84, 92, 95, 97, 148,)),
    (259, 300, (12, 36, 44, 47, 49, 52, 60, 84, 92, 95, 97, 100,)),
    (300, 305, (12, 132,)),
    (305, 308, (12, 148,)),
    (308, 310, (12, 132, 145, 148,)),
    (310, 313, (12, 143, 145, 148,)),
    (313, 318, (12, 132, 140, 143, 145, 148,)),
    (318, 323, (20, 23, 25, 28, 36, 132, 140, 143, 145, 148,)),
    (323, 326, (20, 23, 25, 132, 140, 143, 145, 148,)),
    (326, 328, (20, 23, 36, 132, 140, 143, 145, 148,)),
    (328, 331, (20, 132, 140, 143, 145, 148,)),
    (331, 336, (36, 132, 140, 143, 145, 148,)),
    (336, 341, (44, 47, 49, 52, 140, 143, 145, 148,)),
    (341, 344, (44, 47, 49, 143, 145, 148,)),
    (344, 346, (44, 47, 145, 148,)),
    (346, 349, (44, 148,)),
    (354, 359, (12, 132,)),
    (359, 362, (12, 148,)),
    (362, 364, (12, 132, 145, 148,)),
    (364, 367, (12, 143, 145, 148,)),
    (367, 390, (12, 132, 140, 143, 145, 148,)),
    (390, 395, (12, 36, 60, 84, 140, 143, 145, 148,)),
    (395, 398, (12, 36, 44, 84, 92, 143, 145, 148,)),
    (398, 400, (12, 36, 44, 47, 60, 84, 92, 95, 145, 148,)),
    (400, 403, (12, 36, 44, 47, 49, 84, 92, 95, 97, 148,)),
    (403, 444, (12, 36, 44, 47, 49, 52, 60, 84, 92, 95, 97, 100,)),
    (444, 462, (12, 84, 92, 95, 97, 100,)),
    (462, 467, (20, 23, 25, 28, 36, 60, 92, 95, 97, 100,)),
    (467, 470, (20, 23, 25, 60, 68, 95, 97, 100,)),
    (470, 472, (20, 23, 36, 60, 68, 71, 97, 100,)),
    (472, 475, (20, 60, 68, 71, 73, 100,)),
    (475, 480, (36, 60, 68, 71, 73, 76,)),
    (480, 485, (44, 47, 49, 52, 68, 71, 73, 76,)),
    (485, 488, (44, 47, 49, 71, 73, 76,)),
    (488, 490, (44, 47, 73, 76,)),
    (490, 493, (44, 76,)),
    (498, 503, (12, 132,)),
    (503, 506, (12, 148,)),
    (506, 508, (12, 132, 145, 148,)),
    (508, 511, (12, 143, 145, 148,)),
    (511, 534, (12, 132, 140, 143, 145, 148,)),
    (534, 539, (20, 23, 25, 28, 108, 132, 140, 143, 145, 148,)),
    (539, 542, (20, 23, 25, 132, 140, 143, 145, 148,)),
    (542, 544, (20, 23, 108, 132, 140, 143, 145, 148,)),
    (544, 547, (20, 132, 140, 143, 145, 148,)),
    (547, 624, (108, 132, 140, 143, 145, 148,)),
    (624, 629, (116, 119, 121, 124, 140, 143, 145, 148,)),
    (629, 632, (116, 119, 121, 143, 145, 148,)),
    (632, 634, (116, 119, 145, 148,)),
    (634, 637, (116, 148,)),
    (642, 647, (12, 132,)),
    (647, 650, (12, 148,)),
    (650, 652, (12, 132, 145, 148,)),
    (652, 655, (12, 143, 145, 148,)),
    (655, 678, (12, 132, 140, 143, 145, 148,)),
    (678, 683, (12, 36, 60, 84, 108, 132, 140, 143, 145, 148,)),
    (683, 686, (12, 36, 44, 84, 92, 132, 140, 143, 145, 148,)),
    (686, 688, (12, 36, 44, 47, 60, 84, 92, 95, 108, 132, 140, 143, 145, 148,)),
    (688, 691, (12, 36, 44, 47, 49, 84, 92, 95, 97, 132, 140, 143, 145, 148,)),
    (691, 732, (12, 36, 44, 47, 49, 52, 60, 84, 92, 95, 97, 100, 108, 132, 140, 143, 145, 148,)),
    (732, 737, (12, 36, 44, 47, 49, 52, 68, 71, 73, 76, 92, 95, 97, 100, 108, 132, 140, 143, 145, 148,)),
    (737, 740, (12, 36, 44, 47, 49, 52, 68, 71, 73, 95, 97, 100, 108, 132, 140, 143, 145, 148,)),
    (740, 742, (12, 36, 44, 47, 49, 52, 68, 71, 97, 100, 108, 132, 140, 143, 145, 148,)),
    (742, 745, (12, 36, 44, 47, 49, 52, 68, 100, 108, 132, 140, 143, 145, 148,)),
    (745, 768, (12, 36, 44, 47, 49, 52, 108, 132, 140, 143, 145, 148,)),
    (768, 773, (20, 23, 25, 28, 44, 47, 49, 52, 116, 119, 121, 124, 140, 143, 145, 148,)),
    (773, 776, (20, 23, 25, 47, 49, 52, 116, 119, 121, 143, 145, 148,)),
    (776, 778, (20, 23, 49, 52, 116, 119, 145, 148,)),
    (778, 781, (20, 52, 116, 148,)),
)
# END LOGO
LOGO_SCALE = 0.36  # SVG units to screen pixels: 277 px wide
LOGO_DIST = 1600  # camera distance in SVG units; smaller is more perspective
LOGO_SUB = "badger"


def _shades(r, g, b):
    return [color.rgb(int(r * k), int(g * k), int(b * k)) for k in [0.45 + 0.55 * i / (SHADES - 1) for i in range(SHADES)]]


LOGO_SHADES = _shades(228, 87, 46)
splash_at = None  # ticks of the first frame


def spin(t):
    # Angle of the wordmark at t ms: ease-out over two full turns, ending face-on.
    u = min(1, t / SPIN_MS)
    return (1 - (1 - u) ** 3) * 4 * math.pi


def draw_logo(theta, cx, cy, scale):
    # The badge draws only rectangles, so fake 3D: turn the wordmark about its
    # vertical axis one column at a time, each column with its own perspective
    # height. Past 90 degrees it is the back of the sign: mirrored and dimmer.
    c, s = math.cos(theta), math.sin(theta)
    shade = min(SHADES - 1, int(abs(c) * SHADES))
    if c < 0:
        shade = max(0, shade - 2)
    x0, y0, x1, y1 = LOGO_BOX
    mx, my = (x0 + x1) / 2, (y0 + y1) / 2

    def proj(x):
        x -= mx
        p = LOGO_DIST / (LOGO_DIST + x * s)
        return cx + x * c * p * scale, p * scale

    # A shadow on the floor that narrows as the sign turns edge-on.
    shadow = abs(c) * (x1 - x0) * scale
    screen.pen = EDGE
    screen.rectangle(int(cx - shadow / 2), int(cy + (y1 - my) * scale + 10), max(2, int(shadow)), 2)
    screen.pen = LOGO_SHADES[shade]
    for a, b, runs in LOGO:
        xa, pa = proj(a)
        xb, pb = proj(b)
        # Round both edges, not origin and size, so neighbouring runs meet
        # exactly and the 1 px echo outlines stay even.
        lo, hi = (round(xa), round(xb)) if xa < xb else (round(xb), round(xa))
        w = max(1, hi - lo)
        p = (pa + pb) / 2
        for i in range(0, len(runs), 2):
            top = round(cy + (runs[i] - my) * p)
            screen.rectangle(lo, top, w, max(1, round(cy + (runs[i + 1] - my) * p) - top))
    return c


def draw_subtitle(n, cx, y):
    # "b · a · d · g · e · r" as on the setup page, typing in n letters.
    step = 22
    x = cx - step * (len(LOGO_SUB) - 1) / 2
    for i, ch in enumerate(LOGO_SUB[:n]):
        write(ch, x - measure(ch, 14) / 2, y, 14, MUTED)
        if i < len(LOGO_SUB) - 1 and i < n - 1:
            screen.pen = MUTED
            screen.rectangle(int(x + step / 2) - 1, y + 8, 2, 2)
        x += step


def splash():
    # Startup: the MAPLE wordmark turns twice and settles, then the subtitle. Any button skips.
    global splash_at
    if splash_at is None:
        splash_at = badge.ticks
    t = badge.ticks - splash_at
    if t >= SPLASH_MS:
        return False
    if t > 300 and any(pressed(b) for b in (BUTTON_UP, BUTTON_DOWN, BUTTON_LEFT, BUTTON_RIGHT, BUTTON_SELECT)):
        splash_at = badge.ticks - SPLASH_MS
        return False
    screen.pen = BG
    screen.clear()
    cy = 92
    c = draw_logo(spin(t), W // 2, cy, LOGO_SCALE)
    if t > SPIN_MS:
        draw_subtitle(1 + (t - SPIN_MS) // 60, W // 2, cy + 44)
        write("Starting" + "." * (1 + (t // 300) % 3), (W - measure("Starting...", 12)) / 2, 200, 12, MUTED)
    case(*[0.15 + 0.6 * abs(c)] * 4)
    return True


def frame():
    global toast
    if isinstance(link, UsbLink):
        fall_back()
    elif usb_left:
        # Keep draining USB after falling back. A full stdin buffer stalls USB
        # receive, so the companion's Ctrl-C never lands and it can't take the
        # badge back without a reset.
        usb_left.poll()
    desk.tick(badge.ticks)
    if desk.changed:
        desk.changed = False
        if link:
            ping()  # tell the companion now, not at the next 5 s ping
        if not desk.dnd:
            n = len(reqs)
            toast = ("Welcome back" + (": %d waiting" % n if n else ""), ACCENT, badge.ticks + TOAST_MS)
    if link:
        link.tick()
    read_input()
    if splash():
        display.update()
        return
    handle_buttons()
    screen.pen = BG
    screen.clear()
    if desk.dnd:
        draw_header()
        draw_dnd()
    elif view == "q":
        r = reqs[idx]
        draw_header(countdown(r))
        draw_request(r)
    else:
        draw_header()
        if view == "desk":
            draw_desk()
        elif mute_view:
            draw_muted()
        elif detail and pick < len(agents):
            draw_detail(agents[pick])
        else:
            draw_now()
    draw_toast()
    lights()
    # The firmware's run() does not present frames for apps launched over the raw REPL.
    display.update()


def update():
    # An error in one frame must not end the app: an app that dies after a raw
    # REPL launch leaves a blank, unresponsive screen. Keep the first error of
    # the run for the companion and show a short notice.
    global errors, toast
    try:
        frame()
    except Exception as e:  # noqa: BLE001
        errors += 1
        if errors == 1:
            save_error(e)
        if errors <= 3 or errors % 100 == 0:
            gc.collect()
        toast = ("Hit an error; still running", RED, badge.ticks + 4000)
        try:
            draw_toast()
            display.update()
        except Exception:  # noqa: BLE001
            pass


def save_error(e):
    try:
        out = io.StringIO()
        sys.print_exception(e, out)
        text = out.getvalue()[-ERROR_MAX:]
        with open(ERROR_FILE, "w") as f:
            f.write(text)
    except Exception:  # noqa: BLE001
        pass


def on_exit():
    badge.caselights(0)
    desk.restore()
    if link:
        link.close()


desk = Desk()  # before the link: hello() reports its readings
link = open_link()
link_since = None
usb_left = None  # the USB link we fell back from, still drained
last_error = load_error()
errors = 0
run(update)
