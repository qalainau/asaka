package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createBusinessTables(ctx context.Context) error {
	if err := schema.Create(ctx, "customers", func(table *schema.Blueprint) {
		table.ID()
		table.String("company_name")
		table.String("contact_name")
		table.String("email")
		table.String("rank").Default("standard")
		table.BigInteger("total_sales").Default(0)
		table.Text("notes").Default("")
		table.Timestamps()

		table.Index("rank")
	}); err != nil {
		return err
	}

	return schema.Create(ctx, "orders", func(table *schema.Blueprint) {
		table.ID()
		table.String("order_number")
		table.String("customer_name")
		table.String("item_summary")
		table.String("status").Default("pending")
		table.BigInteger("amount").Default(0)
		table.String("due_date").Default("")
		table.Text("notes").Default("")
		table.Timestamps()

		table.Index("status")
		table.Index("due_date")
	})
}
