package stubs

import "embed"

// Files holds the embedded Asaka Core React/TypeScript frontend stubs
// matching the target Laravel Go project's resources/js/ directory layout.
//
//go:embed pages/Admin/Dashboard.tsx pages/Admin/ResourceIndex.tsx components/GlobalSearchModal.tsx components/SchemaRenderer.tsx lib/i18n.ts
var Files embed.FS

// Paths lists every embedded stub relative to resources/js/.
var Paths = []string{
	"pages/Admin/Dashboard.tsx",
	"pages/Admin/ResourceIndex.tsx",
	"components/GlobalSearchModal.tsx",
	"components/SchemaRenderer.tsx",
	"lib/i18n.ts",
}
