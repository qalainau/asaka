package migrations

import (
	"context"

	"go.laravel.com/db"
)

func createActivityLogsTable(ctx context.Context) error {
	conn := db.From(ctx)

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS "activity_logs" (
			"id" BIGSERIAL PRIMARY KEY,
			"resource_slug" VARCHAR(255) NOT NULL,
			"record_id" BIGINT,
			"action" VARCHAR(255) NOT NULL,
			"summary" TEXT NOT NULL DEFAULT '',
			"created_at" TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS "activity_logs_resource_slug_index" ON "activity_logs" ("resource_slug")`,
		`CREATE INDEX IF NOT EXISTS "activity_logs_created_at_index" ON "activity_logs" ("created_at")`,
	}

	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}

	return nil
}
