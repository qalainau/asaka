import {
    AlertTriangle,
    Bell,
    Check,
    CheckCheck,
    CheckCircle2,
    ExternalLink,
    Info,
    Trash2,
    X,
    XCircle,
} from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { createPortal } from 'react-dom';

import { useDialogFocus } from '@/lib/useDialogFocus';
import { asakaHeaders } from '@/lib/csrf';
import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';

export type AsakaNotificationAction = {
    label: string;
    url: string;
    tone?: string;
    open_in_new_tab?: boolean;
};

export type AsakaNotification = {
    id?: number;
    title: string;
    body?: string;
    tone: 'success' | 'warning' | 'danger' | 'info' | string;
    icon?: string;
    duration_ms?: number;
    actions?: AsakaNotificationAction[];
    read_at?: string | null;
    created_at?: string;
};

const TONE_STYLES: Record<string, { border: string; iconBg: string; text: string }> = {
    success: {
        border: 'border-emerald-500/30',
        iconBg: 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-400',
        text: 'text-emerald-700 dark:text-emerald-300',
    },
    warning: {
        border: 'border-amber-500/30',
        iconBg: 'bg-amber-500/15 text-amber-700 dark:text-amber-400',
        text: 'text-amber-800 dark:text-amber-300',
    },
    danger: {
        border: 'border-rose-500/30',
        iconBg: 'bg-rose-500/15 text-rose-600 dark:text-rose-400',
        text: 'text-rose-700 dark:text-rose-300',
    },
    info: {
        border: 'border-sky-500/30',
        iconBg: 'bg-sky-500/15 text-sky-700 dark:text-sky-400',
        text: 'text-sky-700 dark:text-sky-300',
    },
};

function ToneIcon({ tone }: { tone: string }) {
    switch (tone) {
        case 'success':
            return <CheckCircle2 className="h-4 w-4" />;
        case 'warning':
            return <AlertTriangle className="h-4 w-4" />;
        case 'danger':
            return <XCircle className="h-4 w-4" />;
        default:
            return <Info className="h-4 w-4" />;
    }
}

export function ToastStack({
    notifications,
    flash,
}: {
    notifications?: AsakaNotification[] | null;
    flash?: string | null;
}) {
    const { t, tLabel } = useI18n();
    const [items, setItems] = useState<(AsakaNotification & { _key: string })[]>([]);

    useEffect(() => {
        const incoming: (AsakaNotification & { _key: string })[] = [];
        if (notifications && notifications.length > 0) {
            notifications.forEach((n, idx) => {
                incoming.push({ ...n, _key: `${Date.now()}-${idx}-${n.title}` });
            });
        } else if (flash) {
            incoming.push({
                title: flash,
                tone: 'success',
                duration_ms: 4000,
                _key: `${Date.now()}-flash-${flash}`,
            });
        }
        if (incoming.length === 0) return;
        setItems((prev) => [...prev, ...incoming]);

        const timers = incoming.map((item) => {
            const ms = item.duration_ms ?? 4500;
            if (ms <= 0) return null;
            return window.setTimeout(() => {
                setItems((prev) => prev.filter((x) => x._key !== item._key));
            }, ms);
        });
        return () => {
            timers.forEach((t) => {
                if (t) window.clearTimeout(t);
            });
        };
    }, [notifications, flash]);

    if (items.length === 0) return null;

    return (
        <div className="pointer-events-none fixed end-4 top-4 z-50 flex w-full max-w-sm flex-col gap-2">
            {items.map((item) => {
                const st = TONE_STYLES[item.tone] ?? TONE_STYLES.info;
                return (
                    <div
                        key={item._key}
                        className={`pointer-events-auto flex items-start gap-3 rounded-xl border bg-white/95 p-3.5 shadow-lg backdrop-blur dark:bg-slate-900/95 ${st.border}`}
                    >
                        <div
                            className={`mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-lg ${st.iconBg}`}
                        >
                            <ToneIcon tone={item.tone} />
                        </div>
                        <div className="min-w-0 flex-1">
                            <p dir="auto" className="text-sm font-semibold text-slate-900 dark:text-white">
                                {tLabel(item.title)}
                            </p>
                            {item.body && (
                                <p dir="auto" className="mt-0.5 text-xs text-slate-600 dark:text-slate-300">
                                    {tLabel(item.body)}
                                </p>
                            )}
                            {item.actions && item.actions.length > 0 && (
                                <div className="mt-2 flex flex-wrap gap-2">
                                    {item.actions.map((act, i) => (
                                        <a
                                            key={i}
                                            href={act.url}
                                            target={act.open_in_new_tab ? '_blank' : undefined}
                                            rel={act.open_in_new_tab ? 'noreferrer' : undefined}
                                            className={`inline-flex items-center gap-1 text-xs font-medium underline-offset-2 hover:underline ${st.text}`}
                                        >
                                            {tLabel(act.label)}
                                            {act.open_in_new_tab && <ExternalLink className="h-3 w-3" />}
                                        </a>
                                    ))}
                                </div>
                            )}
                        </div>
                        <button
                            aria-label={t('close')}
                            type="button"
                            onClick={() => setItems((prev) => prev.filter((x) => x._key !== item._key))}
                            className="rounded-md p-1 text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                        >
                            <X className="h-3.5 w-3.5" />
                        </button>
                    </div>
                );
            })}
        </div>
    );
}

