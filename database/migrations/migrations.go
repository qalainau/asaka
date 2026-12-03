package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000001_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000002_create_jobs_table", Run: createJobsTable},
	{Name: "2026_12_03_000001_create_business_tables", Run: createBusinessTables},
	{Name: "2026_12_03_000002_add_customer_id_to_orders", Run: addCustomerIDToOrders},
	{Name: "2026_12_03_000003_create_activity_logs_table", Run: createActivityLogsTable},
	{Name: "2026_12_03_000004_add_line_items_to_orders", Run: addLineItemsToOrders},
	{Name: "2026_12_03_000005_create_form_demos_table", Run: createFormDemosTable},
}
