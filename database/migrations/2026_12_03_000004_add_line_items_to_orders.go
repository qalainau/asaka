package migrations

import (
	"context"

	"go.laravel.com/db"
)

func addLineItemsToOrders(ctx context.Context) error {
	conn := db.From(ctx)

	stmts := []string{
		`ALTER TABLE "orders" ADD COLUMN IF NOT EXISTS "line_items" JSONB NOT NULL DEFAULT '[]'::jsonb`,
		`UPDATE "orders"
		 SET "line_items" = jsonb_build_array(
		     jsonb_build_object(
		         'sku', 'SKU-' || lpad((("id" % 900) + 100)::text, 3, '0'),
		         'name', COALESCE(NULLIF("item_summary", ''), 'Industrial Component'),
		         'qty', GREATEST(1, (("id" % 5) + 1)),
		         'unit_price', GREATEST(1, ROUND(("amount" * 0.70) / GREATEST(1, (("id" % 5) + 1)))::bigint)
		     ),
		     jsonb_build_object(
		         'sku', 'ACC-' || lpad((("id" % 800) + 200)::text, 3, '0'),
		         'name', 'Packaging & Calibration Kit',
		         'qty', 1,
		         'unit_price', GREATEST(1, "amount" - (GREATEST(1, (("id" % 5) + 1)) * GREATEST(1, ROUND(("amount" * 0.70) / GREATEST(1, (("id" % 5) + 1)))::bigint)))
		     )
		 )
		 WHERE "line_items" = '[]'::jsonb`,
	}

	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}

	return nil
}
