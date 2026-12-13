import { Head, Link, router } from '@inertiajs/react';
import { ArrowRight, Zap } from 'lucide-react';
import { useEffect, useMemo } from 'react';

import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import type { AsakaNotification } from '@/components/NotificationCenter';
import WidgetRenderer, { type WidgetPayload } from '@/components/WidgetRenderer';
import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';

type StatCard = {
    label: string;
    value: string;
    description?: string;
    tone?: 'default' | 'emerald' | 'amber' | 'sky' | 'rose';
};

type StatusBreakdownItem = {
    status: string;
    label: string;
    color: string;
    count: number;
    amount: number;
};

type TopCustomerItem = {
    id: number;
    company_name: string;
    order_count: number;
    revenue: number;
};

type RecentOrderItem = {
    id: number;
    order_number: string;
    customer_name: string;
    item_summary: string;
    status: string;
    amount: number;
    due_date: string;
};

type Props = {
    panel_title: string;
    prefix: string;
    panel?: PanelMeta;
    navigation: NavItemDef[];
    server_ms?: number;
    kpis: StatCard[];
    status_breakdown: StatusBreakdownItem[];
    top_customers: TopCustomerItem[];
    recent_orders: RecentOrderItem[];
    widgets?: WidgetPayload[];
    dashboard_filters?: unknown[];
    active_filters?: Record<string, string>;
    poll_interval_sec?: number;
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
    ga_id?: string;
};

const STAT_ACCENT: Record<string, string> = {
    emerald: 'text-emerald-700 dark:text-emerald-400',
    amber: 'text-amber-700 dark:text-amber-400',
    sky: 'text-sky-700 dark:text-sky-400',
    rose: 'text-rose-600 dark:text-rose-400',
    default: 'text-slate-900 dark:text-white',
};

const BADGE_CLASSES: Record<string, string> = {
    emerald: 'bg-emerald-500/15 text-emerald-700 ring-1 ring-emerald-500/30 dark:text-emerald-300',
    amber: 'bg-amber-500/15 text-amber-800 ring-1 ring-amber-500/30 dark:text-amber-300',
    sky: 'bg-sky-500/15 text-sky-700 ring-1 ring-sky-500/30 dark:text-sky-300',
    indigo: 'bg-indigo-500/15 text-indigo-700 ring-1 ring-indigo-500/30 dark:text-indigo-300',
    rose: 'bg-rose-500/15 text-rose-700 ring-1 ring-rose-500/30 dark:text-rose-300',
    default: 'bg-slate-500/15 text-slate-700 ring-1 ring-slate-500/30 dark:text-slate-300',
};

const BAR_BG: Record<string, string> = {
    emerald: 'bg-emerald-500',
    amber: 'bg-amber-500',
    sky: 'bg-sky-500',
    indigo: 'bg-indigo-500',
    rose: 'bg-rose-500',
    default: 'bg-slate-400',
};

const STATUS_META: Record<string, { label: string; color: string }> = {
    pending: { label: 'Pending', color: 'amber' },
    processing: { label: 'Processing', color: 'sky' },
    shipped: { label: 'Shipped', color: 'indigo' },
    completed: { label: 'Completed', color: 'emerald' },
    cancelled: { label: 'Cancelled', color: 'rose' },
};

