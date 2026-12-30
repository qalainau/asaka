import { useState } from 'react';
import { Head, router } from '@inertiajs/react';
import { BarChart3, Lock, Plus, Share2, Trash2 } from 'lucide-react';
import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import { asakaHeaders } from '@/lib/csrf';

type WidgetSpec = {
    id: string;
    label: string;
    type: 'stat' | 'line' | 'bar' | 'table';
    resource: string;
    metric: 'count' | 'sum' | 'avg' | 'min' | 'max';
    column?: string;
    date_column?: string;
    interval?: 'day' | 'week' | 'month';
    days?: number;
    group_by?: string;
    tab?: string;
    width?: 'half' | 'full';
};

type UserDashboard = {
    id: number;
    owner_id: string;
    name: string;
    shared: boolean;
    mine: boolean;
    widgets: WidgetSpec[];
};

type WidgetResult = {
    id: string;
    label: string;
    type: string;
    width: string;
    currency?: string;
    hidden?: boolean;
    error?: string;
    value?: number;
    previous?: number;
    series?: Array<{ label: string; value: number }>;
};

type CatalogResource = {
    slug: string;
    label: string;
    numeric_cols?: Array<{ name: string; label: string; type: string; currency?: string }>;
    date_cols?: Array<{ name: string; label: string }>;
    group_cols?: Array<{ name: string; label: string }>;
    tabs?: Array<{ key: string; label: string }>;
};

type Props = {
    panel: PanelMeta;
    nav: NavItemDef[];
    flash?: string;
    dashboards?: UserDashboard[];
    active?: UserDashboard | null;
    results?: WidgetResult[];
    catalog?: CatalogResource[];
};

