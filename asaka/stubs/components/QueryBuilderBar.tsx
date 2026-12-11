import { Check, ListFilter, Plus, RotateCcw, X } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';

import { useI18n } from '@/lib/i18n';

export type QueryConstraint = {
    name: string;
    label: string;
    type: 'text' | 'number' | 'date' | 'select' | 'boolean' | string;
    options?: { value: string; label: string; color?: string }[];
};

export type QueryRule = {
    field: string;
    op: string;
    value: string;
};

export type QueryBuilderValue = {
    combinator: 'and' | 'or';
    rules: QueryRule[];
};

// label is a message key; a symbol such as '≥' is its own text.
type OperatorOption = {
    value: string;
    label: string;
};

const OPERATORS_BY_TYPE: Record<string, OperatorOption[]> = {
    text: [
        { value: 'contains', label: 'qbContains' },
        { value: 'not_contains', label: 'qbNotContains' },
        { value: '=', label: 'qbEquals' },
        { value: '!=', label: 'qbNotEquals' },
        { value: 'starts_with', label: 'qbStartsWith' },
        { value: 'ends_with', label: 'qbEndsWith' },
        { value: 'is_blank', label: 'qbIsBlank' },
        { value: 'is_not_blank', label: 'qbIsNotBlank' },
    ],
    number: [
        { value: '=', label: '=' },
        { value: '!=', label: '≠' },
        { value: '>', label: '>' },
        { value: '>=', label: '≥' },
        { value: '<', label: '<' },
        { value: '<=', label: '≤' },
    ],
    date: [
        { value: '=', label: 'qbIsOn' },
        { value: '!=', label: 'qbIsNotOn' },
        { value: '>', label: 'qbIsAfter' },
        { value: '>=', label: 'qbIsOnOrAfter' },
        { value: '<', label: 'qbIsBefore' },
        { value: '<=', label: 'qbIsOnOrBefore' },
    ],
    select: [
        { value: '=', label: 'qbIs' },
        { value: '!=', label: 'qbIsNot' },
    ],
    boolean: [
        { value: 'is_true', label: 'qbIsTrue' },
        { value: 'is_false', label: 'qbIsFalse' },
    ],
};

const VALUELESS_OPS = new Set(['is_blank', 'is_not_blank', 'is_true', 'is_false']);

function operatorsForType(type: string): OperatorOption[] {
    return OPERATORS_BY_TYPE[type] ?? OPERATORS_BY_TYPE.text;
}

function defaultRuleForConstraint(constraint: QueryConstraint): QueryRule {
    const ops = operatorsForType(constraint.type);
    const defaultOp = ops[0]?.value ?? 'contains';
    const defaultValue =
        constraint.type === 'select' && constraint.options && constraint.options.length > 0
            ? constraint.options[0].value
            : '';
    return {
        field: constraint.name,
        op: defaultOp,
        value: VALUELESS_OPS.has(defaultOp) ? '' : defaultValue,
    };
}

export function parseQueryBuilderValue(raw?: string): QueryBuilderValue {
    if (!raw || !raw.trim()) {
        return { combinator: 'and', rules: [] };
    }
    try {
        const parsed = JSON.parse(raw) as Partial<QueryBuilderValue>;
        const combinator: 'and' | 'or' = parsed.combinator === 'or' ? 'or' : 'and';
        const rules: QueryRule[] = Array.isArray(parsed.rules)
            ? parsed.rules
                  .filter(
                      (r): r is QueryRule =>
                          Boolean(r) && typeof r.field === 'string' && typeof r.op === 'string',
                  )
                  .map((r) => ({
                      field: r.field,
                      op: r.op,
                      value: typeof r.value === 'string' ? r.value : String(r.value ?? ''),
                  }))
            : [];
        return { combinator, rules };
    } catch {
        return { combinator: 'and', rules: [] };
    }
}

export type QueryBuilderTriggerProps = {
    label?: string;
    value?: string;
    open: boolean;
    onToggle: () => void;
};

