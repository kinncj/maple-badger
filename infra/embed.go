// Package infra embeds the service definitions so `maple-badger service` can install
// them without a source checkout.
package infra

import "embed"

//go:embed launchd/badger.plist.tmpl systemd/badger.service.tmpl udev/70-badger-badge.rules
var Files embed.FS
