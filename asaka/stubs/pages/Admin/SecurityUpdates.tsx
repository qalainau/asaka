import { useState } from 'react';
import { Head, router } from '@inertiajs/react';
import AdminLayout, { type PanelMeta, type NavItemDef } from '@/components/AdminLayout';
import { useI18n } from '@/lib/i18n';
type Finding = {
    id: string;
    aliases: string[];
    summary: string;
    module: string;
    installed: string;
    fixed: string;
    url: string;
    command: string;
};
type Result = {
    status: string;
    checked_at: string | null;
    findings: Finding[];
    notes: string[];
    error: string;
    go_version: string;
    asaka_version: string;
    newer_asaka: string;
};
export default function SecurityUpdates({
    panel,
    nav,
    security: s,
}: {
    panel: PanelMeta;
    nav: NavItemDef[];
    security: Result;
}) {
    const { t, lang } = useI18n();
    const [busy, setBusy] = useState(false);
    const secondary =
        'inline-flex items-center rounded-lg border border-slate-200 bg-white px-3 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800';
    return (
        <AdminLayout panel={panel} nav={nav} activeSlug="system/security" activeCluster="system">
            <Head title={t('secTitle')} />
            <div className="space-y-4 rounded-2xl border border-slate-200 bg-white p-5 text-slate-900 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-100">
                <h1 className="text-2xl font-bold">{t('secTitle')}</h1>
                <p>{t('secCaveat')}</p>
                <dl className="grid gap-4 sm:grid-cols-2">
                    {[
                        ['secGo', s.go_version || '—'],
                        ['secAsaka', s.asaka_version || '—'],
                        ['secChecked', s.checked_at ? new Date(s.checked_at).toLocaleString(lang) : '—'],
                        ['secStatus', t('secStatus_' + s.status)],
                    ].map(([key, value]) => (
                        <div key={key}>
                            <dt className="font-semibold">{t(key)}</dt>
                            <dd>{value}</dd>
                        </div>
                    ))}
                </dl>
                {s.error && <p role="alert">{s.error}</p>}
                <button
                    className={secondary}
                    disabled={busy}
                    onClick={() =>
                        router.post(
                            panel.prefix + '/system/security/check',
                            {},
                            { onStart: () => setBusy(true), onFinish: () => setBusy(false) },
                        )
                    }
                >
                    {t('secCheck')}
                </button>
                {(s.findings ?? []).length > 0 ? (
                    <>
                        <div className="overflow-x-auto">
                            <table className="w-full text-start text-sm">
                                <thead>
                                    <tr>
                                        {['secID', 'secModule', 'secInstalled', 'secFixed', 'secSummary'].map((k) => (
                                            <th className="p-2 text-start" key={k}>
                                                {t(k)}
                                            </th>
                                        ))}
                                    </tr>
                                </thead>
                                <tbody>
                                    {(s.findings ?? []).map((f) => (
                                        <tr key={f.id + f.module}>
                                            <td className="p-2">
                                                <a href={f.url} className="underline">
                                                    {f.id}
                                                </a>{' '}
                                                {(f.aliases ?? []).join(', ')}
                                            </td>
                                            <td className="p-2">{f.module === 'stdlib' ? t('secStdlib') : f.module}</td>
                                            <td className="p-2">{f.installed}</td>
                                            <td className="p-2">{f.fixed}</td>
                                            <td className="p-2">{f.summary}</td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                        {(s.findings ?? [])
                            .filter((f) => f.command)
                            .map((f) => (
                                <div key={f.id + f.module} className="flex gap-3">
                                    <code>{f.command}</code>
                                    <button
                                        className={secondary}
                                        aria-label={t('secCopy') + ': ' + f.command}
                                        onClick={() => navigator.clipboard.writeText(f.command)}
                                    >
                                        {t('secCopy')}
                                    </button>
                                </div>
                            ))}
                        <p>{t('secRebuild')}</p>
                    </>
                ) : (
                    s.status === 'ok' && (
                        <p className="rounded-lg bg-emerald-50 p-3 text-sm text-emerald-800 dark:bg-emerald-950 dark:text-emerald-200">
                            {t('secOK')}
                        </p>
                    )
                )}
                {s.newer_asaka && <p>{t('secNewer', { version: s.newer_asaka })}</p>}
                {(s.notes ?? []).map((note, i) => (
                    <p key={i}>{note}</p>
                ))}
            </div>
        </AdminLayout>
    );
}
