import { router } from '@inertiajs/react';
import { Activity, Building2, CornerDownLeft, Search, ShoppingCart, X, Zap } from 'lucide-react';
import { useEffect, useId, useMemo, useRef, useState } from 'react';

import { useDialogFocus } from '@/lib/useDialogFocus';

type SearchItem = {
    id: number;
    title: string;
    subtitle: string;
    url: string;
};

type SearchGroup = {
    slug: string;
    label: string;
    icon: string;
    items: SearchItem[];
};

type SearchResponse = {
    query: string;
    server_ms: number;
    groups: SearchGroup[];
};

type Props = {
    open: boolean;
    onOpen: () => void;
    onClose: () => void;
    prefix: string;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
};

function GroupIcon({ name, className = 'h-3.5 w-3.5' }: { name: string; className?: string }) {
    if (name === 'building') return <Building2 className={className} />;
    if (name === 'activity') return <Activity className={className} />;
    return <ShoppingCart className={className} />;
}

export default function GlobalSearchModal({ open, onOpen, onClose, prefix, t, tLabel }: Props) {
    const titleId = useId();
    const resultsId = useId();
    const dialogRef = useDialogFocus(open, onClose);
    const [query, setQuery] = useState('');
    const [groups, setGroups] = useState<SearchGroup[]>([]);
    const [serverMs, setServerMs] = useState<number | null>(null);
    const [loading, setLoading] = useState(false);
    const [activeIdx, setActiveIdx] = useState(0);
    const inputRef = useRef<HTMLInputElement | null>(null);
    const reqSeq = useRef(0);
    const keyboardMove = useRef(false);

    // Global Cmd+K / Ctrl+K shortcut
    useEffect(() => {
        const onKeyDown = (e: KeyboardEvent) => {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
                e.preventDefault();
                if (open) {
                    onClose();
                } else {
                    onOpen();
                }
            }
        };
        window.addEventListener('keydown', onKeyDown);
        return () => window.removeEventListener('keydown', onKeyDown);
    }, [open, onOpen, onClose]);

    // Reset the active result when opened
    useEffect(() => {
        if (open) {
            setActiveIdx(0);
        }
    }, [open]);

    // Debounced live search (100ms)
    useEffect(() => {
        if (!open) return;
        const trimmed = query.trim();
        if (!trimmed) {
            setGroups([]);
            setServerMs(null);
            setLoading(false);
            setActiveIdx(0);
            return;
        }

        const seq = ++reqSeq.current;
        setLoading(true);
        const timer = window.setTimeout(async () => {
            try {
                const resp = await fetch(`${prefix}/search?q=${encodeURIComponent(trimmed)}`);
                if (!resp.ok || reqSeq.current !== seq) return;
                const data = (await resp.json()) as SearchResponse;
                if (reqSeq.current !== seq) return;
                setGroups(data.groups ?? []);
                setServerMs(typeof data.server_ms === 'number' ? data.server_ms : 0);
                setActiveIdx(0);
            } catch {
                if (reqSeq.current === seq) {
                    setGroups([]);
                }
            } finally {
                if (reqSeq.current === seq) {
                    setLoading(false);
                }
            }
        }, 100);

        return () => window.clearTimeout(timer);
    }, [query, open, prefix]);

    const flatItems = useMemo(() => {
        const list: { groupSlug: string; item: SearchItem }[] = [];
        for (const g of groups) {
            for (const item of g.items) {
                list.push({ groupSlug: g.slug, item });
            }
        }
        return list;
    }, [groups]);
    // The listbox exists only while it has results; aria-controls must point at a rendered element.
    const listboxShown = query.trim() !== '' && groups.length > 0;

    useEffect(() => {
        if (open && keyboardMove.current)
            document.getElementById(`${resultsId}-${activeIdx}`)?.scrollIntoView({ block: 'nearest' });
        keyboardMove.current = false;
    }, [open, activeIdx, groups, resultsId]);

    function navigateTo(item: SearchItem) {
        onClose();
        setQuery('');
        router.visit(item.url);
    }

    function handleInputKeyDown(e: React.KeyboardEvent<HTMLInputElement>) {
        if (e.key === 'ArrowDown') {
            e.preventDefault();
            keyboardMove.current = true;
            if (flatItems.length > 0) {
                setActiveIdx((prev) => (prev + 1) % flatItems.length);
            }
        } else if (e.key === 'ArrowUp') {
            e.preventDefault();
            keyboardMove.current = true;
            if (flatItems.length > 0) {
                setActiveIdx((prev) =>
                    prev < 0 ? flatItems.length - 1 : (prev - 1 + flatItems.length) % flatItems.length,
                );
            }
        } else if (e.key === 'Enter') {
            e.preventDefault();
            const selected = flatItems[activeIdx < 0 ? 0 : activeIdx];
            if (selected) {
                navigateTo(selected.item);
            }
        }
    }

    if (!open) return null;

    let runningIndex = 0;

    return (
        <div
            onClick={onClose}
            className="fixed inset-0 z-50 flex items-start justify-center bg-slate-950/55 px-4 pt-[12vh] backdrop-blur-xs"
        >
            <div
                ref={dialogRef}
                role="dialog"
                aria-modal="true"
                aria-labelledby={titleId}
                tabIndex={-1}
                onClick={(e) => e.stopPropagation()}
                className="flex max-h-[72vh] w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl dark:border-slate-700 dark:bg-slate-900"
            >
                <h2 id={titleId} className="sr-only">
                    {t('globalSearch')}
                </h2>
                {/* Search Input Row */}
                <div className="flex items-center gap-3 border-b border-slate-200 px-4 py-3.5 dark:border-slate-800">
                    <Search className="h-4 w-4 shrink-0 text-slate-500 dark:text-slate-400" />
                    <input
                        ref={inputRef}
                        role="combobox"
                        aria-expanded={listboxShown}
                        aria-autocomplete="list"
                        aria-activedescendant={flatItems[activeIdx] ? `${resultsId}-${activeIdx}` : undefined}
                        aria-controls={listboxShown ? resultsId : undefined}
                        aria-label={t('globalSearch')}
                        type="text"
                        value={query}
                        onChange={(e) => setQuery(e.target.value)}
                        onKeyDown={handleInputKeyDown}
                        placeholder={t('searchPlaceholder')}
                        className="w-full bg-transparent text-sm text-slate-900 placeholder:text-slate-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-slate-100 dark:placeholder:text-slate-400"
                    />
                    {serverMs !== null && query.trim() !== '' && (
                        <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-emerald-500/12 px-2 py-0.5 font-mono text-[11px] font-bold text-emerald-700 ring-1 ring-emerald-500/30 dark:text-emerald-300">
                            <Zap className="h-3 w-3" />
                            {serverMs.toFixed(1)} ms
                        </span>
                    )}
                    {query && (
                        <button
                            type="button"
                            aria-label={t('clear')}
                            onClick={() => setQuery('')}
                            className="rounded-md p-1 text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200 dark:text-slate-400"
                        >
                            <X className="h-4 w-4" />
                        </button>
                    )}
                    <button
                        type="button"
                        onClick={onClose}
                        className="rounded border border-slate-200 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-slate-500 hover:bg-slate-100 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-slate-800"
                    >
                        ESC
                    </button>
                </div>

                {/* Results Body */}
                <div className="flex-1 overflow-y-auto p-2">
                    {query.trim() === '' ? (
                        <div className="px-4 py-10 text-center text-xs text-slate-500 dark:text-slate-400">
                            {t('searchHint')}
                        </div>
                    ) : loading && groups.length === 0 ? (
                        <div className="px-4 py-10 text-center text-xs text-slate-500 dark:text-slate-400">
                            {t('searchSearching')}
                        </div>
                    ) : groups.length === 0 ? (
                        <div className="px-4 py-10 text-center text-xs text-slate-500 dark:text-slate-400">
                            {t('searchEmpty')}
                        </div>
                    ) : (
                        <div id={resultsId} role="listbox" aria-label={t('globalSearch')} className="space-y-3 p-1">
                            {groups.map((group) => (
                                <div key={group.slug} role="group" aria-labelledby={`${resultsId}-${group.slug}-label`}>
                                    <div
                                        id={`${resultsId}-${group.slug}-label`}
                                        className="mb-1 flex items-center justify-between px-2.5 py-1 text-[11px] font-semibold tracking-wider text-slate-500 uppercase dark:text-slate-400"
                                    >
                                        <span className="inline-flex items-center gap-1.5">
                                            <GroupIcon name={group.icon} />
                                            {tLabel(group.label)}
                                        </span>
                                        <span className="font-mono text-[10px]">{group.items.length}</span>
                                    </div>
                                    <div className="space-y-0.5">
                                        {group.items.map((item) => {
                                            const idx = runningIndex++;
                                            const isSelected = idx === activeIdx;
                                            return (
                                                <button
                                                    key={`${group.slug}-${item.id}`}
                                                    id={`${resultsId}-${idx}`}
                                                    role="option"
                                                    aria-selected={isSelected}
                                                    tabIndex={-1}
                                                    type="button"
                                                    onMouseEnter={() => {
                                                        keyboardMove.current = false;
                                                        setActiveIdx(idx);
                                                    }}
                                                    onClick={() => navigateTo(item)}
                                                    className={`flex w-full items-center justify-between rounded-lg px-3 py-2.5 text-start transition ${
                                                        isSelected
                                                            ? 'bg-cyan-500/12 text-cyan-900 dark:bg-cyan-500/20 dark:text-cyan-100'
                                                            : 'text-slate-700 hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800'
                                                    }`}
                                                >
                                                    <div className="min-w-0 pe-3">
                                                        <div className="truncate text-sm font-semibold">
                                                            {item.title}
                                                        </div>
                                                        {item.subtitle && (
                                                            <div className="truncate text-xs text-slate-500 dark:text-slate-400">
                                                                {item.subtitle}
                                                            </div>
                                                        )}
                                                    </div>
                                                    <CornerDownLeft
                                                        className={`h-3.5 w-3.5 shrink-0 ${
                                                            isSelected
                                                                ? 'text-cyan-700 dark:text-cyan-300'
                                                                : 'opacity-25'
                                                        }`}
                                                    />
                                                </button>
                                            );
                                        })}
                                    </div>
                                </div>
                            ))}
                        </div>
                    )}
                </div>

                {/* Footer hints */}
                <div className="flex items-center justify-between border-t border-slate-200 bg-slate-50/70 px-4 py-2 text-[11px] text-slate-500 dark:border-slate-800 dark:bg-slate-900/70 dark:text-slate-400">
                    <div className="flex items-center gap-3">
                        <span className="inline-flex items-center gap-1">
                            <kbd className="rounded border border-slate-300 bg-white px-1 py-0.5 font-mono text-[10px] dark:border-slate-700 dark:bg-slate-800">
                                ↑↓
                            </kbd>
                            {t('searchFooterMove')}
                        </span>
                        <span className="inline-flex items-center gap-1">
                            <kbd className="rounded border border-slate-300 bg-white px-1 py-0.5 font-mono text-[10px] dark:border-slate-700 dark:bg-slate-800">
                                ↵
                            </kbd>
                            {t('searchFooterSelect')}
                        </span>
                    </div>
                    <span className="inline-flex items-center gap-1">
                        <kbd className="rounded border border-slate-300 bg-white px-1 py-0.5 font-mono text-[10px] dark:border-slate-700 dark:bg-slate-800">
                            ESC
                        </kbd>
                        {t('searchFooterClose')}
                    </span>
                </div>
            </div>
        </div>
    );
}
