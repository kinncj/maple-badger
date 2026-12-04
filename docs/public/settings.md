# Settings

Every setting is on the [setup page](setup-page.md) and saved in `config.json` in the state folder. You rarely
need to edit the file; if you do, restart `serve`.

<!-- toc -->

## The state folder

`$BADGER_HOME`, else `$XDG_CONFIG_HOME/badger`, else `~/.config/badger`, on macOS too.

| File | What it holds |
| --- | --- |
| `config.json` | Settings |
| `token` | The API token (mode 0600). Anything that can read it can drive the companion |
| `endpoint` | The address `serve` is listening on, for the CLI and hooks |
| `badges.json` | Paired badges and their keys (mode 0600) |
| `muted.json` | Your mutes |
| `parked.json` | Snoozed and dismissed items, so they survive restarts |
| `ble-bridge.log` | The Bluetooth helper's log |

## `config.json`

| Setting | Default | Meaning |
| --- | --- | --- |
| `badge_port` | `auto` | The badge's USB port: `auto`, `none`, or a device path. Needs a restart |
| `herdr_enabled` | `true` | Mirror Herdr agents |
| `rex_enabled` | `true` | Mirror agents in Rex terminals |
| `herdr_interval_seconds` | `2` | How often to look at Herdr and Rex, 1 to 60 |
| `github_enabled` | `false` | Mirror pull requests that need you |
| `default_ttl_seconds` | `300` | How long a question stays open when the agent gives no TTL, 5 to 3600 |
| `lights` | `all` | Case lights: `all`, `questions` or `off` |
| `dnd_lights` | `true` | Keep the case lights on while the badge is face down |
| `ble_enabled` | `false` | Accept paired badges over Bluetooth. Pairing turns it on |
| `wifi_enabled` | `false` | Accept paired badges over Wi-Fi. Pairing turns it on |
| `link_port` | `7342` | The Wi-Fi port, 1024 to 65535 |
| `tailnet_enabled` | `false` | Also serve the agent API on this computer's Tailscale address |

Out-of-range values are refused, on the setup page and when `serve` reads the file; `serve` then stops and names
the setting. Unknown keys in the file are ignored.
