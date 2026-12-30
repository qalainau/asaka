import PermissionMatrixField from '@/components/PermissionMatrixField';
import type { SchemaOption } from '@/components/SchemaRenderer';
import { Check, CheckCircle2, ChevronDown, ChevronRight, Copy, ExternalLink, XCircle } from 'lucide-react';
import { useState } from 'react';

import AssistantChat, { AssistantSectionContext } from '@/components/AssistantChat';
import type { SchemaCondition } from '@/components/SchemaRenderer';
import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';
import { valueToString } from '@/lib/string';

export type InfolistEntry = {
    name: string;
    label: string;
    type: string;
    copyable?: boolean;
    badge?: boolean;
    color?: string;
    colors?: Record<string, string>;
    labels?: Record<string, string>;
    icon?: string;
    limit?: number;
    placeholder?: string;
    prefix?: string;
    suffix?: string;
    currency?: string;
    span_full?: boolean;
    language?: string;
    options?: SchemaOption[];
    circular?: boolean;
    size?: number;
    url?: string;
    open_in_new_tab?: boolean;
    sub_entries?: InfolistEntry[];
};

export type InfolistNode = {
    kind: 'section' | 'tabs' | 'tab' | 'grid' | 'split' | 'fieldset' | 'entry';
    label?: string;
    description?: string;
    icon?: string;
    columns?: number;
    collapsible?: boolean;
    collapsed?: boolean;
    aside?: boolean;
    entry?: InfolistEntry;
    children?: InfolistNode[];
    visible_when?: SchemaCondition;
};

const BADGE_MAP: Record<string, string> = {
    emerald: 'bg-emerald-500/15 text-emerald-700 ring-1 ring-emerald-500/30 dark:text-emerald-300',
    amber: 'bg-amber-500/15 text-amber-800 ring-1 ring-amber-500/30 dark:text-amber-300',
    sky: 'bg-sky-500/15 text-sky-700 ring-1 ring-sky-500/30 dark:text-sky-300',
    indigo: 'bg-indigo-500/15 text-indigo-700 ring-1 ring-indigo-500/30 dark:text-indigo-300',
    rose: 'bg-rose-500/15 text-rose-700 ring-1 ring-rose-500/30 dark:text-rose-300',
    cyan: 'bg-cyan-500/15 text-cyan-700 ring-1 ring-cyan-500/30 dark:text-cyan-300',
    default: 'bg-slate-500/15 text-slate-700 ring-1 ring-slate-500/30 dark:text-slate-300',
};

function evalCond(cond: SchemaCondition | undefined, record: Record<string, unknown>): boolean {
    if (!cond) return true;
    const raw = record[cond.field];
    const str = raw === null || raw === undefined ? '' : valueToString(raw);
    if (cond.op === '==') return str === cond.value;
    if (cond.op === '!=') return str !== cond.value;
    return true;
}

function CopyButton({ value }: { value: string }) {
    const { t } = useI18n();
    const [copied, setCopied] = useState(false);
    return (
        <button
            type="button"
            onClick={() => {
                void navigator.clipboard?.writeText(value);
                setCopied(true);
                window.setTimeout(() => setCopied(false), 1500);
            }}
            className="ms-1.5 inline-flex items-center rounded p-0.5 text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
            title={t('copy')}
        >
            {copied ? <Check className="h-3.5 w-3.5 text-emerald-500" /> : <Copy className="h-3.5 w-3.5" />}
        </button>
    );
}

