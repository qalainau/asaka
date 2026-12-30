import { Link } from '@inertiajs/react';
import { ArrowDownRight, ArrowRight, ArrowUpRight } from 'lucide-react';
import type { ComponentType } from 'react';

import { ChartView, type ChartData, type ChartType } from '@/components/ChartView';
import { useI18n } from '@/lib/i18n';

export type { ChartDataset } from '@/components/ChartView';

export type AsakaCustomWidgetComponent = ComponentType<{ widget: WidgetPayload }>;

const customWidgetRegistry = new Map<string, AsakaCustomWidgetComponent>();

export function registerAsakaWidget(type: string, component: AsakaCustomWidgetComponent): void {
    customWidgetRegistry.set(type, component);
}

export function getAsakaWidget(type: string): AsakaCustomWidgetComponent | undefined {
    return customWidgetRegistry.get(type);
}

export type WidgetStat = {
    label: string;
    value: string;
    description?: string;
    trend?: string;
    trend_up?: boolean;
    tone?: string;
    icon?: string;
    url?: string;
    sparkline?: (number | null)[];
};

export type WidgetPayload = {
    data?: unknown;
    id: string;
    type: 'stats' | 'chart' | 'table' | string;
    heading?: string;
    description?: string;
    column_span?: number;
    footer?: boolean;
    poll_interval_sec?: number;
    chart_type?: ChartType | string;
    stats?: WidgetStat[];
    chart?: ChartData;
    columns?: { name: string; label: string; type?: string }[];
    rows?: Record<string, unknown>[];
    action_url?: string;
    action_label?: string;
};

function Sparkline({ data, color = '#06b6d4' }: { data: (number | null)[]; color?: string }) {
    const values = data.filter((v): v is number => v !== null && Number.isFinite(v));
    if (values.length === 0) return null;
    let min = values[0],
        max = values[0];
    for (const value of values) {
        min = Math.min(min, value);
        max = Math.max(max, value);
    }
    const span = max - min;
    const scaleMin = Number.isFinite(span) ? min : -Number.MAX_VALUE / 2;
    const scaleMax = Number.isFinite(span) ? max : Number.MAX_VALUE / 2;
    const scaleSpan = scaleMax - scaleMin || 1;
    const segments: string[][] = [];
    let segment: string[] = [];
    data.forEach((v, i) => {
        if (v === null || !Number.isFinite(v)) {
            if (segment.length) segments.push(segment);
            segment = [];
        } else
            segment.push(
                `${data.length === 1 ? 48 : (i / (data.length - 1)) * 96},${26 - ((v - scaleMin) / scaleSpan) * 24}`,
            );
    });
    if (segment.length) segments.push(segment);
    return (
        <svg direction="ltr" viewBox="0 0 96 28" className="h-7 w-24 shrink-0 overflow-visible">
            {segments.map((ps, i) => (
                <g key={i}>
                    {ps.length === 1 ? (
                        <circle
                            cx={Number(ps[0].split(',')[0])}
                            cy={Number(ps[0].split(',')[1])}
                            r={1.5}
                            fill={color}
                        />
                    ) : (
                        <polyline
                            fill="none"
                            stroke={color}
                            strokeWidth="2"
                            strokeLinecap="round"
                            strokeLinejoin="round"
                            points={ps.join(' ')}
                        />
                    )}
                </g>
            ))}
        </svg>
    );
}

// Size the grid to the card count so a 2- or 3-card widget fills the row.
const STATS_COLS: Record<number, string> = {
    1: 'lg:grid-cols-1',
    2: 'lg:grid-cols-2',
    3: 'lg:grid-cols-3',
    4: 'lg:grid-cols-4',
};

