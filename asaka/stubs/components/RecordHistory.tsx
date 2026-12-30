import { router } from '@inertiajs/react';
import { useEffect, useRef, useState } from 'react';
import { asakaHeaders } from '@/lib/csrf';
import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';
import { useDialogFocus } from '@/lib/useDialogFocus';

type Change = { column: string; label: string; old: unknown; new: unknown; restorable: boolean };
type Entry = {
    id: number;
    action: string;
    summary: string;
    created_at: string;
    channel?: string;
    source_detail?: string;
    request_id?: string;
    actor_id?: string;
    actor_name?: string;
    changes: Change[];
    restorable: boolean;
    reason: string;
};

const CHANNELS = [
    { key: '', label: 'All' },
    { key: 'ui', label: 'UI' },
    { key: 'api', label: 'API' },
    { key: 'mcp', label: 'MCP' },
    { key: 'csv_import', label: 'CSV' },
    { key: 'job', label: 'Job' },
    { key: 'approval', label: 'Approval' },
];
type Conflict = { column: string; label: string; current: unknown; will_restore: unknown };

export function historyValue(value: unknown): string {
    return value == null ? '—' : typeof value === 'object' ? JSON.stringify(value) : String(value as string);
}

const button =
    'rounded-lg border border-slate-300 px-3 py-2 text-sm font-semibold text-slate-700 hover:bg-slate-50 focus-visible:ring-2 focus-visible:ring-cyan-500 disabled:opacity-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800';

