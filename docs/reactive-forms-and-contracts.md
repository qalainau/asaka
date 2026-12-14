# Reactive Forms, Typed Binding, and JSON Schema Contracts (v0.53.0–v0.54.0)

This guide covers Asaka's reactive form engine, typed struct binding for custom pages and actions, protocol safety valves, stable-key repeaters, partial DOM patching, accessibility helpers, and the TypeScript-to-JSON-Schema conformance suite.

---

## 1. Shared Server / Browser `Expression` AST

Instead of writing separate visibility/validation logic in Go and React, Asaka lets you declare dynamic rules with a JSON AST (`*asaka.Expression`) that evaluates identically in the browser (zero network round-trips) and on the server (re-evaluated on every submit).

### Supported Operators (`snake_case`)

| Category | Operator | Go Constructor | Description |
| --- | --- | --- | --- |
| Reference | `state` | `asaka.ExprState("status")` | Reads a form value (supports dot paths like `"shipping.country"`). |
| Literal | `value` | `asaka.ExprValue("approved")` | Constant JSON value (`string`, `number`, `bool`, `null`, array, object). |
| Comparison | `eq` | `asaka.ExprEq(a, b)` | Value equality (coerces numeric strings such as `"5"` == `5`). |
| Comparison | `in` | `asaka.ExprIn(val, v1, v2)` | Membership check against literal values or an array. |
| Comparison | `gt`, `lt` | `asaka.ExprGt(a, b)`, `asaka.ExprLt(a, b)` | Numeric comparison (supports numeric strings like `"120.5"` > `100`). |
| Logic | `filled` | `asaka.ExprFilled(val)` | True when non-`nil`, non-blank string, non-empty slice/map (`0` and `false` are filled). |
| Logic | `not` | `asaka.ExprNot(val)` | Boolean negation. |
| Logic | `all`, `any` | `asaka.ExprAll(...)`, `asaka.ExprAny(...)` | Logical AND / OR across expressions. |
| Branching | `if` | `asaka.ExprIf(cond, then, otherwise)` | Conditional value expression. |
| Branching | `switch` | `asaka.ExprSwitch(val, cases, otherwise)` | Multi-branch match with `asaka.Case(match, then)` + `otherwise`. |

### Attaching Expressions to Fields and Containers

Attach expressions to any `SchemaNode` or `Field`:

```go
asaka.Schema(
    asaka.SelectInput("plan", "Plan", []asaka.Option{
        {Value: "free", Label: "Free"},
        {Value: "enterprise", Label: "Enterprise"},
    }).Node(),

    asaka.TextInput("po_number", "PO Number").
        HiddenWhen(asaka.ExprNot(asaka.ExprEq(asaka.ExprState("plan"), asaka.ExprValue("enterprise")))).
        RequiredWhenExpr(asaka.ExprEq(asaka.ExprState("plan"), asaka.ExprValue("enterprise"))).
        LabelWhenExpr(asaka.ExprIf(
            asaka.ExprEq(asaka.ExprState("plan"), asaka.ExprValue("enterprise")),
            asaka.ExprValue("Enterprise Purchase Order #"),
            asaka.ExprValue("PO Number"),
        )).
        Node(),

    asaka.NumberInput("discount", "Discount %").
        DisabledWhenExpr(asaka.ExprEq(asaka.ExprState("status"), asaka.ExprValue("locked"))).
        Node(),
)
```

- **Browser**: `SchemaRenderer` evaluates `hidden_when`, `disabled_expr`, `required_expr`, and `label_expr` on every keystroke with zero HTTP requests.
- **Server**: On create, update, section save, custom page submit, and action submit, Asaka re-evaluates the exact same expressions. Tampered values submitted for hidden or disabled fields are automatically stripped and never persisted.

---

## 2. Typed `FillUsing` / `SubmitUsing` and the `null` Convention

Custom pages (`*asaka.Page`) and action modals (`asaka.Action`) can bind directly to Go structs instead of `map[string]any`:

```go
type MailSettings struct {
    FromName     string  `json:"from_name"`
    ReplyToEmail *string `json:"reply_to_email"` // optional: "" -> nil
    DailyLimit   *int64  `json:"daily_limit"`    // optional: "" -> nil, "500" -> 500
    EnableTLS    bool    `json:"enable_tls"`
}

settingsPage := &asaka.Page{
    Slug:  "mail-settings",
    Title: "Mail Settings",
    FormSchema: asaka.Schema(
        asaka.TextInput("from_name", "From Name").MakeRequired().Node(),
        asaka.EmailInput("reply_to_email", "Reply-To Email").Node(),
        asaka.TextInput("daily_limit", "Daily Limit").Node(),
        asaka.ToggleInput("enable_tls", "Enable TLS").Node(),
    ),
    LoadState: asaka.FillUsing(func(ctx context.Context) (MailSettings, error) {
        return loadMailSettings(ctx)
    }),
    OnSubmit: asaka.SubmitUsing(func(ctx context.Context, input MailSettings) (string, error) {
        return "Settings saved.", saveMailSettings(ctx, input)
    }),
}
```

You can also use `asaka.PageFillUsing`, `asaka.PageSubmitUsing`, `asaka.ActionFillUsing`, and `asaka.ActionSubmitUsing` (for `Action.WithFillForm` and `Action.WithRunForm`).

### The `null` Convention