function StatsWidgetView({ widget }: { widget: WidgetPayload }) {
    const { tLabel } = useI18n();
    const stats = widget.stats ?? [];
    if (stats.length === 0) return null;

    return (
        <div className="space-y-2.5">
            {widget.heading && (
                <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400">
                    <bdi>{tLabel(widget.heading)}</bdi>
                </h3>
            )}
            <div
                className={`grid grid-cols-1 gap-x-[var(--asaka-grid-gap-x,16px)] gap-y-[var(--asaka-grid-gap-y,16px)] sm:grid-cols-2 ${STATS_COLS[Math.min(stats.length, 4)] ?? STATS_COLS[4]}`}
            >
                {stats.map((s, idx) => {
                    const sparkColor =
                        s.tone === 'emerald'
                            ? '#10b981'
                            : s.tone === 'amber'
                              ? '#f59e0b'
                              : s.tone === 'rose'
                                ? '#f43f5e'
                                : '#06b6d4';
                    const card = (
                        <div className="rounded-xl border border-slate-200 bg-white p-4 shadow-xs transition hover:border-cyan-400/60 dark:border-slate-800 dark:bg-slate-900">
                            <div className="flex items-start justify-between gap-2">
                                <div>
                                    <p className="text-xs font-medium text-slate-500 dark:text-slate-400">
                                        <bdi>{tLabel(s.label)}</bdi>
                                    </p>
                                    <p className="mt-1 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
                                        <bdi>{s.value}</bdi>
                                    </p>
                                </div>
                                {s.sparkline && s.sparkline.length > 1 && (
                                    <Sparkline data={s.sparkline} color={sparkColor} />
                                )}
                            </div>
                            {(s.description || s.trend) && (
                                <div className="mt-2 flex items-center gap-2 text-xs">
                                    {s.trend && (
                                        <span
                                            className={`inline-flex items-center gap-0.5 font-semibold ${
                                                s.trend_up === false
                                                    ? 'text-rose-600 dark:text-rose-400'
                                                    : 'text-emerald-700 dark:text-emerald-400'
                                            }`}
                                        >
                                            {s.trend_up === false ? (
                                                <ArrowDownRight className="h-3.5 w-3.5" />
                                            ) : (
                                                <ArrowUpRight className="h-3.5 w-3.5" />
                                            )}
                                            <bdi>{s.trend}</bdi>
                                        </span>
                                    )}
                                    {s.description && (
                                        <span className="truncate text-slate-500 dark:text-slate-400">
                                            <bdi>{tLabel(s.description)}</bdi>
                                        </span>
                                    )}
                                </div>
                            )}
                        </div>
                    );
                    return s.url ? (
                        <Link key={idx} href={s.url} className="block">
                            {card}
                        </Link>
                    ) : (
                        <div key={idx}>{card}</div>
                    );
                })}
            </div>
        </div>
    );
}

function ChartWidgetView({ widget }: { widget: WidgetPayload }) {
    const { t, tLabel } = useI18n();
    const chart = widget.chart;
    if (!chart || !chart.datasets?.length) return null;

    return (
        <div className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
            <div className="mb-4 flex items-center justify-between">
                <div>
                    {widget.heading && (
                        <h3 className="text-sm font-semibold text-slate-900 dark:text-white">
                            <bdi>{tLabel(widget.heading)}</bdi>
                        </h3>
                    )}
                    {widget.description && (
                        <p className="text-xs text-slate-500 dark:text-slate-400">
                            <bdi>{tLabel(widget.description)}</bdi>
                        </p>
                    )}
                </div>
                {widget.action_url && (
                    <Link
                        href={widget.action_url}
                        className="inline-flex items-center gap-1 text-xs font-medium text-cyan-700 hover:underline dark:text-cyan-400"
                    >
                        {widget.action_label ? tLabel(widget.action_label) : t('viewAll')}
                        <ArrowRight className="h-3 w-3 rtl:rotate-180" />
                    </Link>
                )}
            </div>

            <ChartView chart={chart} chartType={widget.chart_type} title={tLabel(widget.heading ?? '')} />
        </div>
    );
}

