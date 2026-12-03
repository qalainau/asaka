import { useState } from 'react';

export type SchemaOption = {
    value: string;
    label: string;
    color?: string;
};

export type SchemaCondition = {
    field: string;
    op: '==' | '!=' | string;
    value: string;
};

export type SchemaField = {
    name: string;
    label: string;
    type: 'text' | 'email' | 'number' | 'select' | 'date' | 'textarea' | 'belongs_to';
    required: boolean;
    placeholder?: string;
    default?: string | number;
    options?: SchemaOption[];
    span_full?: boolean;
    section?: string;
    relation_table?: string;
    relation_label_col?: string;
};

export type SchemaNode = {
    kind: 'section' | 'tabs' | 'tab' | 'grid' | 'field';
    label?: string;
    description?: string;
    columns?: number;
    field?: SchemaField;
    children?: SchemaNode[];
    visible_when?: SchemaCondition;
};

export function evaluateCondition(
    cond: SchemaCondition | undefined,
    values: Record<string, string | number>,
): boolean {
    if (!cond) return true;
    const actual = String(values[cond.field] ?? '');
    if (cond.op === '==') return actual === cond.value;
    if (cond.op === '!=') return actual !== cond.value;
    return true;
}

export function collectFieldsFromSchema(nodes: SchemaNode[] | undefined): SchemaField[] {
    if (!nodes || nodes.length === 0) return [];
    const out: SchemaField[] = [];
    const walk = (list: SchemaNode[]) => {
        for (const node of list) {
            if (node.kind === 'field' && node.field) {
                out.push(node.field);
            }
            if (node.children && node.children.length > 0) {
                walk(node.children);
            }
        }
    };
    walk(nodes);
    return out;
}

function nodeHasError(node: SchemaNode, errors: Record<string, string>): boolean {
    if (node.kind === 'field' && node.field && errors[node.field.name]) {
        return true;
    }
    if (node.children) {
        return node.children.some((child) => nodeHasError(child, errors));
    }
    return false;
}

function gridColsClass(columns?: number): string {
    if (columns === 3) return 'grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3';
    if (columns === 2) return 'grid grid-cols-1 gap-4 sm:grid-cols-2';
    return 'grid grid-cols-1 gap-4';
}

type RendererProps = {
    nodes: SchemaNode[];
    formValues: Record<string, string | number>;
    formErrors: Record<string, string>;
    relationOptions: Record<string, SchemaOption[]>;
    onChange: (name: string, value: string) => void;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
};

function TabsNodeView({
    node,
    formValues,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
}: Omit<RendererProps, 'nodes'> & { node: SchemaNode }) {
    const visibleTabs = (node.children ?? []).filter(
        (child) => child.kind === 'tab' && evaluateCondition(child.visible_when, formValues),
    );
    const [activeIdx, setActiveIdx] = useState(0);

    if (visibleTabs.length === 0) return null;
    const safeIdx = activeIdx < visibleTabs.length ? activeIdx : 0;
    const activeTab = visibleTabs[safeIdx];

    return (
        <div className="space-y-4">
            <div className="flex items-center gap-1 border-b border-slate-200 dark:border-slate-800">
                {visibleTabs.map((tab, idx) => {
                    const isActive = idx === safeIdx;
                    const hasErr = nodeHasError(tab, formErrors);
                    return (
                        <button
                            key={tab.label || `tab-${idx}`}
                            type="button"
                            onClick={() => setActiveIdx(idx)}
                            className={`inline-flex items-center gap-1.5 border-b-2 px-3.5 py-2 text-xs font-semibold transition ${
                                isActive
                                    ? 'border-cyan-600 text-cyan-700 dark:text-cyan-300'
                                    : 'border-transparent text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'
                            }`}
                        >
                            <span>{tLabel(tab.label || `Tab ${idx + 1}`)}</span>
                            {hasErr && (
                                <span
                                    className="h-1.5 w-1.5 rounded-full bg-rose-500"
                                    aria-label="Validation error"
                                />
                            )}
                        </button>
                    );
                })}
            </div>
            <div className="space-y-4">
                {(activeTab.children ?? []).map((child, idx) => (
                    <SchemaNodeView
                        key={child.field?.name || child.label || `tab-child-${idx}`}
                        node={child}
                        formValues={formValues}
                        formErrors={formErrors}
                        relationOptions={relationOptions}
                        onChange={onChange}
                        t={t}
                        tLabel={tLabel}
                    />
                ))}
            </div>
        </div>
    );
}

