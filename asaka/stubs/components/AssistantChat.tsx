import { usePage } from '@inertiajs/react';
import { Check, Plus, Send, X } from 'lucide-react';
import { createContext, Fragment, useContext, useEffect, useId, useRef, useState } from 'react';

import { ChartView, type ChartData } from '@/components/ChartView';
import WidgetRenderer, { type WidgetPayload } from '@/components/WidgetRenderer';

import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';
import { useDialogFocus } from '@/lib/useDialogFocus';

export const AssistantSectionContext = createContext<{ label?: string } | null>(null);

type AssistantConfig = {
    title?: string;
    launcher?: boolean;
    endpoint: string;
    confirm_endpoint: string;
    page_endpoint: string;
    widget_endpoint?: string;
};
type RecordContext = { resource: string; id: string | number };
type Display = {
    kind: 'read' | 'table' | 'confirm' | 'result' | 'run' | 'widget' | 'chart';
    widget?: WidgetPayload;
    heading?: string;
    unavailable?: boolean;
    filters?: { name: string; label: string; options?: { value: string; label: string }[] }[];
    values?: Record<string, string>;
    generated?: boolean;
    chart_type?: string;
    chart?: ChartData;
    page?: number;
    last_page?: number;
    has_next?: boolean | null;
    has_prev?: boolean | null;
    status_url?: string;
    status?: string;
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
    display?: Display;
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
        <svg
            width="24"
            height="24"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.7"
            aria-hidden="true"
        >
            <path d="m12 3 2.7 6.3L21 12l-6.3 2.7L12 21l-2.7-6.3L3 12l6.3-2.7L12 3Z" />
            <path d="m20 2 .7 1.3L22 4l-1.3.7L20 6l-.7-1.3L18 4l1.3-.7L20 2Z" />
        </svg>
    );
}

