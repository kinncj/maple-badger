# How it works

What runs where, what travels between the companion and the badge, and why an answer can't land on the wrong
question.

<!-- toc -->

## In plain words

- **The companion is the one source of truth.** Agents, mirrors, the badge and the setup page all go through its
  store of questions and statuses.
- **The badge is a display with buttons.** It draws what the companion sends and sends back which button you
  pressed, for which question and which version of it.
- **Every answer is checked.** A late, duplicate or out-of-date answer is refused, so it never reaches an agent.
- **The wireless link is encrypted end to end,** with a key that was only ever sent over the USB cable.

## The pieces

| Piece | What it does |
| --- | --- |
| `maple-badger serve` | The companion: the HTTP API on `127.0.0.1:7341`, the request store, the mirrors, and the badge bridge |
| Request store | Holds questions and statuses. Checks every answer by id, version and session, and expires questions |
| Mirrors | Herdr, Rex and GitHub, read-only: they turn what they see into statuses |
| Hooks | Run by the agent harnesses; turn harness events into statuses and questions through the API |
| Badge bridge | Sends the store's state to the badge and passes its answers and actions back to the store |
| `maple-badger-ble` | Started for Bluetooth: relays encrypted bytes between the badge and the companion |
| *Maple Badger* | The MicroPython app on the badge: draws, reads buttons, lights the case |
| Setup page | A web page served by the companion, at `127.0.0.1:7341/ui/` |

```text
 agents ─ hooks ─┐                       ┌─ USB serial
 maple-badger ask ┼─ HTTP API ─ store ─ bridge ─┼─ Wi-Fi (TCP 7342) ─── badge
 Herdr, Rex, GitHub ─┘       │                  └─ BLE helper
                         setup page
```

## The badge protocol

Companion and badge exchange lines of JSON. The companion sends a `sync`, the whole picture, whenever something
changes and every 3 seconds:

```json
{"t":"sync","seq":12,"reqs":[{"id":"r1","v":1,"s":"herdr:w1:p2","a":"copilot","q":"Deploy?","c":["Yes","No"],"ttl":118,"tot":120}],"ag":[{"a":"web#412","st":"blocked","tx":"Review for you","src":"github","id":"9f2c41d0","k":"pr","o":1,"ag":180,"mu":"repo web"}],"lt":"all"}
```

The badge answers with the question's id, version and session, and the choice:

```json
@B {"t":"ans","id":"r1","v":1,"s":"herdr:w1:p2","c":0}
```

and the companion replies with `res`, `ok` or why not. Item actions (`open`, `snooze`, `dismiss`, `mute`) use
`act`, and `hello` and `ping` carry the badge's battery, room light and face-down state. A sync carries at most five
questions and eight items, and the badge shows "offline" when none has arrived for 8 seconds.

Because each sync is the whole picture, nothing is lost when the link drops: the next sync puts the badge right.

## Why an answer can't go astray

Each question has an id, a version and the session that asked. The store accepts an answer only if all three match
a question that is still waiting:

- **Changed:** an agent edited the question while you were choosing. The version differs; refused.
- **Replaced:** the agent asked something new. The old id is no longer waiting; refused.
- **Expired** or **already answered** (at the keyboard, or on the setup page): refused.

The badge then shows why ("Not sent: question expired"), and the agent never sees the stale answer.

## The wireless link

Bluetooth and Wi-Fi carry the same lines as USB, inside an encrypted channel the companion and badge build from
what the badge firmware has: AES and SHA-256.

1. **Pairing**, over USB: the companion makes a random 256-bit key and writes it to the badge with its id. The key
   is never sent over the air.
2. **Handshake:** the badge sends its id and a random number, the companion replies with its own and a proof
   (an HMAC with the key over both), and the badge proves itself the same way. Neither proof can be replayed, because
   both numbers are fresh.
3. **Frames:** each direction gets its own encryption and authentication keys from the handshake. Every frame is
   encrypted (AES-256 in counter mode) and tagged (HMAC-SHA-256), with a counter that must go up by exactly one, so
   a replayed, dropped or reordered frame closes the link.

The Bluetooth helper only moves bytes: it sees nothing it could read or forge.

## Local by design

- The API listens on `127.0.0.1`, needs the token, and refuses requests whose Host header is not a loopback name.
- The setup page signs in with a one-time link and a session cookie; it can't be reached from another machine.
- Over Tailscale (off by default), only the agent API is served, with the token.
- The mirrors only read: Herdr and Rex lists, and `gh` queries.

## The live demo

[The live demo](../../app/site/try/index.html) runs the same `__init__.py` on the
[badge simulator](https://badger.github.io/simulator/): MicroPython compiled to WebAssembly with the badge's
firmware API. In place of a link, a small pretend companion (`demo_companion.py`) sends `sync` lines and answers
`ans` and `act` the way the real one does.
