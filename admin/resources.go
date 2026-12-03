package admin

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/qalainau/asaka/asaka"
)

func NewPanel() *asaka.Panel {
	p := asaka.New("Asaka", "/admin")
	p.EnableActivityLog = true
	up := true
	return p.
		RegisterWidgets(
			asaka.StatsWidget("live-velocity", "Live Operations Pulse", func(ctx context.Context, _ map[string]string) ([]asaka.WidgetStat, error) {
				conn := db.From(ctx)
				var ordersCnt, customersCnt int64
				_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "orders"`).Scan(&ordersCnt)
				_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "customers"`).Scan(&customersCnt)
				return []asaka.WidgetStat{
					{Label: "Indexed Orders", Value: formatCount(ordersCnt), Trend: "+14.2%", TrendUp: &up, Tone: "emerald", Sparkline: []float64{42, 48, 45, 56, 63, 71}},
					{Label: "Active Accounts", Value: formatCount(customersCnt), Trend: "+6.8%", TrendUp: &up, Tone: "sky", Sparkline: []float64{18, 20, 22, 21, 25, 29}},
				}, nil
			}),
		).
		RegisterPages(SettingsPage()).
		Register(
			OrdersResource(),
			CustomersResource(),
			FormShowcaseResource(),
			ActivityLogsResource(),
		)
}

func SettingsPage() *asaka.Page {
	return &asaka.Page{
		Slug:        "settings",
		Title:       "Workspace Settings",
		Description: "Custom Filament-style admin page with Wizard, Split, and Callout schema nodes.",
		Icon:        "settings",
		Group:       "System",
		FormSchema: asaka.Schema(
			asaka.Callout("Server-Driven Custom Page", "This page is declared purely in Go using asaka.Page without custom React.", "info"),
			asaka.Wizard(
				asaka.WizardStep("General",
					asaka.TextInput("workspace_name", "Workspace Name").MakeRequired().WithHelperText("Displayed in emails and invoices.").Node(),
					asaka.SelectInput("timezone", "Timezone", []asaka.Option{
						{Value: "Asia/Tokyo", Label: "Asia/Tokyo (JST)"},
						{Value: "UTC", Label: "UTC"},
						{Value: "America/New_York", Label: "America/New_York (EST)"},
					}).Node(),
				),
				asaka.WizardStep("Notifications",
					asaka.ToggleInput("email_alerts", "Enable Email Alerts").Node(),
					asaka.ToggleInput("slack_digest", "Daily Slack Digest").Node(),
				),
			),
		),
		LoadState: func(ctx context.Context) (map[string]any, error) {
			return map[string]any{
				"workspace_name": "Asaka Manufacturing",
				"timezone":       "Asia/Tokyo",
				"email_alerts":   true,
				"slack_digest":   false,
			}, nil
		},
		OnSubmit: func(ctx context.Context, data map[string]any) (string, error) {
			return fmt.Sprintf("Saved settings for %v.", data["workspace_name"]), nil
		},
	}
}

func orderStatuses() []asaka.Option {
	return []asaka.Option{
		{Value: "pending", Label: "Pending", Color: "amber"},
		{Value: "processing", Label: "Processing", Color: "sky"},
		{Value: "shipped", Label: "Shipped", Color: "indigo"},
		{Value: "completed", Label: "Completed", Color: "emerald"},
		{Value: "cancelled", Label: "Cancelled", Color: "rose"},
	}
}

