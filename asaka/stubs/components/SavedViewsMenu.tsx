import { router } from '@inertiajs/react';
import { useEffect, useRef, useState } from 'react';
import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';
import { useDialogFocus, usePopoverFocus } from '@/lib/useDialogFocus';

export type SavedView = {
    id: number;
    name: string;
    shared: boolean;
    is_default: boolean;
    mine: boolean;
    query: Record<string, string>;
    hidden_columns: string[];
    url: string;
};

export function hiddenColumnsForView(
    columns: { name: string; toggleable?: boolean; toggled_hidden_by_default?: boolean }[],
    active: SavedView | null,
): Record<string, boolean> {
    const hidden: Record<string, boolean> = {};
    for (const column of columns) {
        if (
            column.toggleable &&
            (active ? active.hidden_columns.includes(column.name) : column.toggled_hidden_by_default)
        )
            hidden[column.name] = true;
    }
    return hidden;
}

type Props = {
    baseUrl: string;
    views: SavedView[];
    active: SavedView | null;
    query: Record<string, string>;
    hiddenColumns: string[];
};

const buttonClass =
    'rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700';
const itemClass =
    'block w-full rounded-lg px-2 py-1.5 text-start text-xs text-slate-700 hover:bg-slate-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-slate-200 dark:hover:bg-slate-800';