export function QueryBuilderTrigger({ label, value, open, onToggle }: QueryBuilderTriggerProps) {
    const { t, tLabel } = useI18n();
    const activeCount = useMemo(() => parseQueryBuilderValue(value).rules.length, [value]);
    const isHighlighted = open || activeCount > 0;

    return (
        <button
            type="button"
            onClick={onToggle}
            aria-expanded={open}
            className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-semibold transition ${
                isHighlighted
                    ? 'border-cyan-500/50 bg-cyan-50 text-cyan-700 hover:bg-cyan-100/70 dark:border-cyan-500/40 dark:bg-cyan-950/40 dark:text-cyan-300 dark:hover:bg-cyan-950/70'
                    : 'border-slate-300 bg-white text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700'
            }`}
        >
            <ListFilter className="h-3.5 w-3.5" />
            <span>{label ? tLabel(label) : t('queryBuilder')}</span>
            {activeCount > 0 && (
                <span className="inline-flex min-w-[18px] items-center justify-center rounded-full bg-cyan-700 px-1.5 py-0.5 text-[10px] leading-none font-bold text-white">
                    {activeCount}
                </span>
            )}
        </button>
    );
}

export type QueryBuilderBarProps = {
    constraints: QueryConstraint[];
    value?: string;
    open: boolean;
    onApply: (jsonString: string) => void;
    onClose?: () => void;
};

export default function QueryBuilderBar({
    constraints,
    value,
    open,
    onApply,
    onClose,
}: QueryBuilderBarProps) {
    const { t, tLabel } = useI18n();
    const [combinator, setCombinator] = useState<'and' | 'or'>(() => parseQueryBuilderValue(value).combinator);
    const [rules, setRules] = useState<QueryRule[]>(() => parseQueryBuilderValue(value).rules);

    const constraintMap = useMemo(() => {
        const map = new Map<string, QueryConstraint>();
        for (const c of constraints) {
            map.set(c.name, c);
        }
        return map;
    }, [constraints]);

    useEffect(() => {
        const parsed = parseQueryBuilderValue(value);
        setCombinator(parsed.combinator);
        setRules(parsed.rules);
    }, [value]);

    if (!open || constraints.length === 0) {
        return null;
    }

    function handleAddRule() {
        const first = constraints[0];
        if (!first) return;
        setRules((prev) => [...prev, defaultRuleForConstraint(first)]);
    }

    function handleRemoveRule(index: number) {
        setRules((prev) => prev.filter((_, i) => i !== index));
    }

    function handleFieldChange(index: number, nextField: string) {
        const nextConstraint = constraintMap.get(nextField);
        if (!nextConstraint) return;
        const fresh = defaultRuleForConstraint(nextConstraint);
        setRules((prev) => prev.map((r, i) => (i === index ? fresh : r)));
    }

    function handleOpChange(index: number, nextOp: string) {
        setRules((prev) =>
            prev.map((r, i) =>
                i === index
                    ? {
                          ...r,
                          op: nextOp,
                          value: VALUELESS_OPS.has(nextOp) ? '' : r.value,
                      }
                    : r,
            ),
        );
    }

    function handleValueChange(index: number, nextValue: string) {
        setRules((prev) => prev.map((r, i) => (i === index ? { ...r, value: nextValue } : r)));
    }

    function handleClear() {
        setCombinator('and');
        setRules([]);
        onApply('');
    }

    function handleApply() {
        const cleaned = rules
            .filter((r) => {
                if (!r.field || !r.op) return false;
                if (VALUELESS_OPS.has(r.op)) return true;
                return r.value.trim() !== '';
            })
            .map((r) => ({
                field: r.field,
                op: r.op,
                value: VALUELESS_OPS.has(r.op) ? '' : r.value,
            }));

        if (cleaned.length === 0) {
            onApply('');
            return;
        }
        const payload: QueryBuilderValue = {
            combinator,
            rules: cleaned,
        };
        onApply(JSON.stringify(payload));
    }

    function handleKeyDown(e: React.KeyboardEvent) {
        if (e.key === 'Enter') {
            e.preventDefault();
            handleApply();
        }
    }

    return (
        <div className="border-b border-slate-200 bg-slate-50/70 px-4 py-3 dark:border-slate-800 dark:bg-slate-800/40">
            <div className="space-y-2.5">
                {/* Header row: Combinator toggle + Close */}
                <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                        <span className="text-[11px] font-semibold tracking-wider text-slate-500 uppercase dark:text-slate-400">
                            {t('queryBuilder')}
                        </span>
                        <div className="inline-flex items-center rounded-lg border border-slate-300 bg-white p-0.5 text-xs font-semibold dark:border-slate-700 dark:bg-slate-900">
                            <button
                                type="button"
                                onClick={() => setCombinator('and')}
                                className={`rounded-md px-2.5 py-1 transition ${
                                    combinator === 'and'
                                        ? 'bg-cyan-700 text-white shadow-xs'
                                        : 'text-slate-600 hover:text-slate-900 dark:text-slate-300 dark:hover:text-white'
                                }`}
                            >
                                {t('qbMatchAll')}
                            </button>
                            <button
                                type="button"
                                onClick={() => setCombinator('or')}
                                className={`rounded-md px-2.5 py-1 transition ${
                                    combinator === 'or'
                                        ? 'bg-cyan-700 text-white shadow-xs'
                                        : 'text-slate-600 hover:text-slate-900 dark:text-slate-300 dark:hover:text-white'
                                }`}
                            >
                                {t('qbMatchAny')}
                            </button>
                        </div>
                    </div>

                    {onClose && (
                        <button
                            type="button"
                            onClick={onClose}
                            aria-label={t('qbClose')}
                            className="rounded-md p-1 text-slate-500 transition hover:bg-slate-200/70 hover:text-slate-700 dark:hover:bg-slate-700 dark:hover:text-slate-200 dark:text-slate-400"
                        >
                            <X className="h-4 w-4" />
                        </button>
                    )}
                </div>

                {/* Rule rows */}
                {rules.length === 0 ? (
                    <div className="rounded-lg border border-dashed border-slate-300 bg-white/60 px-3 py-3 text-xs text-slate-500 dark:border-slate-700 dark:bg-slate-900/40 dark:text-slate-400">
                        {t('qbEmptyBefore')} <span className="font-semibold">+ {t('qbAddRule')}</span> {t('qbEmptyAfter')}
                    </div>
                ) : (
                    <div className="space-y-2">
                        {rules.map((rule, idx) => {
                            const constraint = constraintMap.get(rule.field) ?? constraints[0];
                            const fieldType = constraint?.type ?? 'text';
                            const ops = operatorsForType(fieldType);
                            const hideValue = VALUELESS_OPS.has(rule.op);

                            return (
                                <div
                                    key={`${idx}-${rule.field}`}
                                    className="flex flex-wrap items-center gap-2 rounded-lg border border-slate-200 bg-white p-2 shadow-2xs dark:border-slate-700/80 dark:bg-slate-900/80"
                                >
                                    <span className="w-12 shrink-0 text-center font-mono text-[10px] font-bold tracking-wider text-slate-500 uppercase dark:text-slate-400">
                                        {idx === 0 ? t('qbWhere') : t(combinator === 'or' ? 'qbOr' : 'qbAnd')}
                                    </span>

                                    {/* Field select */}
                                    <select
                                        aria-label={t('qbField')}
                                        value={rule.field}
                                        onChange={(e) => handleFieldChange(idx, e.target.value)}
                                        className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs font-medium text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                    >
                                        {constraints.map((c) => (
                                            <option key={c.name} value={c.name}>
                                                {tLabel(c.label)}
                                            </option>
                                        ))}
                                    </select>

                                    {/* Operator select */}
                                    <select
                                        aria-label={t('qbOperator')}
                                        value={rule.op}
                                        onChange={(e) => handleOpChange(idx, e.target.value)}
                                        className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs font-medium text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                    >
                                        {ops.map((op) => (
                                            <option key={op.value} value={op.value}>
                                                {t(op.label)}
                                            </option>
                                        ))}
                                    </select>

                                    {/* Value control */}
                                    {!hideValue &&
                                        (fieldType === 'select' ? (
                                            <select
                                                aria-label={t('qbValue')}
                                                value={rule.value}
                                                onChange={(e) => handleValueChange(idx, e.target.value)}
                                                className="min-w-[160px] flex-1 rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 sm:flex-none dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                            >
                                                <option value="">{t('selectEllipsis')}</option>
                                                {(constraint?.options ?? []).map((opt) => (
                                                    <option key={opt.value} value={opt.value}>
                                                        {tLabel(opt.label)}
                                                    </option>
                                                ))}
                                            </select>
                                        ) : fieldType === 'date' ? (
                                            <input
                                                type="date"
                                                aria-label={t('qbValue')}
                                                value={rule.value}
                                                onChange={(e) => handleValueChange(idx, e.target.value)}
                                                onKeyDown={handleKeyDown}
                                                className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                            />
                                        ) : fieldType === 'number' ? (
                                            <input
                                                type="number"
                                                step="any"
                                                aria-label={t('qbValue')}
                                                placeholder={t('qbValuePlaceholder')}
                                                value={rule.value}
                                                onChange={(e) => handleValueChange(idx, e.target.value)}
                                                onKeyDown={handleKeyDown}
                                                className="w-36 rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                            />
                                        ) : (
                                            <input
                                                type="text"
                                                aria-label={t('qbValue')}
                                                placeholder={t('qbValuePlaceholder')}
                                                value={rule.value}
                                                onChange={(e) => handleValueChange(idx, e.target.value)}
                                                onKeyDown={handleKeyDown}
                                                className="min-w-[180px] flex-1 rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 sm:max-w-xs dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                            />
                                        ))}

                                    {/* Remove row */}
                                    <button
                                        type="button"
                                        onClick={() => handleRemoveRule(idx)}
                                        aria-label={t('qbRemoveRule')}
                                        title={t('qbRemoveRule')}
                                        className="ms-auto inline-flex h-7 w-7 items-center justify-center rounded-md text-slate-500 transition hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:hover:text-rose-400 dark:text-slate-400"
                                    >
                                        <X className="h-3.5 w-3.5" />
                                    </button>
                                </div>
                            );
                        })}
                    </div>
                )}

                {/* Footer actions */}
                <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                    <button
                        type="button"
                        onClick={handleAddRule}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs font-semibold text-slate-700 transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                    >
                        <Plus className="h-3.5 w-3.5" />
                        {t('qbAddRule')}
                    </button>

                    <div className="flex items-center gap-2">
                        <button
                            type="button"
                            onClick={handleClear}
                            className="inline-flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs font-medium text-slate-600 transition hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                        >
                            <RotateCcw className="h-3.5 w-3.5" />
                            {t('clearFilters')}
                        </button>
                        <button
                            type="button"
                            onClick={handleApply}
                            className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-700 px-3 py-1.5 text-xs font-semibold text-white shadow-xs transition hover:bg-cyan-800"
                        >
                            <Check className="h-3.5 w-3.5" />
                            {t('apply')}
                        </button>
                    </div>
                </div>
            </div>
        </div>
    );
}