func OrdersResource() *asaka.Resource {
	statuses := orderStatuses()
	customerRanks := []asaka.Option{
		{Value: "vip", Label: "Enterprise", Color: "emerald"},
		{Value: "standard", Label: "Standard", Color: "sky"},
		{Value: "lead", Label: "New Lead", Color: "amber"},
	}

	return &asaka.Resource{
		Slug:          "orders",
		Table:         "orders",
		Label:         "Orders",
		SingularLabel: "Order",
		Icon:          "shopping-cart",
		Group:         "Sales & Operations",
		DefaultSort:   "id",
		DefaultDir:    "desc",
		PerPage:       25,
		HasViewPage:   true,
		Groups: []asaka.TableGroup{
			{Column: "status", Label: "Status", Collapsible: true},
		},
		Tabs: []asaka.TableTab{
			{Key: "", Label: "All Orders"},
			{Key: "pending", Label: "Pending", WhereSQL: `base."status" = $1`, WhereArgs: []any{"pending"}},
			{Key: "processing", Label: "Processing", WhereSQL: `base."status" = $1`, WhereArgs: []any{"processing"}},
			{Key: "shipped", Label: "Shipped", WhereSQL: `base."status" = $1`, WhereArgs: []any{"shipped"}},
			{Key: "completed", Label: "Completed", WhereSQL: `base."status" = $1`, WhereArgs: []any{"completed"}},
		},
		HeaderActions: []asaka.Action{
			asaka.NewAction("broadcast_notice", "Send Notice").
				WithModal("Send Database Notification", "Persist a notification to the bell drawer.", "Send Notification").
				WithForm(
					asaka.TextInput("title", "Title").MakeRequired().WithDefault("Dispatch Update").Node(),
					asaka.TextareaInput("body", "Message").WithDefault("All priority orders have been queued for shipment.").Node(),
				).
				WithRunForm(func(ctx context.Context, _ []int64, data map[string]any) (string, error) {
					title := fmt.Sprint(data["title"])
					body := fmt.Sprint(data["body"])
					_ = asaka.Notify(title).Info().WithBody(body).SendToDatabase(ctx, "")
					return "Sent database notification: " + title, nil
				}),
		},
		InfolistSchema: asaka.Infolist(
			asaka.InfoSplit(
				asaka.InfoSection("Order Summary",
					asaka.TextEntry("order_number", "Order #").MakeCopyable().Node(),
					asaka.BadgeEntry("status", "Status", statuses).Node(),
					asaka.TextEntry("item_summary", "Line Item").MakeSpanFull().Node(),
					asaka.MoneyEntry("amount", "Amount").MakeCopyable().Node(),
					asaka.DateEntry("due_date", "Due Date").Node(),
				).WithColumns(2),
				asaka.InfoSection("Notes",
					asaka.TextEntry("notes", "Delivery Notes").WithPlaceholder("No delivery notes").MakeSpanFull().Node(),
				).WithColumns(1).MakeCollapsible(),
			),
		),
		Columns: []asaka.Column{
			asaka.TextColumn("order_number", "Order #").MakeSortable().MakeSearchable(),
			asaka.BelongsToColumn("customer_id", "Customer", "customers", "company_name").MakeSortable().MakeSearchable(),
			asaka.TextColumn("item_summary", "Line Item").MakeSearchable().MakeToggleable(),
			asaka.BadgeColumn("status", "Status", statuses).MakeSortable(),
			asaka.MoneyColumn("amount", "Amount").MakeSortable().MakeEditable().SummarizeSum(),
			asaka.DateColumn("due_date", "Due Date").MakeSortable().MakeEditable().MakeToggleable(),
		},
		Filters: []asaka.Filter{
			asaka.SelectFilter("status", "Status", statuses),
			asaka.DateRangeFilter("due_date", "Due Date"),
			asaka.NumberRangeFilter("amount", "Amount"),
			asaka.QueryBuilderFilter("qb", "Query Builder",
				asaka.TextConstraint("order_number", "Order #"),
				asaka.TextConstraint("item_summary", "Line Item"),
				asaka.SelectConstraint("status", "Status", statuses),
				asaka.NumberConstraint("amount", "Amount"),
				asaka.DateConstraint("due_date", "Due Date"),
			),
		},
		RowActions: []asaka.Action{
			{
				Name:           "mark_shipped",
				Label:          "Mark Shipped",
				Tone:           "sky",
				ConfirmMessage: "Mark this order as shipped?",
				Run: func(ctx context.Context, ids []int64) (string, error) {
					if err := updateOrdersStatus(ctx, ids, "shipped"); err != nil {
						return "", err
					}
					if len(ids) == 1 {
						return fmt.Sprintf("Marked order #%d as shipped.", ids[0]), nil
					}
					return fmt.Sprintf("Marked %d order(s) as shipped.", len(ids)), nil
				},
			},
			asaka.NewAction("append_note", "Add Note").
				WithTone("amber").
				AsSlideOver().
				WithModal("Add Delivery Note", "Appends a note to this order via slide-over Action form.", "Save Note").
				WithForm(
					asaka.TextareaInput("note", "Note").MakeRequired().WithPlaceholder("Confirmed dock window...").Node(),
				).
				WithRunForm(func(ctx context.Context, ids []int64, data map[string]any) (string, error) {
					if len(ids) == 0 {
						return "", nil
					}
					note := strings.TrimSpace(fmt.Sprint(data["note"]))
					_, err := db.From(ctx).ExecContext(ctx, `UPDATE "orders" SET "notes" = $1, "updated_at" = NOW() WHERE "id" = $2`, note, ids[0])
					if err != nil {
						return "", err
					}
					return fmt.Sprintf("Updated note on order #%d.", ids[0]), nil
				}),
		},
		BulkActions: []asaka.Action{
			{
				Name:           "bulk_complete",
				Label:          "Mark Completed",
				Tone:           "emerald",
				ConfirmMessage: "Mark selected orders as completed?",
				Run: func(ctx context.Context, ids []int64) (string, error) {
					if err := updateOrdersStatus(ctx, ids, "completed"); err != nil {
						return "", err
					}
					return fmt.Sprintf("Marked %d order(s) as completed.", len(ids)), nil
				},
			},
		},
		FormSchema: asaka.Schema(
			asaka.Tabs(
				asaka.Tab("Order Details",
					asaka.Grid(2,
						asaka.TextInput("order_number", "Order Number").MakeRequired().MakeUnique().WithPlaceholder("ORD-2026-10999").Node(),
						asaka.BelongsToSelect("customer_id", "Customer", "customers", "company_name").
							MakeRequired().
							MakeSearchable().
							WithCreateOptionForm(
								asaka.TextInput("company_name", "Company Name").MakeRequired().WithPlaceholder("Northwind Logistics LLC").Node(),
								asaka.TextInput("contact_name", "Contact Person").MakeRequired().WithPlaceholder("Sarah Chen").Node(),
								asaka.EmailInput("email", "Email Address").MakeRequired().WithPlaceholder("sarah@northwind.example.com").Node(),
								asaka.SelectInput("rank", "Customer Tier", customerRanks).MakeRequired().WithDefault("standard").Node(),
							).
							Node(),
						asaka.TextInput("item_summary", "Line Item").MakeRequired().WithPlaceholder("Aluminum Extrusion A-400 (50 pcs)").Node(),
						asaka.SelectInput("status", "Status", statuses).MakeRequired().MakeSearchable().Node(),
					),
					asaka.Section("Pricing",
						asaka.NumberInput("amount", "Amount (USD)").MakeRequired().WithMin(1).WithDefault(2400).Node(),
					),
				),
				asaka.Tab("Line Items",
					asaka.Repeater("line_items", "Order Line Items",
						asaka.TextInput("sku", "SKU").MakeRequired().WithPlaceholder("ALU-400"),
						asaka.TextInput("name", "Item Name").MakeRequired().WithPlaceholder("Aluminum Extrusion"),
						asaka.NumberInput("qty", "Qty").MakeRequired().WithDefault(1),
						asaka.NumberInput("unit_price", "Unit Price ($)").MakeRequired().WithDefault(100),
					).WithAddLabel("Add Line Item").Node(),
				),
				asaka.Tab("Delivery & Notes",
					asaka.DateInput("due_date", "Due Date").WithDefault("2026-12-20").Node().VisibleWhen("status", "!=", "cancelled"),
					asaka.TextareaInput("notes", "Delivery Notes").WithPlaceholder("Dock B receiving, call 24h ahead...").Node(),
				),
			),
		),
		Stats: func(ctx context.Context) ([]asaka.StatCard, error) {
			conn := db.From(ctx)
			var totalCount, activeCount, totalAmount int64
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(amount), 0) FROM "orders" WHERE "status" != 'cancelled'`).Scan(&totalCount, &totalAmount)
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "orders" WHERE "status" IN ('pending', 'processing')`).Scan(&activeCount)
			return []asaka.StatCard{
				{Label: "Active Orders", Value: formatCount(totalCount), Description: "Excluding cancelled", Tone: "default"},
				{Label: "In Progress", Value: formatCount(activeCount), Description: "Pending & processing", Tone: "amber"},
				{Label: "Total Pipeline Value", Value: formatUSD(totalAmount), Description: "Live PostgreSQL aggregate", Tone: "emerald"},
			}, nil
		},
	}
}