export default function RecordHistory({ endpoint, version }: { endpoint: string; version: string }) {
    const { t, tLabel } = useI18n();
    const fmt = useFormat();
    const [entries, setEntries] = useState<Entry[]>([]);
    const [channel, setChannel] = useState('');
    const nextPage = useRef(2);
    const [more, setMore] = useState(false);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const [selected, setSelected] = useState<Entry | null>(null);
    const [conflicts, setConflicts] = useState<Conflict[]>([]);
    const lock = useRef(false);
    const close = () => {
        if (!lock.current) {
            setSelected(null);
            setConflicts([]);
        }
    };
    const dialog = useDialogFocus(!!selected, close);

    useEffect(() => {
        const controller = new AbortController();
        nextPage.current = 2;
        setEntries([]);
        setMore(false);
        setError('');
        setBusy(true);
        setSelected(null);
        setConflicts([]);
        const qs = channel ? `?page=1&channel=${encodeURIComponent(channel)}` : '?page=1';
        fetch(`${endpoint}${qs}`, { headers: asakaHeaders(), signal: controller.signal })
            .then(async (res) => {
                if (!res.ok) throw new Error();
                return res.json();
            })
            .then((body) => {
                setEntries(body.data);
                setMore(body.has_more);
            })
            .catch(() => {
                if (!controller.signal.aborted) setError(t('historyFailed'));
            })
            .finally(() => {
                if (!controller.signal.aborted) setBusy(false);
            });
        return () => controller.abort();
    }, [endpoint, version, channel, t]);

    const loadMore = async () => {
        if (lock.current) return;
        lock.current = true;
        setBusy(true);
        setError('');
        try {
            const next = nextPage.current;
            const res = await fetch(`${endpoint}?page=${next}`, { headers: asakaHeaders() });
            if (!res.ok) throw new Error();
            const body = await res.json();
            setEntries((current) => [...current, ...body.data]);
            nextPage.current++;
            setMore(body.has_more);
        } catch {
            setError(t('historyFailed'));
        } finally {
            lock.current = false;
            setBusy(false);
        }
    };

    const restore = async (force: boolean) => {
        if (!selected || lock.current) return;
        lock.current = true;
        setBusy(true);
        setError('');
        try {
            const res = await fetch(`${endpoint}/${selected.id}/restore`, {
                method: 'POST',
                headers: asakaHeaders(),
                body: JSON.stringify({ expected_version: version, force }),
            });
            const body = await res.json();
            if (res.status === 409 && Array.isArray(body.conflicts)) {
                setConflicts(body.conflicts);
                return;
            }
            if (!res.ok) {
                setError(
                    body.reason ?? body.message ?? (Object.values(body.errors ?? {}).join(' ') || t('historyFailed')),
                );
                return;
            }
            setSelected(null);
            router.reload();
        } catch {
            setError(t('historyFailed'));
        } finally {
            lock.current = false;
            setBusy(false);
        }
    };

    return (
        <details
            id="history"
            className="rounded-xl border border-slate-200 bg-white p-5 text-slate-900 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-100"
            open={typeof window !== 'undefined' && window.location.hash === '#history'}
        >
            <summary className="cursor-pointer font-semibold focus-visible:ring-2 focus-visible:ring-cyan-500">
                {t('history')}
            </summary>
            <div className="mt-3 flex flex-wrap gap-1.5" role="group" aria-label="Channel filter">
                {CHANNELS.map((ch) => (
                    <button
                        key={ch.key || 'all'}
                        type="button"
                        aria-pressed={channel === ch.key}
                        onClick={() => setChannel(ch.key)}
                        className={`rounded-full px-2.5 py-0.5 text-xs font-medium transition ${
                            channel === ch.key
                                ? 'bg-cyan-700 text-white'
                                : 'border border-slate-300 text-slate-600 hover:bg-slate-100 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800'
                        }`}
                    >
                        {ch.label}
                    </button>
                ))}
            </div>
            {error && (
                <p role="alert" className="mt-3 text-rose-700 dark:text-rose-400">
                    {error}
                </p>
            )}
            <div aria-busy={busy} className="mt-4 space-y-4">
                {!busy && entries.length === 0 && <p>{t('historyEmpty')}</p>}
                {entries.map((entry) => (
                    <article key={entry.id} className="space-y-2 border-b border-slate-200 pb-4 dark:border-slate-700">
                        <p className="flex flex-wrap items-center gap-2">
                            <time dateTime={entry.created_at}>{fmt.dateTime(entry.created_at)}</time>
                            {entry.channel && (
                                <span className="rounded bg-slate-100 px-1.5 py-0.5 text-xs font-semibold text-slate-700 dark:bg-slate-800 dark:text-slate-200">
                                    {entry.channel}
                                </span>
                            )}
                            {entry.actor_name && (
                                <span className="text-xs text-slate-500 dark:text-slate-400">
                                    by {entry.actor_name}
                                </span>
                            )}
                            {entry.source_detail && (
                                <span className="text-xs text-slate-500 dark:text-slate-400">
                                    ({entry.source_detail})
                                </span>
                            )}
                            <span>· {entry.summary}</span>
                        </p>
                        <ul className="space-y-1 text-sm">
                            {entry.changes.map((c) => (
                                <li key={c.column}>
                                    {tLabel(c.label)}: <bdi>{historyValue(c.old)}</bdi> →{' '}
                                    <bdi>{historyValue(c.new)}</bdi>
                                </li>
                            ))}
                        </ul>
                        {entry.restorable ? (
                            <button
                                type="button"
                                className={button}
                                disabled={busy}
                                onClick={() => {
                                    setSelected(entry);
                                    setConflicts([]);
                                    setError('');
                                }}
                            >
                                {t('historyRestore')}
                            </button>
                        ) : (
                            <p className="text-sm">{entry.reason}</p>
                        )}
                    </article>
                ))}
                {more && (
                    <button type="button" className={button} disabled={busy} onClick={loadMore}>
                        {t('historyMore')}
                    </button>
                )}
            </div>
            {selected && (
                <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
                    <div
                        ref={dialog}
                        role="dialog"
                        aria-modal="true"
                        aria-labelledby="history-confirm"
                        tabIndex={-1}
                        className="max-h-[85vh] w-full max-w-lg space-y-4 overflow-auto rounded-xl bg-white p-6 text-slate-900 shadow-xl dark:bg-slate-900 dark:text-slate-100"
                    >
                        <h2 id="history-confirm" className="text-lg font-semibold">
                            {t('historyConfirm')}
                        </h2>
                        <ul>
                            {selected.changes
                                .filter((c) => c.restorable)
                                .map((c) => (
                                    <li key={c.column}>
                                        {tLabel(c.label)}: <bdi>{historyValue(c.old)}</bdi>
                                    </li>
                                ))}
                        </ul>
                        {selected.changes.some((c) => !c.restorable) && (
                            <>
                                <h3 className="font-semibold">{t('historySkipped')}</h3>
                                <ul>
                                    {selected.changes
                                        .filter((c) => !c.restorable)
                                        .map((c) => (
                                            <li key={c.column}>{tLabel(c.label)}</li>
                                        ))}
                                </ul>
                            </>
                        )}
                        {conflicts.length > 0 && (
                            <>
                                <h3 className="font-semibold">{t('historyConflicts')}</h3>
                                <ul>
                                    {conflicts.map((c) => (
                                        <li key={c.column}>
                                            {tLabel(c.label)}: <bdi>{historyValue(c.current)}</bdi> →{' '}
                                            <bdi>{historyValue(c.will_restore)}</bdi>
                                        </li>
                                    ))}
                                </ul>
                            </>
                        )}
                        {error && (
                            <p role="alert" className="text-rose-700 dark:text-rose-400">
                                {error}
                            </p>
                        )}
                        <div className="flex flex-wrap gap-2">
                            <button type="button" className={button} disabled={busy} onClick={close}>
                                {t('cancel')}
                            </button>
                            <button
                                type="button"
                                className={button}
                                disabled={busy}
                                onClick={() => restore(conflicts.length > 0)}
                            >
                                {t(conflicts.length > 0 ? 'historyForce' : 'historyRestore')}
                            </button>
                        </div>
                    </div>
                </div>
            )}
        </details>
    );
}
