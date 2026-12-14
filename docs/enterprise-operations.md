# Enterprise Operations: Approvals, Dry-run, Safe AI Views, Channel Audit & Business Doctor (v0.55.0+)

This guide covers Asaka's built-in operational governance features designed for real-world business admin panels—working identically across the bundled UI, JSON API, and MCP tools while preserving every policy and tenant boundary.

---

## 1. Multi-Stage Approval Flow (`ApprovalFlow`)

Attach a declarative approval workflow directly to any `*asaka.Resource`. Steps can branch dynamically on record values (such as amount thresholds), require rejection reasons, and support delegated approvals with full audit provenance.

### Defining an Approval Flow

```go
&asaka.Resource{
    Slug:          "expenses",
    Table:         "expenses",
    Label:         "Expenses",
    SingularLabel: "Expense",
    HasViewPage:   true,
    Approval: &asaka.ApprovalFlow{
        RequireReasonOnReject: true,
        AllowSendBack:         true,
        Steps: []asaka.ApprovalStep{
            {
                Key:   "manager",
                Label: "Manager",
                // Applies only when amount < 100,000
                When: asaka.ExprLt(asaka.ExprState("amount"), asaka.ExprValue(100000)),
                Approvers: func(ctx context.Context, rec map[string]any) []string {
                    return []string{"mgr_1"}
                },
            },
            {
                Key:   "director",
                Label: "Director",
                // Applies when amount >= 100,000
                When: asaka.ExprNot(asaka.ExprLt(asaka.ExprState("amount"), asaka.ExprValue(100000))),
                Approvers: func(ctx context.Context, rec map[string]any) []string {
                    return []string{"dir_alice"}
                },
                // Delegate when dir_alice is out of office
                Delegates: func(ctx context.Context, approverID string, rec map[string]any) []string {
                    if approverID == "dir_alice" {
                        return []string{"delegate_bob"}
                    }
                    return nil
                },
            },
            {
                Key:   "ceo",
                Label: "CEO",
                When:  asaka.ExprNot(asaka.ExprLt(asaka.ExprState("amount"), asaka.ExprValue(100000))),
                Approvers: func(ctx context.Context, rec map[string]any) []string {
                    return []string{"ceo_carol"}
                },
            },
        },
        OnApproved: func(ctx context.Context, key any, rec map[string]any) error {
            return markExpenseApproved(ctx, key)
        },
    },
}
```

### Operations & State Transitions

| Operation | Endpoint / MCP `op` | Who can run it | Result |
| --- | --- | --- | --- |
| Submit | `POST {prefix}/{slug}/{id}/approval/submit` | Users allowed by `AllowsUpdateRecord` | Evaluates conditional steps and moves to `pending` at step 0. |
| Approve | `POST {prefix}/{slug}/{id}/approval/approve` | Step's `Approvers` or authorized `Delegates` | Advances to next step, or transitions to `approved` and runs `OnApproved`. |
| Reject | `POST {prefix}/{slug}/{id}/approval/reject` | Step's `Approvers` or `Delegates` | Moves to `rejected` (requires `reason` when `RequireReasonOnReject` is true) and runs `OnRejected`. |
| Send back | `POST {prefix}/{slug}/{id}/approval/send_back` | Step's `Approvers` or `Delegates` | Moves to `sent_back` and resets to step 0 (when `AllowSendBack: true`). |
| Cancel | `POST {prefix}/{slug}/{id}/approval/cancel` | Requester or record updater | Moves from `pending` to `cancelled` and runs `OnCancelled`. |

- **Delegated approval auditing**: When a delegate approves, both `asaka_approval_events` and `activity_logs` record the executing user (`actor_id` / `actor_name`), `delegated: true`, and `on_behalf_of` (the original approver).
- **Unified interfaces**:
  - **UI**: `ApprovalPanel.tsx` renders automatically on the record View page whenever `Resource.Approval != nil`.
  - **HTTP API**: `GET {prefix}/{slug}/{id}/approval` and `POST {prefix}/{slug}/{id}/approval/{op}`.
  - **MCP**: Automatically registers `{slug}_approval_status` and `{slug}_approval_action` using the exact same authorization and transition engine.

---

## 2. Transactional Dry-run (`dry_run=true`)

Every Action, Bulk Action, CSV Import, and MCP write tool supports `dry_run=true` (via query string `?dry_run=true`, JSON body `"dry_run": true`, or MCP argument `"dry_run": true`).

### How It Works

1. Asaka opens a real database transaction (`db.Transaction`).
2. Inside the transaction, it runs full validation, policy/RBAC checks, `BeforeCreate`/action callbacks, unique/foreign-key constraints, and SQL writes (using nested savepoints for per-row CSV import).
3. At the end of the transaction, Asaka **always rolls back**, guaranteeing zero database side effects.
4. It returns HTTP `200` with a structured `DryRunReport`:

```json
{
  "dry_run": true,
  "operation": "bulk_action",
  "resource": "orders",
  "action": "mark_shipped",
  "target_count": 2,
  "will_create": 0,
  "will_update": 1,
  "will_delete": 0,
  "refused_count": 1,
  "error_count": 0,
  "diffs": [
    { "id": "1", "op": "update", "values": {} }
  ],
  "errors": [
    { "id": "2", "status": "refused", "message": "Locked order cannot be shipped." }
  ]
}
```

- **UI integration**: `ActionModal.tsx` includes a **Preview (Dry-run)** button so operators can inspect affected counts, refusals, and errors before clicking Submit.
- **MCP integration**: Passing `"dry_run": true` to an MCP action tool previews the outcome immediately without consuming a confirmation token.

---

## 3. Natural Language -> Safe Saved View / Filter JSON

Instead of letting an LLM generate raw SQL, Asaka converts natural language requests into a strictly typed, allowlist-validated `StructuredViewQuery`:

```http
POST /admin/deals/views/ai
Content-Type: application/json

{ "prompt": "先月の東京エリアの未入金案件を金額順で出して" }
```

Response:

```json
{
  "filters": {
    "filter_area": "tokyo",
    "filter_payment_status": "unpaid",
    "filter_created_at_from": "2026-11-01",
    "filter_created_at_to": "2026-11-30"
  },
  "sort": "amount",
  "dir": "desc",
  "query_params": {
    "dir": "desc",
    "filter_area": "tokyo",
    "filter_created_at_from": "2026-11-01",
    "filter_created_at_to": "2026-11-30",
    "filter_payment_status": "unpaid",
    "sort": "amount"
  },
  "url": "/admin/deals?dir=desc&filter_area=tokyo&...",
  "suggested_name": "先月の東京エリアの未入金案件を金額順で出して"
}
```

### Security Guarantees

- **Zero raw SQL**: Output is exclusively typed query parameters (`search`, `filter_*`, `sort`, `dir`, `group`, `tab`, `summary`).
- **Allowlist sanitization**: `SanitizeStructuredViewQuery` validates every filter name, select option value, sortable column, group, and tab against the current user's `requestResource` (so `VisibleFor`-hidden columns are never exposed or usable). Invalid or unauthorized keys are stripped and listed in `rejected`.
- **Works with or without an LLM**: Uses `Panel.WithAssistant(...)` when configured, and falls back to a built-in multilingual (EN/JA) parser otherwise.
- **UI**: Built into `SavedViewsMenu.tsx` — type a prompt, apply the filter view immediately, and save it as a reusable Saved View in one click.

---

## 4. Channel-Aware Audit Trace

Asaka automatically captures **how** and **by whom** every record change entered the system:

- **Channels**: `ui`, `api`, `mcp`, `csv_import`, `job`, `approval`
- **Captured metadata**: `channel`, `source_detail` (MCP tool name, job name, CSV filename, delegation details), `request_id`, `actor_id`, `actor_name`
- **Custom code**: Attach metadata in background jobs or custom handlers with `asaka.WithAuditMeta(ctx, asaka.AuditMeta{Channel: asaka.AuditChannelJob, SourceDetail: "nightly_sync"})`.
- **Filtering & UI**:
  - `GET {prefix}/{slug}/{id}/history?channel=mcp` filters a record's history by ingress channel.
  - `RecordHistory.tsx` displays channel filter pills (`All`, `UI`, `API`, `MCP`, `CSV`, `Job`, `Approval`), actor name, channel badge, and source detail on each entry.

---

## 5. Declarative Business Doctor

Define business-domain anomaly checks alongside your Resources or Panel:

```go
&asaka.Resource{
    Slug:  "inventory",
    Table: "inventory",
    BusinessRules: []asaka.BusinessRule{
        {
            Key:         "negative_stock",
            Label:       "Negative Inventory",
            Description: "SKUs whose stock count dropped below zero.",
            Severity:    "error",
            WhereSQL:    `"stock" < 0`,
            Notify:      true, // pushes a notification when count > 0
        },
    },
}
```

For cross-table or workflow checks (such as approvals pending for more than 7 days), supply a custom `Evaluate func(ctx context.Context, p *asaka.Panel) ([]asaka.BusinessAnomalyRecord, error)` on `BusinessRule` or register panel-wide rules with `panel.WithBusinessRules(...)`.

- **Automatic tenant & soft-delete scoping**: SQL rules automatically apply `appendTenantWhere` and `deleted_at IS NULL` (when `SoftDeletes: true`).
- **Execution channels**:
  - **Manual / HTTP**: `GET {prefix}/business-doctor` and `POST {prefix}/business-doctor/run` return `total_anomalies` and per-rule counts with direct admin links (`/admin/{slug}/{id}`).
  - **Scheduled task**: Call `panel.RunBusinessDoctor(ctx)` from a Laravel for Go scheduled job (with `Notify: true` to push SSE/database alerts).
  - **CLI**: `go run . asaka:doctor` (and `asaka:doctor --json`) includes Business Doctor findings alongside live schema validation.
