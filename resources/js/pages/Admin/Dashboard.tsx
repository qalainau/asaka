import { Head, Link, router } from '@inertiajs/react';
import {
    Activity,
    ArrowRight,
    Building2,
    LayoutDashboard,
    LogOut,
    Moon,
    Plus,
    Search,
    ShoppingCart,
    Sparkles,
    Sun,
    Zap,
} from 'lucide-react';
import { type FormEvent, useEffect, useMemo, useState } from 'react';

import { type PanelMeta } from '@/components/AdminLayout';
import GlobalSearchModal from '@/components/GlobalSearchModal';
import { type AsakaNotification, NotificationBell, ToastStack } from '@/components/NotificationCenter';
import WidgetRenderer, { type WidgetPayload } from '@/components/WidgetRenderer';
import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';

type StatCard = {
    label: string;
    value: string;
    description?: string;
    tone?: 'default' | 'emerald' | 'amber' | 'sky' | 'rose';
};

type NavItem = {
    slug: string;
    label: string;
    icon: string;
    group: string;
    count: number;
    badge?: string;
    kind?: string;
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
    panelTitle: string;
    prefix: string;
    panel?: PanelMeta;
    navigation: NavItem[];
    serverMs?: number;
    kpis: StatCard[];
    statusBreakdown: StatusBreakdownItem[];
    topCustomers: TopCustomerItem[];
    recentOrders: RecentOrderItem[];
    widgets?: WidgetPayload[];
    pollIntervalSec?: number;
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
    gaId?: string;
};

const STAT_ACCENT: Record<string, string> = {
    emerald: 'text-emerald-600 dark:text-emerald-400',
    amber: 'text-amber-600 dark:text-amber-400',
    sky: 'text-sky-600 dark:text-sky-400',
    rose: 'text-rose-600 dark:text-rose-400',
    default: 'text-slate-900 dark:text-white',
};