func CustomersResource() *asaka.Resource {
	ranks := []asaka.Option{
		{Value: "vip", Label: "Enterprise", Color: "emerald"},
		{Value: "standard", Label: "Standard", Color: "sky"},
		{Value: "lead", Label: "New Lead", Color: "amber"},
	}

	return &asaka.Resource{
		Slug:          "customers",
		Table:         "customers",
		Label:         "Customers",
		SingularLabel: "Customer",
		Icon:          "building",
		Group:         "Directory",
		DefaultSort:   "total_sales",
		DefaultDir:    "desc",
		PerPage:       25,
		HasViewPage:   true,
		Columns: []asaka.Column{
			asaka.TextColumn("company_name", "Company").MakeSortable().MakeSearchable(),
			asaka.TextColumn("contact_name", "Contact").MakeSortable().MakeSearchable(),
			asaka.TextColumn("email", "Email").MakeSearchable(),
			asaka.BadgeColumn("rank", "Tier", ranks).MakeSortable(),
			asaka.MoneyColumn("total_sales", "Lifetime Value").MakeSortable(),
		},
		Filters: []asaka.Filter{
			asaka.SelectFilter("rank", "Tier", ranks),
		},
		FormSchema: asaka.Schema(
			asaka.Section("Account Details",
				asaka.TextInput("company_name", "Company Name").MakeRequired().WithPlaceholder("Northwind Logistics LLC").Node(),
				asaka.TextInput("contact_name", "Contact Person").MakeRequired().WithPlaceholder("Sarah Chen").Node(),
				asaka.EmailInput("email", "Email Address").MakeRequired().MakeUnique().WithPlaceholder("sarah@northwind.example.com").Node(),
				asaka.SelectInput("rank", "Customer Tier", ranks).MakeRequired().MakeSearchable().Node(),
			).WithColumns(2),
			asaka.Section("Billing & Notes",
				asaka.NumberInput("total_sales", "Lifetime Value (USD)").WithDefault(0).Node(),
				asaka.TextareaInput("notes", "Account Notes").WithPlaceholder("Net-30 billing terms...").Node(),
			).WithColumns(2),
		),
		Relations: []asaka.RelationTab{
			{
				Slug:       "orders",
				Label:      "Related Orders",
				Table:      "orders",
				ForeignKey: "customer_id",
				CanCreate:  true,
				CanUpdate:  true,
				CanDelete:  true,
				Columns: []asaka.Column{
					asaka.TextColumn("order_number", "Order #").MakeSearchable(),
					asaka.TextColumn("item_summary", "Line Item").MakeSearchable(),
					asaka.BadgeColumn("status", "Status", orderStatuses()),
					asaka.MoneyColumn("amount", "Amount"),
					asaka.DateColumn("due_date", "Due Date"),
				},
				Fields: []asaka.Field{
					asaka.TextInput("order_number", "Order #").MakeRequired(),
					asaka.TextInput("item_summary", "Line Item").MakeRequired(),
					asaka.SelectInput("status", "Status", orderStatuses()).MakeRequired(),
					asaka.NumberInput("amount", "Amount").MakeRequired().WithDefault(500),
					asaka.DateInput("due_date", "Due Date").WithDefault("2026-12-30"),
				},
			},
		},
		Stats: func(ctx context.Context) ([]asaka.StatCard, error) {
			conn := db.From(ctx)
			var totalCount, vipCount, salesSum int64
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(total_sales), 0) FROM "customers"`).Scan(&totalCount, &salesSum)
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "customers" WHERE "rank" = 'vip'`).Scan(&vipCount)
			return []asaka.StatCard{
				{Label: "Total Customers", Value: formatCount(totalCount), Description: "Active B2B accounts", Tone: "default"},
				{Label: "Enterprise Accounts", Value: formatCount(vipCount), Description: "Priority SLA tier", Tone: "emerald"},
				{Label: "Lifetime Revenue", Value: formatUSD(salesSum), Description: "Across all accounts", Tone: "sky"},
			}, nil
		},
	}
}

