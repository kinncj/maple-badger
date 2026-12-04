// Package badgeapp embeds the MicroPython badge app so the companion binary is self-contained.
package badgeapp

import _ "embed"

//go:embed companion/__init__.py
var Source []byte

// Icon is the badge menu icon, generated from ui/static/mark.svg.
//
//go:embed companion/icon.png
var Icon []byte
