package seeders

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
)

var All = []laravel.Seeder{
	{Name: "database", Run: database},
}

func database(ctx context.Context) error {
	conn := db.From(ctx)

	var count int64
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "customers"`).Scan(&count); err == nil && count > 0 {
		return nil
	}

	now := time.Now()
	customers := []struct {
		company, contact, email, rank string
		sales                         int64
		notes                         string
	}{
		{"Apex Industrial Supply", "Kenji Takahashi", "kenji@apex-supply.example.com", "vip", 148000, "Net-30 billing. Monthly recurring bulk orders."},
		{"Pacific Robotics Corp", "Elena Rostova", "elena@pacific-robotics.example.com", "vip", 112500, "Priority air freight for custom CNC parts."},
		{"Northwind Logistics LLC", "Marcus Vance", "marcus@northwind-logi.example.com", "standard", 64000, "Call warehouse Dock B 24h before delivery."},
		{"Summit Construction Group", "David Miller", "david@summit-build.example.com", "vip", 189000, "Direct-to-jobsite pallet shipments."},
		{"Heartland Packaging Co", "Rachel Green", "rachel@heartland-pkg.example.com", "standard", 39500, "Quarterly corrugated box contract."},
		{"Frontier Electronics Inc", "Liam O'Connor", "liam@frontier-elec.example.com", "standard", 52000, "Requires PDF invoice emailed to AP."},
		{"Vanguard Precision Labs", "Sophia Patel", "sophia@vanguard-labs.example.com", "vip", 98000, "Include ISO-9001 inspection certificate."},
		{"Verdant AgriTech", "Lucas Meyer", "lucas@verdant-agri.example.com", "lead", 12000, "New referral — onboarding next month."},
		{"Keystone Trading Partners", "Chloe Brooks", "chloe@keystone-tp.example.com", "standard", 46000, "Reseller pricing tier applied."},
		{"Meridian Tech Systems", "Noah Kim", "noah@meridian-ts.example.com", "lead", 8500, "Pilot order in evaluation."},
	}

	for _, c := range customers {
		if _, err := conn.ExecContext(ctx,
			`INSERT INTO "customers" ("company_name","contact_name","email","rank","total_sales","notes","created_at","updated_at") VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			c.company, c.contact, c.email, c.rank, c.sales, c.notes, now, now,
		); err != nil {
			return err
		}
	}

	// Fast PostgreSQL set-based generation of 10,000 realistic order rows
	_, err := conn.ExecContext(ctx, `
WITH customer_names(idx, name) AS (
  VALUES
    (0, 'Apex Industrial Supply'),
    (1, 'Pacific Robotics Corp'),
    (2, 'Northwind Logistics LLC'),
    (3, 'Summit Construction Group'),
    (4, 'Heartland Packaging Co'),
    (5, 'Frontier Electronics Inc'),
    (6, 'Vanguard Precision Labs'),
    (7, 'Verdant AgriTech'),
    (8, 'Keystone Trading Partners'),
    (9, 'Meridian Tech Systems')
)
INSERT INTO "orders" ("order_number", "customer_id", "customer_name", "item_summary", "status", "amount", "due_date", "notes", "created_at", "updated_at")
SELECT
  'ORD-2026-' || lpad((10000 + g)::text, 5, '0'),
  c."id",
  cn.name,
  (ARRAY[
    'Aluminum Extrusion A-400 (50 pcs)',
    'SUS304 Hex Bolt Kit (200 boxes)',
    'Heavy-Duty Pallet 1100x1100 (40 units)',
    'Thermal Insulation Panel 20mm (120 sheets)',
    'Custom 4-Tier Steel Rack (15 units)',
    'Industrial Stretch Film (80 rolls)',
    'Precision Bearing B-12 (300 pcs)'
  ])[1 + (g % 7)],
  (ARRAY['pending','processing','shipped','completed','cancelled'])[1 + (g % 5)],
  (1200 + ((g * 371) % 24000))::bigint,
  to_char(CURRENT_DATE + ((g % 45) - 10) * interval '1 day', 'YYYY-MM-DD'),
  'Live demo order #' || g,
  NOW() - ((g % 90) * interval '1 hour'),
  NOW()
FROM generate_series(1, 10000) AS g
JOIN customer_names cn ON cn.idx = (g % 10)
LEFT JOIN "customers" c ON c."company_name" = cn.name
`)
	return err
}
