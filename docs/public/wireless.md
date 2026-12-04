# Bluetooth and Wi-Fi

Pair the badge once over USB, and from then on it finds your computer by itself over Bluetooth, Wi-Fi or both,
whenever you open *Maple Badger* from its menu.

<!-- toc -->

## In plain words

- **Pairing needs the cable.** Plug the badge in, then `maple-badger pair --ble`, `--wifi`, or both.
- **Then unplug** and open *Maple Badger* from the badge menu. The header shows **BT** or **Wi-Fi** when it connects.
- **One computer at a time.** Pairing with another computer replaces the first.
- **The link is encrypted** with a key made at pairing; nobody else on the network can read or answer your questions.

## Pair

1. Start `maple-badger serve` and plug the badge in.
2. If you haven't yet, put the app on the badge: **Install on badge** on the setup page's **Badge** page.
3. Pair, on the **Wireless** page or in a terminal:

```sh
maple-badger pair --ble                                   # Bluetooth
maple-badger pair --wifi                                  # Wi-Fi, using the network saved on the badge
maple-badger pair --ble --wifi --wifi-ssid "Office"      # both, on another network
```

With `--wifi-ssid`, the password comes from `$BADGER_WIFI_PASSWORD` or a prompt. It goes to the badge only and is
never stored on your computer.

4. Unplug the badge and open *Maple Badger* from its menu.

Pairing turns on the matching settings (`ble_enabled`, `wifi_enabled`), so the companion starts listening.

## Bluetooth or Wi-Fi?

| | Bluetooth | Wi-Fi |
| --- | --- | --- |
| Range | The room | Anywhere on the same network |
| Survives a new IP address | Yes | No: pair again if your computer's address changes |
| Needs | Bluetooth on your computer | The badge and computer on the same network; port 7342 reachable |

Pair both and the badge uses whichever connects first.

> [!NOTE]
> On macOS, the first Bluetooth connection asks for Bluetooth permission for *Badger.app*. The companion builds that
> small app around `maple-badger-ble` in `~/.config/badger`, because macOS only grants Bluetooth to apps.

## Pair with a new computer

The badge keeps one pairing at a time. On the new computer:

1. [Install](install.md) and start `maple-badger serve`.
2. Plug the badge in. If the new computer has a newer version, use **Install on badge** so the app matches.
3. Run `maple-badger pair --ble` (or `--wifi`), and unplug.

The new pairing makes a new key, so the old computer can no longer reach the badge. It still lists the badge; clear
that on the old computer with `maple-badger unpair --id <badge-id>`. `maple-badger badge` shows the id.

## Forget a badge

```sh
maple-badger unpair              # the badge on USB: clears it here and on the badge
maple-badger unpair --id 0a1b2c3d  # one that is not plugged in: clears it here
```

## How it is secured

- The companion makes a random 256-bit key at pairing and writes it to the badge over USB. It never travels over the
  air.
- Each connection starts with a handshake in which both sides prove they hold the key, then every frame is encrypted
  and authenticated, with a counter that rejects replayed, dropped or reordered frames.
- The Bluetooth helper only relays encrypted bytes; the handshake happens in the companion.
- The companion accepts wireless connections only from badges it paired.

The details are in [How it works](how-it-works.md#the-wireless-link).
