import { usePage } from '@inertiajs/react';
import { Check, Plus, Send, X } from 'lucide-react';
import { createContext, Fragment, useContext, useEffect, useId, useRef, useState } from 'react';

import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';
import { useDialogFocus } from '@/lib/useDialogFocus';

export const AssistantSectionContext = createContext<{ label?: string } | null>(null);

type AssistantConfig = {
    title?: string;
    launcher?: boolean;
    endpoint: string;
    confirm_endpoint: string;
};
type RecordContext = { resource: string; id: string | number };
type Display = {
    kind: 'read' | 'table' | 'confirm' | 'result';
    label?: string;
    url?: string;
    title?: string;
    columns?: { name: string; label: string }[];
    rows?: Record<string, unknown>[];
    total?: number | null;
    tool?: string;
    action_label?: string;
    confirm_text?: string;
    input?: Record<string, unknown>;
    input_json?: string;
    confirmation?: string;
    ok?: boolean;
    message?: string;
    state?: 'running' | 'done' | 'cancelled' | 'failed' | 'already_used';
};
type Item = {
    role: 'user' | 'assistant' | 'tool' | 'event';
    text?: string;
    ok?: boolean;
    status?: string;
    results?: {
        id: string;
        name: string;
        content: string;
        is_error: boolean;
        display: Display;
    }[];
    [key: string]: unknown;
};
type Failure = { status: number; message?: string };

function Sparkle() {
    return (
        <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
            <path d="m12 3 2.7 6.3L21 12l-6.3 2.7L12 21l-2.7-6.3L3 12l6.3-2.7L12 3Z" />
            <path d="m20 2 .7 1.3L22 4l-1.3.7L20 6l-.7-1.3L18 4l1.3-.7L20 2Z" />
        </svg>
    );
}

function valueText(value: unknown): string {
    return value == null ? '' : typeof value === 'object' ? JSON.stringify(value) : String(value);
}

// Only text nodes and explicitly created elements: records cannot inject HTML.
function AssistantText({ text }: { text: string }) {
    const bold = (line: string) =>
        line
            .split(/(\*\*[^*]+\*\*)/g)
            .map((part, i) =>
                part.startsWith('**') && part.endsWith('**') ? (
                    <strong key={i}>{part.slice(2, -2)}</strong>
                ) : (
                    <Fragment key={i}>{part}</Fragment>
                ),
            );
    const lines = text.split('\n');
    const blocks = [];
    for (let i = 0; i < lines.length; i++) {
        if (lines[i].startsWith('- ')) {
            const list = [];
            const start = i;
            while (i < lines.length && lines[i].startsWith('- ')) {
                list.push(<li key={i}>{bold(lines[i].slice(2))}</li>);
                i++;
            }
            i--;
            blocks.push(
                <ul key={start} className="list-disc space-y-1 ps-5">
                    {list}
                </ul>,
            );
        } else
            blocks.push(
                <div key={i} className="min-h-[1.5em] whitespace-pre-wrap">
                    {bold(lines[i])}
                </div>,
            );
    }
    return <>{blocks}</>;
}

// Confirmation tokens live only in a ref until the confirmation POST. Never persist
// them or send them back in a model transcript, including nested tool-call inputs.
function withoutTokens<T>(value: T): T {
    return JSON.parse(JSON.stringify(value, (key, entry) => (key === 'confirmation' ? undefined : entry))) as T;
}

function safeURL(url?: string): string | undefined {
    if (!url?.startsWith('/') || url.startsWith('//')) return undefined;
    try {
        const parsed = new URL(url, window.location.origin);
        return parsed.origin === window.location.origin ? parsed.href : undefined;
    } catch {
        return undefined;
    }
}

const neutral = 'border-slate-200 bg-white text-slate-700 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200';
const danger = 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-800 dark:bg-rose-950 dark:text-rose-200';
const button =
    'inline-flex min-h-10 min-w-10 items-center justify-center rounded-full p-2 disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-emerald-500';

