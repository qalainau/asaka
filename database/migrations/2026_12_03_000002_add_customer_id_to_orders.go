package migrations

import (
	"context"

	"go.laravel.com/db"
)

func addCustomerIDToOrders(ctx context.Context) error {
	conn := db.From(ctx)

	stmts := []string{
		`ALTER TABLE "orders" ADD COLUMN IF NOT EXISTS "customer_id" BIGINT`,
		`CREATE INDEX IF NOT EXISTS "orders_customer_id_index" ON "orders" ("customer_id")`,
		`ALTER TABLE "orders" ALTER COLUMN "customer_name" SET DEFAULT ''`,
		`ALTER TABLE "orders" ALTER COLUMN "customer_name" DROP NOT NULL`,
		`UPDATE "orders" o
		 SET "customer_id" = c."id"
		 FROM "customers" c
		 WHERE o."customer_name" = c."company_name"
		   AND o."customer_id" IS NULL`,
	}

	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}

	return nil
}
