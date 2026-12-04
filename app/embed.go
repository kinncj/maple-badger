// Package app embeds the agent skill and agent definition so the companion
// binary can install them into a project without a source checkout.
package app

import "embed"

//go:embed skills/badge-companion/SKILL.md agents/badge-liaison.agent.md
var AgentFiles embed.FS
