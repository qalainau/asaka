import { ArrowDown, ArrowUp, Check, ChevronDown, Plus, Search, Trash2 } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';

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
    type: 'text' | 'email' | 'number' | 'select' | 'date' | 'textarea' | 'belongs_to' | 'repeater';
    required: boolean;
    searchable?: boolean;
    placeholder?: string;
    default?: string | number;
    options?: SchemaOption[];
    span_full?: boolean;
    section?: string;
    relation_table?: string;
    relation_label_col?: string;
    sub_fields?: SchemaField[];
    add_label?: string;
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
    values: Record<string, unknown>,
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

export function parseRepeaterItems(raw: unknown): Record<string, unknown>[] {
    if (Array.isArray(raw)) {
        return raw.filter((item): item is Record<string, unknown> => item !== null && typeof item === 'object');
    }
    if (typeof raw === 'string') {
        const trimmed = raw.trim();
        if (trimmed.startsWith('[')) {
            try {
                const parsed = JSON.parse(trimmed);
                if (Array.isArray(parsed)) {
                    return parsed.filter(
                        (item): item is Record<string, unknown> => item !== null && typeof item === 'object',
                    );
                }
            } catch {
                // ignore malformed json
            }
        }
    }
    return [];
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

function formatUSD(n: number): string {
    if (!Number.isFinite(n)) return '$0';
    return `$${Math.round(n).toLocaleString('en-US')}`;
}

type RendererProps = {
    nodes: SchemaNode[];
    formValues: Record<string, unknown>;
    formErrors: Record<string, string>;
    relationOptions: Record<string, SchemaOption[]>;
    onChange: (name: string, value: unknown) => void;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
};

function SearchableSelect({
    field,
    options,
    value,
    onChange,
    t,
    tLabel,
}: {
    field: SchemaField;
    options: SchemaOption[];
    value: string;
    onChange: (val: string) => void;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
}) {
    const [open, setOpen] = useState(false);
    const [query, setQuery] = useState('');
    const containerRef = useRef<HTMLDivElement | null>(null);
    const inputRef = useRef<HTMLInputElement | null>(null);
    const triggerRef = useRef<HTMLButtonElement | null>(null);

    const displayLabel = (opt: SchemaOption) => (field.type === 'select' ? tLabel(opt.label) : opt.label);

    const selectedOption = useMemo(() => options.find((opt) => opt.value === value), [options, value]);

    const filteredOptions = useMemo(() => {
        const q = query.trim().toLowerCase();
        if (!q) return options;
        return options.filter((opt) => {
            const label = displayLabel(opt).toLowerCase();
            return label.includes(q) || opt.label.toLowerCase().includes(q) || opt.value.toLowerCase().includes(q);
        });
    }, [options, query, field.type, tLabel]);

    useEffect(() => {
        if (!open) return;
        const timer = window.setTimeout(() => {
            inputRef.current?.focus();
        }, 0);

        const onMouseDown = (e: MouseEvent) => {
            if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
                setOpen(false);
                setQuery('');
            }
        };
        const onKeyDown = (e: KeyboardEvent) => {
            if (e.key === 'Escape') {
                e.preventDefault();
                setOpen(false);
                setQuery('');
                triggerRef.current?.focus();
            }
        };

        document.addEventListener('mousedown', onMouseDown);
        document.addEventListener('keydown', onKeyDown);
        return () => {
            window.clearTimeout(timer);
            document.removeEventListener('mousedown', onMouseDown);
            document.removeEventListener('keydown', onKeyDown);
        };
    }, [open]);

    const placeholderText = t('selectPlaceholder', { label: tLabel(field.label) });

    return (
        <div ref={containerRef} className="relative">
            {field.required && (
                <input
                    tabIndex={-1}
                    aria-hidden="true"
                    required
                    value={value}
                    onChange={() => {}}
                    className="pointer-events-none absolute inset-0 h-full w-full opacity-0"
                />
            )}
            <button
                ref={triggerRef}
                type="button"
                aria-haspopup="listbox"
                aria-expanded={open}
                onClick={() => {
                    setOpen((prev) => {
                        if (prev) setQuery('');
                        return !prev;
                    });
                }}
                className="flex w-full items-center justify-between gap-2 rounded-lg border border-slate-300 bg-white px-3 py-2 text-left text-sm transition hover:border-slate-400 focus:border-cyan-500 focus:outline-none dark:border-slate-700 dark:bg-slate-800 dark:hover:border-slate-600"
            >
                <span
                    className={
                        selectedOption
                            ? 'truncate text-slate-900 dark:text-slate-100'
                            : 'truncate text-slate-400 dark:text-slate-500'
                    }
                >
                    {selectedOption ? displayLabel(selectedOption) : placeholderText}
                </span>
                <ChevronDown
                    className={`h-4 w-4 shrink-0 text-slate-400 transition-transform ${open ? 'rotate-180' : ''}`}
                />
            </button>

            {open && (
                <div className="absolute left-0 z-50 mt-1.5 w-full overflow-hidden rounded-xl border border-slate-200 bg-white shadow-xl dark:border-slate-700 dark:bg-slate-900">
                    <div className="flex items-center gap-2 border-b border-slate-100 px-3 py-2 dark:border-slate-800">
                        <Search className="h-3.5 w-3.5 shrink-0 text-slate-400" />
                        <input
                            ref={inputRef}
                            type="text"
                            value={query}
                            onChange={(e) => setQuery(e.target.value)}
                            placeholder={t('searchOptionsPlaceholder')}
                            className="w-full bg-transparent text-xs text-slate-800 placeholder:text-slate-400 focus:outline-none dark:text-slate-100 dark:placeholder:text-slate-500"
                        />
                    </div>
                    <ul role="listbox" className="max-h-56 overflow-y-auto p-1">
                        {filteredOptions.length === 0 ? (
                            <li className="px-3 py-4 text-center text-xs text-slate-400 dark:text-slate-500">
                                {t('noMatches')}
                            </li>
                        ) : (
                            filteredOptions.map((opt) => {
                                const isSelected = opt.value === value;
                                return (
                                    <li key={opt.value}>
                                        <button
                                            type="button"
                                            role="option"
                                            aria-selected={isSelected}
                                            onClick={() => {
                                                onChange(opt.value);
                                                setOpen(false);
                                                setQuery('');
                                            }}
                                            className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition ${
                                                isSelected
                                                    ? 'bg-cyan-50 font-semibold text-cyan-800 dark:bg-cyan-950/60 dark:text-cyan-200'
                                                    : 'text-slate-700 hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800'
                                            }`}
                                        >
                                            <span className="truncate">{displayLabel(opt)}</span>
                                            {isSelected && (
                                                <Check className="h-3.5 w-3.5 shrink-0 text-cyan-600 dark:text-cyan-400" />
                                            )}
                                        </button>
                                    </li>
                                );
                            })
                        )}
                    </ul>
                </div>
            )}
        </div>
    );
}

function RepeaterField({
    field,
    value,
    onChange,
    t,
    tLabel,
}: {
    field: SchemaField;
    value: unknown;
    onChange: (items: Record<string, unknown>[]) => void;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
}) {
    const subFields = field.sub_fields ?? [];
    const items = useMemo(() => parseRepeaterItems(value), [value]);

    const hasPricingCalc = useMemo(() => {
        const names = new Set(subFields.map((sf) => sf.name));
        return names.has('qty') && names.has('unit_price');
    }, [subFields]);

    const totalAmount = useMemo(() => {
        if (!hasPricingCalc) return 0;
        return items.reduce((sum, row) => {
            const qty = Number(row.qty ?? 0);
            const price = Number(row.unit_price ?? 0);
            if (!Number.isFinite(qty) || !Number.isFinite(price)) return sum;
            return sum + qty * price;
        }, 0);
    }, [items, hasPricingCalc]);

    const subGridClass =
        subFields.length >= 4
            ? 'grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4'
            : subFields.length === 3
              ? 'grid grid-cols-1 gap-3 sm:grid-cols-3'
              : 'grid grid-cols-1 gap-3 sm:grid-cols-2';

    function addRow() {
        const newRow: Record<string, unknown> = {};
        for (const sf of subFields) {
            newRow[sf.name] = sf.default !== undefined ? sf.default : '';
        }
        onChange([...items, newRow]);
    }

    function updateRow(idx: number, subName: string, subVal: string) {
        const next = items.map((row, i) => (i === idx ? { ...row, [subName]: subVal } : row));
        onChange(next);
    }

    function moveRow(idx: number, dir: -1 | 1) {
        const target = idx + dir;
        if (target < 0 || target >= items.length) return;
        const next = [...items];
        const tmp = next[idx];
        next[idx] = next[target];
        next[target] = tmp;
        onChange(next);
    }

    function removeRow(idx: number) {
        onChange(items.filter((_, i) => i !== idx));
    }

    return (
        <div className="space-y-3">
            {items.length === 0 ? (
                <div className="rounded-xl border border-dashed border-slate-300 bg-slate-50/60 px-4 py-6 text-center text-xs text-slate-500 dark:border-slate-700 dark:bg-slate-900/40 dark:text-slate-400">
                    {t('repeaterEmpty')}
                </div>
            ) : (
                <div className="space-y-2.5">
                    {items.map((row, idx) => {
                        const rowSubtotal = hasPricingCalc
                            ? Number(row.qty ?? 0) * Number(row.unit_price ?? 0)
                            : 0;

                        return (
                            <div
                                key={idx}
                                className="rounded-xl border border-slate-200 bg-white p-3.5 shadow-xs dark:border-slate-800 dark:bg-slate-900/70"
                            >
                                <div className="mb-2.5 flex items-center justify-between gap-2 border-b border-slate-100 pb-2 dark:border-slate-800">
                                    <div className="flex items-center gap-2">
                                        <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-md bg-slate-100 px-1.5 text-[11px] font-semibold text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                                            #{idx + 1}
                                        </span>
                                        {hasPricingCalc && (
                                            <span className="text-[11px] font-medium text-slate-500 dark:text-slate-400">
                                                {t('repeaterSubtotal')}:{' '}
                                                <span className="font-semibold text-slate-700 tabular-nums dark:text-slate-200">
                                                    {formatUSD(rowSubtotal)}
                                                </span>
                                            </span>
                                        )}
                                    </div>
                                    <div className="flex items-center gap-1">
                                        <button
                                            type="button"
                                            title={t('moveUp')}
                                            disabled={idx === 0}
                                            onClick={() => moveRow(idx, -1)}
                                            className="rounded-md p-1 text-slate-400 transition hover:bg-slate-100 hover:text-slate-700 disabled:opacity-30 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                                        >
                                            <ArrowUp className="h-3.5 w-3.5" />
                                        </button>
                                        <button
                                            type="button"
                                            title={t('moveDown')}
                                            disabled={idx === items.length - 1}
                                            onClick={() => moveRow(idx, 1)}
                                            className="rounded-md p-1 text-slate-400 transition hover:bg-slate-100 hover:text-slate-700 disabled:opacity-30 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                                        >
                                            <ArrowDown className="h-3.5 w-3.5" />
                                        </button>
                                        <button
                                            type="button"
                                            title={t('removeItem')}
                                            onClick={() => removeRow(idx)}
                                            className="rounded-md p-1 text-slate-400 transition hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:hover:text-rose-400"
                                        >
                                            <Trash2 className="h-3.5 w-3.5" />
                                        </button>
                                    </div>
                                </div>

                                <div className={subGridClass}>
                                    {subFields.map((sf) => (
                                        <div key={sf.name}>
                                            <label className="mb-1 block text-[11px] font-semibold text-slate-600 dark:text-slate-400">
                                                {tLabel(sf.label)}
                                                {sf.required && <span className="ml-0.5 text-rose-500">*</span>}
                                            </label>
                                            {sf.type === 'select' ? (
                                                <select
                                                    required={sf.required}
                                                    value={String(row[sf.name] ?? '')}
                                                    onChange={(e) => updateRow(idx, sf.name, e.target.value)}
                                                    className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs focus:border-cyan-500 focus:outline-none dark:border-slate-700 dark:bg-slate-800"
                                                >
                                                    {(sf.options ?? []).map((opt) => (
                                                        <option key={opt.value} value={opt.value}>
                                                            {tLabel(opt.label)}
                                                        </option>
                                                    ))}
                                                </select>
                                            ) : (
                                                <input
                                                    type={sf.type === 'repeater' ? 'text' : sf.type}
                                                    required={sf.required}
                                                    placeholder={sf.placeholder}
                                                    value={String(row[sf.name] ?? '')}
                                                    onChange={(e) => updateRow(idx, sf.name, e.target.value)}
                                                    className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs focus:border-cyan-500 focus:outline-none dark:border-slate-700 dark:bg-slate-800"
                                                />
                                            )}
                                        </div>
                                    ))}
                                </div>
                            </div>
                        );
                    })}
                </div>
            )}

            <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
                <button
                    type="button"
                    onClick={addRow}
                    className="inline-flex items-center gap-1.5 rounded-lg border border-dashed border-cyan-400 bg-cyan-50/70 px-3 py-1.5 text-xs font-semibold text-cyan-700 transition hover:bg-cyan-100/80 dark:border-cyan-800 dark:bg-cyan-950/40 dark:text-cyan-300 dark:hover:bg-cyan-950/70"
                >
                    <Plus className="h-3.5 w-3.5" />
                    <span>{field.add_label ? tLabel(field.add_label) : t('addItem')}</span>
                </button>

                {hasPricingCalc && (
                    <div className="inline-flex items-center gap-2 rounded-lg border border-emerald-200 bg-emerald-50/80 px-3 py-1.5 text-xs dark:border-emerald-900/70 dark:bg-emerald-950/40">
                        <span className="font-medium text-emerald-700 dark:text-emerald-300">
                            {t('repeaterTotal')}
                        </span>
                        <span className="font-bold text-emerald-800 tabular-nums dark:text-emerald-200">
                            {formatUSD(totalAmount)}
                        </span>
                    </div>
                )}
            </div>
        </div>
    );
}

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
            {field.type === 'repeater' ? (
                <RepeaterField
                    field={field}
                    value={formValues[field.name]}
                    onChange={(items) => onChange(field.name, items)}
                    t={t}
                    tLabel={tLabel}
                />
            ) : (field.type === 'select' || field.type === 'belongs_to') && field.searchable ? (
                <SearchableSelect
                    field={field}
                    options={selectOptions}
                    value={String(formValues[field.name] ?? '')}
                    onChange={(val) => onChange(field.name, val)}
                    t={t}
                    tLabel={tLabel}
                />
            ) : field.type === 'select' || field.type === 'belongs_to' ? (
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
