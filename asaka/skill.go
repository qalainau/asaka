package asaka

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"go.laravel.com/console"
)

//go:embed consumer_skill.md
var consumerSkillMarkdown string

// DefaultSkillPath is the standard workspace path where coding agents discover
// the Asaka application-developer skill.
const DefaultSkillPath = ".agents/skills/asaka/SKILL.md"

// ConsumerSkill returns the embedded SKILL.md tailored for application
// developers and AI coding agents building admin panels with Asaka.
// Because it is embedded inside the Go module, it always matches the exact
// Asaka version pinned in the application's go.mod.
func ConsumerSkill() string {
	return consumerSkillMarkdown
}

// WriteConsumerSkill writes ConsumerSkill() to dstPath (defaulting to
// DefaultSkillPath when empty). If dstPath already exists and force is false,
// WriteConsumerSkill returns wrapped os.ErrExist without modifying the file.
func WriteConsumerSkill(dstPath string, force bool) (created bool, err error) {
	if dstPath == "" {
		dstPath = DefaultSkillPath
	}
	_, statErr := os.Stat(dstPath)
	exists := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return false, fmt.Errorf("asaka skill: stat %s: %w", dstPath, statErr)
	}
	if exists && !force {
		return false, fmt.Errorf("asaka skill: %s already exists (pass --force to overwrite): %w", dstPath, os.ErrExist)
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return false, fmt.Errorf("asaka skill: mkdir %s: %w", filepath.Dir(dstPath), err)
	}
	if err := os.WriteFile(dstPath, []byte(consumerSkillMarkdown), 0o644); err != nil {
		return false, fmt.Errorf("asaka skill: write %s: %w", dstPath, err)
	}
	return !exists, nil
}

// skillCommand is `laravel asaka:skill`: writes the version-matched consumer
// SKILL.md into the application's .agents/skills/asaka/SKILL.md.
type skillCommand struct {
	path  string
	force bool
}

func (*skillCommand) Name() string { return "asaka:skill" }
func (*skillCommand) Description() string {
	return "Write the version-matched Asaka AI agent skill to .agents/skills/asaka/SKILL.md"
}

func (s *skillCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&s.path, "path", DefaultSkillPath, "Destination SKILL.md path")
	flags.BoolVar(&s.force, "force", true, "Overwrite existing SKILL.md")
}

func (s *skillCommand) Run(_ context.Context, c *console.Console) error {
	dst := s.path
	if dst == "" {
		dst = DefaultSkillPath
	}
	created, err := WriteConsumerSkill(dst, s.force)
	if err != nil {
		return err
	}
	if created {
		c.Success("Created Asaka agent skill: " + dst)
	} else {
		c.Success("Updated Asaka agent skill: " + dst)
	}
	return nil
}