function EntryValue({ entry, record }: { entry: InfolistEntry; record: Record<string, unknown> }) {
    const { t, tLabel } = useI18n();
    const fmt = useFormat();
    let raw = record[entry.name];
    if (entry.type === 'belongs_to' && record[`${entry.name}__label`] !== undefined) {
        raw = record[`${entry.name}__label`];
    }

    if (entry.type === 'permission_matrix') {
        return <PermissionMatrixField value={raw} options={entry.options} disabled />;
    }

    if (raw === null || raw === undefined || raw === '') {
        return <span className="text-sm text-slate-500 dark:text-slate-400">{entry.placeholder || '—'}</span>;
    }

    if (entry.type === 'boolean' || entry.type === 'icon') {
        const truthy = raw === true || raw === 'true' || raw === 1 || raw === '1';
        return truthy ? (
            <span className="inline-flex items-center gap-1.5 text-sm font-medium text-emerald-700 dark:text-emerald-400">
                <CheckCircle2 className="h-4 w-4" />
                {t('yes')}
            </span>
        ) : (
            <span className="inline-flex items-center gap-1.5 text-sm font-medium text-slate-500 dark:text-slate-400">
                <XCircle className="h-4 w-4" />
                {t('no')}
            </span>
        );
    }

    if (entry.type === 'image') {
        const size = entry.size || 64;
        return (
            <img
                src={valueToString(raw)}
                alt={tLabel(entry.label)}
                style={{ width: size, height: size }}
                className={`object-cover ring-1 ring-slate-200 dark:ring-slate-700 ${entry.circular ? 'rounded-full' : 'rounded-lg'}`}
            />
        );
    }

    if (entry.type === 'color') {
        const hex = valueToString(raw);
        return (
            <span className="inline-flex items-center gap-2 text-sm font-mono text-slate-800 dark:text-slate-200">
                <span
                    className="h-5 w-5 rounded-md border border-slate-300 shadow-xs"
                    style={{ backgroundColor: hex }}
                />
                {hex}
                {entry.copyable && <CopyButton value={hex} />}
            </span>
        );
    }

    if (entry.type === 'money') {
        const num = Number(raw);
        // A prefix or suffix the app set is kept as it is; otherwise the currency decides the symbol.
        const formatted = !Number.isFinite(num)
            ? valueToString(raw)
            : entry.prefix || entry.suffix
              ? `${entry.prefix || ''}${fmt.number(num, { maximumFractionDigits: 3 })}${entry.suffix || ''}`
              : fmt.money(num, entry.currency || 'USD');
        return (
            <span className="text-sm font-semibold tabular-nums text-slate-900 dark:text-white">
                <bdi>{formatted}</bdi>
                {entry.copyable && <CopyButton value={formatted} />}
            </span>
        );
    }

    if (entry.type === 'badge' || entry.badge) {
        const key = valueToString(raw);
        const color = entry.colors?.[key] || entry.color || 'default';
        const label = tLabel(entry.labels?.[key] || key);
        return (
            <span
                className={`inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-semibold ${BADGE_MAP[color] ?? BADGE_MAP.default}`}
            >
                {label}
            </span>
        );
    }

    if (entry.type === 'key_value') {
        let obj: Record<string, unknown> = {};
        if (typeof raw === 'string') {
            try {
                obj = JSON.parse(raw);
            } catch {
                obj = {};
            }
        } else if (typeof raw === 'object') {
            obj = raw as Record<string, unknown>;
        }
        const pairs = Object.entries(obj);
        if (pairs.length === 0) return <span className="text-sm text-slate-500 dark:text-slate-400">—</span>;
        return (
            <div className="overflow-hidden rounded-lg border border-slate-200 dark:border-slate-700">
                <table className="w-full text-start text-xs">
                    <tbody className="divide-y divide-slate-200 dark:divide-slate-800">
                        {pairs.map(([k, v]) => (
                            <tr key={k}>
                                <td className="w-1/3 bg-slate-50 px-3 py-2 font-medium text-slate-600 dark:bg-slate-800/60 dark:text-slate-300">
                                    {k}
                                </td>
                                <td className="px-3 py-2 font-mono text-slate-800 dark:text-slate-200">
                                    {valueToString(v ?? '')}
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
        );
    }

    if (entry.type === 'code') {
        const text = typeof raw === 'string' ? raw : JSON.stringify(raw, null, 2);
        return (
            <pre dir="ltr" className="overflow-x-auto rounded-lg bg-slate-950 p-3 text-xs font-mono text-cyan-200">
                {text}
            </pre>
        );
    }

    if (entry.type === 'repeatable') {
        let arr: Record<string, unknown>[] = [];
        if (typeof raw === 'string') {
            try {
                arr = JSON.parse(raw);
            } catch {
                arr = [];
            }
        } else if (Array.isArray(raw)) {
            arr = raw as Record<string, unknown>[];
        }
        if (arr.length === 0) return <span className="text-sm text-slate-500 dark:text-slate-400">—</span>;
        return (
            <div className="space-y-2">
                {arr.map((item, idx) => (
                    <div
                        key={idx}
                        className="grid grid-cols-2 gap-3 rounded-lg border border-slate-200 bg-slate-50/70 p-3 sm:grid-cols-3 dark:border-slate-700 dark:bg-slate-800/40"
                    >
                        {(entry.sub_entries ?? []).map((sub) => (
                            <div key={sub.name}>
                                <p className="text-[11px] font-medium uppercase tracking-wide text-slate-500 dark:text-slate-400">
                                    {tLabel(sub.label)}
                                </p>
                                <div className="mt-0.5">
                                    <EntryValue entry={sub} record={item} />
                                </div>
                            </div>
                        ))}
                    </div>
                ))}
            </div>
        );
    }

    const shown = entry.type === 'date' ? fmt.dateAuto(raw) : valueToString(raw);
    let text = `${entry.prefix || ''}${shown}${entry.suffix || ''}`;
    if (entry.limit && text.length > entry.limit) {
        text = text.slice(0, entry.limit) + '…';
    }

    const content = entry.url ? (
        <a
            href={entry.url}
            target={entry.open_in_new_tab ? '_blank' : undefined}
            rel={entry.open_in_new_tab ? 'noreferrer' : undefined}
            className="inline-flex items-center gap-1 text-sm font-medium text-cyan-700 hover:underline dark:text-cyan-400"
        >
            {text}
            {entry.open_in_new_tab && <ExternalLink className="h-3.5 w-3.5" />}
        </a>
    ) : (
        <span className="whitespace-pre-wrap text-sm text-slate-900 dark:text-slate-100">
            <bdi>{text}</bdi>
        </span>
    );

    return (
        <span className="inline-flex items-center">
            {content}
            {entry.copyable && <CopyButton value={valueToString(raw)} />}
        </span>
    );
}

function TabsNode({ node, record }: { node: InfolistNode; record: Record<string, unknown> }) {
    const { tLabel } = useI18n();
    const tabs = (node.children ?? []).filter((t) => evalCond(t.visible_when, record));
    const [active, setActive] = useState(0);
    if (tabs.length === 0) return null;
    const current = tabs[active] ?? tabs[0];

    return (
        <div className="rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
            <div className="flex gap-1 border-b border-slate-200 px-3 pt-2 dark:border-slate-800">
                {tabs.map((tab, i) => (
                    <button
                        key={i}
                        type="button"
                        aria-pressed={i === active}
                        onClick={() => setActive(i)}
                        className={`focus-visible:ring-2 focus-visible:ring-cyan-500 border-b-2 px-3 py-2 text-xs font-semibold transition ${
                            i === active
                                ? 'border-cyan-500 text-cyan-700 dark:text-cyan-400'
                                : 'border-transparent text-slate-500 hover:text-slate-800 dark:text-slate-400'
                        }`}
                    >
                        {tLabel(tab.label ?? '')}
                    </button>
                ))}
            </div>
            <div className="p-5">
                <InfolistRenderer nodes={current.children ?? []} record={record} />
            </div>
        </div>
    );
}

function SectionNode({ node, record }: { node: InfolistNode; record: Record<string, unknown> }) {
    const { tLabel } = useI18n();
    const [collapsed, setCollapsed] = useState(Boolean(node.collapsed));
    const children = (node.children ?? []).filter((child) => evalCond(child.visible_when, record));
    if (children.length === 1 && children[0].kind === 'entry' && children[0].entry?.type === 'assistant') {
        return (
            <AssistantSectionContext.Provider value={null}>
                <AssistantChat label={children[0].entry.label} />
            </AssistantSectionContext.Provider>
        );
    }
    const cols = node.columns || 2;
    const gridCls =
        cols === 1 ? 'grid-cols-1' : cols === 3 ? 'grid-cols-1 sm:grid-cols-3' : 'grid-cols-1 sm:grid-cols-2';

    return (
        <div className="rounded-xl border border-slate-200 bg-white shadow-xs dark:border-slate-800 dark:bg-slate-900">
            {(node.label || node.description) && (
                <div
                    onClick={() => node.collapsible && setCollapsed((c) => !c)}
                    className={`focus-visible:ring-2 focus-visible:ring-cyan-500 flex items-center justify-between border-b border-slate-100 px-5 py-3.5 dark:border-slate-800 ${
                        node.collapsible ? 'cursor-pointer select-none' : ''
                    }`}
                >
                    <div>
                        {(node.label || node.collapsible) && (
                            <h3 className="text-sm font-semibold text-slate-900 dark:text-white">
                                {node.collapsible ? (
                                    <button
                                        type="button"
                                        aria-expanded={!collapsed}
                                        onClick={(e) => {
                                            e.stopPropagation();
                                            setCollapsed((c) => !c);
                                        }}
                                        className="text-start focus-visible:ring-2 focus-visible:ring-cyan-500"
                                    >
                                        <bdi>{tLabel(node.label || node.description || '')}</bdi>
                                    </button>
                                ) : (
                                    <bdi>{tLabel(node.label || '')}</bdi>
                                )}
                            </h3>
                        )}
                        {node.description && (!node.collapsible || node.label) && (
                            <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                                <bdi>{tLabel(node.description)}</bdi>
                            </p>
                        )}
                    </div>
                    {node.collapsible && (
                        <span className="text-slate-500 dark:text-slate-400">
                            {collapsed ? (
                                <ChevronRight className="h-4 w-4 rtl:rotate-180" />
                            ) : (
                                <ChevronDown className="h-4 w-4" />
                            )}
                        </span>
                    )}
                </div>
            )}
            {!collapsed && (
                <AssistantSectionContext.Provider value={{ label: node.label }}>
                    <div
                        className={`grid gap-x-[var(--asaka-grid-gap-x,16px)] gap-y-[var(--asaka-grid-gap-y,16px)] p-5 ${gridCls}`}
                    >
                        {children.map((child, idx) => (
                            <NodeSwitch key={idx} node={child} record={record} />
                        ))}
                    </div>
                </AssistantSectionContext.Provider>
            )}
        </div>
    );
}

function NodeSwitch({ node, record }: { node: InfolistNode; record: Record<string, unknown> }) {
    const { tLabel } = useI18n();
    if (!evalCond(node.visible_when, record)) return null;

    if (node.kind === 'section') return <SectionNode node={node} record={record} />;
    if (node.kind === 'tabs') return <TabsNode node={node} record={record} />;
    if (node.kind === 'fieldset') {
        return (
            <fieldset className="col-span-full rounded-xl border border-slate-200 p-4 dark:border-slate-700">
                {node.label && (
                    <legend className="px-2 text-xs font-semibold text-slate-600 dark:text-slate-300">
                        {tLabel(node.label)}
                    </legend>
                )}
                <div className="grid grid-cols-1 gap-x-[var(--asaka-grid-gap-x,16px)] gap-y-[var(--asaka-grid-gap-y,16px)] sm:grid-cols-2">
                    {(node.children ?? []).map((c, i) => (
                        <NodeSwitch key={i} node={c} record={record} />
                    ))}
                </div>
            </fieldset>
        );
    }
    if (node.kind === 'split') {
        return (
            <div className="col-span-full grid grid-cols-1 gap-x-[var(--asaka-grid-gap-x,16px)] gap-y-[var(--asaka-grid-gap-y,16px)] lg:grid-cols-3">
                {(node.children ?? []).map((c, i) => (
                    <div key={i} className={i === 0 ? 'lg:col-span-2' : 'lg:col-span-1'}>
                        <NodeSwitch node={c} record={record} />
                    </div>
                ))}
            </div>
        );
    }
    if (node.kind === 'grid') {
        const cols = node.columns || 2;
        const gridCls =
            cols === 1 ? 'grid-cols-1' : cols === 3 ? 'grid-cols-1 sm:grid-cols-3' : 'grid-cols-1 sm:grid-cols-2';
        return (
            <div
                className={`col-span-full grid gap-x-[var(--asaka-grid-gap-x,16px)] gap-y-[var(--asaka-grid-gap-y,16px)] ${gridCls}`}
            >
                {(node.children ?? []).map((c, i) => (
                    <NodeSwitch key={i} node={c} record={record} />
                ))}
            </div>
        );
    }
    if (node.kind === 'entry' && node.entry?.type === 'assistant') return <AssistantChat label={node.entry.label} />;
    if (node.kind === 'entry' && node.entry) {
        return (
            <dl className={node.entry.span_full ? 'col-span-full' : ''}>
                <dt className="text-xs font-medium text-slate-500 dark:text-slate-400">
                    <bdi>{tLabel(node.entry.label)}</bdi>
                </dt>
                <dd className="mt-1">
                    <EntryValue entry={node.entry} record={record} />
                </dd>
            </dl>
        );
    }
    return null;
}

export default function InfolistRenderer({
    nodes,
    record,
}: {
    nodes: InfolistNode[];
    record: Record<string, unknown>;
}) {
    return (
        <div className="space-y-5">
            {nodes.map((node, i) => (
                <NodeSwitch key={i} node={node} record={record} />
            ))}
        </div>
    );
}