- **Outgoing (`FillUsing`)**: `nil` pointer fields are explicitly serialized as JSON `null`.
- **Incoming (`SubmitUsing`)**: Empty string inputs (`""`) are normalized to `null` before struct binding:
  - Optional pointer fields (`*string`, `*int64`, `*float64`, `*bool`) receive `nil`.
  - Non-pointer fields receive their Go zero value.
  - Invalid non-empty values (such as `"abc"` for `*int64`) return HTTP `422` with `{"errors": {"daily_limit": "must be an integer"}}`.

---

## 3. Protocol Safety Valves (`lock-resolution` & `saved_without_reload`)

### `lock-resolution`

Before accepting a form submission, `asaka.ResolveSchemaLocks` resolves field visibility and disabled rules in topological dependency order:

- **Circular dependencies** (e.g., field A disables field B and field B disables field A) are rejected with HTTP `422`:
  ```json
  {
    "code": "lock_resolution",
    "reason": "circular_dependency",
    "fields": ["a", "b"],
    "errors": { "_form": "Cannot resolve field protection rules: circular dependency involving a, b." }
  }
  ```
- **Hidden controlling fields** (a field's protection rule references a controller that is hidden by `hidden_when`, `visible_when`, `HiddenOn`, or `VisibleFor`) are rejected with HTTP `422` (`"reason": "hidden_controller"`).
- **Browser edit preservation**: When a user edits a field, changes a controlling field so the target becomes locked or hidden, and then changes the controller back to unlock it, the browser preserves the user's in-progress edit in React state.

### `saved_without_reload: true`

When a database write succeeds (in a Custom Page submit or Section Save), but reloading the updated state afterwards fails (for example, due to a transient read error), Asaka never returns a misleading `500` that could trick the user into double-submitting:

- Server responds with HTTP `200`:
  ```json
  {
    "saved": true,
    "saved_without_reload": true,
    "message": "Settings saved"
  }
  ```
- Frontend (`CustomPage.tsx`, `ResourceEdit.tsx`, `ActionModal.tsx`) disables the submit button to block duplicate submissions and displays a banner (`data-asaka-saved-without-reload="true"`) with a **Reload** button.

---

## 4. Repeater Stable Item Keys & Granular Operations (v0.54.0+)

Repeaters track each item by a stable key (`_key`, e.g. `k3f9`) rather than array index:

```go
asaka.Repeater("items", "Line Items",
    asaka.TextInput("name", "Item Name").MakeRequired(),
    asaka.NumberInput("qty", "Qty").MakeRequired(),
).
    MakeAddable(true).
    MakeDeletable(true).
    MakeDuplicable(true).
    MakeReorderable(true).
    WithMinItems(1).
    WithMaxItems(20).
    Node()
```

- **Keyed validation errors**: Subfield validation errors are emitted as `<field>.<item_key>.<subfield>` (e.g. `items.k3f9.name`). Inserting, deleting, or reordering rows never shifts error messages onto the wrong row.
- **Server-validated operations**: `POST {prefix}/{slug}/live` accepts `repeater_op`:
  - `{"field": "items", "op": "add"}` or `{"field": "items", "op": "add", "after": "k1"}`
  - `{"field": "items", "op": "delete", "key": "k1"}`
  - `{"field": "items", "op": "duplicate", "key": "k1"}`
  - `{"field": "items", "op": "reorder", "order": ["k2", "k1"]}`
  - Forbidden operations or min/max violations return HTTP `422` (`"code": "repeater_operation_denied"`).

---

## 5. `HiddenSchemaComponent` Placeholders & Partial `nodes` Re-render (v0.54.0+)

- Any component hidden by permissions or `hidden_when` is represented in partial updates as a zero-leakage placeholder:
  ```json
  { "type": "field", "key": "internal_notes", "hidden": true, "props": {} }
  ```
  No label, value, options, or child nodes are ever emitted for hidden components, while the tree slot remains stable if the component later becomes visible.
- `POST {prefix}/{slug}/live` returns a `nodes` map keyed by stable component key. The frontend applies `applyNodePatches` so only changed nodes re-render and untouched subtrees keep their exact React object references.

---

## 6. Accessibility & UX Refinements (v0.54.0+)

- **Auto-focus first error**: On HTTP `422` validation errors across Create, Edit, Custom Page, and Action Modal forms, Asaka automatically moves focus to the first invalid field (including keyed repeater subfields via `data-asaka-error-key`).
- **Search count live announcements & `:label` ARIA templates**: Searchable selects announce pluralized result counts (`zero` / `one` / `other`) via an `aria-live="polite"` status region and render `:label`-templated `aria-label` attributes on search inputs, clear buttons, and remove-option buttons.

---

## 7. TypeScript Contract -> JSON Schema Conformance Suite

Asaka's JSON wire contract is defined in a single TypeScript file ([contract/types.ts](../contract/types.ts)) and compiled into a Draft 2020-12 JSON Schema ([contract/contract.schema.json](../contract/contract.schema.json)):

```bash
npm run contract:schema
```

Language-agnostic conformance fixtures under `contract/conformance/` (`expressions.json`, `typed_forms.json`, `lock_resolution.json`, `saved_without_reload.json`, `repeater_operations.json`, `hidden_and_nodes.json`) are executed by both:
- **Go**: `go test ./asaka -run TestConformance` (validating HTTP responses against `contract.schema.json`)
- **Browser/TS**: `npm --prefix asaka/ui test` (verifying `expression.ts`, `schemaPatch.ts`, `a11y.ts`, and schema freshness)

This complements (and does not replace) the existing `/_contract/manifest.json` E2E route contract.