const BADGE_CLASSES: Record<string, string> = {
    emerald: 'bg-emerald-500/15 text-emerald-700 ring-1 ring-emerald-500/30 dark:text-emerald-300',
    amber: 'bg-amber-500/15 text-amber-700 ring-1 ring-amber-500/30 dark:text-amber-300',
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

function NavIcon({ name, className = 'h-4 w-4' }: { name: string; className?: string }) {
    if (name === 'building') return <Building2 className={className} />;
    if (name === 'activity') return <Activity className={className} />;
    return <ShoppingCart className={className} />;
}

function formatMoney(value: number): string {
    return '$' + Number(value ?? 0).toLocaleString('en-US');
}

export default function Dashboard({
    panelTitle,
    prefix,
    panel,
    navigation,
    serverMs = 0,
    kpis = [],
    statusBreakdown = [],
    topCustomers = [],
    recentOrders = [],
    widgets,
    pollIntervalSec,
    flash,
    notifications,
    gaId,
}: Props) {
    const { lang, toggleLang, t, tLabel } = useI18n();
    const [searchOpen, setSearchOpen] = useState(false);
    const [newTenantOpen, setNewTenantOpen] = useState(false);
    const [newTenantName, setNewTenantName] = useState('');
    const [darkMode, setDarkMode] = useState(() =>
        typeof document !== 'undefined' ? document.documentElement.classList.contains('dark') : false,
    );

    const switchTenant = async (tenantId: string) => {
        await fetch(`${prefix}/tenant/switch`, {
            method: 'POST',
            headers: asakaHeaders(true),
            body: JSON.stringify({ tenant_id: tenantId }),
        });
        router.reload();
    };

    const createTenant = async (e: FormEvent) => {
        e.preventDefault();
        if (!newTenantName.trim()) return;
        await fetch(`${prefix}/tenant/create`, {
            method: 'POST',
            headers: asakaHeaders(true),
            body: JSON.stringify({ name: newTenantName.trim() }),
        });
        setNewTenantName('');
        setNewTenantOpen(false);
        router.reload();
    };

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

    function toggleDarkMode() {
        setDarkMode((prev) => {
            const next = !prev;
            document.documentElement.classList.toggle('dark', next);
            return next;
        });
    }

    useEffect(() => {
        if (!pollIntervalSec || pollIntervalSec <= 0) return;
        const id = window.setInterval(() => {
            router.reload({ only: ['widgets', 'kpis', 'statusBreakdown', 'topCustomers', 'recentOrders', 'serverMs'] });
        }, pollIntervalSec * 1000);
        return () => window.clearInterval(id);
    }, [pollIntervalSec]);

    const navGroups = useMemo(() => {
        const grouped: Record<string, NavItem[]> = {};
        for (const item of navigation) {
            const g = item.group || 'Navigation';
            if (!grouped[g]) grouped[g] = [];
            grouped[g].push(item);
        }
        return Object.entries(grouped);
    }, [navigation]);

    const totalStatusCount = useMemo(
        () => statusBreakdown.reduce((sum, item) => sum + item.count, 0),
        [statusBreakdown],
    );

    const maxCustomerRevenue = useMemo(
        () => Math.max(1, ...topCustomers.map((c) => c.revenue)),
        [topCustomers],
    );

    return (
        <>
            <Head title={`${t('dashboard')} — ${panelTitle}`} />
            <div className="flex min-h-screen bg-slate-50 text-slate-900 dark:bg-slate-950 dark:text-slate-100">
                {/* Sidebar */}
                <aside className="hidden w-64 shrink-0 flex-col border-r border-slate-200 bg-white lg:flex dark:border-slate-800 dark:bg-slate-900">
                    <div className="flex h-16 items-center gap-2.5 border-b border-slate-200 px-5 dark:border-slate-800">
                        <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-cyan-500 text-white shadow-sm">
                            <Sparkles className="h-4 w-4" />
                        </div>
                        <div>
                            <div className="text-sm font-bold tracking-tight">{panelTitle}</div>
                            <div className="text-[11px] font-medium text-slate-500">Laravel Go + PostgreSQL</div>
                        </div>
                    </div>

                    {panel?.tenancy && panel.tenancy.tenants && (
                        <div className="border-b border-slate-200 px-4 py-3 dark:border-slate-800">
                            <label className="mb-1 block text-[10px] font-semibold tracking-wider text-slate-400 uppercase">
                                {panel.tenancy.label}
                            </label>
                            <div className="flex items-center gap-1.5">
                                <select
                                    value={panel.tenancy.current_id}
                                    onChange={(e) => switchTenant(e.target.value)}
                                    className="min-w-0 flex-1 rounded-lg border border-slate-200 bg-slate-50 px-2 py-1.5 text-xs font-medium text-slate-800 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                                >
                                    {panel.tenancy.tenants.map((tenant) => (
                                        <option key={tenant.id} value={tenant.id}>
                                            {tenant.name}
                                        </option>
                                    ))}
                                </select>
                                {panel.tenancy.can_create && (
                                    <button
                                        type="button"
                                        onClick={() => setNewTenantOpen(true)}
                                        className="rounded-lg border border-slate-200 p-1.5 text-slate-500 hover:bg-slate-100 dark:border-slate-700 dark:hover:bg-slate-800"
                                        title={`New ${panel.tenancy.label}`}
                                    >
                                        <Plus className="h-3.5 w-3.5" />
                                    </button>
                                )}
                            </div>
                        </div>
                    )}

                    <nav className="flex-1 space-y-6 p-4">
                        <div>
                            <div className="mb-2 px-2.5 text-[11px] font-semibold tracking-wider text-slate-400 uppercase">
                                {t('overview')}
                            </div>
                            <div className="space-y-1">
                                <Link
                                    href={prefix}
                                    className="flex items-center justify-between rounded-lg bg-cyan-500/12 px-3 py-2 text-sm font-medium text-cyan-700 transition dark:text-cyan-300"
                                >
                                    <span className="flex items-center gap-2.5">
                                        <LayoutDashboard className="h-4 w-4" />
                                        {t('dashboard')}
                                    </span>
                                </Link>
                            </div>
                        </div>

                        {navGroups.map(([group, items]) => (
                            <div key={group}>
                                <div className="mb-2 px-2.5 text-[11px] font-semibold tracking-wider text-slate-400 uppercase">
                                    {tLabel(group)}
                                </div>
                                <div className="space-y-1">
                                    {items.map((item) => (
                                        <Link
                                            key={`${item.kind || 'res'}-${item.slug}`}
                                            href={item.kind === 'page' ? `${prefix}/pages/${item.slug}` : `${prefix}/${item.slug}`}
                                            className="flex items-center justify-between rounded-lg px-3 py-2 text-sm font-medium text-slate-600 transition hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800"
                                        >
                                            <span className="flex items-center gap-2.5">
                                                <NavIcon name={item.icon} />
                                                {tLabel(item.label)}
                                            </span>
                                            {(item.badge || item.kind !== 'page') && (
                                                <span className="rounded-full bg-slate-100 px-2 py-0.5 text-xs font-semibold text-slate-500 dark:bg-slate-800 dark:text-slate-400">
                                                    {item.badge || item.count}
                                                </span>
                                            )}
                                        </Link>
                                    ))}
                                </div>
                            </div>
                        ))}
                    </nav>

                    <div className="space-y-2.5 border-t border-slate-200 p-4 text-xs text-slate-500 dark:border-slate-800">
                        {panel?.sibling_panels && panel.sibling_panels.length > 0 && (
                            <div className="flex flex-wrap gap-1.5">
                                {panel.sibling_panels.map((sp) => (
                                    <a
                                        key={sp.id}
                                        href={sp.prefix}
                                        className="rounded-md border border-slate-200 px-2 py-1 text-[11px] font-medium text-slate-600 transition hover:bg-slate-100 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                                    >
                                        {sp.title}
                                    </a>
                                ))}
                            </div>
                        )}
                        {panel?.user ? (
                            <div className="flex items-center justify-between gap-2 rounded-lg bg-slate-50 px-2.5 py-2 dark:bg-slate-800/60">
                                <Link
                                    href={panel.profile_enabled ? `${prefix}/profile` : prefix}
                                    className="flex min-w-0 items-center gap-2"
                                >
                                    <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-cyan-600 text-xs font-bold text-white">
                                        {panel.user.name.slice(0, 1).toUpperCase()}
                                    </div>
                                    <div className="min-w-0">
                                        <p className="truncate text-xs font-semibold text-slate-900 dark:text-white">
                                            {panel.user.name}
                                        </p>
                                        <p className="truncate text-[10px] text-slate-500">{panel.user.email}</p>
                                    </div>
                                </Link>
                                <button
                                    type="button"
                                    onClick={() => router.post(`${prefix}/logout`)}
                                    className="rounded p-1.5 text-slate-400 hover:bg-slate-200 hover:text-rose-600 dark:hover:bg-slate-700"
                                    title="Sign out"
                                >
                                    <LogOut className="h-3.5 w-3.5" />
                                </button>
                            </div>
                        ) : (
                            <div>
                                <div className="font-semibold text-slate-700 dark:text-slate-300">
                                    {t('asakaAdminPanel')}
                                </div>
                                <div className="mt-0.5">{t('builtInAsaka')}</div>
                            </div>
                        )}
                    </div>
                </aside>

                {/* Main Content */}
                <main className="flex-1">
                    {/* Header */}
                    <header className="sticky top-0 z-10 flex h-16 items-center justify-between border-b border-slate-200 bg-white/90 px-6 backdrop-blur dark:border-slate-800 dark:bg-slate-900/90">
                        <div className="flex items-center gap-3">
                            <h1 className="text-xl font-bold tracking-tight">{t('dashboard')}</h1>
                            <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/12 px-2.5 py-0.5 font-mono text-xs font-bold text-emerald-700 ring-1 ring-emerald-500/30 dark:text-emerald-300">
                                <Zap className="h-3.5 w-3.5" />
                                Go + PG: {serverMs.toFixed(1)} ms
                            </span>
                        </div>
                        <div className="flex items-center gap-2.5">
                            <button
                                type="button"
                                onClick={() => setSearchOpen(true)}
                                className="inline-flex h-9 items-center gap-2 rounded-lg border border-slate-300 bg-slate-50 px-3 text-xs font-medium text-slate-600 shadow-xs transition hover:border-cyan-500/60 hover:bg-white hover:text-slate-900 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                            >
                                <Search className="h-3.5 w-3.5 text-slate-400" />
                                <span>{t('searchTrigger')}</span>
                                <kbd className="rounded border border-slate-300 bg-white px-1.5 py-0.5 font-mono text-[10px] font-semibold text-slate-500 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-400">
                                    ⌘K
                                </kbd>
                            </button>
                            <button
                                type="button"
                                onClick={toggleLang}
                                title="Switch language (EN / JA)"
                                className="inline-flex h-9 items-center gap-1 rounded-lg border border-slate-300 bg-white px-2.5 font-mono text-xs font-semibold text-slate-600 shadow-xs transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                            >
                                <span className={lang === 'en' ? 'text-cyan-600 dark:text-cyan-400' : 'opacity-45'}>
                                    EN
                                </span>
                                <span className="opacity-30">/</span>
                                <span className={lang === 'ja' ? 'text-cyan-600 dark:text-cyan-400' : 'opacity-45'}>
                                    JA
                                </span>
                            </button>
                            <NotificationBell prefix={prefix} />
                            <button
                                type="button"
                                onClick={toggleDarkMode}
                                title={darkMode ? t('switchLight') : t('switchDark')}
                                className="inline-flex h-9 w-9 items-center justify-center rounded-lg border border-slate-300 bg-white text-slate-600 shadow-xs transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                            >
                                {darkMode ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
                            </button>
                        </div>
                    </header>

                    <div className="mx-auto max-w-7xl space-y-6 p-6">
                        <ToastStack notifications={notifications} flash={flash} />
                        {widgets && widgets.length > 0 && <WidgetRenderer widgets={widgets} />}
                        {/* 4 KPI Cards */}
                        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
                            {kpis.map((st) => (
                                <div
                                    key={st.label}
                                    className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900"
                                >
                                    <div className="text-xs font-semibold text-slate-500">{tLabel(st.label)}</div>
                                    <div
                                        className={`mt-2 text-2xl font-extrabold tracking-tight ${
                                            STAT_ACCENT[st.tone ?? 'default'] ?? STAT_ACCENT.default
                                        }`}
                                    >
                                        {st.value}
                                    </div>
                                    {st.description && (
                                        <div className="mt-1 text-xs text-slate-400">{tLabel(st.description)}</div>
                                    )}
                                </div>
                            ))}
                        </div>

                        {/* Two Side-by-Side Chart Cards */}
                        {(statusBreakdown.length > 0 || topCustomers.length > 0) && (
                        <div className="grid gap-6 lg:grid-cols-2">
                            {/* Order Status Breakdown */}
                            <div className="flex flex-col rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
                                <div className="flex items-start justify-between gap-2">
                                    <div>
                                        <h2 className="text-sm font-bold tracking-tight">{t('statusBreakdown')}</h2>
                                        <p className="mt-0.5 text-xs text-slate-500">{t('statusBreakdownSub')}</p>
                                    </div>
                                    <span className="rounded-full bg-slate-100 px-2.5 py-0.5 font-mono text-xs font-semibold text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                                        {totalStatusCount.toLocaleString('en-US')}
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
                                                title={`${tLabel(item.label)}: ${item.count.toLocaleString('en-US')} (${pct.toFixed(1)}%)`}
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
                                                className="flex w-full items-center justify-between py-2.5 text-left text-xs transition hover:bg-slate-50/80 dark:hover:bg-slate-800/40"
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
                                                    <span className="text-slate-400">({pct.toFixed(1)}%)</span>
                                                </div>
                                                <div className="flex items-center gap-4 font-mono tabular-nums">
                                                    <span className="text-slate-500 dark:text-slate-400">
                                                        {t('ordersCount', { count: item.count.toLocaleString('en-US') })}
                                                    </span>
                                                    <span className="w-24 text-right font-semibold text-slate-800 dark:text-slate-100">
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
                                    <p className="mt-0.5 text-xs text-slate-500">{t('topCustomersSub')}</p>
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
                                                className="group block w-full text-left"
                                            >
                                                <div className="mb-1 flex items-center justify-between gap-2 text-xs">
                                                    <div className="flex min-w-0 items-center gap-2">
                                                        <span className="w-4 font-mono text-[11px] font-semibold text-slate-400">
                                                            {idx + 1}.
                                                        </span>
                                                        <span className="truncate font-semibold text-slate-700 group-hover:text-cyan-600 dark:text-slate-200 dark:group-hover:text-cyan-400">
                                                            {cust.company_name}
                                                        </span>
                                                        <span className="shrink-0 text-[11px] text-slate-400">
                                                            ({t('ordersCount', { count: cust.order_count })})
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
                        <div className="overflow-hidden rounded-xl border border-slate-200 bg-white shadow-xs dark:border-slate-800 dark:bg-slate-900">
                            <div className="flex items-center justify-between border-b border-slate-200 px-5 py-4 dark:border-slate-800">
                                <div>
                                    <h2 className="text-sm font-bold tracking-tight">{t('recentOrders')}</h2>
                                    <p className="mt-0.5 text-xs text-slate-500">{t('recentOrdersSub')}</p>
                                </div>
                                <Link
                                    href={`${prefix}/orders`}
                                    className="inline-flex items-center gap-1 text-xs font-semibold text-cyan-600 hover:text-cyan-500 dark:text-cyan-400"
                                >
                                    {t('viewAllOrders')}
                                    <ArrowRight className="h-3.5 w-3.5" />
                                </Link>
                            </div>

                            <div className="overflow-x-auto">
                                <table className="w-full border-collapse text-left text-sm">
                                    <thead>
                                        <tr className="border-b border-slate-200 bg-slate-50/80 text-xs font-semibold text-slate-500 uppercase dark:border-slate-800 dark:bg-slate-800/50">
                                            <th className="px-5 py-3">{tLabel('Order #')}</th>
                                            <th className="px-5 py-3">{tLabel('Customer')}</th>
                                            <th className="px-5 py-3">{tLabel('Line Item')}</th>
                                            <th className="px-5 py-3">{tLabel('Status')}</th>
                                            <th className="px-5 py-3 text-right">{tLabel('Amount')}</th>
                                            <th className="px-5 py-3">{tLabel('Due Date')}</th>
                                        </tr>
                                    </thead>
                                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                                        {recentOrders.length === 0 ? (
                                            <tr>
                                                <td colSpan={6} className="px-5 py-10 text-center text-slate-400">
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
                                                        onClick={() =>
                                                            router.visit(
                                                                `${prefix}/orders?search=${encodeURIComponent(order.order_number)}`,
                                                            )
                                                        }
                                                        className="cursor-pointer transition hover:bg-cyan-50/50 dark:hover:bg-slate-800/60"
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
                                                        <td className="px-5 py-3 text-right font-mono font-semibold tabular-nums">
                                                            {formatMoney(order.amount)}
                                                        </td>
                                                        <td className="whitespace-nowrap px-5 py-3 font-mono text-xs text-slate-600 dark:text-slate-300">
                                                            {order.due_date}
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
                    </div>
                </main>
            </div>

            {newTenantOpen && (
                <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-4 backdrop-blur-xs">
                    <form
                        onSubmit={createTenant}
                        className="w-full max-w-sm rounded-2xl border border-slate-200 bg-white p-5 shadow-2xl dark:border-slate-800 dark:bg-slate-900"
                    >
                        <h3 className="text-sm font-semibold text-slate-900 dark:text-white">
                            New {panel?.tenancy?.label || 'Workspace'}
                        </h3>
                        <input
                            type="text"
                            required
                            value={newTenantName}
                            onChange={(e) => setNewTenantName(e.target.value)}
                            placeholder="Workspace name"
                            className="mt-3 w-full rounded-lg border border-slate-300 px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                        />
                        <div className="mt-4 flex justify-end gap-2">
                            <button
                                type="button"
                                onClick={() => setNewTenantOpen(false)}
                                className="rounded-lg border border-slate-300 px-3 py-1.5 text-xs font-semibold text-slate-700 dark:border-slate-700 dark:text-slate-300"
                            >
                                Cancel
                            </button>
                            <button
                                type="submit"
                                className="rounded-lg bg-cyan-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-cyan-700"
                            >
                                Create
                            </button>
                        </div>
                    </form>
                </div>
            )}

            <GlobalSearchModal
                open={searchOpen}
                onOpen={() => setSearchOpen(true)}
                onClose={() => setSearchOpen(false)}
                prefix={prefix}
                t={t}
                tLabel={tLabel}
            />
        </>
    );
}