export default function Dashboard({
    panel_title: panelTitle,
    prefix,
    panel,
    navigation,
    server_ms: serverMs = 0,
    kpis = [],
    status_breakdown: statusBreakdown = [],
    top_customers: topCustomers = [],
    recent_orders: recentOrders = [],
    widgets,
    poll_interval_sec: pollIntervalSec,
    flash,
    notifications,
    ga_id: gaId,
}: Props) {
    const { t, tLabel } = useI18n();
    const fmt = useFormat();
    const formatMoney = (value: number) => fmt.money(Number(value ?? 0));
    const resolvedPanel: PanelMeta = panel ?? { title: panelTitle, prefix };

    useEffect(() => {
        if (!gaId) return;
        const w = window as unknown as {
            dataLayer?: unknown[];
            gtag?: (...args: unknown[]) => void;
            __asakaGaLoaded?: boolean;
        };
        if (!w.__asakaGaLoaded) {
            w.__asakaGaLoaded = true;
            w.dataLayer = w.dataLayer || [];
            w.gtag = function (...args: unknown[]) {
                w.dataLayer?.push(args);
            };
            w.gtag('js', new Date());
            w.gtag('config', gaId, { content_group: 'Asaka Demo' });
            const s = document.createElement('script');
            s.async = true;
            s.src = `https://www.googletagmanager.com/gtag/js?id=${encodeURIComponent(gaId)}`;
            document.head.appendChild(s);
        } else if (w.gtag) {
            w.gtag('event', 'page_view', {
                page_path: window.location.pathname + window.location.search,
                page_title: `Dashboard — ${panelTitle}`,
            });
        }
    }, [gaId, panelTitle]);

    useEffect(() => {
        if (!pollIntervalSec || pollIntervalSec <= 0) return;
        const id = window.setInterval(() => {
            router.reload({ only: ['widgets', 'kpis', 'status_breakdown', 'top_customers', 'recent_orders', 'server_ms'] });
        }, pollIntervalSec * 1000);
        return () => window.clearInterval(id);
    }, [pollIntervalSec]);

    const totalStatusCount = useMemo(
        () => statusBreakdown.reduce((sum, item) => sum + item.count, 0),
        [statusBreakdown],
    );

    const topWidgets = useMemo(() => (widgets ?? []).filter((w) => !w.footer), [widgets]);
    const bottomWidgets = useMemo(() => (widgets ?? []).filter((w) => w.footer), [widgets]);

    const maxCustomerRevenue = useMemo(
        () => Math.max(1, ...topCustomers.map((c) => c.revenue)),
        [topCustomers],
    );

    return (
        <AdminLayout
            panel={resolvedPanel}
            nav={navigation}
            flash={flash}
            notifications={notifications}
            headerLeft={
                <div className="flex items-center gap-3">
                    <h1 className="text-lg font-bold tracking-tight sm:text-xl">{t('dashboard')}</h1>
                    <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/12 px-2.5 py-0.5 font-mono text-xs font-bold text-emerald-700 ring-1 ring-emerald-500/30 dark:text-emerald-300">
                        <Zap className="h-3.5 w-3.5" />
                        <bdi>{resolvedPanel.server_label ?? 'Go + PG'}: {serverMs.toFixed(1)} ms</bdi>
                    </span>
                </div>
            }
        >
            <Head title={`${t('dashboard')} — ${panelTitle}`} />

            <div className="flex flex-col gap-y-[var(--asaka-grid-gap-y,16px)]">
                {topWidgets.length > 0 && <WidgetRenderer widgets={topWidgets} />}
                        {/* 4 KPI Cards */}
                        <div className="grid gap-x-[var(--asaka-grid-gap-x,16px)] gap-y-[var(--asaka-grid-gap-y,16px)] sm:grid-cols-2 lg:grid-cols-4">
                            {kpis.map((st) => (
                                <div
                                    key={st.label}
                                    className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900"
                                >
                                    <div className="text-xs font-semibold text-slate-500 dark:text-slate-400">
                                        <bdi>{tLabel(st.label)}</bdi>
                                    </div>
                                    <div
                                        className={`mt-2 text-2xl font-extrabold tracking-tight ${
                                            STAT_ACCENT[st.tone ?? 'default'] ?? STAT_ACCENT.default
                                        }`}
                                    >
                                        <bdi>{st.value}</bdi>
                                    </div>
                                    {st.description && (
                                        <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
                                            <bdi>{tLabel(st.description)}</bdi>
                                        </div>
                                    )}
                                </div>
                            ))}
                        </div>

                        {/* Two Side-by-Side Chart Cards */}
                        {(statusBreakdown.length > 0 || topCustomers.length > 0) && (
                        <div className="grid gap-x-[var(--asaka-grid-gap-x,16px)] gap-y-[var(--asaka-grid-gap-y,16px)] lg:grid-cols-2">
                            {/* Order Status Breakdown */}
                            <div className="flex flex-col rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
                                <div className="flex items-start justify-between gap-2">
                                    <div>
                                        <h2 className="text-sm font-bold tracking-tight">{t('statusBreakdown')}</h2>
                                        <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">{t('statusBreakdownSub')}</p>
                                    </div>
                                    <span className="rounded-full bg-slate-100 px-2.5 py-0.5 font-mono text-xs font-semibold text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                                        {fmt.number(totalStatusCount)}
                                    </span>
                                </div>

                                {/* Stacked Horizontal Bar */}
                                <div className="mt-5 flex h-4 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800">
                                    {statusBreakdown.map((item) => {
                                        const pct = totalStatusCount > 0 ? (item.count / totalStatusCount) * 100 : 0;
                                        if (pct <= 0) return null;
                                        return (
                                            <button
                                                key={item.status}
                                                type="button"
                                                title={`${tLabel(item.label)}: ${fmt.number(item.count)} (${fmt.percent(pct)})`}
                                                onClick={() =>
                                                    router.visit(
                                                        `${prefix}/orders?filter_status=${encodeURIComponent(item.status)}`,
                                                    )
                                                }
                                                style={{ width: `${pct}%` }}
                                                className={`h-full transition-opacity hover:opacity-85 ${
                                                    BAR_BG[item.color] ?? BAR_BG.default
                                                }`}
                                            />
                                        );
                                    })}
                                </div>

                                {/* Legend rows */}
                                <div className="mt-5 divide-y divide-slate-100 dark:divide-slate-800">
                                    {statusBreakdown.map((item) => {
                                        const pct = totalStatusCount > 0 ? (item.count / totalStatusCount) * 100 : 0;
                                        return (
                                            <button
                                                key={item.status}
                                                type="button"
                                                onClick={() =>
                                                    router.visit(
                                                        `${prefix}/orders?filter_status=${encodeURIComponent(item.status)}`,
                                                    )
                                                }
                                                className="flex w-full items-center justify-between py-2.5 text-start text-xs transition hover:bg-slate-50/80 dark:hover:bg-slate-800/40"
                                            >
                                                <div className="flex items-center gap-2.5">
                                                    <span
                                                        className={`h-2.5 w-2.5 rounded-full ${
                                                            BAR_BG[item.color] ?? BAR_BG.default
                                                        }`}
                                                    />
                                                    <span className="font-semibold text-slate-700 dark:text-slate-200">
                                                        {tLabel(item.label)}
                                                    </span>
                                                    <span className="text-slate-500 dark:text-slate-400">({fmt.percent(pct)})</span>
                                                </div>
                                                <div className="flex items-center gap-4 font-mono tabular-nums">
                                                    <span className="text-slate-500 dark:text-slate-400">
                                                        {t('ordersCount', { count: fmt.number(item.count) })}
                                                    </span>
                                                    <span className="w-24 text-end font-semibold text-slate-800 dark:text-slate-100">
                                                        {formatMoney(item.amount)}
                                                    </span>
                                                </div>
                                            </button>
                                        );
                                    })}
                                </div>
                            </div>

                            {/* Top Customers by Revenue */}
                            <div className="flex flex-col rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
                                <div>
                                    <h2 className="text-sm font-bold tracking-tight">{t('topCustomers')}</h2>
                                    <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">{t('topCustomersSub')}</p>
                                </div>

                                <div className="mt-5 flex-1 space-y-3.5">
                                    {topCustomers.map((cust, idx) => {
                                        const pct = Math.max(4, (cust.revenue / maxCustomerRevenue) * 100);
                                        return (
                                            <button
                                                key={cust.id}
                                                type="button"
                                                onClick={() =>
                                                    router.visit(
                                                        `${prefix}/customers?search=${encodeURIComponent(cust.company_name)}`,
                                                    )
                                                }
                                                className="group block w-full text-start"
                                            >
                                                <div className="mb-1 flex items-center justify-between gap-2 text-xs">
                                                    <div className="flex min-w-0 items-center gap-2">
                                                        <span className="w-4 font-mono text-[11px] font-semibold text-slate-500 dark:text-slate-400">
                                                            {idx + 1}.
                                                        </span>
                                                        <span className="truncate font-semibold text-slate-700 group-hover:text-cyan-800 dark:text-slate-200 dark:group-hover:text-cyan-400">
                                                            {cust.company_name}
                                                        </span>
                                                        <span className="shrink-0 text-[11px] text-slate-500 dark:text-slate-400">
                                                            ({t('ordersCount', { count: fmt.number(cust.order_count) })})
                                                        </span>
                                                    </div>
                                                    <span className="shrink-0 font-mono font-semibold text-slate-800 tabular-nums dark:text-slate-100">
                                                        {formatMoney(cust.revenue)}
                                                    </span>
                                                </div>
                                                <div className="h-2 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800">
                                                    <div
                                                        style={{ width: `${pct}%` }}
                                                        className="h-full rounded-full bg-gradient-to-r from-cyan-500 to-emerald-500 transition-all group-hover:opacity-90"
                                                    />
                                                </div>
                                            </button>
                                        );
                                    })}
                                </div>
                            </div>
                        </div>
                        )}

                        {/* Recent Orders Table Card */}
                        {(statusBreakdown.length > 0 || recentOrders.length > 0) && (
                        <div className="overflow-hidden rounded-[var(--asaka-table-radius,8px)] border border-slate-200 bg-white shadow-xs dark:border-slate-800 dark:bg-slate-900">
                            <div className="flex items-center justify-between border-b border-slate-200 px-5 py-4 dark:border-slate-800">
                                <div>
                                    <h2 className="text-sm font-bold tracking-tight">{t('recentOrders')}</h2>
                                    <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">{t('recentOrdersSub')}</p>
                                </div>
                                <Link
                                    href={`${prefix}/orders`}
                                    className="inline-flex items-center gap-1 text-xs font-semibold text-cyan-700 hover:text-cyan-800 dark:text-cyan-400 dark:hover:text-cyan-300"
                                >
                                    {t('viewAllOrders')}
                                    <ArrowRight className="h-3.5 w-3.5 rtl:rotate-180" />
                                </Link>
                            </div>

                            <div className="overflow-x-auto">
                                <table className="w-full border-collapse text-start text-[length:var(--asaka-table-font-size,14px)] [&_th]:px-[var(--asaka-table-px,12px)] [&_th]:py-[var(--asaka-table-py,8px)] [&_td]:px-[var(--asaka-table-px,12px)] [&_td]:py-[var(--asaka-table-py,8px)]">
                                    <thead>
                                        <tr className="border-b border-slate-200 bg-slate-50/80 text-[length:var(--asaka-table-header-font-size,12px)] font-semibold text-slate-500 dark:text-slate-400 uppercase dark:border-slate-800 dark:bg-slate-800/50">
                                            <th className="px-5 py-3">{tLabel('Order #')}</th>
                                            <th className="px-5 py-3">{tLabel('Customer')}</th>
                                            <th className="px-5 py-3">{tLabel('Line Item')}</th>
                                            <th className="px-5 py-3">{tLabel('Status')}</th>
                                            <th className="px-5 py-3 text-end">{tLabel('Amount')}</th>
                                            <th className="px-5 py-3">{tLabel('Due Date')}</th>
                                        </tr>
                                    </thead>
                                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                                        {recentOrders.length === 0 ? (
                                            <tr>
                                                <td colSpan={6} className="px-5 !py-10 text-center text-slate-500 dark:text-slate-400">
                                                    {t('noMatchingRecords')}
                                                </td>
                                            </tr>
                                        ) : (
                                            recentOrders.map((order) => {
                                                const stMeta = STATUS_META[order.status] ?? {
                                                    label: order.status,
                                                    color: 'default',
                                                };
                                                return (
                                                    <tr
                                                        key={order.id}
                                                        role="row" tabIndex={0}
                                                        onKeyDown={(e) => {
                                                            if (e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ')) {
                                                                e.preventDefault();
                                                                router.visit(`${prefix}/orders?search=${encodeURIComponent(order.order_number)}`);
                                                            }
                                                        }}
                                                        onClick={() =>
                                                            router.visit(
                                                                `${prefix}/orders?search=${encodeURIComponent(order.order_number)}`,
                                                            )
                                                        }
                                                        className="focus-visible:ring-2 focus-visible:ring-cyan-500 cursor-pointer transition hover:bg-cyan-50/50 dark:hover:bg-slate-800/60"
                                                    >
                                                        <td className="whitespace-nowrap px-5 py-3 font-mono text-xs font-medium text-slate-800 dark:text-slate-200">
                                                            {order.order_number}
                                                        </td>
                                                        <td className="px-5 py-3 font-medium text-slate-800 dark:text-slate-200">
                                                            {order.customer_name}
                                                        </td>
                                                        <td className="px-5 py-3 text-slate-600 dark:text-slate-300">
                                                            {order.item_summary}
                                                        </td>
                                                        <td className="px-5 py-3">
                                                            <span
                                                                className={`inline-flex rounded-full px-2.5 py-0.5 text-xs font-semibold ${
                                                                    BADGE_CLASSES[stMeta.color] ?? BADGE_CLASSES.default
                                                                }`}
                                                            >
                                                                {tLabel(stMeta.label)}
                                                            </span>
                                                        </td>
                                                        <td className="px-5 py-3 text-end font-mono font-semibold tabular-nums">
                                                            {formatMoney(order.amount)}
                                                        </td>
                                                        <td className="whitespace-nowrap px-5 py-3 font-mono text-xs text-slate-600 dark:text-slate-300">
                                                            {fmt.date(order.due_date)}
                                                        </td>
                                                    </tr>
                                                );
                                            })
                                        )}
                                    </tbody>
                                </table>
                            </div>
                        </div>
                        )}

                {bottomWidgets.length > 0 && <WidgetRenderer widgets={bottomWidgets} />}
            </div>
        </AdminLayout>
    );
}