export default function SavedViewsMenu({ baseUrl, views, active, query, hiddenColumns }: Props) {
    const { t } = useI18n();
    const [open, setOpen] = useState(false);
    const [mode, setMode] = useState<'save' | 'rename' | 'delete' | null>(null);
    const [name, setName] = useState('');
    const [shared, setShared] = useState(false);
    const [isDefault, setDefault] = useState(false);
    const [busy, setBusy] = useState(false);
    const locked = useRef(false);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [aiPrompt, setAiPrompt] = useState('');
    const [aiBusy, setAiBusy] = useState(false);
    const [aiResult, setAiResult] = useState<{
        url: string;
        suggested_name: string;
        query_params: Record<string, string>;
    } | null>(null);
    const wrapper = useRef<HTMLDivElement>(null);
    const trigger = useRef<HTMLButtonElement>(null);
    const popover = usePopoverFocus(open, () => setOpen(false));
    const dialog = useDialogFocus(mode !== null, () => {
        if (!locked.current) setMode(null);
    });
    useEffect(() => {
        if (!open) return;
        const close = (event: MouseEvent) => {
            if (!wrapper.current?.contains(event.target as Node)) setOpen(false);
        };
        document.addEventListener('mousedown', close);
        const runAiView = async (event: React.FormEvent) => {
            event.preventDefault();
            if (!aiPrompt.trim() || aiBusy) return;
            setAiBusy(true);
            setErrors({});
            try {
                const res = await fetch(`${baseUrl}/views/ai`, {
                    method: 'POST',
                    headers: asakaHeaders(true),
                    body: JSON.stringify({ prompt: aiPrompt.trim() }),
                });
                const body = await res.json().catch(() => ({}));
                if (!res.ok) {
                    setErrors(body.errors ?? { request: t('savedViewError') });
                    return;
                }
                setAiResult(body);
            } catch {
                setErrors({ request: t('savedViewError') });
            } finally {
                setAiBusy(false);
            }
        };
        return () => document.removeEventListener('mousedown', close);
    }, [open]);
    const begin = (next: 'save' | 'rename' | 'delete') => {
        if (locked.current) return;
        // The modal restores focus to a trigger that survives closing the menu.
        trigger.current?.focus();
        setOpen(false);
        setName(next === 'save' ? '' : (active?.name ?? ''));
        setShared(next === 'save' ? false : (active?.shared ?? false));
        setDefault(next === 'save' ? false : (active?.is_default ?? false));
        setErrors({});
        setMode(next);
    };
    const write = async (action: 'save' | 'rename' | 'overwrite' | 'delete') => {
        if (locked.current || (action !== 'save' && !active?.mine)) return;
        locked.current = true;
        setBusy(true);
        setErrors({});
        try {
            const payload =
                action === 'overwrite'
                    ? {
                          name: active!.name,
                          shared: active!.shared,
                          is_default: active!.is_default,
                          query,
                          hidden_columns: hiddenColumns,
                      }
                    : {
                          name,
                          shared,
                          is_default: isDefault,
                          query: action === 'rename' ? active!.query : query,
                          hidden_columns: action === 'rename' ? active!.hidden_columns : hiddenColumns,
                      };
            const response = await fetch(`${baseUrl}/views${action === 'save' ? '' : `/${active!.id}`}`, {
                method: action === 'save' ? 'POST' : action === 'delete' ? 'DELETE' : 'PUT',
                headers: asakaHeaders(),
                ...(action === 'delete' ? {} : { body: JSON.stringify(payload) }),
            });
            if (!response.ok) {
                const body = await response.json().catch(() => ({}));
                setErrors(body.errors ?? { request: t('savedViewError') });
                return;
            }
            setMode(null);
            setOpen(false);
            if (action === 'delete') {
                const params = new URLSearchParams(window.location.search);
                params.delete('view');
                // An explicit query avoids redirecting back to a different default.
                params.set('page', '1');
                router.get(`${baseUrl}?${params.toString()}`);
            } else {
                const saved = (await response.json()) as SavedView;
                router.get(saved.url);
            }
        } catch {
            setErrors({ request: t('savedViewError') });
        } finally {
            locked.current = false;
            setBusy(false);
        }
    };
    const runAiView = async (event: React.FormEvent) => {
        event.preventDefault();
        if (!aiPrompt.trim() || aiBusy) return;
        setAiBusy(true);
        setErrors({});
        try {
            const res = await fetch(`${baseUrl}/views/ai`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ prompt: aiPrompt.trim() }),
            });
            const body = await res.json().catch(() => ({}));
            if (!res.ok) {
                setErrors(body.errors ?? { request: t('savedViewError') });
                return;
            }
            setAiResult(body);
        } catch {
            setErrors({ request: t('savedViewError') });
        } finally {
            setAiBusy(false);
        }
    };
    return (
        <div ref={wrapper} className="relative">
            <button
                ref={trigger}
                type="button"
                className={buttonClass}
                aria-expanded={open}
                onClick={() => setOpen(!open)}
            >
                {t('savedViews')}
            </button>
            {open && (
                <div
                    ref={popover}
                    role="group"
                    aria-label={t('savedViews')}
                    className="absolute start-0 z-30 mt-1.5 max-h-96 w-72 overflow-auto rounded-xl border border-slate-200 bg-white p-2 shadow-xl dark:border-slate-700 dark:bg-slate-900"
                >
                    <form onSubmit={runAiView} className="mb-2 border-b border-slate-100 pb-2 dark:border-slate-800">
                        <label className="block px-1 text-[11px] font-semibold text-slate-500 dark:text-slate-400">
                            AI Filter View
                            <div className="mt-1 flex gap-1">
                                <input
                                    type="text"
                                    value={aiPrompt}
                                    onChange={(e) => setAiPrompt(e.target.value)}
                                    placeholder="e.g. unpaid orders sorted by amount..."
                                    className="w-full rounded-md border border-slate-300 bg-white px-2 py-1 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-100"
                                />
                                <button type="submit" disabled={aiBusy} className={buttonClass}>
                                    {aiBusy ? '...' : 'Go'}
                                </button>
                            </div>
                        </label>
                        {aiResult && (
                            <div className="mt-1.5 flex items-center justify-between gap-1 rounded-md bg-cyan-50 px-2 py-1 text-[11px] text-cyan-900 dark:bg-cyan-950/40 dark:text-cyan-200">
                                <button
                                    type="button"
                                    className="truncate font-semibold underline"
                                    onClick={() => {
                                        setOpen(false);
                                        router.get(aiResult.url);
                                    }}
                                >
                                    Apply: {aiResult.suggested_name}
                                </button>
                            </div>
                        )}
                    </form>
                    {[true, false]
                        .filter((mine) => views.some((v) => v.mine === mine))
                        .map((mine) => (
                            <div key={String(mine)}>
                                <div className="px-2 py-1 text-xs font-semibold text-slate-500 dark:text-slate-400">
                                    {t(mine ? 'myViews' : 'sharedViews')}
                                </div>
                                {views
                                    .filter((v) => v.mine === mine)
                                    .map((view) => (
                                        <button
                                            key={view.id}
                                            type="button"
                                            className={itemClass}
                                            aria-current={active?.id === view.id ? 'true' : undefined}
                                            onClick={() => {
                                                setOpen(false);
                                                router.get(view.url);
                                            }}
                                        >
                                            {active?.id === view.id && <span aria-hidden="true">✓ </span>}
                                            {view.name}
                                        </button>
                                    ))}
                            </div>
                        ))}
                    <button type="button" className={itemClass} onClick={() => begin('save')}>
                        {t('saveCurrentView')}
                    </button>
                    {active?.mine && (
                        <>
                            <button
                                type="button"
                                disabled={busy}
                                className={itemClass}
                                onClick={() => void write('overwrite')}
                            >
                                {t('overwriteView')}
                            </button>
                            <button type="button" className={itemClass} onClick={() => begin('rename')}>
                                {t('renameView')}
                            </button>
                            <button type="button" className={itemClass} onClick={() => begin('delete')}>
                                {t('delete')}
                            </button>
                        </>
                    )}
                </div>
            )}
            {!mode && Object.keys(errors).length > 0 && (
                <div role="alert" className="text-sm text-rose-700 dark:text-rose-400">
                    {Object.values(errors).join(' ')}
                </div>
            )}
            {mode && (
                <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-4">
                    <div
                        ref={dialog}
                        role="dialog"
                        aria-modal="true"
                        aria-labelledby="saved-view-heading"
                        tabIndex={-1}
                        className="w-full max-w-md rounded-xl bg-white p-6 shadow-xl dark:bg-slate-900"
                    >
                        <h2
                            id="saved-view-heading"
                            className="mb-4 text-lg font-semibold text-slate-900 dark:text-slate-100"
                        >
                            {t(
                                mode === 'save'
                                    ? 'saveCurrentView'
                                    : mode === 'rename'
                                      ? 'renameView'
                                      : 'deleteViewConfirm',
                            )}
                        </h2>
                        <form
                            onSubmit={(event) => {
                                event.preventDefault();
                                void write(mode);
                            }}
                        >
                            {mode !== 'delete' && (
                                <>
                                    <label className="block text-sm text-slate-700 dark:text-slate-200">
                                        {t('name')}
                                        <input
                                            value={name}
                                            onChange={(event) => setName(event.target.value)}
                                            required
                                            aria-invalid={Boolean(errors.name)}
                                            aria-describedby={errors.name ? 'saved-view-name-error' : undefined}
                                            className="mt-1 block w-full rounded-lg border border-slate-300 bg-white p-2 text-slate-900 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-100"
                                        />
                                    </label>
                                    {errors.name && (
                                        <p
                                            id="saved-view-name-error"
                                            role="alert"
                                            className="text-sm text-rose-700 dark:text-rose-400"
                                        >
                                            {errors.name}
                                        </p>
                                    )}
                                    <label className="mt-3 flex items-center gap-2 text-sm text-slate-700 dark:text-slate-200">
                                        <input
                                            type="checkbox"
                                            checked={shared}
                                            onChange={(event) => setShared(event.target.checked)}
                                        />
                                        {t('shareView')}
                                    </label>
                                    <label className="mt-3 flex items-center gap-2 text-sm text-slate-700 dark:text-slate-200">
                                        <input
                                            type="checkbox"
                                            checked={isDefault}
                                            onChange={(event) => setDefault(event.target.checked)}
                                        />
                                        {t('defaultView')}
                                    </label>
                                </>
                            )}
                            {Object.entries(errors)
                                .filter(([key]) => key !== 'name')
                                .map(([key, message]) => (
                                    <p key={key} role="alert" className="text-sm text-rose-700 dark:text-rose-400">
                                        {message}
                                    </p>
                                ))}
                            <div className="mt-5 flex justify-end gap-2">
                                <button
                                    type="button"
                                    disabled={busy}
                                    className={buttonClass}
                                    onClick={() => setMode(null)}
                                >
                                    {t('cancel')}
                                </button>
                                <button
                                    type="submit"
                                    disabled={busy}
                                    className="rounded-lg bg-cyan-700 px-3 py-2 text-sm font-semibold text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 disabled:opacity-50"
                                >
                                    {t(mode === 'delete' ? 'delete' : 'save')}
                                </button>
                            </div>
                        </form>
                    </div>
                </div>
            )}
        </div>
    );
}