// The notifications stream is the page's one long-lived connection, so a page that
// wants to hear about the saves of a record asks that stream for them (?watch=)
// instead of opening a second one. A browser keeps only a few connections to one
// host over HTTP/1.1, and a held stream per tab would leave a save without one.
let watched = '';
let watchedClient = '';
const WATCH_EVENT = 'asaka:watch-record';

export const RECORD_SAVED_EVENT = 'asaka:record-saved';
export const PAGE_SAVED_EVENT = 'asaka:page-saved';
export const PRESENCE_EVENT = 'asaka:presence';
export const COMMENT_EVENT = 'asaka:comment';
export const COLLAB_DOC_EVENT = 'asaka:collab-doc';

export type RecordSaved = { resource: string; key: string; version: string; client?: string };
export type PageSaved = { target: string; client?: string };

// watchRecord asks for the saves and live collaboration events of one record or
// custom page until the returned function is called.
export function watchRecord(resourceOrTarget: string, key?: string | number, clientId = ''): () => void {
    const nextWatch = key !== undefined ? `${resourceOrTarget}/${key}` : resourceOrTarget;
    watched = nextWatch;
    watchedClient = clientId;
    window.dispatchEvent(new Event(WATCH_EVENT));
    return () => {
        if (watched === nextWatch && watchedClient === clientId) {
            watched = '';
            watchedClient = '';
            window.dispatchEvent(new Event(WATCH_EVENT));
        }
    };
}