function valueText(value: unknown): string {
    return value == null ? '' : typeof value === 'object' ? JSON.stringify(value) : String(value as string);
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

// Displays stay out of model results; provider payloads and tool inputs are opaque.
function modelTranscript(items: Item[]): Item[] {
    return withoutTokens(items).map((item) => ({
        ...item,
        results: item.results?.map(({ display: _display, ...result }) => result),
    })) as Item[];
}

function mergeTurn(current: Item[], length: number, returned: Item[] = []): Item[] {
    return [...current.slice(0, length), ...withoutTokens(returned)];
}

function storedDisplay(display: Display): Display {
    if (!display || display.kind !== 'widget') return display;
    return {
        kind: display.kind,
        tool: display.tool,
        input: display.input,
        values: display.values,
        heading: display.heading ?? display.widget?.heading,
    };
}

function storageTranscript(items: Item[]): Item[] {
    return withoutTokens(items).map((item) => ({
        ...item,
        ...(item.display ? { display: storedDisplay(item.display) } : {}),
        ...(item.results
            ? {
                  results: item.results.map((result) => ({
                      ...result,
                      ...(result.display ? { display: storedDisplay(result.display) } : {}),
                  })),
              }
            : {}),
    }));
}

function saveTranscript(storage: Pick<Storage, 'setItem'>, key: string, items: Item[]): void {
    const saved = storageTranscript(items);
    try {
        storage.setItem(key, JSON.stringify(saved));
    } catch {
        try {
            storage.setItem(key, JSON.stringify(saved.slice(Math.max(1, Math.floor(saved.length / 2)))));
        } catch {
            /* Storage unavailable. */
        }
    }
}

function validWidgetDisplay(value: unknown): value is Display {
    if (!value || typeof value !== 'object') return false;
    const display = value as Display;
    return (
        display.kind === 'widget' &&
        !!display.widget &&
        typeof display.widget === 'object' &&
        !Array.isArray(display.widget) &&
        typeof display.widget.type === 'string' &&
        display.widget.type.length > 0
    );
}

function unavailableWidget(display: Display): Display {
    return { ...storedDisplay(display), unavailable: true };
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

// Only these two statuses permit another poll; terminal or unknown states stop.
function shouldPoll(status?: string): boolean {
    return status === 'queued' || status === 'running';
}

function pageInput(input: Record<string, unknown> = {}, page: number, search?: string): Record<string, unknown> {
    const next: Record<string, unknown> = { ...input, page: Math.max(1, page), pagination: 'page' };
    delete next.cursor;
    if (search !== undefined) next.search = search;
    return next;
}

type Run = {
    status?: string;
    action_label?: string;
    total?: number | null;
    done?: number;
    rejected?: number;
    failed?: number;
    skipped?: number;
    entries?: { id: unknown; label?: string; status: string; reason?: string; code?: string }[];
};

function RunCard({ display }: { display: Display }) {
    const { t } = useI18n();
    const [run, setRun] = useState<Run>(display);
    const [error, setError] = useState(false);
    const [retry, setRetry] = useState(0);
    const [stopping, setStopping] = useState(false);
    const [stopError, setStopError] = useState(false);
    const [stopRequested, setStopRequested] = useState(false);
    const controller = useRef<AbortController | null>(null);
    const url = safeURL(display.status_url);
    const active = shouldPoll(run.status);
    useEffect(() => {
        if (!active) return;
        const abort = new AbortController();
        controller.current = abort;
        let timer: ReturnType<typeof setTimeout>;
        const poll = async () => {
            try {
                if (!url) throw new Error('Invalid status URL');
                const response = await fetch(url, { headers: asakaHeaders(), signal: abort.signal });
                if (!response.ok) throw new Error('Status request failed');
                const data = await response.json();
                if (!data.run || typeof data.run.status !== 'string') throw new Error('Invalid run');
                if (abort.signal.aborted) return;
                setRun(data.run);
                setError(false);
                if (shouldPoll(data.run.status)) timer = setTimeout(poll, 2000);
            } catch {
                if (!abort.signal.aborted) setError(true);
            }
        };
        // Retry also waits two seconds, so failures cannot create a fast loop.
        timer = setTimeout(poll, 2000);
        return () => {
            abort.abort();
            clearTimeout(timer);
        };
    }, [url, retry, active]);
    const stop = async () => {
        if (!url || stopping || stopRequested) return;
        setStopping(true);
        setStopError(false);
        const signal = controller.current?.signal;
        try {
            const response = await fetch(`${url}/cancel`, { method: 'POST', headers: asakaHeaders(), signal });
            if (!response.ok) throw new Error('Cancel request failed');
            if (!signal?.aborted) setStopRequested(true);
        } catch {
            if (!signal?.aborted) setStopError(true);
        } finally {
            if (!signal?.aborted) setStopping(false);
        }
    };
    const total = run.total ?? 0;
    const completed = (run.done ?? 0) + (run.rejected ?? 0) + (run.failed ?? 0) + (run.skipped ?? 0);
    const refused = (run.entries ?? []).filter((row) => row.status === 'rejected').slice(0, 5);
    const reasonKeys: Record<string, string> = {
        forbidden: 'bulkReasonForbidden',
        not_found: 'bulkReasonNotFound',
        blocked: 'bulkReasonBlocked',
        stopped: 'bulkReasonStopped',
        failed: 'bulkReasonFailed',
        cancelled: 'bulkReasonCancelled',
        refused: 'bulkReasonRefused',
        already_deleted: 'bulkReasonAlreadyDeleted',
    };
    return (
        <div className={`rounded-xl border p-3 ${neutral}`}>
            <div aria-live="polite" aria-atomic="true">
                <p className="font-semibold">
                    {t(
                        active
                            ? 'asaka.assistant.background'
                            : run.status === 'done'
                              ? 'asaka.assistant.done'
                              : run.status === 'cancelled'
                                ? 'asaka.assistant.cancelled'
                                : 'asaka.assistant.failed',
                    )}
                </p>
                <p>{run.action_label ?? display.action_label}</p>
                <div className="mt-2 flex flex-wrap gap-x-3 gap-y-1 text-xs">
                    <span>{t('bulkCountDone', { count: run.done ?? 0 })}</span>
                    <span>{t('bulkCountRejected', { count: run.rejected ?? 0 })}</span>
                    <span>{t('bulkCountFailed', { count: run.failed ?? 0 })}</span>
                    <span>{t('bulkCountSkipped', { count: run.skipped ?? 0 })}</span>
                </div>
            </div>
            <div
                role="progressbar"
                aria-label={run.action_label ?? display.action_label ?? t('asaka.assistant.background')}
                aria-valuemin={0}
                aria-valuenow={Math.min(completed, total)}
                aria-valuemax={total}
                className="mt-3 h-2 overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800"
            >
                <div
                    className="h-full bg-emerald-500"
                    style={{ width: `${total > 0 ? Math.min(100, (completed / total) * 100) : 0}%` }}
                />
            </div>
            {!active && refused.length > 0 && (
                <ul className="mt-2 space-y-1 text-xs">
                    {refused.map((row, i) => (
                        <li key={i}>
                            {valueText(row.label || row.id)}:{' '}
                            {row.code && reasonKeys[row.code]
                                ? t(reasonKeys[row.code])
                                : row.reason || t('bulkReasonRefused')}
                        </li>
                    ))}
                </ul>
            )}
            {active && (
                <button
                    type="button"
                    className={`${button} mt-2 border px-3`}
                    disabled={stopping || stopRequested || !url}
                    onClick={() => void stop()}
                >
                    {t('asaka.assistant.stop')}
                </button>
            )}
            {stopError && (
                <p role="status" className="mt-2 text-xs">
                    {t('asaka.assistant.couldNotStop')}
                </p>
            )}
            {error && (
                <div role="status" className="mt-2 text-xs">
                    {t('asaka.assistant.statusError')}
                    <button
                        type="button"
                        className={`${button} ms-2 border px-3`}
                        onClick={() => {
                            setError(false);
                            setRetry((value) => value + 1);
                        }}
                    >
                        {t('asaka.assistant.retry')}
                    </button>
                </div>
            )}
        </div>
    );
}

function TableCard({ display, endpoint }: { display: Display; endpoint: string }) {
    const { t } = useI18n();
    // Paging never changes the transcript or its saved original display.
    const [d, setDisplay] = useState(display);
    const [search, setSearch] = useState(valueText(display.input?.search));
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState<number | null>(null);
    const controller = useRef<AbortController | null>(null);
    useEffect(() => () => controller.current?.abort(), []);
    const load = async (page: number, query?: string) => {
        if (controller.current && !controller.current.signal.aborted) return;
        const abort = new AbortController();
        controller.current = abort;
        setLoading(true);
        setError(null);
        try {
            const response = await fetch(endpoint, {
                method: 'POST',
                headers: asakaHeaders(),
                signal: abort.signal,
                body: JSON.stringify({ tool: d.tool, input: pageInput(d.input, page, query) }),
            });
            if (!response.ok) throw { status: response.status };
            const data = await response.json();
            if (data.display?.kind !== 'table') throw new Error('Invalid page');
            if (!abort.signal.aborted) setDisplay(data.display);
        } catch (error) {
            if (!abort.signal.aborted) setError((error as Failure)?.status ?? 0);
        } finally {
            if (!abort.signal.aborted) setLoading(false);
            abort.abort();
        }
    };
    const page = d.page || 1;
    const columns = (d.columns ?? []).slice(0, 6);
    return (
        <div className={`min-w-0 overflow-hidden rounded-xl border ${neutral}`}>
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
            <div className="flex flex-wrap items-center gap-2 p-3 text-xs">
                <button
                    type="button"
                    className={`${button} border px-3`}
                    disabled={loading || !(d.has_prev ?? page > 1)}
                    onClick={() => void load(page - 1)}
                >
                    {t('asaka.assistant.previous')}
                </button>
                <span aria-live="polite">{t('asaka.assistant.page', { page, total: d.last_page ?? 1 })}</span>
                <button
                    type="button"
                    className={`${button} border px-3`}
                    disabled={loading || !(d.has_next ?? page < (d.last_page ?? 1))}
                    onClick={() => void load(page + 1)}
                >
                    {t('asaka.assistant.next')}
                </button>
                <form
                    onSubmit={(e) => {
                        e.preventDefault();
                        void load(1, search);
                    }}
                >
                    <input
                        type="search"
                        aria-label={t('asaka.assistant.search')}
                        placeholder={t('asaka.assistant.search')}
                        value={search}
                        onChange={(e) => setSearch(e.target.value)}
                        disabled={loading}
                        className="min-h-10 w-36 rounded-lg border border-slate-200 bg-slate-50 px-3 dark:border-slate-700 dark:bg-slate-950"
                    />
                </form>
                {error !== null && (
                    <p role="status">{t(error === 429 ? 'asaka.assistant.slowDown' : 'asaka.assistant.error')}</p>
                )}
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

function WidgetCard({
    display,
    endpoint,
    onChange,
}: {
    display: Display;
    endpoint: string;
    onChange: (display: Display) => void;
}) {
    const { t, tLabel } = useI18n();
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState<number | null>(null);
    const [updated, setUpdated] = useState(false);
    const controller = useRef<AbortController | null>(null);
    useEffect(() => {
        void load();
        return () => controller.current?.abort();
    }, []);
    const load = async (name?: string, value?: string) => {
        if (controller.current && !controller.current.signal.aborted) return;
        const abort = new AbortController();
        controller.current = abort;
        const values = { ...display.values };
        if (name !== undefined) {
            if (value === undefined) delete values[name];
            else values[name] = value;
        }
        setLoading(true);
        setError(null);
        try {
            const response = await fetch(endpoint, {
                method: 'POST',
                headers: asakaHeaders(),
                signal: abort.signal,
                body: JSON.stringify({ tool: display.tool, input: values }),
            });
            if (!response.ok) throw { status: response.status };
            const data = await response.json();
            if (!validWidgetDisplay(data.display)) throw new Error('Invalid widget');
            if (!abort.signal.aborted) {
                onChange(data.display);
                setUpdated(true);
            }
        } catch (error) {
            if (!abort.signal.aborted) {
                const status = (error as Failure)?.status ?? 0;
                setError(status);
                if (status === 403 || status === 404) onChange(unavailableWidget(display));
            }
        } finally {
            if (!abort.signal.aborted) setLoading(false);
            abort.abort();
        }
    };
    return (
        <div aria-busy={loading} className={`min-w-0 overflow-hidden rounded-xl border p-3 ${neutral}`}>
            <div className="mb-3 flex flex-wrap gap-3">
                {(display.filters ?? []).map((filter) => (
                    <label key={filter.name} className="flex flex-col gap-1 text-xs">
                        {tLabel(filter.label)}
                        <select
                            value={
                                display.values?.[filter.name] === undefined
                                    ? ''
                                    : `value:${display.values[filter.name]}`
                            }
                            disabled={loading}
                            onChange={(e) =>
                                void load(filter.name, e.target.value === '' ? undefined : e.target.value.slice(6))
                            }
                            className="min-h-10 rounded-lg border border-slate-200 bg-white px-3 dark:border-slate-700 dark:bg-slate-950"
                        >
                            <option value="">{t('asaka.assistant.defaultFilter')}</option>
                            {(filter.options ?? []).map((option) => (
                                <option key={option.value} value={`value:${option.value}`}>
                                    {tLabel(option.label)}
                                </option>
                            ))}
                        </select>
                    </label>
                ))}
            </div>
            {display.widget && <WidgetRenderer widgets={[{ ...display.widget, column_span: 2 }]} />}
            <p className="mt-2 text-xs text-slate-500 dark:text-slate-400">{t('asaka.assistant.liveData')}</p>
            <p role="status" aria-live="polite" className="text-xs">
                {t(
                    loading
                        ? 'asaka.assistant.running'
                        : display.unavailable
                          ? 'asaka.assistant.noLongerAvailable'
                          : error !== null
                            ? error === 429
                                ? 'asaka.assistant.slowDown'
                                : 'asaka.assistant.error'
                            : updated
                              ? 'asaka.assistant.updated'
                              : 'asaka.assistant.liveData',
                )}
            </p>
        </div>
    );
}

function GeneratedChartCard({ display }: { display: Display }) {
    const { t } = useI18n();
    const noteID = useId();
    return (
        <div className="rounded-xl border border-amber-200 bg-amber-50/40 p-3 dark:border-amber-800 dark:bg-amber-950/20">
            {display.title && <p className="font-semibold">{display.title}</p>}
            <div
                role="region"
                aria-label={display.title ?? t('asaka.assistant.generatedChart')}
                aria-describedby={noteID}
            >
                {display.chart && (
                    <ChartView chart={display.chart} chartType={display.chart_type} title={display.title} />
                )}
            </div>
            <p id={noteID} className="mt-2 text-xs text-amber-800 dark:text-amber-200">
                {t('asaka.assistant.generatedChart')}
            </p>
        </div>
    );
}

function Chat({
    config,
    title,
    context,
    launcher = false,
    prefix,
    embedded = false,
    hideTitle = false,
    tenant,
}: {
    config: AssistantConfig;
    title: string;
    context?: RecordContext;
    launcher?: boolean;
    prefix: string;
    embedded?: boolean;
    hideTitle?: boolean;
    tenant?: string;
}) {
    const { t } = useI18n();
    const storageKey = `asaka:assistant:${prefix}:${tenant ?? ''}`;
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
                saveTranscript(sessionStorage, storageKey, items);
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
                transcript: modelTranscript(transcript),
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
            setItems((current) => mergeTurn(current, transcript.length, data.items as Item[]));
        } catch (error) {
            if (alive.current) {
                setItems((current) => mergeTurn(current, transcript.length));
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
            const data = await request(
                config.confirm_endpoint,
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
                    <Check className="mb-1 h-4 w-4 text-emerald-700 dark:text-emerald-400" aria-hidden="true" />
                ) : (
                    !cancelled && (
                        <p className="font-semibold">
                            {t(stale ? 'asaka.assistant.stale' : 'asaka.assistant.couldNotRun')}
                        </p>
                    )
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
                    {d.ok && (
                        <Check className="h-5 w-5 shrink-0 text-emerald-700 dark:text-emerald-400" aria-hidden="true" />
                    )}
                    <p className="whitespace-pre-wrap">{d.message}</p>
                </div>
            );
        if (d.kind === 'widget')
            return (
                <WidgetCard
                    key={key}
                    display={d}
                    endpoint={config.widget_endpoint ?? `${config.endpoint}/widget`}
                    onChange={(display) =>
                        setItems((current) =>
                            current.map((item, i) => ({
                                ...item,
                                ...(key === `event-display:${i}` ? { display } : {}),
                                results: item.results?.map((result, j) =>
                                    `${i}:${j}` === key ? { ...result, display } : result,
                                ),
                            })),
                        )
                    }
                />
            );
        if (d.kind === 'chart' && d.generated && d.chart) return <GeneratedChartCard key={key} display={d} />;
        if (d.kind === 'run') return <RunCard key={key} display={d} />;
        if (d.kind === 'table') return <TableCard key={key} display={d} endpoint={config.page_endpoint} />;
        if (d.kind !== 'confirm') return null;
        const available = tokens.current.has(key) && !d.state;
        const data = d.input?.data;
        return (
            <div
                key={key}
                className="rounded-xl border border-emerald-200 bg-emerald-50 p-3 dark:border-emerald-800 dark:bg-emerald-950"
            >
                <p className="mb-2 font-semibold">{t('asaka.assistant.check')}</p>
                <dl className="space-y-1 break-words">
                    <div>
                        <dt className="inline font-medium">{t('asaka.assistant.action')}: </dt>
                        <dd className="inline">{d.action_label}</dd>
                    </div>
                    <div>
                        <dt className="inline font-medium">{t('asaka.assistant.target')}: </dt>
                        <dd className="inline">
                            {(d.rows ?? [])
                                .map((row) => `${valueText(row.label ?? row.id)} #${valueText(row.id)}`)
                                .join(', ')}
                        </dd>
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
                        {cardFailures[key].message && (
                            <span className="block whitespace-pre-wrap">{cardFailures[key].message}</span>
                        )}
                    </p>
                )}
                {d.confirm_text && <p className="mt-2 whitespace-pre-wrap">{d.confirm_text}</p>}
                {available || (d.state === 'running' && busy) ? (
                    <div className="mt-3 flex flex-wrap gap-2">
                        <button
                            type="button"
                            disabled={busy || !available}
                            onClick={() => void confirm(key, d)}
                            className={`${button} rounded-lg bg-emerald-700 px-4 text-white hover:bg-emerald-800`}
                        >
                            {t(d.state === 'running' ? 'asaka.assistant.running' : 'asaka.assistant.run', {
                                action: d.action_label ?? '',
                            })}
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
                        {t(
                            `asaka.assistant.${d.state === 'running' || d.state === 'already_used' ? 'unavailable' : (d.state ?? 'unavailable')}`,
                        )}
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
                <button
                    type="button"
                    aria-label={t('asaka.assistant.close')}
                    onClick={() => setOpen(false)}
                    className={button}
                >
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
                        <Fragment key={`event:${i}`}>
                            {event(item, `event:${i}`)}
                            {item.display && renderDisplay(item.display, `event-display:${i}`)}
                        </Fragment>
                    ) : (
                        <Fragment key={i}>
                            {item.text && (
                                <div className={`flex ${item.role === 'user' ? 'justify-end' : 'justify-start'}`}>
                                    <div
                                        className={`max-w-[90%] break-words rounded-2xl px-4 py-2.5 ${item.role === 'user' ? `rounded-ee-sm text-white ${launcher ? 'bg-emerald-700' : 'bg-slate-900 dark:bg-slate-700'}` : `rounded-es-sm border ${neutral}`}`}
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
                    <div
                        role="alert"
                        className={`rounded-xl border p-3 ${[429, 413].includes(failure.status) ? neutral : danger}`}
                    >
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
                        if (
                            e.key === 'Enter' &&
                            !e.shiftKey &&
                            !e.nativeEvent.isComposing &&
                            e.nativeEvent.keyCode !== 229
                        ) {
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
            <section
                className={`col-span-full flex h-[560px] min-w-0 flex-col overflow-hidden bg-white text-slate-900 dark:bg-slate-900 dark:text-slate-100 ${embedded ? '' : 'rounded-xl border border-slate-200 dark:border-slate-800'}`}
            >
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
                className="fixed end-5 bottom-5 z-40 flex h-[60px] w-[60px] items-center justify-center rounded-full bg-emerald-700 text-white shadow-lg hover:bg-emerald-800 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-emerald-500"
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
        panel?: { prefix?: string; tenancy?: { current_id?: string } | null };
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
    const title = label
        ? tLabel(label)
        : (launcher && config.title && tLabel(config.title)) || t('asaka.assistant.title');
    return (
        <Chat
            key={`${launcher ? prefix : page.url}:${props.panel?.tenancy?.current_id ?? ''}`}
            config={config}
            title={title}
            embedded={!launcher && section !== null}
            hideTitle={!launcher && !!section?.label && tLabel(section.label) === title}
            context={context}
            launcher={launcher}
            prefix={prefix}
            tenant={props.panel?.tenancy?.current_id}
        />
    );
}
