/**
 * Asaka JSON Contract (Go / Rust / React shared source of truth).
 *
 * Run `npm run contract:schema` to regenerate `contract/contract.schema.json`
 * from these TypeScript definitions. All JSON keys use snake_case.
 */

export type ExprCase = {
    match: Expression;
    then: Expression;
};

export type Expression =
    | { op: 'state'; path: string }
    | { op: 'value'; value: unknown }
    | { op: 'eq'; left: Expression; right: Expression }
    | { op: 'in'; value: Expression; values: Expression[] }
    | { op: 'gt'; left: Expression; right: Expression }
    | { op: 'lt'; left: Expression; right: Expression }
    | { op: 'filled'; value: Expression }
    | { op: 'not'; value: Expression }
    | { op: 'all'; conditions: Expression[] }
    | { op: 'any'; conditions: Expression[] }
    | { op: 'if'; condition: Expression; then: Expression; otherwise?: Expression }
    | { op: 'switch'; value: Expression; cases: ExprCase[]; otherwise?: Expression };

export type SchemaOption = {
    value: string;
    label: string;
    color?: string;
};

export type SchemaCondition = {
    field: string;
    op: string;
    value?: string;
    values?: string[];
};

export type SchemaField = {
    name: string;
    label: string;
    type: string;
    required: boolean;
    disabled?: boolean;
    read_only?: boolean;
    not_editable?: boolean;
    hidden_on?: string;
    default?: unknown;
    options?: SchemaOption[];
    hidden_when?: Expression;
    required_expr?: Expression;
    disabled_expr?: Expression;
    label_expr?: Expression;
};

export type SchemaNode = {
    kind: string;
    label?: string;
    description?: string;
    key?: string;
    save_button?: boolean;
    field?: SchemaField;
    children?: SchemaNode[];
    visible_when?: SchemaCondition;
    required_when?: SchemaCondition;
    disabled_when?: SchemaCondition;
    hidden_when?: Expression;
    required_expr?: Expression;
    disabled_expr?: Expression;
    label_expr?: Expression;
};

export type ValidationErrorResponse = {
    errors: Record<string, string>;
};

export type LockResolutionReason = 'circular_dependency' | 'hidden_controller';

export type LockResolutionErrorResponse = {
    code: 'lock_resolution';
    reason: LockResolutionReason;
    fields: string[];
    errors: Record<string, string>;
};

export type SavedWithoutReloadResponse = {
    saved: true;
    saved_without_reload: true;
    message: string;
    version?: string;
    values?: Record<string, unknown>;
    record?: Record<string, unknown> | null;
};

export type SectionSavedResponse = {
    version: string;
    values: Record<string, unknown>;
    record: Record<string, unknown> | null;
    out_of_scope?: boolean;
    saved?: boolean;
    saved_without_reload?: boolean;
    message?: string;
};

export type ActionSubmitRequest = {
    ids?: (string | number)[];
    data: Record<string, unknown>;
};

export type ContractRoot = {
    expression?: Expression;
    schema_node?: SchemaNode;
    validation_error_response?: ValidationErrorResponse;
    lock_resolution_error_response?: LockResolutionErrorResponse;
    saved_without_reload_response?: SavedWithoutReloadResponse;
    section_saved_response?: SectionSavedResponse;
    action_submit_request?: ActionSubmitRequest;
};