func ActivityLogsResource() *asaka.Resource {
	deny := func(*web.Request) bool { return false }

	resourceOpts := []asaka.Option{
		{Value: "orders", Label: "Orders"},
		{Value: "customers", Label: "Customers"},
		{Value: "form-showcase", Label: "Form Fields (All 20)"},
	}

	actionOpts := []asaka.Option{
		{Value: "created", Label: "Created", Color: "emerald"},
		{Value: "updated", Label: "Updated", Color: "sky"},
		{Value: "inline_updated", Label: "Inline Updated", Color: "sky"},
		{Value: "deleted", Label: "Deleted", Color: "rose"},
		{Value: "bulk_deleted", Label: "Bulk Deleted", Color: "rose"},
		{Value: "import_csv", Label: "CSV Import", Color: "indigo"},
		{Value: "action:mark_shipped", Label: "Mark Shipped", Color: "sky"},
		{Value: "action:bulk_complete", Label: "Mark Completed", Color: "emerald"},
	}

	return &asaka.Resource{
		Slug:          "activity-logs",
		Table:         "activity_logs",
		Label:         "Activity Logs",
		SingularLabel: "Activity Log",
		Icon:          "activity",
		Group:         "System",
		DefaultSort:   "id",
		DefaultDir:    "desc",
		PerPage:       25,
		Policy: asaka.Policy{
			CanCreate: deny,
			CanUpdate: deny,
			CanDelete: deny,
		},
		Columns: []asaka.Column{
			asaka.TextColumn("resource_slug", "Resource").MakeSortable().MakeSearchable(),
			asaka.TextColumn("record_id", "Record ID").MakeSortable(),
			asaka.BadgeColumn("action", "Action", actionOpts).MakeSortable(),
			asaka.TextColumn("summary", "Summary").MakeSearchable(),
			asaka.DateColumn("created_at", "Timestamp").MakeSortable(),
		},
		Filters: []asaka.Filter{
			asaka.SelectFilter("resource_slug", "Resource", resourceOpts),
			asaka.SelectFilter("action", "Action", actionOpts),
		},
	}
}