function FieldNodeView({
    field,
    formValues,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
}: Omit<RendererProps, 'nodes'> & { field: SchemaField }) {
    const selectOptions =
        field.type === 'belongs_to' ? (relationOptions[field.name] ?? []) : (field.options ?? []);

    return (
        <div className={field.span_full ? 'col-span-full' : ''}>
            <label className="mb-1.5 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                {tLabel(field.label)}
                {field.required && <span className="ml-1 text-rose-500">*</span>}
            </label>
            {field.type === 'select' || field.type === 'belongs_to' ? (
                <select
                    required={field.required}
                    value={String(formValues[field.name] ?? '')}
                    onChange={(e) => onChange(field.name, e.target.value)}
                    className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-cyan-500 focus:outline-none dark:border-slate-700 dark:bg-slate-800"
                >
                    {field.type === 'belongs_to' && (
                        <option value="">
                            {t('selectPlaceholder', { label: tLabel(field.label) })}
                        </option>
                    )}
                    {selectOptions.map((opt) => (
                        <option key={opt.value} value={opt.value}>
                            {field.type === 'select' ? tLabel(opt.label) : opt.label}
                        </option>
                    ))}
                </select>
            ) : field.type === 'textarea' ? (
                <textarea
                    rows={3}
                    required={field.required}
                    value={String(formValues[field.name] ?? '')}
                    placeholder={field.placeholder}
                    onChange={(e) => onChange(field.name, e.target.value)}
                    className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-cyan-500 focus:outline-none dark:border-slate-700 dark:bg-slate-800"
                />
            ) : (
                <input
                    type={field.type}
                    required={field.required}
                    placeholder={field.placeholder}
                    value={String(formValues[field.name] ?? '')}
                    onChange={(e) => onChange(field.name, e.target.value)}
                    className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-cyan-500 focus:outline-none dark:border-slate-700 dark:bg-slate-800"
                />
            )}
            {formErrors[field.name] && (
                <p className="mt-1 text-xs text-rose-600">{formErrors[field.name]}</p>
            )}
        </div>
    );
}

function SchemaNodeView({
    node,
    formValues,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
}: Omit<RendererProps, 'nodes'> & { node: SchemaNode }) {
    if (!evaluateCondition(node.visible_when, formValues)) {
        return null;
    }

    switch (node.kind) {
        case 'tabs':
            return (
                <TabsNodeView
                    node={node}
                    formValues={formValues}
                    formErrors={formErrors}
                    relationOptions={relationOptions}
                    onChange={onChange}
                    t={t}
                    tLabel={tLabel}
                />
            );

        case 'tab':
            return (
                <div className="space-y-4">
                    {(node.children ?? []).map((child, idx) => (
                        <SchemaNodeView
                            key={child.field?.name || child.label || `tab-item-${idx}`}
                            node={child}
                            formValues={formValues}
                            formErrors={formErrors}
                            relationOptions={relationOptions}
                            onChange={onChange}
                            t={t}
                            tLabel={tLabel}
                        />
                    ))}
                </div>
            );

        case 'section':
            return (
                <div className="rounded-xl border border-slate-200 bg-slate-50/50 p-4 dark:border-slate-800 dark:bg-slate-900/40">
                    {(node.label || node.description) && (
                        <div className="mb-3.5 border-b border-slate-200 pb-2 dark:border-slate-800">
                            {node.label && (
                                <h3 className="text-xs font-semibold tracking-wider text-slate-600 uppercase dark:text-slate-300">
                                    {tLabel(node.label)}
                                </h3>
                            )}
                            {node.description && (
                                <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                                    {tLabel(node.description)}
                                </p>
                            )}
                        </div>
                    )}
                    <div className={gridColsClass(node.columns)}>
                        {(node.children ?? []).map((child, idx) => (
                            <SchemaNodeView
                                key={child.field?.name || child.label || `sec-child-${idx}`}
                                node={child}
                                formValues={formValues}
                                formErrors={formErrors}
                                relationOptions={relationOptions}
                                onChange={onChange}
                                t={t}
                                tLabel={tLabel}
                            />
                        ))}
                    </div>
                </div>
            );

        case 'grid':
            return (
                <div className={gridColsClass(node.columns ?? 2)}>
                    {(node.children ?? []).map((child, idx) => (
                        <SchemaNodeView
                            key={child.field?.name || child.label || `grid-child-${idx}`}
                            node={child}
                            formValues={formValues}
                            formErrors={formErrors}
                            relationOptions={relationOptions}
                            onChange={onChange}
                            t={t}
                            tLabel={tLabel}
                        />
                    ))}
                </div>
            );

        case 'field':
            if (!node.field) return null;
            return (
                <FieldNodeView
                    field={node.field}
                    formValues={formValues}
                    formErrors={formErrors}
                    relationOptions={relationOptions}
                    onChange={onChange}
                    t={t}
                    tLabel={tLabel}
                />
            );

        default:
            return null;
    }
}

export function SchemaRenderer({
    nodes,
    formValues,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
}: RendererProps) {
    return (
        <div className="space-y-5">
            {nodes.map((node, idx) => (
                <SchemaNodeView
                    key={node.field?.name || node.label || `root-${idx}`}
                    node={node}
                    formValues={formValues}
                    formErrors={formErrors}
                    relationOptions={relationOptions}
                    onChange={onChange}
                    t={t}
                    tLabel={tLabel}
                />
            ))}
        </div>
    );
}

export default SchemaRenderer;
