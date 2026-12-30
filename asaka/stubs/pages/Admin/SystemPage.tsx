import { Head, Link, router } from '@inertiajs/react';
import { ArrowLeft, Loader2 } from 'lucide-react';
import { useState } from 'react';

import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import type { AsakaNotification } from '@/components/NotificationCenter';
import { asakaHeaders } from '@/lib/csrf';
import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';

type SystemAction = {
    name: string;
    label: string;
    tone?: string;
    confirm?: string;
    endpoint: string;
    body?: Record<string, unknown>;
    prompt?: string;
};

type SystemRow = {
    id: string;
    href?: string;
    cells: Record<string, string>;
    actions: SystemAction[];
};

type SystemView = {
    slug: string;
    title: string;
    description?: string;
    kind: 'list' | 'detail';
    back?: string;
    notice?: string;
    filters: { name: string; label: string; current: string; options: { value: string; label: string }[] }[];
    columns: { key: string; label: string }[];
    rows: SystemRow[];
    fields: { label: string; value: string }[];
    blocks: { label: string; value: string }[];
    actions: SystemAction[];
};

// The server sends the moments of this screen as RFC 3339 in UTC; the browser shows them in its own time zone.
const UTC_MOMENT = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$/;

const TONE: Record<string, string> = {
    emerald: 'bg-emerald-700 hover:bg-emerald-800',
    sky: 'bg-sky-700 hover:bg-sky-800',
    rose: 'bg-rose-600 hover:bg-rose-700',
    default: 'bg-cyan-700 hover:bg-cyan-800',
};

