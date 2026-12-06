import { Link } from '@inertiajs/react';
import { ArrowDownRight, ArrowRight, ArrowUpRight } from 'lucide-react';
import type { ComponentType } from 'react';

import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';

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
    sparkline?: number[];
};

export type ChartDataset = {
    label: string;
    data: number[];
    color?: string;
};

export type WidgetPayload = {
    id: string;
    type: 'stats' | 'chart' | 'table' | string;
    heading?: string;
    description?: string;
    column_span?: number;
    footer?: boolean;
    poll_interval_sec?: number;
    chart_type?: 'line' | 'bar' | 'doughnut' | 'pie' | 'area' | string;
    stats?: WidgetStat[];
    chart?: {
        labels: string[];
        datasets: ChartDataset[];
    };
    columns?: { name: string; label: string; type?: string }[];
    rows?: Record<string, unknown>[];
    action_url?: string;
    action_label?: string;
};

const PALETTE = ['#06b6d4', '#6366f1', '#10b981', '#f59e0b', '#f43f5e', '#8b5cf6'];

function Sparkline({ data, color = '#06b6d4' }: { data: number[]; color?: string }) {
    if (!data || data.length < 2) return null;
    const min = Math.min(...data);
    const max = Math.max(...data);
    const range = max - min || 1;
    const w = 96;
    const h = 28;
    const pts = data
        .map((v, i) => {
            const x = (i / (data.length - 1)) * w;
            const y = h - ((v - min) / range) * (h - 4) - 2;
            return `${x.toFixed(1)},${y.toFixed(1)}`;
        })
        .join(' ');
    return (
        <svg viewBox={`0 0 ${w} ${h}`} className="h-7 w-24 shrink-0 overflow-visible">
            <polyline fill="none" stroke={color} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" points={pts} />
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
            <div className={`grid grid-cols-1 gap-4 sm:grid-cols-2 ${STATS_COLS[Math.min(stats.length, 4)] ?? STATS_COLS[4]}`}>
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
                                {s.sparkline && s.sparkline.length > 1 && <Sparkline data={s.sparkline} color={sparkColor} />}
                            </div>
                            {(s.description || s.trend) && (
                                <div className="mt-2 flex items-center gap-2 text-xs">
                                    {s.trend && (
                                        <span
                                            className={`inline-flex items-center gap-0.5 font-semibold ${
                                                s.trend_up === false
                                                    ? 'text-rose-600 dark:text-rose-400'
                                                    : 'text-emerald-600 dark:text-emerald-400'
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
    const fmt = useFormat();
    const chart = widget.chart;
    if (!chart || chart.labels.length === 0 || chart.datasets.length === 0) return null;

    const ds = chart.datasets[0];
    const maxVal = Math.max(1, ...chart.datasets.flatMap((d) => d.data));
    const kind = widget.chart_type || 'bar';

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
                        className="inline-flex items-center gap-1 text-xs font-medium text-cyan-600 hover:underline dark:text-cyan-400"
                    >
                        {widget.action_label ? tLabel(widget.action_label) : t('viewAll')}
                        <ArrowRight className="h-3 w-3 rtl:rotate-180" />
                    </Link>
                )}
            </div>

            {kind === 'doughnut' || kind === 'pie' ? (
                <div className="flex flex-col items-center gap-4 sm:flex-row">
                    {(() => {
                        const total = ds.data.reduce((a, b) => a + Math.max(0, b), 0) || 1;
                        let cum = 0;
                        const r = 40;
                        const circ = 2 * Math.PI * r;
                        return (
                            <svg viewBox="0 0 100 100" className="h-36 w-36 shrink-0 -rotate-90">
                                {ds.data.map((val, i) => {
                                    const frac = Math.max(0, val) / total;
                                    const dash = frac * circ;
                                    const offset = -cum * circ;
                                    cum += frac;
                                    return (
                                        <circle
                                            key={i}
                                            cx="50"
                                            cy="50"
                                            r={r}
                                            fill="transparent"
                                            stroke={PALETTE[i % PALETTE.length]}
                                            strokeWidth={kind === 'pie' ? 40 : 16}
                                            strokeDasharray={`${dash} ${circ}`}
                                            strokeDashoffset={offset}
                                        />
                                    );
                                })}
                            </svg>
                        );
                    })()}
                    <div className="flex-1 space-y-1.5">
                        {chart.labels.map((lbl, i) => (
                            <div key={i} className="flex items-center justify-between text-xs">
                                <span className="flex items-center gap-2 text-slate-600 dark:text-slate-300">
                                    <span
                                        className="h-2.5 w-2.5 rounded-full"
                                        style={{ backgroundColor: PALETTE[i % PALETTE.length] }}
                                    />
                                    {tLabel(lbl)}
                                </span>
                                <span className="font-semibold tabular-nums text-slate-900 dark:text-white">
                                    {ds.data[i] === undefined ? '' : fmt.number(ds.data[i], { maximumFractionDigits: 3 })}
                                </span>
                            </div>
                        ))}
                    </div>
                </div>
            ) : kind === 'line' || kind === 'area' ? (
                <div>
                    <svg viewBox="0 0 400 140" className="h-40 w-full overflow-visible">
                        {chart.datasets.map((series, sIdx) => {
                            const color = series.color || PALETTE[sIdx % PALETTE.length];
                            const pts = series.data.map((v, i) => {
                                const x = series.data.length === 1 ? 200 : (i / (series.data.length - 1)) * 380 + 10;
                                const y = 125 - (v / maxVal) * 105;
                                return { x, y };
                            });
                            const linePts = pts.map((p) => `${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ');
                            const areaPts = `10,125 ${linePts} 390,125`;
                            return (
                                <g key={sIdx}>
                                    {kind === 'area' && <polygon points={areaPts} fill={color} fillOpacity="0.14" />}
                                    <polyline fill="none" stroke={color} strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" points={linePts} />
                                    {pts.map((p, i) => (
                                        <circle key={i} cx={p.x} cy={p.y} r="3" fill={color} />
                                    ))}
                                </g>
                            );
                        })}
                    </svg>
                    <div className="mt-1 flex justify-between px-2 text-[11px] text-slate-400">
                        {chart.labels.map((lbl, i) => (
                            <span key={i} className="truncate">
                                {tLabel(lbl)}
                            </span>
                        ))}
                    </div>
                </div>
            ) : (
                <div className="space-y-2.5">
                    {chart.labels.map((lbl, i) => {
                        const val = ds.data[i] ?? 0;
                        const pct = Math.min(100, Math.round((val / maxVal) * 100));
                        return (
                            <div key={i} className="space-y-1">
                                <div className="flex items-center justify-between text-xs">
                                    <span className="truncate font-medium text-slate-700 dark:text-slate-300">{tLabel(lbl)}</span>
                                    <span className="font-semibold tabular-nums text-slate-900 dark:text-white">
                                        {fmt.number(val, { maximumFractionDigits: 3 })}
                                    </span>
                                </div>
                                <div className="h-2 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800">
                                    <div
                                        className="h-full rounded-full transition-all"
                                        style={{ width: `${pct}%`, backgroundColor: ds.color || PALETTE[i % PALETTE.length] }}
                                    />
                                </div>
                            </div>
                        );
                    })}
                </div>
            )}
        </div>
    );
}

function TableWidgetView({ widget }: { widget: WidgetPayload }) {
    const { t, tLabel } = useI18n();
    const cols = widget.columns ?? [];
    const rows = widget.rows ?? [];

    return (
        <div className="overflow-hidden rounded-xl border border-slate-200 bg-white shadow-xs dark:border-slate-800 dark:bg-slate-900">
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
                        className="inline-flex items-center gap-1 text-xs font-medium text-cyan-600 hover:underline dark:text-cyan-400"
                    >
                        {widget.action_label ? tLabel(widget.action_label) : t('viewAll')}
                        <ArrowRight className="h-3 w-3 rtl:rotate-180" />
                    </Link>
                )}
            </div>
            <div className="overflow-x-auto">
                <table className="w-full text-start text-xs">
                    <thead className="border-b border-slate-100 bg-slate-50/70 text-[11px] uppercase tracking-wider text-slate-500 dark:border-slate-800 dark:bg-slate-800/40 dark:text-slate-400">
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
                                <td colSpan={Math.max(1, cols.length)} className="px-4 py-8 text-center text-slate-400">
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
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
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
