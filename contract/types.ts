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
    unique?: boolean;
    searchable?: boolean;
    multiple?: boolean;
    inline?: boolean;
    columns?: number;
    min?: number;
    max?: number;
    step?: number;
    placeholder?: string;
    helper_text?: string;
    hint?: string;
    prefix?: string;
    suffix?: string;
    disabled?: boolean;
    read_only?: boolean;
    skip_save?: boolean;
    not_editable?: boolean;
    hidden_on?: string;
    live?: boolean;
    live_debounce_ms?: number;
    async_search?: boolean;
    default?: unknown;
    options?: SchemaOption[];
    suggestions?: string[];
    accept?: string;
    max_size_kb?: number;
    key_label?: string;
    value_label?: string;
    language?: string;
    custom_component?: string;
    span_full?: boolean;
    section?: string;
    relation_table?: string;
    relation_label_col?: string;
    sub_fields?: SchemaField[];
    add_label?: string;
    addable?: boolean;
    deletable?: boolean;
    duplicable?: boolean;
    reorderable?: boolean;
    min_items?: number;
    max_items?: number;
    compact?: boolean;
    column_width?: string;
    translatable?: boolean;
    shared_tags_pool?: string;
    media_collection?: string;
    media_image?: boolean;
    media_private?: boolean;
    media_max_files?: number;
    hidden_when?: Expression;
    required_expr?: Expression;
    disabled_expr?: Expression;
    label_expr?: Expression;
};

export type SchemaNode = {
    kind: string;
    label?: string;
    description?: string;
    icon?: string;
    tone?: string;
    content?: string;
    columns?: number;
    collapsible?: boolean;
    collapsed?: boolean;
    aside?: boolean;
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

export type RepeaterOperationOp = 'add' | 'delete' | 'duplicate' | 'reorder';

export type RepeaterOperation = {
    field: string;
    op: RepeaterOperationOp;
    key?: string;
    after?: string;
    order?: string[];
    item?: Record<string, unknown>;
};

export type RepeaterState = {
    order: string[];
    items: Record<string, Record<string, unknown>>;
};

export type RepeaterOperationErrorCode = 'repeater_operation_denied' | 'invalid_repeater_operation';

export type RepeaterOperationErrorResponse = {
    code: RepeaterOperationErrorCode;
    field: string;
    op: string;
    errors: Record<string, string>;
};

export type HiddenSchemaComponent = {
    type: string;
    key: string;
    hidden: true;
    props: Record<string, unknown>;
};

export type LiveUpdateResponse = {
    updates: Record<string, unknown>;
    options: Record<string, SchemaOption[]>;
    nodes: Record<string, SchemaNode | HiddenSchemaComponent>;
    repeater_state?: RepeaterState;
    created_key?: string;
};

export type ContractRoot = {
    expression?: Expression;
    schema_node?: SchemaNode;
    hidden_schema_component?: HiddenSchemaComponent;
    validation_error_response?: ValidationErrorResponse;
    lock_resolution_error_response?: LockResolutionErrorResponse;
    saved_without_reload_response?: SavedWithoutReloadResponse;
    section_saved_response?: SectionSavedResponse;
    action_submit_request?: ActionSubmitRequest;
    repeater_operation?: RepeaterOperation;
    repeater_state?: RepeaterState;
    repeater_operation_error_response?: RepeaterOperationErrorResponse;
    live_update_response?: LiveUpdateResponse;
};