export default function SystemPage({
    panel,
    nav,
    system,
    active_slug,
    flash,
    notifications,
}: {
    panel: PanelMeta;
    nav: NavItemDef[];
    system: SystemView;
    active_slug: string;
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
}) {
    const { t } = useI18n();
    const fmt = useFormat();
    // The words of this screen come from the server in English; a translation
    // lives under 'sys:<English>' and is used only here.
    const tLabel = (text: string): string => {
        const key = `sys:${text}`;
        const translated = t(key);
        return translated === key ? text : translated;
    };
    const [busy, setBusy] = useState<string | null>(null);
    const [error, setError] = useState<string | null>(null);

    const run = async (action: SystemAction, key: string) => {
        if (action.confirm && !window.confirm(tLabel(action.confirm))) return;
        let body: Record<string, unknown> = { ...(action.body ?? {}) };
        if (action.prompt) {
            const raw = window.prompt(tLabel(action.prompt), '');
            if (raw === null) return;
            try {
                body = { ...body, value: JSON.parse(raw) };
            } catch {
                body = { ...body, value: raw };
            }
        }
        setBusy(key);
        setError(null);
        try {
            const res = await fetch(action.endpoint, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify(body),
            });
            if (res.ok) {
                router.reload();
                return;
            }
            const failure = await res.json().catch(() => ({}));
            setError(failure.error ? tLabel(failure.error) : t('sysActionFailed'));
        } finally {
            setBusy(null);
        }
    };

    const buttons = (actions: SystemAction[], keyPrefix: string) =>
        actions.length > 0 && (
            <div className="flex flex-wrap justify-end gap-2">
                {actions.map((act) => {
                    const key = `${keyPrefix}:${act.name}`;
                    return (
                        <button
                            key={act.name}
                            type="button"
                            disabled={busy !== null}
                            onClick={() => run(act, key)}
                            className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold text-white disabled:opacity-50 ${TONE[act.tone ?? 'default'] ?? TONE.default}`}
                        >
                            {busy === key && <Loader2 className="h-3 w-3 animate-spin" />}
                            {tLabel(act.label)}
                        </button>
                    );
                })}
            </div>
        );

    const moment = (value: string) => (UTC_MOMENT.test(value) ? fmt.dateTime(value) : value);

    const show = (key: string, value: string) =>
        (key === 'status' || key === 'value') && value
            ? tLabel(key === 'status' ? value.charAt(0).toUpperCase() + value.slice(1) : value)
            : moment(value);

    const hasActions = system.rows.some((r) => r.actions.length > 0);

    return (
        <AdminLayout
            panel={panel}
            nav={nav}
            activeSlug={active_slug}
            activeCluster="system"
            flash={flash}
            notifications={notifications}
        >
            <Head title={`${tLabel(system.title)} — ${panel.title}`} />

            <div className="space-y-6">
                <div>
                    {system.back && (
                        <Link
                            href={system.back}
                            className="mb-2 inline-flex items-center gap-1 text-xs font-semibold text-slate-500 hover:text-slate-700 dark:text-slate-400 dark:hover:text-slate-200"
                        >
                            <ArrowLeft className="h-3.5 w-3.5 rtl:rotate-180" />
                            {t('sysBack')}
                        </Link>
                    )}
                    <h1 className="text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
                        <bdi>{tLabel(system.title)}</bdi>
                    </h1>
                    {system.description && (
                        <p className="mt-1 text-sm text-slate-500 dark:text-slate-400">
                            <bdi>{tLabel(system.description)}</bdi>
                        </p>
                    )}
                </div>

                {system.notice && (
                    <p className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-200">
                        {tLabel(system.notice)}
                    </p>
                )}
                {error && (
                    <p
                        role="alert"
                        className="rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-sm text-rose-800 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-200"
                    >
                        <bdi>{error}</bdi>
                    </p>
                )}

                {system.kind === 'list' &&
                    system.filters.map((f) => (
                        <label
                            key={f.name}
                            className="flex items-center gap-2 text-sm text-slate-600 dark:text-slate-300"
                        >
                            <span>{tLabel(f.label)}</span>
                            <select
                                value={f.current}
                                onChange={(e) =>
                                    router.get(
                                        `${panel.prefix}/system/${system.slug}`,
                                        e.target.value ? { [f.name]: e.target.value } : {},
                                    )
                                }
                                className="rounded-lg border border-slate-200 bg-white px-2 py-1 text-sm dark:border-slate-700 dark:bg-slate-900"
                            >
                                {f.options.map((o) => (
                                    <option key={o.value} value={o.value}>
                                        {tLabel(o.label)}
                                    </option>
                                ))}
                            </select>
                        </label>
                    ))}

                {system.kind === 'detail' && (
                    <div className="space-y-4">
                        <dl className="grid gap-3 rounded-2xl border border-slate-200 bg-white p-5 sm:grid-cols-2 dark:border-slate-800 dark:bg-slate-900">
                            {system.fields.map((f) => (
                                <div key={f.label}>
                                    <dt className="text-xs font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400">
                                        {tLabel(f.label)}
                                    </dt>
                                    <dd className="mt-0.5 break-all text-sm text-slate-900 dark:text-slate-100">
                                        <bdi>
                                            {f.label === 'Status' ? show('status', f.value) : moment(f.value) || '—'}
                                        </bdi>
                                    </dd>
                                </div>
                            ))}
                        </dl>
                        {buttons(system.actions, 'detail')}
                        {system.blocks.map((b) => (
                            <div key={b.label}>
                                <h2 className="mb-1 text-sm font-semibold text-slate-700 dark:text-slate-200">
                                    {tLabel(b.label)}
                                </h2>
                                <pre
                                    dir="ltr"
                                    className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-xl border border-slate-200 bg-slate-50 p-3 text-xs text-slate-800 dark:border-slate-800 dark:bg-slate-950 dark:text-slate-200"
                                >
                                    {b.value}
                                </pre>
                            </div>
                        ))}
                        {system.rows.length > 0 && (
                            <h2 className="text-sm font-semibold text-slate-700 dark:text-slate-200">
                                {t('sysSteps')}
                            </h2>
                        )}
                    </div>
                )}

                {(system.kind === 'list' || system.rows.length > 0) && (
                    <div className="overflow-x-auto rounded-[var(--asaka-table-radius,8px)] border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
                        <table className="min-w-full text-[length:var(--asaka-table-font-size,14px)] [&_th]:px-[var(--asaka-table-px,12px)] [&_th]:py-[var(--asaka-table-py,8px)] [&_td]:px-[var(--asaka-table-px,12px)] [&_td]:py-[var(--asaka-table-py,8px)]">
                            <thead className="bg-slate-50 text-start text-[length:var(--asaka-table-header-font-size,12px)] uppercase tracking-wider text-slate-500 dark:bg-slate-800/60 dark:text-slate-400">
                                <tr>
                                    {system.columns.map((c) => (
                                        <th key={c.key} className="px-4 py-2.5 text-start font-semibold">
                                            {tLabel(c.label)}
                                        </th>
                                    ))}
                                    {hasActions && <th className="px-4 py-2.5" />}
                                </tr>
                            </thead>
                            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                                {system.rows.length === 0 && (
                                    <tr>
                                        <td
                                            colSpan={system.columns.length + 1}
                                            className="px-4 !py-8 text-center text-slate-500 dark:text-slate-400"
                                        >
                                            {t('sysEmpty')}
                                        </td>
                                    </tr>
                                )}
                                {system.rows.map((row) => (
                                    <tr key={row.id}>
                                        {system.columns.map((c, i) => (
                                            <td
                                                key={c.key}
                                                className="px-4 py-2.5 align-top text-slate-700 dark:text-slate-200"
                                            >
                                                {i === 0 && row.href ? (
                                                    <Link
                                                        href={row.href}
                                                        className="font-medium text-cyan-700 hover:underline dark:text-cyan-400"
                                                    >
                                                        <bdi>{show(c.key, row.cells[c.key])}</bdi>
                                                    </Link>
                                                ) : (
                                                    <bdi>{show(c.key, row.cells[c.key])}</bdi>
                                                )}
                                            </td>
                                        ))}
                                        {hasActions && (
                                            <td className="px-4 py-2.5 align-top">{buttons(row.actions, row.id)}</td>
                                        )}
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </div>
        </AdminLayout>
    );
}