func FormShowcaseResource() *asaka.Resource {
	categories := []asaka.Option{
		{Value: "product", Label: "Product Launch", Color: "sky"},
		{Value: "finance", Label: "Finance & Pricing", Color: "emerald"},
		{Value: "operations", Label: "Operations", Color: "indigo"},
		{Value: "support", Label: "Customer Success", Color: "amber"},
		{Value: "compliance", Label: "Security & Audit", Color: "rose"},
	}

	regions := []asaka.Option{
		{Value: "jp", Label: "Japan"},
		{Value: "us", Label: "United States"},
		{Value: "eu", Label: "Europe"},
		{Value: "apac", Label: "Asia-Pacific"},
	}

	channels := []asaka.Option{
		{Value: "web", Label: "Web Portal"},
		{Value: "email", Label: "Email Digest"},
		{Value: "slack", Label: "Slack Alerts"},
		{Value: "webhook", Label: "Webhook API"},
	}

	billingCycles := []asaka.Option{
		{Value: "monthly", Label: "Monthly"},
		{Value: "quarterly", Label: "Quarterly"},
		{Value: "annual", Label: "Annual"},
	}

	statusModes := []asaka.Option{
		{Value: "draft", Label: "Draft", Color: "amber"},
		{Value: "active", Label: "Active", Color: "emerald"},
		{Value: "archived", Label: "Archived", Color: "default"},
	}

	calloutTones := []asaka.Option{
		{Value: "emerald", Label: "Success (Emerald)"},
		{Value: "sky", Label: "Info (Sky)"},
		{Value: "amber", Label: "Warning (Amber)"},
		{Value: "rose", Label: "Alert (Rose)"},
	}

	return &asaka.Resource{
		Slug:          "form-showcase",
		Table:         "form_demos",
		Label:         "Form Fields (All 20)",
		SingularLabel: "Form Demo",
		Icon:          "sliders",
		Group:         "Showcase",
		DefaultSort:   "id",
		DefaultDir:    "desc",
		PerPage:       25,
		Columns: []asaka.Column{
			asaka.TextColumn("title", "Title").MakeSortable().MakeSearchable(),
			asaka.BadgeColumn("category", "Category", categories).MakeSortable(),
			asaka.BadgeColumn("status_mode", "Mode", statusModes).MakeSortable(),
			asaka.TextColumn("priority_score", "Priority").MakeSortable(),
			asaka.DateColumn("launch_date", "Launch Date").MakeSortable(),
		},
		Filters: []asaka.Filter{
			asaka.SelectFilter("category", "Category", categories),
			asaka.SelectFilter("status_mode", "Mode", statusModes),
		},
		FormSchema: asaka.Schema(
			asaka.Tabs(
				asaka.Tab("Inputs & Choices",
					asaka.Section("Basic Inputs",
						asaka.TextInput("title", "Title").MakeRequired().WithPlaceholder("Q4 Enterprise Portal Launch").Node(),
						asaka.EmailInput("contact_email", "Contact Email").WithPlaceholder("ops@asaka.dev").Node(),
						asaka.PasswordInput("secret_pin", "Access Passcode").WithPlaceholder("••••••••").Node(),
						asaka.NumberInput("priority_score", "Priority Score").WithMin(0).WithMax(100).WithDefault(50).Node(),
						asaka.SelectInput("category", "Category", categories).MakeRequired().MakeSearchable().Node(),
						asaka.SelectInput("target_regions", "Target Regions (Multi-Select)", regions).MakeSearchable().MakeMultiple().Node(),
						asaka.TextareaInput("summary", "Executive Summary").WithPlaceholder("Short overview...").Node(),
					).WithColumns(2),
					asaka.Section("Booleans, Choices & Range",
						asaka.CheckboxInput("is_featured", "Feature on Dashboard").Node(),
						asaka.ToggleInput("is_published", "Published Live").WithDefault(true).Node(),
						asaka.RadioInput("billing_cycle", "Billing Cycle", billingCycles).MakeInline().Node(),
						asaka.ToggleButtonsInput("status_mode", "Status Mode", statusModes).Node(),
						asaka.SliderInput("confidence_pct", "Launch Confidence (%)").WithMin(0).WithMax(100).WithStep(5).WithDefault(80).MakeSpanFull().Node(),
						asaka.CheckboxListInput("enabled_channels", "Notification Channels", channels).WithColumns(2).Node(),
					).WithColumns(2),
				),
				asaka.Tab("Dates & Media",
					asaka.Section("Schedule & Branding",
						asaka.DateInput("launch_date", "Launch Date").WithDefault("2026-12-20").Node(),
						asaka.DateTimeInput("scheduled_at", "Scheduled Publish At").Node(),
						asaka.TimeInput("daily_cutoff", "Daily Cutoff Time").WithDefault("17:00").Node(),
						asaka.ColorPickerInput("brand_color", "Brand Accent Color").WithDefault("#06b6d4").Node(),
					).WithColumns(2),
					asaka.Section("File Uploads",
						asaka.FileUploadInput("cover_image", "Cover Image (Single)").WithAccept("image/*").WithMaxSizeKB(5120).Node(),
						asaka.FileUploadInput("attachments", "Supporting Files (Multiple)").WithAccept("image/*,.pdf,.csv,.txt,.json").MakeMultiple().WithMaxSizeKB(5120).Node(),
					),
				),
				asaka.Tab("Editors & Code",
					asaka.RichEditorInput("rich_content", "Rich Text Content (WYSIWYG)").Node(),
					asaka.MarkdownEditorInput("markdown_notes", "Markdown Specification").WithPlaceholder("# Heading\nWrite **markdown** here...").Node(),
					asaka.CodeEditorInput("webhook_json", "Webhook Payload").WithLanguage("json").Node(),
				),
				asaka.Tab("Repeater & Builder",
					asaka.Repeater("checklist_items", "Launch Checklist (Repeater)",
						asaka.TextInput("task", "Task").MakeRequired().WithPlaceholder("Run smoke tests"),
						asaka.TextInput("owner", "Owner").WithPlaceholder("Platform"),
						asaka.CheckboxInput("done", "Done"),
					).WithAddLabel("Add Checklist Item").Node(),
					asaka.BuilderInput("page_blocks", "Page Content Blocks (Builder)",
						asaka.Block("hero", "Hero Banner",
							asaka.TextInput("heading", "Heading").MakeRequired().WithPlaceholder("Ship faster with Go"),
							asaka.TextInput("subheading", "Subheading").WithPlaceholder("Single-binary admin panel"),
							asaka.TextInput("cta_label", "CTA Button Label").WithPlaceholder("Get Started"),
						),
						asaka.Block("callout", "Callout Notice",
							asaka.SelectInput("tone", "Tone", calloutTones),
							asaka.TextareaInput("body", "Message").MakeRequired().WithPlaceholder("Important announcement..."),
						),
						asaka.Block("quote", "Customer Quote",
							asaka.TextareaInput("quote", "Quote").MakeRequired().WithPlaceholder("Best admin experience in Go."),
							asaka.TextInput("author", "Author").WithPlaceholder("Jane Doe"),
						),
					).WithAddLabel("Add Block").Node(),
				),
				asaka.Tab("Custom & Meta",
					asaka.Section("Tags, Key-Value & Custom Field",
						asaka.TagsInput("tags", "Topic Tags").WithSuggestions("go", "react", "filament", "postgresql", "mit", "inertia").Node(),
						asaka.KeyValueInput("metadata", "Custom Metadata").WithKeyLabel("Attribute").WithValueLabel("Value").Node(),
						asaka.CustomField("rating", "Overall Rating (Custom Field: star_rating)", "star_rating").WithDefault(4).Node(),
						asaka.HiddenInput("internal_ref").WithDefault("FORM-DEMO").Node(),
					),
				),
			),
		),
		Stats: func(ctx context.Context) ([]asaka.StatCard, error) {
			conn := db.From(ctx)
			var totalCount, publishedCount, featuredCount int64
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "form_demos"`).Scan(&totalCount)
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "form_demos" WHERE "is_published" = true`).Scan(&publishedCount)
			_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "form_demos" WHERE "is_featured" = true`).Scan(&featuredCount)
			return []asaka.StatCard{
				{Label: "Showcase Records", Value: formatCount(totalCount), Description: "All 20 Filament 5.x fields", Tone: "default"},
				{Label: "Published", Value: formatCount(publishedCount), Description: "Toggle = true in PostgreSQL", Tone: "emerald"},
				{Label: "Featured", Value: formatCount(featuredCount), Description: "Checkbox = true in PostgreSQL", Tone: "sky"},
			}, nil
		},
	}
}

func updateOrdersStatus(ctx context.Context, ids []int64, status string) error {
	if len(ids) == 0 {
		return nil
	}
	ph := make([]string, len(ids))
	args := make([]any, 0, len(ids)+2)
	args = append(args, status, time.Now())
	for i, id := range ids {
		ph[i] = fmt.Sprintf("$%d", i+3)
		args = append(args, id)
	}
	sqlStr := fmt.Sprintf(`UPDATE "orders" SET "status" = $1, "updated_at" = $2 WHERE "id" IN (%s)`, strings.Join(ph, ", "))
	_, err := db.From(ctx).ExecContext(ctx, sqlStr, args...)
	return err
}

func formatCount(n int64) string {
	return formatWithCommas(n)
}

func formatUSD(n int64) string {
	return "$" + formatWithCommas(n)
}

func formatWithCommas(n int64) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	return string(out)
}