export default function UserDashboards({
    panel,
    nav,
    flash,
    dashboards = [],
    active = null,
    results = [],
    catalog = [],
}: Props) {
    const [creating, setCreating] = useState(false);
    const [newName, setNewName] = useState('');
    const [newShared, setNewShared] = useState(false);
    const [addingWidget, setAddingWidget] = useState(false);
    const [wLabel, setWLabel] = useState('');
    const [wType, setWType] = useState<WidgetSpec['type']>('stat');
    const [wResource, setWResource] = useState(catalog[0]?.slug ?? '');
    const [wMetric, setWMetric] = useState<WidgetSpec['metric']>('count');
    const [wColumn, setWColumn] = useState('');
    const [wDateCol, setWDateCol] = useState('');
    const [wGroupBy, setWGroupBy] = useState('');
    const [wDays, setWDays] = useState(30);
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const selectedCatalog = catalog.find((c) => c.slug === wResource) ?? catalog[0];

    async function handleCreateDashboard() {
        if (!newName.trim() || busy) return;
        setBusy(true);
        setError(null);
        try {
            const res = await fetch(`${panel.prefix}/dashboards`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ name: newName.trim(), shared: newShared, widgets: [] }),
            });
            const data = await res.json();
            if (!res.ok) {
                setError(data.message || 'Could not create dashboard.');
                return;
            }
            setCreating(false);
            setNewName('');
            setNewShared(false);
            router.visit(`${panel.prefix}/dashboards?id=${data.id}`);
        } finally {
            setBusy(false);
        }
    }

    async function handleAddWidget() {
        if (!active || !wResource || busy) return;
        setBusy(true);
        setError(null);
        const spec: WidgetSpec = {
            id: `w_${Date.now()}`,
            label: wLabel.trim() || `${selectedCatalog?.label ?? wResource} (${wMetric})`,
            type: wType,
            resource: wResource,
            metric: wMetric,
            column: wMetric === 'count' ? '' : wColumn,
            date_column: wDateCol,
            interval: 'day',
            days: wDays,
            group_by: wGroupBy,
            width: wType === 'stat' ? 'half' : 'full',
        };
        try {
            const res = await fetch(`${panel.prefix}/dashboards/${active.id}`, {
                method: 'PUT',
                headers: asakaHeaders(true),
                body: JSON.stringify({
                    name: active.name,
                    shared: active.shared,
                    widgets: [...(active.widgets ?? []), spec],
                }),
            });
            const data = await res.json();
            if (!res.ok) {
                setError(data.message || 'Could not add widget.');
                return;
            }
            setAddingWidget(false);
            setWLabel('');
            router.reload();
        } finally {
            setBusy(false);
        }
    }

    async function handleToggleShare() {
        if (!active || !active.mine || busy) return;
        setBusy(true);
        try {
            await fetch(`${panel.prefix}/dashboards/${active.id}`, {
                method: 'PUT',
                headers: asakaHeaders(true),
                body: JSON.stringify({ name: active.name, shared: !active.shared, widgets: active.widgets }),
            });
            router.reload();
        } finally {
            setBusy(false);
        }
    }

    async function handleRemoveWidget(widgetId: string) {
        if (!active || !active.mine || busy) return;
        setBusy(true);
        try {
            await fetch(`${panel.prefix}/dashboards/${active.id}`, {
                method: 'PUT',
                headers: asakaHeaders(true),
                body: JSON.stringify({
                    name: active.name,
                    shared: active.shared,
                    widgets: (active.widgets ?? []).filter((w) => w.id !== widgetId),
                }),
            });
            router.reload();
        } finally {
            setBusy(false);
        }
    }

    async function handleDeleteDashboard() {
        if (!active || !active.mine || busy) return;
        setBusy(true);
        try {
            await fetch(`${panel.prefix}/dashboards/${active.id}`, {
                method: 'DELETE',
                headers: asakaHeaders(false),
            });
            router.visit(`${panel.prefix}/dashboards`);
        } finally {
            setBusy(false);
        }
    }

    return (
        <AdminLayout panel={panel} nav={nav} activeSlug="__dashboards" flash={flash}>
            <Head title={`Dashboards - ${panel.title}`} />
            <div className="space-y-6">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                        <h1 className="text-xl font-semibold text-slate-900 dark:text-white">Custom Dashboards</h1>
                        <p className="text-xs text-slate-500 dark:text-slate-400">
                            Build personal or tenant-shared dashboards. Every widget respects the viewer&apos;s own
                            permissions.
                        </p>
                    </div>
                    <div className="flex items-center gap-2">
                        <button
                            type="button"
                            onClick={() => setCreating((v) => !v)}
                            className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-cyan-700"
                        >
                            <Plus className="h-3.5 w-3.5" /> New Dashboard
                        </button>
                    </div>
                </div>

                {error && (
                    <div className="rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:border-rose-900/50 dark:bg-rose-950/30 dark:text-rose-300">
                        {error}
                    </div>
                )}

                {creating && (
                    <div className="rounded-xl border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900">
                        <div className="flex flex-wrap items-center gap-3">
                            <input
                                type="text"
                                value={newName}
                                onChange={(e) => setNewName(e.target.value)}
                                placeholder="Dashboard name (e.g. Weekly Sales)"
                                className="flex-1 rounded-lg border border-slate-300 px-3 py-1.5 text-sm dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                            />
                            <label className="inline-flex items-center gap-1.5 text-xs text-slate-600 dark:text-slate-300">
                                <input
                                    type="checkbox"
                                    checked={newShared}
                                    onChange={(e) => setNewShared(e.target.checked)}
                                />
                                Share with workspace
                            </label>
                            <button
                                type="button"
                                disabled={busy || !newName.trim()}
                                onClick={handleCreateDashboard}
                                className="rounded-lg bg-slate-900 px-3 py-1.5 text-xs font-medium text-white disabled:opacity-50 dark:bg-white dark:text-slate-900"
                            >
                                Create
                            </button>
                        </div>
                    </div>
                )}

                {dashboards.length > 0 && (
                    <div className="flex flex-wrap items-center gap-2 border-b border-slate-200 pb-3 dark:border-slate-800">
                        {dashboards.map((d) => (
                            <button
                                key={d.id}
                                type="button"
                                onClick={() => router.visit(`${panel.prefix}/dashboards?id=${d.id}`)}
                                className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition ${
                                    active?.id === d.id
                                        ? 'bg-cyan-600 text-white'
                                        : 'bg-slate-100 text-slate-700 hover:bg-slate-200 dark:bg-slate-800 dark:text-slate-300'
                                }`}
                            >
                                <BarChart3 className="h-3.5 w-3.5" />
                                <span>{d.name}</span>
                                {d.shared && <Share2 className="h-3 w-3 opacity-80" />}
                            </button>
                        ))}
                    </div>
                )}

                {active ? (
                    <div className="space-y-4">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                            <h2 className="text-base font-semibold text-slate-900 dark:text-white">{active.name}</h2>
                            {active.mine && (
                                <div className="flex items-center gap-2">
                                    <button
                                        type="button"
                                        onClick={() => setAddingWidget((v) => !v)}
                                        className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
                                    >
                                        <Plus className="h-3.5 w-3.5" /> Add Widget
                                    </button>
                                    <button
                                        type="button"
                                        onClick={handleToggleShare}
                                        className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
                                    >
                                        <Share2 className="h-3.5 w-3.5" /> {active.shared ? 'Shared' : 'Private'}
                                    </button>
                                    <button
                                        type="button"
                                        onClick={handleDeleteDashboard}
                                        className="inline-flex items-center gap-1 rounded-lg border border-rose-200 px-2.5 py-1 text-xs font-medium text-rose-600 hover:bg-rose-50 dark:border-rose-900/50 dark:text-rose-400"
                                    >
                                        <Trash2 className="h-3.5 w-3.5" /> Delete
                                    </button>
                                </div>
                            )}
                        </div>

                        {addingWidget && active.mine && (
                            <div className="grid grid-cols-1 gap-3 rounded-xl border border-slate-200 bg-white p-4 sm:grid-cols-3 dark:border-slate-800 dark:bg-slate-900">
                                <input
                                    type="text"
                                    value={wLabel}
                                    onChange={(e) => setWLabel(e.target.value)}
                                    placeholder="Widget label"
                                    className="rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                                />
                                <select
                                    value={wType}
                                    onChange={(e) => setWType(e.target.value as WidgetSpec['type'])}
                                    className="rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                                >
                                    <option value="stat">Number (Stat)</option>
                                    <option value="bar">Bar Breakdown</option>
                                    <option value="line">Line Over Time</option>
                                    <option value="table">Summary Table</option>
                                </select>
                                <select
                                    value={wResource}
                                    onChange={(e) => setWResource(e.target.value)}
                                    className="rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                                >
                                    {catalog.map((c) => (
                                        <option key={c.slug} value={c.slug}>
                                            {c.label}
                                        </option>
                                    ))}
                                </select>
                                <select
                                    value={wMetric}
                                    onChange={(e) => setWMetric(e.target.value as WidgetSpec['metric'])}
                                    className="rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                                >
                                    <option value="count">Count</option>
                                    <option value="sum">Sum</option>
                                    <option value="avg">Average</option>
                                    <option value="min">Minimum</option>
                                    <option value="max">Maximum</option>
                                </select>
                                {wMetric !== 'count' && (
                                    <select
                                        value={wColumn}
                                        onChange={(e) => setWColumn(e.target.value)}
                                        className="rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                                    >
                                        <option value="">Pick numeric column…</option>
                                        {(selectedCatalog?.numeric_cols ?? []).map((c) => (
                                            <option key={c.name} value={c.name}>
                                                {c.label}
                                            </option>
                                        ))}
                                    </select>
                                )}
                                {(wType === 'bar' || wType === 'table') && (
                                    <select
                                        value={wGroupBy}
                                        onChange={(e) => setWGroupBy(e.target.value)}
                                        className="rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                                    >
                                        <option value="">Group by column…</option>
                                        {(selectedCatalog?.group_cols ?? []).map((c) => (
                                            <option key={c.name} value={c.name}>
                                                {c.label}
                                            </option>
                                        ))}
                                    </select>
                                )}
                                {wType === 'line' && (
                                    <select
                                        value={wDateCol}
                                        onChange={(e) => setWDateCol(e.target.value)}
                                        className="rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                                    >
                                        <option value="">Date column…</option>
                                        {(selectedCatalog?.date_cols ?? []).map((c) => (
                                            <option key={c.name} value={c.name}>
                                                {c.label}
                                            </option>
                                        ))}
                                    </select>
                                )}
                                <input
                                    type="number"
                                    min={0}
                                    value={wDays}
                                    onChange={(e) => setWDays(Number(e.target.value))}
                                    placeholder="Last N days (0 = all)"
                                    className="rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                                />
                                <div className="flex justify-end sm:col-span-3">
                                    <button
                                        type="button"
                                        disabled={busy}
                                        onClick={handleAddWidget}
                                        className="rounded-lg bg-cyan-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-cyan-700"
                                    >
                                        Save Widget
                                    </button>
                                </div>
                            </div>
                        )}

                        <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                            {(results ?? []).map((r) => (
                                <div
                                    key={r.id}
                                    className={`rounded-xl border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900 ${
                                        r.width === 'full' ? 'md:col-span-2' : ''
                                    }`}
                                >
                                    <div className="mb-2 flex items-center justify-between">
                                        <h3 className="text-sm font-medium text-slate-700 dark:text-slate-200">
                                            {r.label}
                                        </h3>
                                        {active.mine && (
                                            <button
                                                type="button"
                                                onClick={() => handleRemoveWidget(r.id)}
                                                className="text-slate-400 hover:text-rose-500"
                                                aria-label={`Remove ${r.label}`}
                                            >
                                                <Trash2 className="h-3.5 w-3.5" />
                                            </button>
                                        )}
                                    </div>
                                    {r.hidden ? (
                                        <div className="flex items-center gap-2 py-4 text-xs text-slate-400">
                                            <Lock className="h-4 w-4" /> Hidden by your permissions
                                        </div>
                                    ) : r.error ? (
                                        <div className="py-4 text-xs text-rose-500">{r.error}</div>
                                    ) : r.type === 'stat' ? (
                                        <div className="flex items-baseline gap-3">
                                            <span className="text-2xl font-bold text-slate-900 dark:text-white">
                                                {r.currency ? `${r.currency} ` : ''}
                                                {(r.value ?? 0).toLocaleString()}
                                            </span>
                                            {r.previous !== undefined && (
                                                <span className="text-xs text-slate-500">
                                                    prev: {r.previous.toLocaleString()}
                                                </span>
                                            )}
                                        </div>
                                    ) : (
                                        <div className="space-y-1.5">
                                            {(r.series ?? []).length === 0 ? (
                                                <p className="text-xs text-slate-400">No data</p>
                                            ) : (
                                                (r.series ?? []).map((pt) => (
                                                    <div
                                                        key={pt.label}
                                                        className="flex items-center justify-between text-xs"
                                                    >
                                                        <span className="truncate text-slate-600 dark:text-slate-300">
                                                            {pt.label}
                                                        </span>
                                                        <span className="font-mono font-medium text-slate-900 dark:text-white">
                                                            {pt.value.toLocaleString()}
                                                        </span>
                                                    </div>
                                                ))
                                            )}
                                        </div>
                                    )}
                                </div>
                            ))}
                        </div>
                    </div>
                ) : (
                    <div className="rounded-xl border border-dashed border-slate-300 p-8 text-center text-sm text-slate-500 dark:border-slate-700 dark:text-slate-400">
                        No custom dashboards yet. Click <strong>New Dashboard</strong> to build one from your resources.
                    </div>
                )}
            </div>
        </AdminLayout>
    );
}