function TableWidgetView({ widget }: { widget: WidgetPayload }) {
    const { t, tLabel } = useI18n();
    const cols = widget.columns ?? [];
    const rows = widget.rows ?? [];

    return (
        <div className="overflow-hidden rounded-[var(--asaka-table-radius,8px)] border border-slate-200 bg-white shadow-xs dark:border-slate-800 dark:bg-slate-900">
            <div className="flex items-center justify-between border-b border-slate-200 px-5 py-3.5 dark:border-slate-800">
                <div>
                    {widget.heading && (
                        <h3 className="text-sm font-semibold text-slate-900 dark:text-white">
                            <bdi>{tLabel(widget.heading)}</bdi>
                        </h3>
                    )}
                    {widget.description && (
                        <p className="text-xs text-slate-500 dark:text-slate-400">
                            <bdi>{tLabel(widget.description)}</bdi>
                        </p>
                    )}
                </div>
                {widget.action_url && (
                    <Link
                        href={widget.action_url}
                        className="inline-flex items-center gap-1 text-xs font-medium text-cyan-700 hover:underline dark:text-cyan-400"
                    >
                        {widget.action_label ? tLabel(widget.action_label) : t('viewAll')}
                        <ArrowRight className="h-3 w-3 rtl:rotate-180" />
                    </Link>
                )}
            </div>
            <div className="overflow-x-auto">
                <table className="w-full text-start text-[length:var(--asaka-table-font-size,14px)] [&_th]:px-[var(--asaka-table-px,12px)] [&_th]:py-[var(--asaka-table-py,8px)] [&_td]:px-[var(--asaka-table-px,12px)] [&_td]:py-[var(--asaka-table-py,8px)]">
                    <thead className="border-b border-slate-100 bg-slate-50/70 text-[length:var(--asaka-table-header-font-size,12px)] uppercase tracking-wider text-slate-500 dark:border-slate-800 dark:bg-slate-800/40 dark:text-slate-400">
                        <tr>
                            {cols.map((c) => (
                                <th key={c.name} className="px-4 py-2.5 font-semibold">
                                    {tLabel(c.label)}
                                </th>
                            ))}
                        </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                        {rows.length === 0 ? (
                            <tr>
                                <td
                                    colSpan={Math.max(1, cols.length)}
                                    className="px-4 !py-8 text-center text-slate-500 dark:text-slate-400"
                                >
                                    {t('noRecords')}
                                </td>
                            </tr>
                        ) : (
                            rows.map((row, idx) => (
                                <tr key={idx} className="hover:bg-slate-50/70 dark:hover:bg-slate-800/40">
                                    {cols.map((c) => (
                                        <td key={c.name} className="px-4 py-2.5 text-slate-700 dark:text-slate-200">
                                            <bdi>{String(row[c.name] ?? '—')}</bdi>
                                        </td>
                                    ))}
                                </tr>
                            ))
                        )}
                    </tbody>
                </table>
            </div>
        </div>
    );
}

export default function WidgetRenderer({ widgets }: { widgets?: WidgetPayload[] | null }) {
    if (!widgets || widgets.length === 0) return null;

    return (
        <div className="grid grid-cols-1 gap-x-[var(--asaka-grid-gap-x,16px)] gap-y-[var(--asaka-grid-gap-y,16px)] lg:grid-cols-2">
            {widgets.map((w) => {
                const spanCls = w.column_span === 1 ? 'lg:col-span-1' : 'lg:col-span-2';
                const CustomWidget = getAsakaWidget(w.type);
                return (
                    <div key={w.id} className={spanCls}>
                        {CustomWidget ? (
                            <CustomWidget widget={w} />
                        ) : (
                            <>
                                {w.type === 'stats' && <StatsWidgetView widget={w} />}
                                {w.type === 'chart' && <ChartWidgetView widget={w} />}
                                {w.type === 'table' && <TableWidgetView widget={w} />}
                            </>
                        )}
                    </div>
                );
            })}
        </div>
    );
}
