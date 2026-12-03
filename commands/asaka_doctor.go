package commands

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/console"

	"github.com/qalainau/asaka/admin"
	"github.com/qalainau/asaka/asaka"
)

// AsakaDoctor validates all registered Asaka panel resources against the live PostgreSQL schema.
type AsakaDoctor struct{}

func (*AsakaDoctor) Name() string { return "asaka:doctor" }
func (*AsakaDoctor) Description() string {
	return "Validate Asaka admin resources against the PostgreSQL schema"
}

func (*AsakaDoctor) Run(ctx context.Context, c *console.Console) error {
	issues, err := admin.NewPanel().Doctor(ctx)
	if err != nil {
		return err
	}

	c.Line(asaka.FormatDoctorReport(issues))

	errCount := 0
	for _, issue := range issues {
		if strings.EqualFold(issue.Severity, "error") {
			errCount++
		}
	}
	if errCount > 0 {
		return fmt.Errorf("asaka:doctor found %d schema error(s)", errCount)
	}

	return nil
}
