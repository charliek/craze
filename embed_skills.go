package craze

import "embed"

// CrazeSkillFS embeds the bundled craze skill tree (skills/craze/SKILL.md and
// its references/) for `craze skill install`. Placed at the module root so Go
// source files never enter the skills/ directory copied by agent plugins.
//
//go:embed skills/craze
var CrazeSkillFS embed.FS