function Chat({
    config,
    title,
    context,
    launcher = false,
    prefix,
    embedded = false,
    hideTitle = false,
}: {
    config: AssistantConfig;
    title: string;
    context?: RecordContext;
    launcher?: boolean;
    prefix: string;
    embedded?: boolean;
    hideTitle?: boolean;
}) {
    const { t } = useI18n();
    const storageKey = `asaka:assistant:${prefix}`;
    const [items, setItems] = useState<Item[]>(() => {
        if (!launcher || typeof sessionStorage === 'undefined') return [];
        try {
            const saved: unknown = JSON.parse(sessionStorage.getItem(storageKey) ?? '[]');
            return Array.isArray(saved) ? withoutTokens(saved) : [];
        } catch {
            return [];
        }
    });
    const [open, setOpen] = useState(false);
    const [message, setMessage] = useState('');
    const [busy, setBusy] = useState(false);
    const [failure, setFailure] = useState<Failure | null>(null);
    const [cardFailures, setCardFailures] = useState<Record<string, Failure>>({});
    const locked = useRef(false);
    const alive = useRef(true);
    const tokens = useRef(new Map<string, string>());
    const input = useRef<HTMLTextAreaElement>(null);
    const end = useRef<HTMLDivElement>(null);
    const inputID = useId();
    const dialog = useDialogFocus(launcher && open, () => setOpen(false));
    useEffect(() => {
        alive.current = true;
        return () => {
            alive.current = false;
        };
    }, []);
    useEffect(() => {
        if (launcher) {
            try {
                sessionStorage.setItem(storageKey, JSON.stringify(withoutTokens(items)));
            } catch {
                /* Storage may be unavailable. */
            }
        }
    }, [items, launcher, storageKey]);
    useEffect(() => {
        end.current?.scrollIntoView?.({ block: 'nearest' });
    }, [items, busy, failure, open]);

    const newChat = () => {
        if (locked.current) return;
        tokens.current.clear();
        setCardFailures({});
        setItems([]);
        setFailure(null);
        setMessage('');
        input.current?.focus();
    };
    const request = async (endpoint: string, body: unknown) => {
        const response = await fetch(endpoint, {
            method: 'POST',
            headers: asakaHeaders(),
            body: typeof body === 'string' ? body : JSON.stringify(body),
        });
        const data = await response.json().catch(() => ({}));
        if (!response.ok) throw { status: response.status, message: data.message };
        return data;
    };
    const failed = (error: unknown) => {
        const e = error as Failure;
        setFailure({
            status: e?.status ?? 0,
            message: typeof e?.message === 'string' ? e.message : undefined,
        });
    };
    const send = async (text = message) => {
        if (locked.current || !text.trim()) return;
        locked.current = true;
        setBusy(true);
        setFailure(null);
        setMessage('');
        const transcript = items;
        setItems([...items, { role: 'user', text }]);
        try {
            const data = await request(config.endpoint, {
                message: text,
                ...(context ? { context } : {}),
                transcript: withoutTokens(transcript),
            });
            if (!Array.isArray(data.items)) throw new Error('Invalid assistant response');
            if (!alive.current) return;
            // The response already includes this turn's user item.
            const base = transcript.length;
            (data.items as Item[]).forEach((item, i) =>
                item.results?.forEach((result, j) => {
                    if (result.display?.kind === 'confirm' && result.display.confirmation)
                        tokens.current.set(`${base + i}:${j}`, result.display.confirmation);
                }),
            );
            setItems([...transcript, ...withoutTokens(data.items as Item[])]);
        } catch (error) {
            if (alive.current) {
                setItems(transcript);
                setMessage(text);
                failed(error);
            }
        } finally {
            locked.current = false;
            if (alive.current) {
                setBusy(false);
                input.current?.focus();
            }
        }
    };
    const setCard = (key: string, state: Display['state']) =>
        setItems((current) =>
            current.map((item, i) => ({
                ...item,
                results: item.results?.map((result, j) =>
                    `${i}:${j}` === key ? { ...result, display: { ...result.display, state } } : result,
                ),
            })),
        );
    const confirm = async (key: string, display: Display, cancel = false) => {
        const token = tokens.current.get(key);
        if (locked.current || !token || display.state) return;
        if (cancel) {
            tokens.current.delete(key);
            setCard(key, 'cancelled');
            setItems((current) => [
                ...current,
                {
                    role: 'event',
                    ok: false,
                    status: 'cancelled',
                    text: `The user cancelled ${display.action_label ?? ''}.`,
                },
            ]);
            return;
        }
        locked.current = true;
        setBusy(true);
        setFailure(null);
        setCardFailures((current) => {
            const next = { ...current };
            delete next[key];
            return next;
        });
        setCard(key, 'running');
        try {
            // Keep numeric IDs out of a JS parse/stringify round trip.
            const body = JSON.stringify({ tool: display.tool, confirmation: token });
            const data = await request(config.confirm_endpoint,
                `${body.slice(0, -1)},"input":${display.input_json ?? JSON.stringify(display.input ?? {})}}`,
            );
            tokens.current.delete(key);
            if (data.item?.role !== 'event') throw new Error('Invalid confirmation response');
            if (!alive.current) return;
            setCard(key, data.item.ok ? 'done' : data.item.status === 'already_used' ? 'already_used' : 'failed');
            setItems((current) => [...current, withoutTokens(data.item as Item)]);
        } catch (error) {
            if (alive.current) {
                const e = error as Failure;
                setCard(key, undefined);
                setCardFailures((current) => ({
                    ...current,
                    [key]: {
                        status: e?.status ?? 0,
                        message: typeof e?.message === 'string' ? e.message : undefined,
                    },
                }));
            }
        } finally {
            locked.current = false;
            if (alive.current) setBusy(false);
        }
    };
    const event = (item: Item, key: string) => {
        const stale = item.status === 'stale';
        const cancelled = item.status === 'cancelled' || item.status === 'already_used';
        return (
            <div
                key={key}
                className={`rounded-xl border p-3 ${stale ? 'border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-700 dark:bg-amber-950 dark:text-amber-200' : item.ok || cancelled ? neutral : danger}`}
            >
                {item.ok ? (
                    <Check className="mb-1 h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                ) : (
                    !cancelled && <p className="font-semibold">{t(stale ? 'asaka.assistant.stale' : 'asaka.assistant.couldNotRun')}</p>
                )}
                <p className="whitespace-pre-wrap">{item.text}</p>
                {stale && (
                    <button
                        type="button"
                        className={`${button} mt-2 border px-4`}
                        disabled={busy}
                        onClick={() => void send('Read it again and check.')}
                    >
                        {t('asaka.assistant.readAgain')}
                    </button>
                )}
            </div>
        );
    };
    const renderDisplay = (d: Display, key: string) => {
        if (d.kind === 'read')
            return (
                <a
                    key={key}
                    href={safeURL(d.url)}
                    className="inline-flex min-h-10 items-center rounded-full border border-slate-200 bg-white px-3 text-xs dark:border-slate-700 dark:bg-slate-900"
                >
                    {t('asaka.assistant.read', { label: d.label ?? '' })}
                </a>
            );
        if (d.kind === 'result')
            return (
                <div key={key} className={`flex gap-2 rounded-xl border p-3 ${d.ok ? neutral : danger}`}>
                    {d.ok && <Check className="h-5 w-5 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />}
                    <p className="whitespace-pre-wrap">{d.message}</p>
                </div>
            );
        if (d.kind === 'table') {
            const columns = (d.columns ?? []).slice(0, 6);
            return (
                <div key={key} className={`min-w-0 overflow-hidden rounded-xl border ${neutral}`}>
                    <p className="p-3 font-semibold">{d.title}</p>
                    <div className="overflow-x-auto">
                        <table className="w-full text-start text-xs">
                            <thead>
                                <tr>
                                    {columns.map((c) => (
                                        <th
                                            key={c.name}
                                            scope="col"
                                            className="whitespace-nowrap border-y border-slate-200 p-2 text-start dark:border-slate-700"
                                        >
                                            {c.label}
                                        </th>
                                    ))}
                                </tr>
                            </thead>
                            <tbody>
                                {(d.rows ?? []).map((row, i) => (
                                    <tr key={i}>
                                        {columns.map((c) => (
                                            <td
                                                key={c.name}
                                                className="max-w-64 truncate border-b border-slate-100 p-2 dark:border-slate-800"
                                                title={valueText(row[c.name])}
                                            >
                                                {valueText(row[c.name])}
                                            </td>
                                        ))}
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2 p-3 text-xs">
                        <span>
                            {t('asaka.assistant.count', {
                                count: (d.rows ?? []).length,
                                total: d.total ?? (d.rows ?? []).length,
                            })}
                        </span>
                        <a
                            href={safeURL(d.url)}
                            className="inline-flex min-h-10 items-center text-emerald-700 underline dark:text-emerald-400"
                        >
                            {t('asaka.assistant.openIn', { title: d.title ?? '' })}
                        </a>
                    </div>
                </div>
            );
        }
        if (d.kind !== 'confirm') return null;
        const available = tokens.current.has(key) && !d.state;
        const data = d.input?.data;
        return (
            <div key={key} className="rounded-xl border border-emerald-200 bg-emerald-50 p-3 dark:border-emerald-800 dark:bg-emerald-950">
                <p className="mb-2 font-semibold">{t('asaka.assistant.check')}</p>
                <dl className="space-y-1 break-words">
                    <div>
                        <dt className="inline font-medium">{t('asaka.assistant.action')}: </dt>
                        <dd className="inline">{d.action_label}</dd>
                    </div>
                    <div>
                        <dt className="inline font-medium">{t('asaka.assistant.target')}: </dt>
                        <dd className="inline">{(d.rows ?? []).map((row) => `${valueText(row.label ?? row.id)} #${valueText(row.id)}`).join(', ')}</dd>
                    </div>
                    {data && typeof data === 'object'
                        ? Object.entries(data).map(([name, value]) => (
                              <div key={name}>
                                  <dt className="inline font-medium">{name}: </dt>
                                  <dd className="inline whitespace-pre-wrap">{valueText(value)}</dd>
                              </div>
                          ))
                        : null}
                </dl>
                {cardFailures[key] && (
                    <p role="alert" className="mt-2 text-rose-700 dark:text-rose-300">
                        {t(cardFailures[key].status === 429 ? 'asaka.assistant.limit' : 'asaka.assistant.error')}
                        {cardFailures[key].message && <span className="block whitespace-pre-wrap">{cardFailures[key].message}</span>}
                    </p>
                )}
                {d.confirm_text && <p className="mt-2 whitespace-pre-wrap">{d.confirm_text}</p>}
                {available || (d.state === 'running' && busy) ? (
                    <div className="mt-3 flex flex-wrap gap-2">
                        <button
                            type="button"
                            disabled={busy || !available}
                            onClick={() => void confirm(key, d)}
                            className={`${button} rounded-lg bg-emerald-600 px-4 text-white hover:bg-emerald-700`}
                        >
                            {t(d.state === 'running' ? 'asaka.assistant.running' : 'asaka.assistant.run', { action: d.action_label ?? '' })}
                        </button>
                        <button
                            type="button"
                            disabled={busy || !available}
                            onClick={() => void confirm(key, d, true)}
                            className={`${button} rounded-lg border border-emerald-300 px-4 dark:border-emerald-700`}
                        >
                            {t('asaka.assistant.cancel')}
                        </button>
                    </div>
                ) : (
                    <p className="mt-3 font-medium">
                        {t(`asaka.assistant.${d.state === 'running' || d.state === 'already_used' ? 'unavailable' : (d.state ?? 'unavailable')}`)}
                    </p>
                )}
            </div>
        );
    };
    const headerActions = (
        <div className="ms-auto flex shrink-0">
            <button
                type="button"
                aria-label={t('asaka.assistant.newChat')}
                title={t('asaka.assistant.newChat')}
                disabled={busy}
                onClick={newChat}
                className={button}
            >
                <Plus size={20} aria-hidden="true" />
            </button>
            {launcher && (
                <button type="button" aria-label={t('asaka.assistant.close')} onClick={() => setOpen(false)} className={button}>
                    <X size={20} aria-hidden="true" />
                </button>
            )}
        </div>
    );
    const chat = (
        <>
            <header
                className={`flex shrink-0 items-center gap-3 border-b p-4 ${launcher ? 'border-slate-800 bg-slate-900 text-white' : 'border-slate-200 dark:border-slate-800'}`}
            >
                <span
                    className={`flex h-10 w-10 shrink-0 items-center justify-center bg-emerald-600 text-white ${launcher ? 'rounded-full' : 'rounded-lg'}`}
                >
                    <Sparkle />
                </span>
                <div className="min-w-0 flex-1">
                    {!hideTitle && <p className="break-words font-semibold leading-snug">{title}</p>}
                    <p
                        className={`flex items-center gap-1.5 text-xs ${launcher ? 'text-slate-300' : 'text-slate-500 dark:text-slate-400'}`}
                    >
                        {launcher && <span className="h-1.5 w-1.5 rounded-full bg-emerald-400" />}
                        {t(launcher ? 'asaka.assistant.visibility' : 'asaka.assistant.record')}
                    </p>
                </div>
                {!launcher && (
                    <span className="rounded-full bg-slate-100 px-2 py-1 text-xs text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                        {t('asaka.assistant.permissions')}
                    </span>
                )}
                {headerActions}
            </header>
            <div
                role="log"
                aria-label={t('asaka.assistant.messages')}
                aria-live="polite"
                aria-busy={busy}
                className={`min-h-0 flex-1 space-y-3.5 overflow-y-auto p-4 text-sm leading-relaxed ${launcher ? 'bg-slate-50 dark:bg-slate-950' : ''}`}
            >
                {items.map((item, i) =>
                    item.role === 'event' ? (
                        event(item, `event:${i}`)
                    ) : (
                        <Fragment key={i}>
                            {item.text && (
                                <div className={`flex ${item.role === 'user' ? 'justify-end' : 'justify-start'}`}>
                                    <div
                                        className={`max-w-[90%] break-words rounded-2xl px-4 py-2.5 ${item.role === 'user' ? `rounded-ee-sm text-white ${launcher ? 'bg-emerald-600' : 'bg-slate-900 dark:bg-slate-700'}` : `rounded-es-sm border ${neutral}`}`}
                                    >
                                        {item.role === 'user' ? (
                                            <p className="whitespace-pre-wrap">{item.text}</p>
                                        ) : (
                                            <AssistantText text={item.text} />
                                        )}
                                    </div>
                                </div>
                            )}
                            {item.results?.map((result, j) => renderDisplay(result.display, `${i}:${j}`))}
                        </Fragment>
                    ),
                )}
                {busy && (
                    <div
                        className={`inline-flex gap-1 rounded-2xl rounded-es-sm border p-4 ${neutral}`}
                        role="status"
                        aria-label={t('asaka.assistant.thinking')}
                    >
                        {[0, 1, 2].map((i) => (
                            <span
                                key={i}
                                className="h-1.5 w-1.5 animate-pulse rounded-full bg-slate-400 motion-reduce:animate-none"
                                style={{ animationDelay: `${i * 150}ms` }}
                            />
                        ))}
                    </div>
                )}
                {failure && (
                    <div role="alert" className={`rounded-xl border p-3 ${[429, 413].includes(failure.status) ? neutral : danger}`}>
                        <p className="font-semibold">
                            {t(
                                failure.status === 429
                                    ? 'asaka.assistant.limit'
                                    : failure.status === 413
                                      ? 'asaka.assistant.tooLarge'
                                      : 'asaka.assistant.error',
                            )}
                        </p>
                        {[429, 502].includes(failure.status) && failure.message && (
                            <p className="mt-1 whitespace-pre-wrap">{failure.message}</p>
                        )}
                        {failure.status === 413 && (
                            <button type="button" className={`${button} mt-2 border px-4`} onClick={newChat}>
                                {t('asaka.assistant.newChat')}
                            </button>
                        )}
                    </div>
                )}
                <div ref={end} />
            </div>
            <form
                onSubmit={(e) => {
                    e.preventDefault();
                    void send();
                }}
                className="flex shrink-0 items-end gap-2 border-t border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-900"
            >
                <label htmlFor={inputID} className="sr-only">
                    {t('asaka.assistant.message')}
                </label>
                <textarea
                    id={inputID}
                    ref={input}
                    rows={launcher ? 1 : 2}
                    maxLength={4000}
                    value={message}
                    onChange={(e) => setMessage(e.target.value)}
                    placeholder={t('asaka.assistant.placeholder')}
                    onKeyDown={(e) => {
                        if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && e.nativeEvent.keyCode !== 229) {
                            e.preventDefault();
                            void send();
                        }
                    }}
                    className="max-h-32 min-h-10 min-w-0 flex-1 resize-none rounded-3xl border border-slate-200 bg-slate-50 px-4 py-2 text-sm outline-emerald-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
                <button
                    type="submit"
                    disabled={busy || !message.trim()}
                    aria-label={t('asaka.assistant.send')}
                    className={`${button} h-10 w-10 bg-emerald-600 text-white hover:bg-emerald-700`}
                >
                    <Send size={18} aria-hidden="true" />
                </button>
            </form>
        </>
    );
    if (!launcher)
        return (
            <section className={`col-span-full flex h-[560px] min-w-0 flex-col overflow-hidden bg-white text-slate-900 dark:bg-slate-900 dark:text-slate-100 ${embedded ? '' : 'rounded-xl border border-slate-200 dark:border-slate-800'}`}>
                {chat}
            </section>
        );
    return (
        <>
            <button
                type="button"
                aria-label={t('asaka.assistant.open')}
                aria-expanded={open}
                aria-controls={`${inputID}-dialog`}
                onClick={() => setOpen((value) => !value)}
                className="fixed end-5 bottom-5 z-40 flex h-[60px] w-[60px] items-center justify-center rounded-full bg-emerald-600 text-white shadow-lg hover:bg-emerald-700 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-emerald-500"
            >
                <Sparkle />
            </button>
            {open && (
                <div
                    id={`${inputID}-dialog`}
                    ref={dialog}
                    role="dialog"
                    aria-modal="true"
                    aria-label={title}
                    tabIndex={-1}
                    className="fixed inset-0 z-50 flex min-w-0 flex-col overflow-hidden bg-white text-slate-900 shadow-2xl sm:inset-auto sm:end-5 sm:bottom-24 sm:h-[600px] sm:max-h-[calc(100dvh-7rem)] sm:w-[400px] sm:max-w-[calc(100vw-2.5rem)] sm:rounded-2xl dark:bg-slate-950 dark:text-slate-100"
                >
                    {chat}
                </div>
            )}
        </>
    );
}

export default function AssistantChat({ label, launcher = false }: { label?: string; launcher?: boolean }) {
    const section = useContext(AssistantSectionContext);
    const page = usePage();
    const { t, tLabel } = useI18n();
    const props = page.props as {
        asaka?: { assistant?: AssistantConfig };
        panel?: { prefix?: string };
        resource?: { slug?: string };
        record?: { id?: unknown };
    };
    const config = props.asaka?.assistant;
    if (!config || (launcher && !config.launcher)) return null;
    const id = props.record?.id;
    const context =
        !launcher && props.resource?.slug && (typeof id === 'string' || typeof id === 'number')
            ? { resource: props.resource.slug, id }
            : undefined;
    const prefix = props.panel?.prefix ?? config.endpoint.replace(/\/assistant$/, '');
    const title = label ? tLabel(label) : (launcher && config.title && tLabel(config.title)) || t('asaka.assistant.title');
    return (
        <Chat
            key={launcher ? prefix : page.url}
            config={config}
            title={title}
            embedded={!launcher && section !== null}
            hideTitle={!launcher && !!section?.label && tLabel(section.label) === title}
            context={context}
            launcher={launcher}
            prefix={prefix}
        />
    );
}