export function NotificationBell({ prefix }: { prefix: string }) {
    const { t, tLabel } = useI18n();
    const fmt = useFormat();
    const [open, setOpen] = useState(false);
    const dialogTitleId = useId();
    const dialogRef = useDialogFocus(open, () => setOpen(false));
    const [items, setItems] = useState<AsakaNotification[]>([]);
    const [unread, setUnread] = useState(0);
    const [loading, setLoading] = useState(false);
    const [liveToasts, setLiveToasts] = useState<(AsakaNotification & { _key: string })[]>([]);
    const toastTimersRef = useRef<number[]>([]);
    const seenIdsRef = useRef<Set<number>>(new Set());
    const [watch, setWatch] = useState(watched);
    const [watchClient, setWatchClient] = useState(watchedClient);

    useEffect(() => {
        const sync = () => {
            setWatch(watched);
            setWatchClient(watchedClient);
        };
        window.addEventListener(WATCH_EVENT, sync);
        sync();
        return () => window.removeEventListener(WATCH_EVENT, sync);
    }, []);

    const fetchNotifications = useCallback(async () => {
        setLoading(true);
        try {
            const res = await fetch(`${prefix}/notifications`, {
                headers: { Accept: 'application/json' },
            });
            if (res.ok) {
                const data = await res.json();
                const list: AsakaNotification[] = data.notifications ?? [];
                seenIdsRef.current = new Set(list.map((n) => n.id).filter((id): id is number => id != null));
                setItems(list);
                setUnread(data.unread_count ?? 0);
            }
        } catch {
            // ignore network hiccups
        } finally {
            setLoading(false);
        }
    }, [prefix]);

    useEffect(() => {
        fetchNotifications();
    }, [fetchNotifications]);

    useEffect(() => {
        if (typeof EventSource === 'undefined') return;

        const query = watch
            ? `?watch=${encodeURIComponent(watch)}${watchClient ? `&client=${encodeURIComponent(watchClient)}` : ''}`
            : '';
        const es = new EventSource(`${prefix}/notifications/stream${query}`);
        let lastSavedSig = '';
        const onRecordSaved = (event: MessageEvent) => {
            try {
                const detail = JSON.parse(event.data) as RecordSaved;
                const sig = `${detail.resource}/${detail.key}@${detail.version}:${detail.client ?? ''}`;
                if (sig === lastSavedSig) return;
                lastSavedSig = sig;
                window.dispatchEvent(new CustomEvent<RecordSaved>(RECORD_SAVED_EVENT, { detail }));
            } catch {
                // an event that cannot be read says nothing
            }
        };
        const forwardEvent = (domEvent: string) => (event: MessageEvent) => {
            try {
                window.dispatchEvent(new CustomEvent(domEvent, { detail: JSON.parse(event.data) }));
            } catch {
                // ignore malformed payload
            }
        };
        const onPageSaved = forwardEvent(PAGE_SAVED_EVENT);
        const onPresence = forwardEvent(PRESENCE_EVENT);
        const onComment = forwardEvent(COMMENT_EVENT);
        const onCollabDoc = forwardEvent(COLLAB_DOC_EVENT);
        const onNotification = (event: MessageEvent) => {
            let incoming: AsakaNotification;
            try {
                incoming = JSON.parse(event.data) as AsakaNotification;
            } catch {
                return;
            }
            if (!incoming || !incoming.title) return;

            if (incoming.id != null) {
                if (seenIdsRef.current.has(incoming.id)) {
                    return;
                }
                seenIdsRef.current.add(incoming.id);
            }

            setItems((prev) => [incoming, ...prev]);
            if (!incoming.read_at) {
                setUnread((u) => u + 1);
            }

            const key = `${Date.now()}-${Math.random().toString(36).slice(2)}-${incoming.id ?? incoming.title}`;
            setLiveToasts((prev) => [...prev, { ...incoming, _key: key }]);
            const timer = window.setTimeout(() => {
                setLiveToasts((prev) => prev.filter((t) => t._key !== key));
            }, 5000);
            toastTimersRef.current.push(timer);
        };

        es.addEventListener('notification', onNotification as EventListener);
        es.addEventListener('record-saved', onRecordSaved as EventListener);
        es.addEventListener('collab-saved', onRecordSaved as EventListener);
        es.addEventListener('page-saved', onPageSaved as EventListener);
        es.addEventListener('presence', onPresence as EventListener);
        es.addEventListener('comment', onComment as EventListener);
        es.addEventListener('collab-doc', onCollabDoc as EventListener);

        return () => {
            es.removeEventListener('notification', onNotification as EventListener);
            es.removeEventListener('record-saved', onRecordSaved as EventListener);
            es.removeEventListener('collab-saved', onRecordSaved as EventListener);
            es.removeEventListener('page-saved', onPageSaved as EventListener);
            es.removeEventListener('presence', onPresence as EventListener);
            es.removeEventListener('comment', onComment as EventListener);
            es.removeEventListener('collab-doc', onCollabDoc as EventListener);
            es.close();
            toastTimersRef.current.forEach((t) => window.clearTimeout(t));
            toastTimersRef.current = [];
        };
    }, [prefix, watch, watchClient]);

    const markRead = async (id: number) => {
        await fetch(`${prefix}/notifications/${id}/read`, { method: 'POST', headers: asakaHeaders(false) });
        setItems((prev) => prev.map((n) => (n.id === id ? { ...n, read_at: new Date().toISOString() } : n)));
        setUnread((u) => Math.max(0, u - 1));
    };

    const markAllRead = async () => {
        await fetch(`${prefix}/notifications/read-all`, { method: 'POST', headers: asakaHeaders(false) });
        setItems((prev) => prev.map((n) => ({ ...n, read_at: n.read_at ?? new Date().toISOString() })));
        setUnread(0);
    };

    const removeItem = async (id: number) => {
        await fetch(`${prefix}/notifications/${id}`, { method: 'DELETE', headers: asakaHeaders(false) });
        setItems((prev) => prev.filter((n) => n.id !== id));
        fetchNotifications();
    };

    return (
        <>
            <button
                type="button"
                onClick={() => {
                    setOpen(true);
                    fetchNotifications();
                }}
                className="relative inline-flex h-8 w-8 items-center justify-center rounded-lg border border-slate-200 bg-white text-slate-600 transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                title={t('bellTitle')}
                aria-label={`${t('bellTitle')}${unread > 0 ? ` ${unread > 99 ? '99+' : unread}` : ''}`}
            >
                <Bell className="h-4 w-4" />
                {unread > 0 && (
                    <span className="absolute -end-1 -top-1 flex h-4 min-w-4 items-center justify-center rounded-full bg-rose-600 px-1 text-[10px] font-bold text-white">
                        {unread > 99 ? '99+' : unread}
                    </span>
                )}
            </button>

            {open &&
                typeof document !== 'undefined' &&
                createPortal(
                    <div
                        className="fixed inset-0 z-50 flex justify-end bg-slate-950/40 backdrop-blur-xs"
                        onClick={() => setOpen(false)}
                    >
                        <div
                            ref={dialogRef}
                            role="dialog"
                            aria-modal="true"
                            aria-labelledby={dialogTitleId}
                            tabIndex={-1}
                            className="flex h-full w-full max-w-md flex-col bg-white shadow-2xl dark:bg-slate-900"
                            onClick={(e) => e.stopPropagation()}
                        >
                            <div className="flex items-center justify-between border-b border-slate-200 px-5 py-4 dark:border-slate-800">
                                <div className="flex items-center gap-2">
                                    <Bell className="h-4 w-4 text-cyan-700 dark:text-cyan-400" />
                                    <h3
                                        id={dialogTitleId}
                                        className="text-sm font-semibold text-slate-900 dark:text-white"
                                    >
                                        {t('bellTitle')}
                                    </h3>
                                    {unread > 0 && (
                                        <span className="rounded-full bg-rose-500/15 px-2 py-0.5 text-xs font-semibold text-rose-600 dark:text-rose-400">
                                            {t('bellUnread').replace(':count', String(unread))}
                                        </span>
                                    )}
                                </div>
                                <div className="flex items-center gap-1.5">
                                    {unread > 0 && (
                                        <button
                                            type="button"
                                            onClick={markAllRead}
                                            className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-cyan-700 hover:bg-cyan-50 dark:text-cyan-400 dark:hover:bg-slate-800"
                                        >
                                            <CheckCheck className="h-3.5 w-3.5" />
                                            {t('bellMarkAllRead')}
                                        </button>
                                    )}
                                    <button
                                        type="button"
                                        onClick={() => setOpen(false)}
                                        aria-label={t('bellClose')}
                                        className="rounded-md p-1.5 text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                                    >
                                        <X className="h-4 w-4" />
                                    </button>
                                </div>
                            </div>

                            <div className="flex-1 overflow-y-auto p-4">
                                {loading && items.length === 0 ? (
                                    <p className="py-10 text-center text-xs text-slate-500 dark:text-slate-400">
                                        {t('bellLoading')}
                                    </p>
                                ) : items.length === 0 ? (
                                    <div className="py-12 text-center">
                                        <Bell className="mx-auto h-8 w-8 text-slate-300 dark:text-slate-700" />
                                        <p className="mt-2 text-sm font-medium text-slate-500 dark:text-slate-400">
                                            {t('bellEmpty')}
                                        </p>
                                    </div>
                                ) : (
                                    <div className="space-y-2.5">
                                        {items.map((n, idx) => {
                                            const st = TONE_STYLES[n.tone] ?? TONE_STYLES.info;
                                            const isUnread = !n.read_at;
                                            return (
                                                <div
                                                    key={n.id ?? `${idx}-${n.title}`}
                                                    className={`rounded-xl border p-3.5 transition ${
                                                        isUnread
                                                            ? 'border-cyan-500/30 bg-cyan-50/40 dark:bg-cyan-950/20'
                                                            : 'border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900'
                                                    }`}
                                                >
                                                    <div className="flex items-start gap-3">
                                                        <div
                                                            className={`mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-lg ${st.iconBg}`}
                                                        >
                                                            <ToneIcon tone={n.tone} />
                                                        </div>
                                                        <div className="min-w-0 flex-1">
                                                            <div className="flex items-center justify-between gap-2">
                                                                <p
                                                                    dir="auto"
                                                                    className="text-sm font-semibold text-slate-900 dark:text-white"
                                                                >
                                                                    {tLabel(n.title)}
                                                                </p>
                                                                <span
                                                                    className="shrink-0 text-[11px] text-slate-500 dark:text-slate-400"
                                                                    title={
                                                                        n.created_at
                                                                            ? fmt.dateTime(n.created_at)
                                                                            : undefined
                                                                    }
                                                                >
                                                                    {n.created_at ? fmt.relative(n.created_at) : ''}
                                                                </span>
                                                            </div>
                                                            {n.body && (
                                                                <p
                                                                    dir="auto"
                                                                    className="mt-0.5 text-xs text-slate-600 dark:text-slate-300"
                                                                >
                                                                    {tLabel(n.body)}
                                                                </p>
                                                            )}
                                                            {n.actions && n.actions.length > 0 && (
                                                                <div className="mt-2 flex flex-wrap gap-2">
                                                                    {n.actions.map((act, i) => (
                                                                        <a
                                                                            key={i}
                                                                            href={act.url}
                                                                            target={
                                                                                act.open_in_new_tab
                                                                                    ? '_blank'
                                                                                    : undefined
                                                                            }
                                                                            rel={
                                                                                act.open_in_new_tab
                                                                                    ? 'noreferrer'
                                                                                    : undefined
                                                                            }
                                                                            className="inline-flex items-center gap-1 rounded-md bg-slate-100 px-2 py-0.5 text-xs font-medium text-slate-700 hover:bg-slate-200 dark:bg-slate-800 dark:text-slate-200"
                                                                        >
                                                                            {tLabel(act.label)}
                                                                        </a>
                                                                    ))}
                                                                </div>
                                                            )}
                                                            <div className="mt-2 flex items-center gap-3">
                                                                {isUnread && n.id && (
                                                                    <button
                                                                        type="button"
                                                                        onClick={() => markRead(n.id!)}
                                                                        className="inline-flex items-center gap-1 text-[11px] font-medium text-cyan-700 hover:underline dark:text-cyan-400"
                                                                    >
                                                                        <Check className="h-3 w-3" />
                                                                        {t('bellMarkRead')}
                                                                    </button>
                                                                )}
                                                                {n.id && (
                                                                    <button
                                                                        type="button"
                                                                        onClick={() => removeItem(n.id!)}
                                                                        className="inline-flex items-center gap-1 text-[11px] font-medium text-slate-500 hover:text-rose-500 dark:text-slate-400"
                                                                    >
                                                                        <Trash2 className="h-3 w-3" />
                                                                        {t('bellDelete')}
                                                                    </button>
                                                                )}
                                                            </div>
                                                        </div>
                                                    </div>
                                                </div>
                                            );
                                        })}
                                    </div>
                                )}
                            </div>
                        </div>
                    </div>,
                    document.body,
                )}

            {liveToasts.length > 0 &&
                typeof document !== 'undefined' &&
                createPortal(
                    <div className="pointer-events-none fixed end-4 top-4 z-50 flex w-full max-w-sm flex-col gap-2">
                        {liveToasts.map((item) => {
                            const st = TONE_STYLES[item.tone] ?? TONE_STYLES.info;
                            return (
                                <div
                                    key={item._key}
                                    className={`pointer-events-auto flex items-start gap-3 rounded-xl border bg-white/95 p-3.5 shadow-lg backdrop-blur dark:bg-slate-900/95 ${st.border}`}
                                >
                                    <div
                                        className={`mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-lg ${st.iconBg}`}
                                    >
                                        <ToneIcon tone={item.tone} />
                                    </div>
                                    <div className="min-w-0 flex-1">
                                        <p className="text-sm font-semibold text-slate-900 dark:text-white">
                                            {tLabel(item.title)}
                                        </p>
                                        {item.body && (
                                            <p className="mt-0.5 text-xs text-slate-600 dark:text-slate-300">
                                                {tLabel(item.body)}
                                            </p>
                                        )}
                                        {item.actions && item.actions.length > 0 && (
                                            <div className="mt-2 flex flex-wrap gap-2">
                                                {item.actions.map((act, i) => (
                                                    <a
                                                        key={i}
                                                        href={act.url}
                                                        target={act.open_in_new_tab ? '_blank' : undefined}
                                                        rel={act.open_in_new_tab ? 'noreferrer' : undefined}
                                                        className={`inline-flex items-center gap-1 text-xs font-medium underline-offset-2 hover:underline ${st.text}`}
                                                    >
                                                        {tLabel(act.label)}
                                                        {act.open_in_new_tab && <ExternalLink className="h-3 w-3" />}
                                                    </a>
                                                ))}
                                            </div>
                                        )}
                                    </div>
                                    <button
                                        aria-label={t('close')}
                                        type="button"
                                        onClick={() =>
                                            setLiveToasts((prev) => prev.filter((x) => x._key !== item._key))
                                        }
                                        className="rounded-md p-1 text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                                    >
                                        <X className="h-3.5 w-3.5" />
                                    </button>
                                </div>
                            );
                        })}
                    </div>,
                    document.body,
                )}
        </>
    );
}
