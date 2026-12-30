import { Head, Link, router } from '@inertiajs/react';
import {
    AlertTriangle,
    ArrowDown,
    ArrowUp,
    ArrowUpDown,
    Ban,
    CheckCircle2,
    ChevronDown,
    ChevronLeft,
    ChevronRight,
    Columns3,
    Download,
    Eye,
    FileText,
    GripVertical,
    LayoutGrid,
    List,
    MinusCircle,
    MoreHorizontal,
    Pencil,
    Plus,
    RotateCcw,
    Search,
    Trash2,
    Upload,
    X,
    XCircle,
    Zap,
} from 'lucide-react';
import { Fragment, useEffect, useMemo, useRef, useState } from 'react';

import ActionModal, { type ActionDef } from '@/components/ActionModal';
import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import type { AsakaNotification } from '@/components/NotificationCenter';
import QueryBuilderBar, { QueryBuilderTrigger, type QueryConstraint } from '@/components/QueryBuilderBar';
import SavedViewsMenu, { hiddenColumnsForView, type SavedView } from '@/components/SavedViewsMenu';
import SchemaRenderer, {
    collectFieldsFromSchema,
    parseRepeaterItems,
    ScreenContext,
    type SchemaField,
    type SchemaNode,
} from '@/components/SchemaRenderer';
import WidgetRenderer, { type WidgetPayload } from '@/components/WidgetRenderer';
import { useDialogFocus, usePopoverFocus } from '@/lib/useDialogFocus';
import { asakaHeaders } from '@/lib/csrf';
import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';
import { LOST_CHANGES_KEY } from '@/lib/unsaved';
import { valueToString } from '@/lib/string';

type Option = {
    value: string;
    label: string;
    color?: string;
};

type Column = {
    name: string;
    label: string;
    type:
        | 'text'
        | 'badge'
        | 'money'
        | 'date'
        | 'belongs_to'
        | 'icon'
        | 'boolean'
        | 'image'
        | 'color'
        | 'toggle'
        | 'checkbox'
        | 'select'
        | 'text_input';
    sortable: boolean;
    searchable: boolean;
    editable?: boolean;
    copyable?: boolean;
    toggleable?: boolean;
    toggled_hidden_by_default?: boolean;
    align?: string;
    summarize?: 'sum' | 'avg' | 'count' | 'range';
    colors?: Record<string, string>;
    labels?: Record<string, string>;
    options?: Option[];
    relation_table?: string;
    relation_label_col?: string;
    description_col?: string;
    prefix?: string;
    suffix?: string;
    // ISO 4217 code of a money column; USD when the app sets none.
    currency?: string;
    circular?: boolean;
};

type Action = ActionDef;

type Filter = {
    name: string;
    label: string;
    type?: 'select' | 'date_range' | 'number_range' | 'ternary' | 'custom' | 'trashed' | 'query_builder';
    options?: Option[];
    constraints?: QueryConstraint[];
    true_label?: string;
    false_label?: string;
};

type TableTab = {
    key: string;
    label: string;
    icon?: string;
    badge_color?: string;
    count: number;
};

type TableGroup = {
    column: string;
    label: string;
    collapsible?: boolean;
};

type Field = SchemaField;

type RelationTab = {
    slug: string;
    label: string;
    columns: Column[];
};

type RelatedState = {
    records: Record<string, unknown>[];
    total: number;
    server_ms: number;
    loading: boolean;
};

type StatCard = {
    label: string;
    value: string;
    description?: string;
    tone?: 'default' | 'emerald' | 'amber' | 'sky' | 'rose';
};

type Props = {
    saved_views?: SavedView[];
    active_view?: SavedView | null;
    panel_title: string;
    prefix: string;
    panel?: PanelMeta;
    navigation: NavItemDef[];
    permissions?: {
        create: boolean;
        update: boolean;
        delete: boolean;
    };
    schema: {
        slug: string;
        label: string;
        singular_label: string;
        icon: string;
        group: string;
        cluster?: string;
        page_mode?: 'modal' | 'page' | 'slideover';
        has_view_page?: boolean;
        soft_deletes?: boolean;
        poll_interval_sec?: number;
        reorder_column?: string;
        table_layout?: string;
        columns: Column[];
        filters: Filter[];
        tabs?: TableTab[];
        groups?: TableGroup[];
        fields: Field[];
        form_schema?: SchemaNode[];
        header_actions?: Action[];
        row_actions?: Action[];
        bulk_actions?: Action[];
        relations?: RelationTab[];
    };
    relation_options?: Record<string, Option[]>;
    stats?: StatCard[];
    header_widgets?: WidgetPayload[];
    footer_widgets?: WidgetPayload[];
    summaries?: Record<string, number | string>;
    // The range of a column as numbers, so that the page writes it in its language.
    summary_details?: Record<string, { min: number; max: number }>;
    // The count and the totals of each group on this page over every row that matches.
    group_summaries?: Record<
        string,
        {
            count: number;
            values?: Record<string, number>;
            ranges?: Record<string, { min: number; max: number }>;
        }
    >;
    records: Record<string, unknown>[];
    record_meta?: Record<
        string,
        {
            can_view?: boolean;
            can_update?: boolean;
            can_delete?: boolean;
            actions?: Record<string, { visible?: boolean; disabled?: boolean; url?: string }>;
        }
    >;
    server_ms?: number;
    meta: {
        total: number;
        per_page: number;
        current_page: number;
        last_page: number;
        pagination_mode?: string;
        has_next?: boolean;
        has_prev?: boolean;
        next_cursor?: string;
        prev_cursor?: string;
        query_sql?: string;
        query_ms?: number;
        ran_count_query?: boolean;
    };
    query: {
        search: string;
        sort: string;
        dir: 'asc' | 'desc';
        per_page?: number;
        tab?: string;
        group?: string;
        cursor?: string;
        filters: Record<string, string>;
    };
    flash?: string | null;
    bulk_result?: BulkResultProps | null;
    notifications?: AsakaNotification[] | null;
    ga_id?: string;
};

type BulkStatus = 'done' | 'rejected' | 'failed' | 'skipped';

type BulkEntry = { id: RecordKey; label?: string; status: BulkStatus; reason?: string; code?: string };

// What the server says about the last bulk delete or bulk action (a flash, so it is there once).
type BulkResultProps = {
    request_id?: string;
    action: string;
    kind: 'delete' | 'action';
    total: number;
    done: number;
    rejected: number;
    failed: number;
    skipped: number;
    blocked: boolean;
    all_or_nothing: boolean;
    details: boolean;
    entries: BulkEntry[];
    more: number;
    refused_ids?: RecordKey[];
};

const BULK_REASON_KEYS: Record<string, string> = {
    forbidden: 'bulkReasonForbidden',
    not_found: 'bulkReasonNotFound',
    blocked: 'bulkReasonBlocked',
    stopped: 'bulkReasonStopped',
    failed: 'bulkReasonFailed',
    cancelled: 'bulkReasonCancelled',
    refused: 'bulkReasonRefused',
    already_deleted: 'bulkReasonAlreadyDeleted',
};

// The request that the last bulk run sent, kept in memory (never in storage: an action's form data may be private)
// so "Continue without the refused rows" can send it again. After a reload it is gone and the button is not offered.
type BulkRequest = { url: string; body: Record<string, unknown>; kind: 'delete' | 'action' };
let lastBulkRequest: BulkRequest | null = null;

function newRequestId(): string {
    if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID();
    return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

function BulkResultBanner({
    result,
    onContinue,
    onDismiss,
    busy,
}: {
    result: BulkResultProps;
    onContinue?: () => void;
    onDismiss: () => void;
    busy: boolean;
}) {
    const { t, tLabel } = useI18n();
    const problems = result.rejected + result.failed > 0 || result.blocked;
    const counts: { status: BulkStatus; n: number; key: string; Icon: typeof Ban }[] = [
        { status: 'done', n: result.done, key: 'bulkCountDone', Icon: CheckCircle2 },
        { status: 'rejected', n: result.rejected, key: 'bulkCountRejected', Icon: Ban },
        { status: 'failed', n: result.failed, key: 'bulkCountFailed', Icon: XCircle },
        { status: 'skipped', n: result.skipped, key: 'bulkCountSkipped', Icon: MinusCircle },
    ];
    const statusKey: Record<BulkStatus, string> = {
        done: 'bulkDone',
        rejected: 'bulkRejected',
        failed: 'bulkFailed',
        skipped: 'bulkSkipped',
    };
    return (
        <section
            role="status"
            aria-live="polite"
            aria-label={t('bulkResultTitle', { action: tLabel(result.action) })}
            className={`focus-visible:ring-2 focus-visible:ring-cyan-500 rounded-xl border p-4 text-sm ${
                problems
                    ? 'border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-100'
                    : 'border-emerald-300 bg-emerald-50 text-emerald-900 dark:border-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-100'
            }`}
        >
            <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                    <h2 className="flex items-center gap-2 font-semibold">
                        {problems ? (
                            <AlertTriangle className="h-4 w-4 shrink-0" aria-hidden="true" />
                        ) : (
                            <CheckCircle2 className="h-4 w-4 shrink-0" aria-hidden="true" />
                        )}
                        {t('bulkResultTitle', { action: tLabel(result.action) })}
                    </h2>
                    <ul className="mt-2 flex flex-wrap gap-x-4 gap-y-1">
                        {counts
                            .filter((c) => c.n > 0 || c.status === 'done')
                            .map(({ status, n, key, Icon }) => (
                                <li key={status} className="inline-flex items-center gap-1.5">
                                    <Icon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                                    <span>{t(key, { count: n })}</span>
                                </li>
                            ))}
                    </ul>
                    {result.blocked && <p className="mt-2">{t('bulkBlockedNote')}</p>}
                </div>
                <button
                    type="button"
                    onClick={onDismiss}
                    aria-label={t('bulkDismiss')}
                    className="shrink-0 rounded-md p-1 hover:bg-black/5 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-cyan-600 dark:hover:bg-white/10"
                >
                    <X className="h-4 w-4" aria-hidden="true" />
                </button>
            </div>

            {result.entries.length > 0 && (
                <ul className="mt-3 max-h-64 divide-y divide-black/10 overflow-y-auto rounded-lg border border-black/10 bg-white/60 text-start dark:divide-white/10 dark:border-white/10 dark:bg-slate-900/40">
                    {result.entries.map((e) => {
                        const Icon = e.status === 'failed' ? XCircle : Ban;
                        const reasonKey = e.code ? BULK_REASON_KEYS[e.code] : undefined;
                        return (
                            <li key={String(e.id)} className="flex items-start gap-2 px-3 py-2">
                                <Icon className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                                <span className="min-w-0">
                                    <span className="font-medium">
                                        <span className="sr-only">{t(statusKey[e.status])}: </span>
                                        {e.label || `#${e.id}`}
                                    </span>
                                    {e.reason && (
                                        <span className="text-slate-600 dark:text-slate-300">
                                            {' — '}
                                            {reasonKey ? t(reasonKey) : e.reason}
                                        </span>
                                    )}
                                </span>
                            </li>
                        );
                    })}
                    {result.more > 0 && (
                        <li className="px-3 py-2 text-slate-600 dark:text-slate-300">
                            {t('bulkMoreRows', { count: result.more })}
                        </li>
                    )}
                </ul>
            )}
            {!result.details && result.rejected + result.failed > 0 && (
                <p className="mt-2 text-xs">{t('bulkNoDetails')}</p>
            )}

            {onContinue && (
                <div className="mt-3">
                    <button
                        type="button"
                        onClick={onContinue}
                        disabled={busy}
                        className="inline-flex items-center gap-1.5 rounded-lg bg-slate-800 px-3 py-1.5 text-xs font-semibold text-white hover:bg-slate-700 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-cyan-600 disabled:opacity-50 dark:bg-slate-200 dark:text-slate-900 dark:hover:bg-white"
                    >
                        {t('bulkContinueWithout')}
                    </button>
                </div>
            )}
        </section>
    );
}

const BADGE_CLASSES: Record<string, string> = {
    emerald: 'bg-emerald-500/15 text-emerald-700 ring-1 ring-emerald-500/30 dark:text-emerald-300',
    amber: 'bg-amber-500/15 text-amber-800 ring-1 ring-amber-500/30 dark:text-amber-300',
    sky: 'bg-sky-500/15 text-sky-700 ring-1 ring-sky-500/30 dark:text-sky-300',
    indigo: 'bg-indigo-500/15 text-indigo-700 ring-1 ring-indigo-500/30 dark:text-indigo-300',
    rose: 'bg-rose-500/15 text-rose-700 ring-1 ring-rose-500/30 dark:text-rose-300',
    default: 'bg-slate-500/15 text-slate-700 ring-1 ring-slate-500/30 dark:text-slate-300',
};

const STAT_ACCENT: Record<string, string> = {
    emerald: 'text-emerald-700 dark:text-emerald-400',
    amber: 'text-amber-700 dark:text-amber-400',
    sky: 'text-sky-700 dark:text-sky-400',
    rose: 'text-rose-600 dark:text-rose-400',
    default: 'text-slate-900 dark:text-white',
};

const ROW_ACTION_CLASSES: Record<string, string> = {
    emerald:
        'border-emerald-200 bg-emerald-50 text-emerald-700 hover:bg-emerald-100 dark:border-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300 dark:hover:bg-emerald-900/60',
    sky: 'border-sky-200 bg-sky-50 text-sky-700 hover:bg-sky-100 dark:border-sky-800 dark:bg-sky-950/60 dark:text-sky-300 dark:hover:bg-sky-900/60',
    amber: 'border-amber-200 bg-amber-50 text-amber-800 hover:bg-amber-100 dark:border-amber-800 dark:bg-amber-950/60 dark:text-amber-300 dark:hover:bg-amber-900/60',
    rose: 'border-rose-200 bg-rose-50 text-rose-700 hover:bg-rose-100 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-300 dark:hover:bg-rose-900/60',
    default:
        'border-slate-200 bg-slate-50 text-slate-700 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700',
};

const BULK_ACTION_CLASSES: Record<string, string> = {
    emerald: 'bg-emerald-700 text-white hover:bg-emerald-800',
    sky: 'bg-sky-700 text-white hover:bg-sky-800',
    amber: 'bg-amber-700 text-white hover:bg-amber-800',
    rose: 'bg-rose-600 text-white hover:bg-rose-700',
    default: 'bg-slate-700 text-white hover:bg-slate-600',
};

const HEADER_BTN =
    'inline-flex h-8 items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-2.5 text-xs font-medium whitespace-nowrap text-slate-700 shadow-xs transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700';

// A record's key is a number for an integer id and a string for a uuid, a ulid
// or any other id; it is never converted with Number().
type RecordKey = string | number;

function recordKey(value: unknown): RecordKey {
    return typeof value === 'number' ? value : String(value);
}

const AGG_LABEL_KEYS = { sum: 'aggSum', avg: 'aggAvg', count: 'aggCount', range: 'aggRange' } as const;

function getXsrfToken(): string {
    const m = document.cookie.match(/(?:^|; )XSRF-TOKEN=([^;]+)/);
    return m ? decodeURIComponent(m[1]) : '';
}

function parseCSVHeaderLine(text: string): string[] {
    const cleaned = text.replace(/^\uFEFF/, '');
    const headers: string[] = [];
    let current = '';
    let inQuotes = false;

    for (let i = 0; i < cleaned.length; i++) {
        const ch = cleaned[i];
        if (inQuotes) {
            if (ch === '"') {
                if (cleaned[i + 1] === '"') {
                    current += '"';
                    i++;
                } else {
                    inQuotes = false;
                }
            } else {
                current += ch;
            }
        } else if (ch === '"') {
            inQuotes = true;
        } else if (ch === ',') {
            headers.push(current.trim());
            current = '';
        } else if (ch === '\r' || ch === '\n') {
            break;
        } else {
            current += ch;
        }
    }

    if (current.length > 0 || headers.length > 0) {
        headers.push(current.trim());
    }

    return headers.filter((h) => h.length > 0);
}

export default function ResourceIndex({
    saved_views,
    active_view = null,
    panel_title: panelTitle,
    prefix,
    panel,
    navigation,
    permissions = { create: true, update: true, delete: true },
    schema,
    relation_options: relationOptions = {},
    stats = [],
    header_widgets: headerWidgets,
    footer_widgets: footerWidgets,
    summaries = {},
    summary_details = {},
    group_summaries = {},
    records,
    record_meta: recordMeta = {},
    server_ms: serverMs = 0,
    meta,
    query,
    flash,
    bulk_result: bulkResult,
    notifications,
    ga_id: gaId,
}: Props) {
    const { t, tLabel } = useI18n();
    const fmt = useFormat();
    // A prefix or suffix the app set is kept as it is; otherwise the currency of the column decides the symbol.
    const formatMoney = (value: unknown, col?: Pick<Column, 'prefix' | 'suffix' | 'currency'>): string => {
        const n = Number(value ?? 0);
        if (Number.isNaN(n)) return valueToString(value ?? '');
        if (col && (col.prefix || col.suffix)) {
            return `${col.prefix ?? ''}${fmt.number(n, { maximumFractionDigits: 3 })}${col.suffix ?? ''}`;
        }
        return fmt.money(n, col?.currency || 'USD');
    };
    const resolvedPanel: PanelMeta = panel ?? { title: panelTitle, prefix };
    const [activeActionModal, setActiveActionModal] = useState<{
        action: Action;
        ids: RecordKey[];
        selection: Record<string, unknown>;
    } | null>(null);
    const [rows, setRows] = useState<Record<string, unknown>[]>(records);
    const [searchText, setSearchText] = useState(query.search || '');
    const [selectedIds, setSelectedIds] = useState<RecordKey[]>([]);
    // "Select all N matching": the server reads the list's rows again; these are the ones left out.
    const [allMatching, setAllMatching] = useState(false);
    const [exceptIds, setExceptIds] = useState<RecordKey[]>([]);
    const [bulkError, setBulkError] = useState<string | null>(null);
    const [bulkBusy, setBulkBusy] = useState(false);
    const bulkBusyRef = useRef(false);
    const [bulkDismissed, setBulkDismissed] = useState<BulkResultProps | null>(null);
    const [drawerOpen, setDrawerOpen] = useState(false);
    const [editingId, setEditingId] = useState<RecordKey | null>(null);
    const [activeTab, setActiveTab] = useState<string>('details');
    const [relatedMap, setRelatedMap] = useState<Record<string, RelatedState>>({});
    const [editingCell, setEditingCell] = useState<{
        rowId: RecordKey;
        colName: string;
        colType: Column['type'];
        value: string;
        originalValue: string;
        // The value the cell showed, as the server sent it: an inline edit is refused if it is not what is stored.
        expected: unknown;
    } | null>(null);
    const [inlineConflict, setInlineConflict] = useState<string | null>(null);
    const cancelInlineRef = useRef(false);
    const [formValues, setFormValues] = useState<Record<string, unknown>>({});
    const [formErrors, setFormErrors] = useState<Record<string, string>>({});
    const [submitting, setSubmitting] = useState(false);
    const [importOpen, setImportOpen] = useState(false);
    const drawerRef = useDialogFocus(drawerOpen, () => setDrawerOpen(false));
    const importRef = useDialogFocus(importOpen, () => setImportOpen(false));
    const [importFile, setImportFile] = useState<File | null>(null);
    const [importText, setImportText] = useState('');
    const [importHeaders, setImportHeaders] = useState<string[]>([]);
    const [importMapping, setImportMapping] = useState<Record<string, string>>({});
    const [importCsvRaw, setImportCsvRaw] = useState('');
    const [importing, setImporting] = useState(false);
    const [importingAsync, setImportingAsync] = useState(false);
    const [rangeDraft, setRangeDraft] = useState<Record<string, string>>(() => ({ ...query.filters }));
    const rangeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const [toast, setToast] = useState<string | null>(flash ?? null);
    // A page that was left with input it could not save says so here, until it is dismissed.
    const [lostNotice, setLostNotice] = useState<string | null>(null);
    useEffect(() => {
        try {
            const text = window.sessionStorage.getItem(LOST_CHANGES_KEY);
            if (!text) return;
            window.sessionStorage.removeItem(LOST_CHANGES_KEY);
            setLostNotice(text);
        } catch {
            // no storage
        }
    }, []);
    const [lastMetric, setLastMetric] = useState<{ label: string; ms: number }>({
        label: resolvedPanel.server_label ?? 'Go + PG',
        ms: serverMs,
    });
    const searchMounted = useRef(false);

    const [hiddenCols, setHiddenCols] = useState<Record<string, boolean>>(() =>
        hiddenColumnsForView(schema.columns, active_view),
    );
    const [columnsMenuOpen, setColumnsMenuOpen] = useState(false);
    const [sqlOpen, setSqlOpen] = useState(() => meta.pagination_mode === 'cursor');
    const [qbOpen, setQbOpen] = useState(false);
    const columnsMenuRef = useRef<HTMLDivElement | null>(null);
    const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>({});
    const [draggedId, setDraggedId] = useState<RecordKey | null>(null);
    const [dragOverId, setDragOverId] = useState<RecordKey | null>(null);
    const [openActionGroup, setOpenActionGroup] = useState<string | null>(null);
    const columnsFocusRef = usePopoverFocus(columnsMenuOpen, () => setColumnsMenuOpen(false));
    const actionMenuTriggerRef = useRef<HTMLButtonElement | null>(null);
    const actionMenuRef = usePopoverFocus(openActionGroup, () => setOpenActionGroup(null));
    const [layout, setLayout] = useState<'table' | 'grid'>(() => (schema.table_layout === 'grid' ? 'grid' : 'table'));

    useEffect(() => {
        setColumnsMenuOpen(false);
        setQbOpen(false);
        setCollapsedGroups({});
        setOpenActionGroup(null);
        setLayout(schema.table_layout === 'grid' ? 'grid' : 'table');
    }, [schema.slug, schema.table_layout]);

    useEffect(() => {
        setHiddenCols(hiddenColumnsForView(schema.columns, active_view));
    }, [schema.slug, schema.table_layout, active_view?.id, JSON.stringify(active_view?.hidden_columns)]);

    useEffect(() => {
        setCollapsedGroups({});
    }, [query.group]);

    useEffect(() => {
        if (!columnsMenuOpen && !openActionGroup) return;
        const onMouseDown = (e: MouseEvent) => {
            if (columnsMenuOpen && columnsMenuRef.current && !columnsMenuRef.current.contains(e.target as Node)) {
                setColumnsMenuOpen(false);
            }
            if (openActionGroup) {
                const target = e.target as HTMLElement | null;
                if (!target?.closest('[data-action-group-menu], [role="dialog"]')) {
                    setOpenActionGroup(null);
                }
            }
        };
        document.addEventListener('mousedown', onMouseDown);
        return () => {
            document.removeEventListener('mousedown', onMouseDown);
        };
    }, [columnsMenuOpen, openActionGroup]);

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
                page_title: `${tLabel(schema.label)} — ${panelTitle}`,
            });
        }
    }, [gaId, schema.slug, panelTitle]);

    useEffect(() => {
        setRows(records);
    }, [records]);

    useEffect(() => {
        setLastMetric({ label: resolvedPanel.server_label ?? 'Go + PG', ms: serverMs });
    }, [serverMs, records]);

    useEffect(() => {
        if (!searchMounted.current) {
            searchMounted.current = true;
            return;
        }
        if (searchText === (query.search || '')) return;
        const timer = setTimeout(() => {
            visitWithParams({ search: searchText.trim(), page: 1 });
        }, 120);
        return () => clearTimeout(timer);
    }, [searchText]);

    useEffect(() => {
        setSearchText(query.search || '');
        setSelectedIds([]);
    }, [schema.slug, query.search, meta.current_page]);

    // "All matching" survives a change of page; a change of what matches (search, tab, any filter, deleted rows) ends it.
    useEffect(() => {
        setAllMatching(false);
        setExceptIds([]);
    }, [schema.slug, query.search, query.tab, JSON.stringify(query.filters || {})]);

    useEffect(() => {
        setRangeDraft({ ...query.filters });
    }, [schema.slug, query.filters]);

    useEffect(() => {
        if (!flash) return;
        setToast(flash);
        const t = setTimeout(() => setToast(null), 3500);
        return () => clearTimeout(t);
    }, [flash]);

    const baseUrl = `${prefix}/${schema.slug}`;

    const effectiveFields = useMemo(() => {
        if (schema.form_schema && schema.form_schema.length > 0) {
            return collectFieldsFromSchema(schema.form_schema);
        }
        return schema.fields ?? [];
    }, [schema.form_schema, schema.fields]);

    const fieldSections = useMemo(() => {
        const sections: { name: string; fields: Field[] }[] = [];
        const byName = new Map<string, { name: string; fields: Field[] }>();
        for (const f of schema.fields ?? []) {
            const key = f.section || '';
            let sec = byName.get(key);
            if (!sec) {
                sec = { name: key, fields: [] };
                byName.set(key, sec);
                sections.push(sec);
            }
            sec.fields.push(f);
        }
        return sections;
    }, [schema.fields]);

    function visitWithParams(overrides: Record<string, string | number | undefined>) {
        const params: Record<string, string> = {};
        if (active_view) params.view = String(active_view.id);
        if (searchText.trim()) params.search = searchText.trim();
        if (query.sort) params.sort = query.sort;
        if (query.dir) params.dir = query.dir;
        if (query.tab) params.tab = query.tab;
        if (query.group) params.group = query.group;
        if (meta.per_page) params.per_page = String(meta.per_page);
        for (const [k, v] of Object.entries(query.filters || {})) {
            if (v) params[`filter_${k}`] = v;
        }
        for (const [k, v] of Object.entries(overrides)) {
            if (v === undefined || v === '') {
                delete params[k];
            } else {
                params[k] = String(v);
            }
        }
        router.get(baseUrl, params, { preserveState: true, preserveScroll: true });
    }

    async function cycleBadgeInline(e: React.MouseEvent, rowId: RecordKey, col: Column, currentVal: string) {
        e.stopPropagation();
        const keys = Object.keys(col.labels ?? {});
        if (keys.length < 2) return;
        const nextVal = keys[(keys.indexOf(currentVal) + 1) % keys.length];

        // Optimistic UI update in React (0 ms perceived latency)
        setRows((prev) => prev.map((r) => (recordKey(r.id) === rowId ? { ...r, [col.name]: nextVal } : r)));

        try {
            const resp = await fetch(`${baseUrl}/${rowId}/inline`, {
                method: 'PATCH',
                headers: {
                    'Content-Type': 'application/json',
                    'X-XSRF-TOKEN': getXsrfToken(),
                },
                body: JSON.stringify({ field: col.name, value: nextVal, expected: currentVal }),
            });
            if (resp.ok) {
                const json = (await resp.json()) as { server_ms?: number };
                setLastMetric({ label: 'Inline PATCH', ms: json.server_ms ?? 0 });
            } else if (resp.status === 409) {
                await showInlineConflict(resp, rowId, col.name, currentVal);
            }
        } catch {
            // ignore network error in demo
        }
    }

    // Someone else changed the value that the cell showed: put their value back and say so.
    async function showInlineConflict(resp: Response, rowId: RecordKey, colName: string, fallback: unknown) {
        const body = (await resp.json().catch(() => null)) as {
            changed?: { field: string; label: string; current: unknown }[];
        } | null;
        const change = body?.changed?.find((c) => c.field === colName);
        const current = change ? change.current : fallback;
        setRows((prev) => prev.map((r) => (recordKey(r.id) === rowId ? { ...r, [colName]: current } : r)));
        const label = tLabel(change?.label ?? colName);
        if (!change) {
            // The server did not say what the value is now (it is not one the page may show).
            setInlineConflict(t('inlineStaleNoValue', { label }));
            return;
        }
        const shown =
            current === null || current === undefined || current === '' ? t('emptyValue') : valueToString(current);
        setInlineConflict(t('inlineStale', { label, value: shown }));
    }

    async function commitInlineEdit() {
        if (cancelInlineRef.current) {
            cancelInlineRef.current = false;
            setEditingCell(null);
            return;
        }
        if (!editingCell) return;
        const { rowId, colName, colType, value, originalValue, expected } = editingCell;
        setEditingCell(null);

        const trimmed = value.trim();
        if (trimmed === originalValue.trim()) return;

        let payloadValue: string | number = trimmed;
        if (colType === 'money') {
            const num = Number(trimmed);
            if (trimmed === '' || Number.isNaN(num)) return;
            payloadValue = Math.round(num);
        }

        // Optimistic UI update
        setRows((prev) => prev.map((r) => (recordKey(r.id) === rowId ? { ...r, [colName]: payloadValue } : r)));

        try {
            const resp = await fetch(`${baseUrl}/${rowId}/inline`, {
                method: 'PATCH',
                headers: {
                    'Content-Type': 'application/json',
                    'X-XSRF-TOKEN': getXsrfToken(),
                },
                body: JSON.stringify({ field: colName, value: payloadValue, expected }),
            });
            if (resp.ok) {
                const json = (await resp.json()) as { server_ms?: number };
                setLastMetric({ label: 'Inline PATCH', ms: json.server_ms ?? 0 });
            } else if (resp.status === 409) {
                await showInlineConflict(resp, rowId, colName, expected);
            } else {
                // Revert on validation error
                const revertVal: string | number = colType === 'money' ? Number(originalValue) : originalValue;
                setRows((prev) => prev.map((r) => (recordKey(r.id) === rowId ? { ...r, [colName]: revertVal } : r)));
            }
        } catch {
            // ignore network error in demo
        }
    }

    async function fetchRelated(recordId: RecordKey, relSlug: string) {
        setRelatedMap((prev) => ({
            ...prev,
            [relSlug]: {
                records: prev[relSlug]?.records ?? [],
                total: prev[relSlug]?.total ?? 0,
                server_ms: prev[relSlug]?.server_ms ?? 0,
                loading: true,
            },
        }));
        try {
            const resp = await fetch(`${baseUrl}/${recordId}/related/${relSlug}`);
            if (resp.ok) {
                const json = (await resp.json()) as {
                    records: Record<string, unknown>[];
                    total: number;
                    server_ms: number;
                };
                setRelatedMap((prev) => ({
                    ...prev,
                    [relSlug]: {
                        records: json.records ?? [],
                        total: json.total ?? 0,
                        server_ms: json.server_ms ?? 0,
                        loading: false,
                    },
                }));
            } else {
                setRelatedMap((prev) => ({
                    ...prev,
                    [relSlug]: {
                        records: [],
                        total: 0,
                        server_ms: 0,
                        loading: false,
                    },
                }));
            }
        } catch {
            setRelatedMap((prev) => ({
                ...prev,
                [relSlug]: {
                    records: [],
                    total: 0,
                    server_ms: 0,
                    loading: false,
                },
            }));
        }
    }

    function handleSearchSubmit(e: React.FormEvent) {
        e.preventDefault();
        visitWithParams({ search: searchText.trim(), page: 1 });
    }

    function toggleSort(col: string) {
        const nextDir = query.sort === col && query.dir === 'asc' ? 'desc' : 'asc';
        visitWithParams({ sort: col, dir: nextDir, page: 1 });
    }

    function openCreate() {
        if (schema.page_mode === 'page') {
            router.visit(`${baseUrl}/create`);
            return;
        }
        const defaults: Record<string, unknown> = {};
        for (const f of effectiveFields) {
            if (f.type === 'belongs_to') {
                const opts = relationOptions[f.name] ?? [];
                defaults[f.name] = opts.length > 0 ? opts[0].value : '';
            } else if (f.type === 'repeater') {
                defaults[f.name] = [];
            } else {
                defaults[f.name] = f.default !== undefined ? f.default : '';
            }
        }
        setEditingId(null);
        setActiveTab('details');
        setRelatedMap({});
        setFormValues(defaults);
        setFormErrors({});
        setDrawerOpen(true);
    }

    function openEdit(row: Record<string, unknown>) {
        const recordId = recordKey(row.id);
        if (schema.page_mode === 'page') {
            router.visit(`${baseUrl}/${recordId}/edit`);
            return;
        }
        const vals: Record<string, unknown> = {};
        for (const f of effectiveFields) {
            const raw = row[f.name];
            if (f.type === 'belongs_to') {
                vals[f.name] = raw === null || raw === undefined ? '' : valueToString(raw);
            } else if (f.type === 'repeater') {
                vals[f.name] = parseRepeaterItems(raw);
            } else {
                vals[f.name] = raw === null || raw === undefined ? '' : (raw as string | number);
            }
        }
        setEditingId(recordId);
        setActiveTab('details');
        setRelatedMap({});
        setFormValues(vals);
        setFormErrors({});
        setDrawerOpen(true);

        if (schema.relations && schema.relations.length > 0) {
            for (const rel of schema.relations) {
                void fetchRelated(recordId, rel.slug);
            }
        }
    }

    function handleSave(e: React.FormEvent) {
        e.preventDefault();
        setSubmitting(true);
        setFormErrors({});

        const url = editingId ? `${baseUrl}/${editingId}` : baseUrl;
        const method = editingId ? 'put' : 'post';

        // The fields that the user may not edit are shown, never sent: a save cannot change them.
        const readOnly = new Set(
            [...collectFieldsFromSchema(schema.form_schema), ...(schema.fields ?? [])]
                .filter((f) => f.not_editable)
                .map((f) => f.name),
        );
        const payload = Object.fromEntries(Object.entries(formValues).filter(([name]) => !readOnly.has(name)));

        // Saved with fetch, as the create and edit pages do: the server answers a failed check with
        // 422 JSON, which an Inertia visit would show as an error page instead of under the fields.
        // A save that worked answers with a redirect, which is not followed so the flash stays.
        void (async () => {
            try {
                const res = await fetch(url, {
                    method: method.toUpperCase(),
                    headers: asakaHeaders(true),
                    body: JSON.stringify(payload),
                    redirect: 'manual',
                });
                if (res.status === 422 || res.status === 409) {
                    const body = await res.json().catch(() => null);
                    const errors = (body?.errors as Record<string, string> | undefined) ?? {};
                    setFormErrors(
                        Object.keys(errors).length > 0
                            ? errors
                            : { _form: body?.message ?? t('bulkRequestFailedStatus', { status: res.status }) },
                    );
                    return;
                }
                if (!res.ok && res.type !== 'opaqueredirect') {
                    setFormErrors({ _form: t('bulkRequestFailedStatus', { status: res.status }) });
                    return;
                }
                setDrawerOpen(false);
                router.reload();
            } finally {
                setSubmitting(false);
            }
        })();
    }

    function handleDelete(id: RecordKey) {
        if (!window.confirm(t('confirmDelete', { label: tLabel(schema.singular_label), id }))) return;
        router.delete(`${baseUrl}/${id}`, { preserveScroll: true });
    }

    const selectedCount = allMatching ? Math.max(0, meta.total - exceptIds.length) : selectedIds.length;
    const isSelected = (id: RecordKey) => (allMatching ? !exceptIds.includes(id) : selectedIds.includes(id));

    function toggleRow(id: RecordKey, on: boolean) {
        if (allMatching) {
            setExceptIds((prev) => (on ? prev.filter((x) => x !== id) : [...prev, id]));
            return;
        }
        setSelectedIds((prev) => (on ? [...prev, id] : prev.filter((x) => x !== id)));
    }

    const rowSelection = (id: RecordKey): Record<string, unknown> => ({ selection: { mode: 'ids', ids: [id] } });

    function clearSelection() {
        setSelectedIds([]);
        setAllMatching(false);
        setExceptIds([]);
    }

    // What the server needs to find the same rows again: the list's own search, tab and filters.
    function currentQuery(): Record<string, string> {
        const q: Record<string, string> = {};
        if (query.search) q.search = query.search;
        if (query.tab) q.tab = query.tab;
        for (const [k, v] of Object.entries(query.filters || {})) {
            if (v) q[`filter_${k}`] = v;
        }
        return q;
    }

    // The picked rows, or "all matching" with the rows that were left out. The server counts; it is not told how many.
    function selectionBody(): Record<string, unknown> {
        if (allMatching) {
            // expected_max: the server refuses if more rows match than the list showed, so a list that grew is reviewed first.
            return {
                selection: {
                    mode: 'all',
                    query: currentQuery(),
                    except: exceptIds,
                    expected_max: Math.max(0, meta.total - exceptIds.length),
                },
            };
        }
        return { selection: { mode: 'ids', ids: selectedIds } };
    }

    // Posts with fetch, so that a refusal (422: over the limit) is shown here and the redirect is not followed:
    // the result waits in the flash for the reload.
    async function postBulk(
        url: string,
        body: Record<string, unknown>,
        kind: 'delete' | 'action' = 'action',
    ): Promise<boolean> {
        if (bulkBusyRef.current) return false;
        bulkBusyRef.current = true;
        setBulkError(null);
        setBulkBusy(true);
        const payload = { request_id: newRequestId(), ...body };
        try {
            const res = await fetch(url, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify(payload),
                redirect: 'manual',
            });
            if (res.status === 422 || res.status === 409) {
                const json = (await res.json().catch(() => ({}))) as {
                    code?: string;
                    limit?: number;
                    errors?: Record<string, string>;
                };
                setBulkError(
                    json.code === 'bulk_limit'
                        ? t('bulkLimitExceeded', { limit: json.limit ?? 0 })
                        : json.code === 'list_changed'
                          ? t('bulkListChanged')
                          : (json.errors?._form ?? t('bulkRequestFailed')),
                );
                return false;
            }
            if (res.status === 419 || res.headers.get('x-csrf-error') === 'token-mismatch') {
                setBulkError(t('bulkExpired'));
                return false;
            }
            if (res.type !== 'opaqueredirect' && !res.ok) {
                setBulkError(t('bulkRequestFailedStatus', { status: res.status }));
                return false;
            }
            lastBulkRequest = { url, body: payload, kind };
            setBulkDismissed(null);
            clearSelection();
            router.reload();
            return true;
        } catch {
            setBulkError(t('bulkRequestFailed'));
            return false;
        } finally {
            bulkBusyRef.current = false;
            setBulkBusy(false);
        }
    }

    // The same request again, with the refused rows left out.
    function continueWithoutRefused() {
        const last = lastBulkRequest;
        const refused = bulkResult?.refused_ids ?? [];
        // Only the request that this result belongs to is sent again (the request_id says which).
        if (
            !last ||
            refused.length === 0 ||
            !bulkResult?.request_id ||
            last.body.request_id !== bulkResult.request_id
        ) {
            return;
        }
        if (last.kind === 'delete' && !window.confirm(t('confirmContinueDelete'))) return;
        const sel = { ...(last.body.selection as Record<string, unknown> | undefined) };
        sel.except = [...((sel.except as RecordKey[] | undefined) ?? []), ...refused];
        if (typeof sel.expected_max === 'number') sel.expected_max = Math.max(0, sel.expected_max - refused.length);
        const { request_id: _previous, ...rest } = last.body;
        void _previous;
        void postBulk(last.url, { ...rest, selection: sel }, last.kind);
    }

    function handleBulkDelete() {
        if (selectedCount === 0) return;
        const message = allMatching
            ? t('confirmBulkDeleteAll', { count: selectedCount })
            : t('confirmBulkDelete', { count: selectedCount });
        if (!window.confirm(message)) return;
        void postBulk(`${baseUrl}/bulk-delete`, selectionBody(), 'delete');
    }

    // The caller decides what the action is for: a row action gets that row, a header action gets no selection
    // (null), a bulk action gets the current selection.
    function handleCustomAction(action: Action, body: Record<string, unknown> | null) {
        const requestBody = { request_id: newRequestId(), ...body };
        if ((action.form && action.form.length > 0) || action.modal_heading || action.slide_over) {
            setActiveActionModal({ action, ids: [], selection: requestBody });
            return;
        }
        if (action.url) {
            if (!/^(?:https?:\/\/|\/(?!\/))/i.test(action.url.trim())) {
                return;
            }
            if (action.open_in_new_tab) {
                window.open(action.url, '_blank', 'noopener,noreferrer');
            } else {
                router.visit(action.url);
            }
            return;
        }
        if (action.confirm_message && !window.confirm(tLabel(action.confirm_message))) return;
        void postBulk(`${baseUrl}/actions/${action.name}`, requestBody);
    }

    useEffect(() => {
        if (!schema.poll_interval_sec || schema.poll_interval_sec <= 0) return;
        const id = window.setInterval(() => {
            router.reload({
                only: ['records', 'meta', 'stats', 'summaries', 'summary_details', 'group_summaries', 'server_ms'],
            });
        }, schema.poll_interval_sec * 1000);
        return () => window.clearInterval(id);
    }, [schema.poll_interval_sec]);

    function handleRangeChange(filterKey: string, value: string, debounceMs = 0) {
        setRangeDraft((prev) => ({ ...prev, [filterKey]: value }));
        if (rangeTimerRef.current) {
            clearTimeout(rangeTimerRef.current);
            rangeTimerRef.current = null;
        }
        const apply = () => {
            visitWithParams({ [`filter_${filterKey}`]: value.trim(), page: 1 });
        };
        if (debounceMs > 0) {
            rangeTimerRef.current = setTimeout(apply, debounceMs);
        } else {
            apply();
        }
    }

    const selectFilters = useMemo(
        () =>
            schema.filters.filter(
                (f) => !f.type || f.type === 'select' || f.type === 'trashed' || f.type === 'ternary',
            ),
        [schema.filters],
    );
    const rangeFilters = useMemo(
        () => schema.filters.filter((f) => f.type === 'date_range' || f.type === 'number_range'),
        [schema.filters],
    );
    const qbFilter = useMemo(
        () => schema.filters.find((f) => f.type === 'query_builder' && (f.constraints?.length ?? 0) > 0) ?? null,
        [schema.filters],
    );

    const hasActiveRangeFilters = useMemo(
        () =>
            rangeFilters.some((f) =>
                f.type === 'date_range'
                    ? Boolean(rangeDraft[`${f.name}_from`] || rangeDraft[`${f.name}_to`])
                    : Boolean(rangeDraft[`${f.name}_min`] || rangeDraft[`${f.name}_max`]),
            ),
        [rangeFilters, rangeDraft],
    );

    function clearRangeFilters() {
        const overrides: Record<string, string | number | undefined> = { page: 1 };
        const nextDraft = { ...rangeDraft };
        for (const f of rangeFilters) {
            if (f.type === 'date_range') {
                overrides[`filter_${f.name}_from`] = '';
                overrides[`filter_${f.name}_to`] = '';
                delete nextDraft[`${f.name}_from`];
                delete nextDraft[`${f.name}_to`];
            } else {
                overrides[`filter_${f.name}_min`] = '';
                overrides[`filter_${f.name}_max`] = '';
                delete nextDraft[`${f.name}_min`];
                delete nextDraft[`${f.name}_max`];
            }
        }
        setRangeDraft(nextDraft);
        visitWithParams(overrides);
    }

    const sampleCsv = useMemo(() => {
        if (!effectiveFields || effectiveFields.length === 0) return '';
        const headers = effectiveFields.map((f) => f.name);
        const sampleRow = effectiveFields.map((f) => {
            if (f.type === 'repeater') {
                return '[]';
            }
            if (f.type === 'belongs_to') {
                const opts = relationOptions[f.name] ?? [];
                return opts.length > 0 ? opts[0].value : '1';
            }
            if (f.type === 'select') {
                return f.options && f.options.length > 0 ? f.options[0].value : '';
            }
            if (f.type === 'number') {
                return valueToString(f.default ?? 2500);
            }
            if (f.type === 'date') {
                return valueToString(f.default ?? '2026-12-25');
            }
            if (f.type === 'email') {
                return `import-${Math.floor(Math.random() * 9000 + 1000)}@example.com`;
            }
            if (f.name === 'order_number') {
                return `ORD-2026-IMP-${Math.floor(Math.random() * 900 + 100)}`;
            }
            return f.placeholder || `Sample ${f.label}`;
        });
        const escapeCell = (s: string) => (s.includes(',') || s.includes('"') ? `"${s.replaceAll('"', '""')}"` : s);
        return `${headers.join(',')}\n${sampleRow.map(escapeCell).join(',')}`;
    }, [effectiveFields, relationOptions]);

    function initImportHeadersFromCsv(text: string) {
        const headers = parseCSVHeaderLine(text);
        setImportHeaders(headers);
        if (headers.length === 0) {
            setImportMapping({});
            return;
        }
        const mapping: Record<string, string> = {};
        for (const h of headers) {
            const lower = h.toLowerCase();
            const match = effectiveFields.find(
                (f) => f.name.toLowerCase() === lower || f.label.toLowerCase() === lower,
            );
            mapping[h] = match ? match.name : '';
        }
        setImportMapping(mapping);
    }

    async function handleImportAsync() {
        const csvPayload = importCsvRaw || importText;
        if (!csvPayload.trim()) return;
        setImportingAsync(true);
        try {
            const resp = await fetch(`${baseUrl}/import-async`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ csv: csvPayload, mapping: importMapping }),
            });
            if (resp.ok) {
                let data: { message?: string } = {};
                try {
                    data = (await resp.json()) as { message?: string };
                } catch {
                    // ignore empty/non-JSON body
                }
                setImportOpen(false);
                setImportFile(null);
                setImportText('');
                setImportCsvRaw('');
                setImportHeaders([]);
                setImportMapping({});
                setToast(data.message || t('importQueued'));
            } else {
                let msg = t('importQueueFailed');
                try {
                    const data = (await resp.json()) as { error?: string; message?: string };
                    if (data.error || data.message) msg = data.error || data.message || msg;
                } catch {
                    // ignore
                }
                setToast(msg);
            }
        } catch {
            setToast(t('importQueueNetworkError'));
        } finally {
            setImportingAsync(false);
        }
    }

    function handleImportSubmit(e: React.FormEvent) {
        e.preventDefault();
        if (!importFile && !importText.trim()) return;
        setImporting(true);

        if (importFile) {
            const fd = new FormData();
            fd.append('file', importFile);
            router.post(`${baseUrl}/import.csv`, fd, {
                forceFormData: true,
                preserveScroll: true,
                onSuccess: () => {
                    setImportOpen(false);
                    setImportFile(null);
                    setImportText('');
                    setImportCsvRaw('');
                    setImportHeaders([]);
                    setImportMapping({});
                    setImporting(false);
                },
                onFinish: () => setImporting(false),
            });
        } else {
            router.post(
                `${baseUrl}/import.csv`,
                { csv: importText },
                {
                    preserveScroll: true,
                    onSuccess: () => {
                        setImportOpen(false);
                        setImportText('');
                        setImportCsvRaw('');
                        setImportHeaders([]);
                        setImportMapping({});
                        setImporting(false);
                    },
                    onFinish: () => setImporting(false),
                },
            );
        }
    }

    const rowActions = schema.row_actions ?? [];
    const bulkActions = schema.bulk_actions ?? [];
    const hasCheckboxes = permissions.delete || (permissions.update && bulkActions.length > 0);
    const hasSummaries = Object.keys(summaries).length > 0;
    const canReorder = Boolean(schema.reorder_column && permissions.update);
    const toggleableColumns = useMemo(() => schema.columns.filter((c) => c.toggleable), [schema.columns]);
    const visibleColumns = useMemo(
        () => schema.columns.filter((c) => !hiddenCols[c.name]),
        [schema.columns, hiddenCols],
    );
    const inlineRowActions = useMemo(() => rowActions.filter((a) => !a.group), [rowActions]);
    const groupedRowActions = useMemo(() => {
        const map = new Map<string, Action[]>();
        for (const a of rowActions) {
            if (!a.group) continue;
            const list = map.get(a.group) ?? [];
            list.push(a);
            map.set(a.group, list);
        }
        return Array.from(map.entries());
    }, [rowActions]);

    const groupedRows = useMemo(() => {
        if (!query.group) return null;
        const map = new Map<string, { key: string; label: string; rows: Record<string, unknown>[] }>();
        const groupCol = schema.columns.find((c) => c.name === query.group);
        for (const row of rows) {
            const rawVal = row[query.group];
            const labelVal = row[`${query.group}__label`] ?? rawVal;
            const key = rawVal === null || rawVal === undefined || rawVal === '' ? '__empty__' : valueToString(rawVal);
            // The label the cell shows for a value of a badge or select column, in the language on screen.
            const optionLabel =
                key === '__empty__'
                    ? undefined
                    : (groupCol?.labels?.[key] ?? groupCol?.options?.find((o) => o.value === key)?.label);
            const label =
                optionLabel !== undefined && optionLabel !== ''
                    ? tLabel(optionLabel)
                    : labelVal === null || labelVal === undefined || labelVal === ''
                      ? '—'
                      : valueToString(labelVal);
            let entry = map.get(key);
            if (!entry) {
                entry = { key, label, rows: [] };
                map.set(key, entry);
            }
            entry.rows.push(row);
        }
        return Array.from(map.values());
    }, [rows, query.group, schema.columns, tLabel]);

    const totalColSpan =
        visibleColumns.length +
        (canReorder ? 1 : 0) +
        (hasCheckboxes ? 1 : 0) +
        (permissions.update || permissions.delete ? 1 : 0);

    async function handleRowDrop(targetId: RecordKey) {
        if (draggedId === null || draggedId === targetId) {
            setDraggedId(null);
            setDragOverId(null);
            return;
        }
        const fromIdx = rows.findIndex((r) => recordKey(r.id) === draggedId);
        const toIdx = rows.findIndex((r) => recordKey(r.id) === targetId);
        setDraggedId(null);
        setDragOverId(null);
        if (fromIdx === -1 || toIdx === -1) return;

        const nextRows = [...rows];
        const [moved] = nextRows.splice(fromIdx, 1);
        nextRows.splice(toIdx, 0, moved);
        setRows(nextRows);

        try {
            await fetch(`${baseUrl}/reorder`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ ids: nextRows.map((r) => recordKey(r.id)) }),
            });
        } catch {
            // ignore network error
        }
    }

    function renderRowActionControls(row: Record<string, unknown>, id: RecordKey) {
        return (
            <div className="inline-flex items-center gap-0.5">
                {schema.has_view_page && (
                    <Link
                        href={`${baseUrl}/${id}`}
                        className="rounded-md p-1 text-slate-500 dark:text-slate-400 hover:bg-slate-100 hover:text-cyan-800 dark:hover:bg-slate-800 dark:hover:text-cyan-300"
                        title={t('view')}
                    >
                        <Eye className="h-4 w-4" />
                    </Link>
                )}
                <a
                    href={`${baseUrl}/${id}/pdf`}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="rounded-md p-1 text-slate-500 dark:text-slate-400 hover:bg-slate-100 hover:text-cyan-800 dark:hover:bg-slate-800 dark:hover:text-cyan-300"
                    title={t('recordPdf')}
                >
                    <FileText className="h-4 w-4" />
                </a>
                {permissions.update &&
                    inlineRowActions.map((act) => {
                        const rm = recordMeta[String(id)]?.actions?.[act.name];
                        if (rm && rm.visible === false) return null;
                        return (
                            <button
                                key={act.name}
                                type="button"
                                disabled={rm?.disabled}
                                onClick={() =>
                                    handleCustomAction(rm?.url ? { ...act, url: rm.url } : act, rowSelection(id))
                                }
                                className={`rounded-md border px-2 py-1 text-xs font-semibold whitespace-nowrap transition disabled:opacity-40 ${
                                    ROW_ACTION_CLASSES[act.tone ?? 'default'] ?? ROW_ACTION_CLASSES.default
                                }`}
                            >
                                {tLabel(act.label)}
                            </button>
                        );
                    })}
                {permissions.update &&
                    groupedRowActions.map(([groupName, groupActs]) => {
                        const visibleGroupActs = groupActs.filter((act) => {
                            const rm = recordMeta[String(id)]?.actions?.[act.name];
                            return !(rm && rm.visible === false);
                        });
                        if (visibleGroupActs.length === 0) return null;
                        const menuKey = `${id}:${groupName}`;
                        const isOpen = openActionGroup === menuKey;
                        return (
                            <div key={groupName} className="relative" data-action-group-menu>
                                <button
                                    type="button"
                                    aria-expanded={isOpen}
                                    onClick={(e) => {
                                        actionMenuTriggerRef.current = e.currentTarget;
                                        setOpenActionGroup(isOpen ? null : menuKey);
                                    }}
                                    title={tLabel(groupName)}
                                    className="inline-flex items-center gap-1 rounded-md border border-slate-200 bg-slate-50 px-2 py-1 text-xs font-semibold text-slate-700 transition hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                                >
                                    <MoreHorizontal className="h-3.5 w-3.5" />
                                    {groupName && <span>{tLabel(groupName)}</span>}
                                </button>
                                {isOpen && (
                                    <div
                                        ref={actionMenuRef}
                                        className="absolute end-0 z-30 mt-1 min-w-[140px] rounded-lg border border-slate-200 bg-white py-1 text-start shadow-lg dark:border-slate-700 dark:bg-slate-900"
                                    >
                                        {visibleGroupActs.map((act) => {
                                            const rm = recordMeta[String(id)]?.actions?.[act.name];
                                            return (
                                                <button
                                                    key={act.name}
                                                    type="button"
                                                    disabled={rm?.disabled}
                                                    onClick={() => {
                                                        setOpenActionGroup(null);
                                                        actionMenuTriggerRef.current?.focus();
                                                        handleCustomAction(
                                                            rm?.url ? { ...act, url: rm.url } : act,
                                                            rowSelection(id),
                                                        );
                                                    }}
                                                    className="flex w-full items-center px-3 py-1.5 text-start text-xs font-medium text-slate-700 transition hover:bg-slate-100 disabled:opacity-40 dark:text-slate-200 dark:hover:bg-slate-800"
                                                >
                                                    {tLabel(act.label)}
                                                </button>
                                            );
                                        })}
                                    </div>
                                )}
                            </div>
                        );
                    })}
                {schema.soft_deletes && Boolean(row.deleted_at) && (
                    <button
                        type="button"
                        onClick={() => router.post(`${baseUrl}/_api/restore/${id}`)}
                        className="rounded-md p-1 text-emerald-700 hover:bg-emerald-50 dark:hover:bg-emerald-950 dark:text-emerald-400"
                        title={t('restore')}
                    >
                        <RotateCcw className="h-4 w-4" />
                    </button>
                )}
                {permissions.update &&
                    recordMeta[String(id)]?.can_update !== false &&
                    (schema.page_mode === 'page' ? (
                        <Link
                            href={`${baseUrl}/${id}/edit`}
                            className="rounded-md p-1 text-slate-500 dark:text-slate-400 hover:bg-slate-100 hover:text-cyan-800 dark:hover:bg-slate-800 dark:hover:text-cyan-300"
                            title={t('edit')}
                        >
                            <Pencil className="h-4 w-4" />
                        </Link>
                    ) : (
                        <button
                            type="button"
                            onClick={() => openEdit(row)}
                            className="rounded-md p-1 text-slate-500 dark:text-slate-400 hover:bg-slate-100 hover:text-cyan-800 dark:hover:bg-slate-800 dark:hover:text-cyan-300"
                            title={t('edit')}
                        >
                            <Pencil className="h-4 w-4" />
                        </button>
                    ))}
                {permissions.delete && recordMeta[String(id)]?.can_delete !== false && (
                    <button
                        type="button"
                        onClick={() =>
                            schema.soft_deletes && Boolean(row.deleted_at)
                                ? router.delete(`${baseUrl}/_api/force-delete/${id}`)
                                : handleDelete(id)
                        }
                        className="rounded-md p-1 text-slate-500 dark:text-slate-400 hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950"
                        title={schema.soft_deletes && Boolean(row.deleted_at) ? t('forceDelete') : t('delete')}
                    >
                        <Trash2 className="h-4 w-4" />
                    </button>
                )}
            </div>
        );
    }

    function renderGridCardValue(row: Record<string, unknown>, col: Column) {
        const val = row[col.name];
        if (col.type === 'badge') {
            const key = valueToString(val ?? '');
            const color = col.colors?.[key] ?? 'default';
            const label = col.labels?.[key] ?? key;
            return (
                <span
                    className={`inline-flex rounded-full px-2 py-0.5 text-xs font-semibold ${
                        BADGE_CLASSES[color] ?? BADGE_CLASSES.default
                    }`}
                >
                    {tLabel(label)}
                </span>
            );
        }
        if (col.type === 'belongs_to') {
            return <span>{valueToString(row[`${col.name}__label`] ?? val ?? '—')}</span>;
        }
        if (col.type === 'boolean' || col.type === 'icon' || col.type === 'toggle' || col.type === 'checkbox') {
            const truthy = val === true || val === 'true' || val === 1 || val === '1';
            return truthy ? (
                <CheckCircle2 className="h-4 w-4 text-emerald-500" />
            ) : (
                <XCircle className="h-4 w-4 text-slate-300 dark:text-slate-600" />
            );
        }
        if (col.type === 'image') {
            return val ? (
                <img
                    src={valueToString(val)}
                    alt={col.label}
                    className={`h-8 w-8 object-cover ring-1 ring-slate-200 dark:ring-slate-700 ${
                        col.circular ? 'rounded-full' : 'rounded-md'
                    }`}
                />
            ) : (
                <span className="text-slate-500 dark:text-slate-400">—</span>
            );
        }
        if (col.type === 'color') {
            const hex = valueToString(val ?? '');
            return hex ? (
                <span className="inline-flex items-center gap-1.5 font-mono text-xs">
                    <span className="h-3.5 w-3.5 rounded border border-slate-300" style={{ backgroundColor: hex }} />
                    {hex}
                </span>
            ) : (
                <span className="text-slate-500 dark:text-slate-400">—</span>
            );
        }
        if (col.type === 'money') {
            return <span className="font-mono font-semibold tabular-nums">{formatMoney(val, col)}</span>;
        }
        if (col.type === 'date' && val) {
            return <span className="truncate">{fmt.dateAuto(val)}</span>;
        }
        return <span className="truncate">{valueToString(val ?? '—')}</span>;
    }

    const ungroupedHeaderActions = (schema.header_actions ?? []).filter((a) => !a.group);
    const groupedHeaderActions = useMemo(() => {
        const map = new Map<string, Action[]>();
        for (const a of schema.header_actions ?? []) {
            if (!a.group) continue;
            map.set(a.group, [...(map.get(a.group) ?? []), a]);
        }
        return Array.from(map.entries());
    }, [schema.header_actions]);

    async function handleExportAsync() {
        const qs = typeof window !== 'undefined' ? window.location.search : '';
        const res = await fetch(`${baseUrl}/export-async${qs}`, {
            method: 'POST',
            headers: asakaHeaders(true),
        });
        if (res.ok) {
            const data = await res.json();
            setToast(data.message || t('exportQueued'));
        } else if (res.status === 409 || res.status === 429) {
            const data = await res.json();
            setToast(data.error);
        }
    }

    type HeaderMenuItem = {
        key: string;
        label: string;
        href?: string;
        newTab?: boolean;
        onSelect?: () => void;
        opensDialog?: boolean;
        disabled?: boolean;
    };

    function renderHeaderMenu(key: string, label: string, Icon: typeof Download, items: HeaderMenuItem[]) {
        if (items.length === 0) return null;
        const menuKey = `header:${key}`;
        const isOpen = openActionGroup === menuKey;
        const itemClass =
            'flex w-full items-center px-3 py-1.5 text-start text-xs font-medium whitespace-nowrap text-slate-700 transition hover:bg-slate-100 disabled:opacity-50 dark:text-slate-200 dark:hover:bg-slate-800';
        return (
            <div key={menuKey} className="relative" data-action-group-menu>
                <button
                    type="button"
                    aria-expanded={isOpen}
                    onClick={(e) => {
                        actionMenuTriggerRef.current = e.currentTarget;
                        setOpenActionGroup(isOpen ? null : menuKey);
                    }}
                    className={HEADER_BTN}
                >
                    <Icon className="h-3.5 w-3.5" />
                    <span>{tLabel(label)}</span>
                    <ChevronDown className="h-3 w-3 text-slate-500 dark:text-slate-400" />
                </button>
                {isOpen && (
                    <div
                        ref={actionMenuRef}
                        className="absolute end-0 z-40 mt-1 min-w-[150px] rounded-lg border border-slate-200 bg-white py-1 text-start shadow-lg dark:border-slate-700 dark:bg-slate-900"
                    >
                        {items.map((item) =>
                            item.href ? (
                                <a
                                    key={item.key}
                                    href={item.href}
                                    target={item.newTab ? '_blank' : undefined}
                                    rel={item.newTab ? 'noopener noreferrer' : undefined}
                                    onClick={() => setOpenActionGroup(null)}
                                    className={itemClass}
                                >
                                    {tLabel(item.label)}
                                </a>
                            ) : (
                                <button
                                    key={item.key}
                                    disabled={item.disabled}
                                    type="button"
                                    onClick={() => {
                                        setOpenActionGroup(null);
                                        actionMenuTriggerRef.current?.focus();
                                        item.onSelect?.();
                                    }}
                                    className={itemClass}
                                >
                                    {tLabel(item.label)}
                                </button>
                            ),
                        )}
                    </div>
                )}
            </div>
        );
    }

    const allRowIds = records.map((r) => recordKey(r.id));
    const allSelected = allRowIds.length > 0 && allRowIds.every((id) => isSelected(id));
    const canSelectAllMatching =
        !allMatching && allSelected && (meta.pagination_mode ?? 'offset') === 'offset' && meta.total > allRowIds.length;

    return (
        <>
            <Head title={`${tLabel(schema.label)} — ${panelTitle}`} />
            <AdminLayout
                panel={resolvedPanel}
                nav={navigation}
                activeSlug={schema.slug}
                activeCluster={schema.cluster}
                flash={null}
                notifications={notifications}
                headerLeft={
                    <div className="flex flex-wrap items-center gap-2.5">
                        <h1 className="text-lg font-bold tracking-tight sm:text-xl">{tLabel(schema.label)}</h1>
                        <span className="rounded-full bg-slate-100 px-2.5 py-0.5 text-xs font-semibold text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                            {t('rowsCount', { count: fmt.number(meta.total) })}
                        </span>
                        <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/12 px-2.5 py-0.5 font-mono text-xs font-bold text-emerald-700 ring-1 ring-emerald-500/30 dark:text-emerald-300">
                            <Zap className="h-3.5 w-3.5" />
                            <bdi>
                                {lastMetric.label}: {lastMetric.ms.toFixed(1)} ms
                            </bdi>
                        </span>
                    </div>
                }
                headerRight={
                    <>
                        {renderHeaderMenu('export', t('exportMenu'), Download, [
                            {
                                key: 'csv',
                                label: t('exportCsv'),
                                href: `${baseUrl}/export.csv${typeof window !== 'undefined' ? window.location.search : ''}`,
                            },
                            {
                                key: 'pdf',
                                label: t('exportPdf'),
                                href: `${baseUrl}/export.pdf${typeof window !== 'undefined' ? window.location.search : ''}`,
                                newTab: true,
                            },
                            ...(meta.total > 1000
                                ? [{ key: 'async', label: t('exportAsync'), onSelect: () => void handleExportAsync() }]
                                : []),
                        ])}
                        {permissions.create && (
                            <button
                                type="button"
                                onClick={() => {
                                    setImportFile(null);
                                    setImportText('');
                                    setImportCsvRaw('');
                                    setImportHeaders([]);
                                    setImportMapping({});
                                    setImportOpen(true);
                                }}
                                className={HEADER_BTN}
                            >
                                <Upload className="h-3.5 w-3.5" />
                                <span>{t('importCsv')}</span>
                            </button>
                        )}
                        {ungroupedHeaderActions.map((act) => (
                            <button
                                key={act.name}
                                type="button"
                                disabled={act.disabled}
                                onClick={() => handleCustomAction(act, null)}
                                className={`${HEADER_BTN} disabled:opacity-50`}
                            >
                                {tLabel(act.label)}
                            </button>
                        ))}
                        {groupedHeaderActions.map(([groupName, acts]) =>
                            renderHeaderMenu(
                                `group:${groupName}`,
                                tLabel(groupName),
                                MoreHorizontal,
                                acts.map((act) => ({
                                    key: act.name,
                                    label: tLabel(act.label),
                                    onSelect: () => handleCustomAction(act, null),
                                    disabled: act.disabled,
                                    opensDialog: Boolean(act.form?.length || act.modal_heading || act.slide_over),
                                })),
                            ),
                        )}
                        {permissions.create &&
                            (schema.page_mode === 'page' ? (
                                <Link
                                    href={`${baseUrl}/create`}
                                    data-asaka-tour="resource:create"
                                    className="inline-flex h-8 items-center gap-1.5 rounded-lg bg-cyan-700 px-3 text-xs font-semibold text-white shadow-xs transition hover:bg-cyan-800"
                                >
                                    <Plus className="h-3.5 w-3.5" />
                                    {t('newRecord', { label: tLabel(schema.singular_label) })}
                                </Link>
                            ) : (
                                <button
                                    type="button"
                                    data-asaka-tour="resource:create"
                                    onClick={openCreate}
                                    className="inline-flex h-8 items-center gap-1.5 rounded-lg bg-cyan-700 px-3 text-xs font-semibold text-white shadow-xs transition hover:bg-cyan-800"
                                >
                                    <Plus className="h-3.5 w-3.5" />
                                    {t('newRecord', { label: tLabel(schema.singular_label) })}
                                </button>
                            ))}
                    </>
                }
            >
                <div className="space-y-6">
                    <ActionModal
                        action={activeActionModal?.action ?? null}
                        endpoint={activeActionModal ? `${baseUrl}/actions/${activeActionModal.action.name}` : ''}
                        ids={activeActionModal?.ids ?? []}
                        selection={activeActionModal?.selection}
                        onSubmitted={(url, body) => {
                            lastBulkRequest = { url, body, kind: 'action' };
                        }}
                        prefix={prefix}
                        relationOptions={relationOptions}
                        onClose={() => setActiveActionModal(null)}
                    />
                    {headerWidgets && headerWidgets.length > 0 && <WidgetRenderer widgets={headerWidgets} />}

                    {bulkError && (
                        <div
                            role="alert"
                            className="flex items-start justify-between gap-3 rounded-xl border border-rose-300 bg-rose-50 p-3 text-sm text-rose-900 dark:border-rose-700 dark:bg-rose-950/40 dark:text-rose-100"
                        >
                            <span className="flex items-center gap-2">
                                <XCircle className="h-4 w-4 shrink-0" aria-hidden="true" />
                                {bulkError}
                            </span>
                            <button
                                type="button"
                                onClick={() => setBulkError(null)}
                                aria-label={t('bulkDismiss')}
                                className="rounded-md p-1 hover:bg-black/5 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-cyan-600"
                            >
                                <X className="h-4 w-4" aria-hidden="true" />
                            </button>
                        </div>
                    )}
                    {bulkResult && bulkDismissed !== bulkResult && (
                        <BulkResultBanner
                            result={bulkResult}
                            busy={bulkBusy}
                            onDismiss={() => setBulkDismissed(bulkResult)}
                            onContinue={
                                bulkResult.blocked &&
                                (bulkResult.refused_ids?.length ?? 0) > 0 &&
                                !!bulkResult.request_id &&
                                lastBulkRequest?.body.request_id === bulkResult.request_id
                                    ? continueWithoutRefused
                                    : undefined
                            }
                        />
                    )}

                    {/* List Page Tabs */}
                    {schema.tabs && schema.tabs.length > 0 && (
                        <div className="flex flex-wrap items-center gap-1.5 border-b border-slate-200 pb-2 dark:border-slate-800">
                            {schema.tabs.map((tab) => {
                                const isActive = (query.tab || '') === tab.key;
                                return (
                                    <button
                                        key={tab.key}
                                        type="button"
                                        aria-current={isActive ? 'page' : undefined}
                                        onClick={() => visitWithParams({ tab: tab.key, page: 1 })}
                                        className={`focus-visible:ring-2 focus-visible:ring-cyan-500 inline-flex items-center gap-2 rounded-lg px-3 py-1.5 text-xs font-semibold transition ${
                                            isActive
                                                ? 'bg-cyan-700 text-white shadow-xs'
                                                : 'bg-white text-slate-600 ring-1 ring-slate-200 hover:bg-slate-50 dark:bg-slate-900 dark:text-slate-300 dark:ring-slate-800'
                                        }`}
                                    >
                                        {tLabel(tab.label)}
                                        <span
                                            className={`rounded-full px-1.5 py-0.5 text-[10px] font-bold ${
                                                isActive
                                                    ? 'bg-white/5 text-white'
                                                    : 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-400'
                                            }`}
                                        >
                                            {tab.count}
                                        </span>
                                    </button>
                                );
                            })}
                        </div>
                    )}

                    {inlineConflict && (
                        <div
                            role="alert"
                            className="flex items-center justify-between rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm font-medium text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-200"
                        >
                            <span>{inlineConflict}</span>
                            <button type="button" aria-label={t('bulkDismiss')} onClick={() => setInlineConflict(null)}>
                                <X className="h-4 w-4 opacity-60 hover:opacity-100" />
                            </button>
                        </div>
                    )}

                    {lostNotice && (
                        <div
                            role="alert"
                            className="flex items-center justify-between rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm font-medium text-amber-800 dark:border-amber-900 dark:bg-amber-950/60 dark:text-amber-300"
                        >
                            <span className="flex items-center gap-2">
                                <AlertTriangle className="h-4 w-4 shrink-0" aria-hidden="true" />
                                {lostNotice}
                            </span>
                            <button type="button" aria-label={t('bulkDismiss')} onClick={() => setLostNotice(null)}>
                                <X className="h-4 w-4 opacity-60 hover:opacity-100" />
                            </button>
                        </div>
                    )}

                    {/* Flash Toast */}
                    {toast && (
                        <div className="flex items-center justify-between rounded-xl border border-emerald-200 bg-emerald-50 px-4 py-3 text-sm font-medium text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/60 dark:text-emerald-300">
                            <span className="flex items-center gap-2">
                                <CheckCircle2 className="h-4 w-4 text-emerald-700 dark:text-emerald-400" />
                                {toast}
                            </span>
                            <button aria-label={t('close')} type="button" onClick={() => setToast(null)}>
                                <X className="h-4 w-4 opacity-60 hover:opacity-100" />
                            </button>
                        </div>
                    )}

                    {/* Stats Overview */}
                    {stats.length > 0 && (
                        <div className="grid gap-4 sm:grid-cols-3">
                            {stats.map((st) => (
                                <div
                                    key={st.label}
                                    className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900"
                                >
                                    <div className="text-xs font-semibold text-slate-500 dark:text-slate-400">
                                        {tLabel(st.label)}
                                    </div>
                                    <div
                                        className={`mt-2 text-2xl font-extrabold tracking-tight ${
                                            STAT_ACCENT[st.tone ?? 'default'] ?? STAT_ACCENT.default
                                        }`}
                                    >
                                        {st.value}
                                    </div>
                                    {st.description && (
                                        <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
                                            {tLabel(st.description)}
                                        </div>
                                    )}
                                </div>
                            ))}
                        </div>
                    )}

                    {/* Table Card */}
                    <div
                        data-asaka-tour="resource:table"
                        className="rounded-[var(--asaka-table-radius,8px)] border border-slate-200 bg-white shadow-xs dark:border-slate-800 dark:bg-slate-900"
                    >
                        {/* Toolbar */}
                        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 p-4 dark:border-slate-800">
                            <div className="flex flex-wrap items-center gap-2.5">
                                <form
                                    data-asaka-tour="resource:search"
                                    onSubmit={handleSearchSubmit}
                                    className="relative"
                                >
                                    <Search className="pointer-events-none absolute top-2.5 start-3 h-4 w-4 text-slate-500 dark:text-slate-400" />
                                    <input
                                        type="text"
                                        value={searchText}
                                        onChange={(e) => setSearchText(e.target.value)}
                                        placeholder={t('liveSearchPlaceholder')}
                                        className="w-64 rounded-lg border border-slate-300 bg-slate-50 py-1.5 pe-3 ps-9 text-sm focus:border-cyan-500 focus:bg-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                    />
                                </form>

                                {selectFilters.map((f) => {
                                    const opts: Option[] =
                                        f.type === 'ternary'
                                            ? [
                                                  { value: 'true', label: f.true_label || t('yes') },
                                                  { value: 'false', label: f.false_label || t('no') },
                                              ]
                                            : (f.options ?? []);
                                    return (
                                        <select
                                            key={f.name}
                                            aria-label={tLabel(f.label)}
                                            value={query.filters?.[f.name] ?? ''}
                                            onChange={(e) =>
                                                visitWithParams({ [`filter_${f.name}`]: e.target.value, page: 1 })
                                            }
                                            className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                        >
                                            <option value="">{t('filterAll', { label: tLabel(f.label) })}</option>
                                            {opts.map((opt) => (
                                                <option key={opt.value} value={opt.value}>
                                                    {tLabel(opt.label)}
                                                </option>
                                            ))}
                                        </select>
                                    );
                                })}

                                {qbFilter && (
                                    <QueryBuilderTrigger
                                        label={qbFilter.label}
                                        value={query.filters?.[qbFilter.name] ?? ''}
                                        open={qbOpen}
                                        onToggle={() => setQbOpen((prev) => !prev)}
                                    />
                                )}

                                {schema.groups && schema.groups.length > 0 && (
                                    <select
                                        aria-label={t('groupBy')}
                                        value={query.group ?? ''}
                                        onChange={(e) => visitWithParams({ group: e.target.value, page: 1 })}
                                        className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                    >
                                        <option value="">{t('groupByEllipsis')}</option>
                                        {schema.groups.map((g) => (
                                            <option key={g.column} value={g.column}>
                                                {tLabel(g.label)}
                                            </option>
                                        ))}
                                    </select>
                                )}

                                {saved_views !== undefined && (
                                    <SavedViewsMenu
                                        baseUrl={baseUrl}
                                        views={saved_views}
                                        active={active_view}
                                        query={{
                                            search: searchText,
                                            sort: query.sort ?? '',
                                            dir: query.dir ?? '',
                                            tab: query.tab ?? '',
                                            group: query.group ?? '',
                                            per_page: String(meta.per_page),
                                            ...Object.fromEntries(
                                                Object.entries(query.filters ?? {}).map(([name, value]) => [
                                                    `filter_${name}`,
                                                    value,
                                                ]),
                                            ),
                                        }}
                                        hiddenColumns={Object.keys(hiddenCols).filter((name) => hiddenCols[name])}
                                    />
                                )}

                                {toggleableColumns.length > 0 && (
                                    <div ref={columnsMenuRef} className="relative">
                                        <button
                                            type="button"
                                            onClick={() => setColumnsMenuOpen((prev) => !prev)}
                                            aria-expanded={columnsMenuOpen}
                                            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs font-semibold text-slate-700 transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                                        >
                                            <Columns3 className="h-3.5 w-3.5 text-slate-500 dark:text-slate-400" />
                                            <span>{t('columns')}</span>
                                        </button>
                                        {columnsMenuOpen && (
                                            <div
                                                ref={columnsFocusRef}
                                                className="absolute start-0 z-30 mt-1.5 w-52 rounded-xl border border-slate-200 bg-white p-2 shadow-xl dark:border-slate-700 dark:bg-slate-900"
                                            >
                                                <div className="mb-1 px-2 py-1 text-[11px] font-semibold tracking-wider text-slate-500 dark:text-slate-400 uppercase">
                                                    {t('toggleColumns')}
                                                </div>
                                                <div className="space-y-0.5">
                                                    {toggleableColumns.map((col) => {
                                                        const checked = !hiddenCols[col.name];
                                                        return (
                                                            <label
                                                                key={col.name}
                                                                className="flex cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800"
                                                            >
                                                                <input
                                                                    type="checkbox"
                                                                    checked={checked}
                                                                    onChange={(e) =>
                                                                        setHiddenCols((prev) => ({
                                                                            ...prev,
                                                                            [col.name]: !e.target.checked,
                                                                        }))
                                                                    }
                                                                    className="h-3.5 w-3.5 rounded border-slate-300 text-cyan-700 focus:ring-cyan-500 dark:text-cyan-400 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                                />
                                                                <span className="truncate">{tLabel(col.label)}</span>
                                                            </label>
                                                        );
                                                    })}
                                                </div>
                                            </div>
                                        )}
                                    </div>
                                )}

                                <div className="inline-flex items-center rounded-lg border border-slate-300 bg-slate-50 p-0.5 dark:border-slate-700 dark:bg-slate-800">
                                    <button
                                        type="button"
                                        onClick={() => setLayout('table')}
                                        title={t('tableView')}
                                        aria-label={t('tableView')}
                                        className={`inline-flex items-center justify-center rounded-md p-1.5 transition ${
                                            layout === 'table'
                                                ? 'bg-cyan-700 text-white shadow-xs'
                                                : 'text-slate-500 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
                                        }`}
                                    >
                                        <List className="h-3.5 w-3.5" />
                                    </button>
                                    <button
                                        type="button"
                                        onClick={() => setLayout('grid')}
                                        title={t('gridView')}
                                        aria-label={t('gridView')}
                                        className={`inline-flex items-center justify-center rounded-md p-1.5 transition ${
                                            layout === 'grid'
                                                ? 'bg-cyan-700 text-white shadow-xs'
                                                : 'text-slate-500 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
                                        }`}
                                    >
                                        <LayoutGrid className="h-3.5 w-3.5" />
                                    </button>
                                </div>

                                <div className="inline-flex items-center rounded-lg border border-slate-300 bg-slate-50 p-0.5 text-xs font-semibold dark:border-slate-700 dark:bg-slate-800">
                                    {[25, 100, 500, 1000].map((n) => (
                                        <button
                                            key={n}
                                            type="button"
                                            onClick={() => visitWithParams({ per_page: n, page: 1 })}
                                            className={`rounded-md px-2.5 py-1 transition ${
                                                meta.per_page === n
                                                    ? 'bg-cyan-700 text-white shadow-xs'
                                                    : 'text-slate-600 hover:text-slate-900 dark:text-slate-300'
                                            }`}
                                        >
                                            {n}
                                        </button>
                                    ))}
                                </div>
                            </div>

                            {selectedCount > 0 && (
                                <div className="flex flex-wrap items-center gap-2">
                                    <span
                                        className="focus-visible:ring-2 focus-visible:ring-cyan-500 text-xs text-slate-600 dark:text-slate-300"
                                        role="status"
                                    >
                                        {allMatching
                                            ? t('allMatchingSelected', { count: selectedCount })
                                            : canSelectAllMatching
                                              ? t('pageSelected', { count: selectedCount })
                                              : null}
                                    </span>
                                    {canSelectAllMatching && (
                                        <button
                                            type="button"
                                            onClick={() => {
                                                setAllMatching(true);
                                                setExceptIds([]);
                                            }}
                                            className="text-xs font-semibold text-cyan-700 underline underline-offset-2 hover:text-cyan-800 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-cyan-600 dark:text-cyan-300 dark:hover:text-cyan-200"
                                        >
                                            {t('selectAllMatching', { count: meta.total })}
                                        </button>
                                    )}
                                    {allMatching && (
                                        <button
                                            type="button"
                                            onClick={clearSelection}
                                            className="text-xs font-semibold text-slate-700 underline underline-offset-2 hover:text-slate-900 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-cyan-600 dark:text-slate-200 dark:hover:text-slate-200"
                                        >
                                            {t('clearSelection')}
                                        </button>
                                    )}
                                    {permissions.update &&
                                        bulkActions.map((act) => (
                                            <button
                                                key={act.name}
                                                type="button"
                                                disabled={bulkBusy}
                                                onClick={() => handleCustomAction(act, selectionBody())}
                                                className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold shadow-xs transition ${
                                                    BULK_ACTION_CLASSES[act.tone ?? 'default'] ??
                                                    BULK_ACTION_CLASSES.default
                                                }`}
                                            >
                                                {tLabel(act.label)} ({selectedCount})
                                            </button>
                                        ))}
                                    {permissions.delete && (
                                        <button
                                            type="button"
                                            disabled={bulkBusy}
                                            onClick={handleBulkDelete}
                                            className="inline-flex items-center gap-1.5 rounded-lg bg-rose-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-rose-500"
                                        >
                                            <Trash2 className="h-3.5 w-3.5" />
                                            {t('deleteSelected', { count: selectedCount })}
                                        </button>
                                    )}
                                </div>
                            )}
                        </div>

                        {/* Range Filters Bar */}
                        {rangeFilters.length > 0 && (
                            <div className="flex flex-wrap items-center gap-3 border-b border-slate-200 bg-slate-50/60 px-4 py-2.5 text-xs dark:border-slate-800 dark:bg-slate-800/30">
                                {rangeFilters.map((f) => {
                                    if (f.type === 'date_range') {
                                        return (
                                            <div key={f.name} className="flex items-center gap-1.5">
                                                <span className="font-semibold text-slate-500 dark:text-slate-400">
                                                    {tLabel(f.label)}:
                                                </span>
                                                <input
                                                    type="date"
                                                    aria-label={`${tLabel(f.label)} ${t('from')}`}
                                                    value={rangeDraft[`${f.name}_from`] ?? ''}
                                                    onChange={(e) =>
                                                        handleRangeChange(`${f.name}_from`, e.target.value)
                                                    }
                                                    className="rounded-md border border-slate-300 bg-white px-2 py-1 text-xs text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                />
                                                <span className="text-slate-500 dark:text-slate-400">–</span>
                                                <input
                                                    type="date"
                                                    aria-label={`${tLabel(f.label)} ${t('to')}`}
                                                    value={rangeDraft[`${f.name}_to`] ?? ''}
                                                    onChange={(e) => handleRangeChange(`${f.name}_to`, e.target.value)}
                                                    className="rounded-md border border-slate-300 bg-white px-2 py-1 text-xs text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                />
                                            </div>
                                        );
                                    }
                                    return (
                                        <div key={f.name} className="flex items-center gap-1.5">
                                            <span className="font-semibold text-slate-500 dark:text-slate-400">
                                                {tLabel(f.label)}:
                                            </span>
                                            <input
                                                type="number"
                                                placeholder={t('min')}
                                                aria-label={`${tLabel(f.label)} ${t('min')}`}
                                                value={rangeDraft[`${f.name}_min`] ?? ''}
                                                onChange={(e) =>
                                                    handleRangeChange(`${f.name}_min`, e.target.value, 300)
                                                }
                                                className="w-24 rounded-md border border-slate-300 bg-white px-2 py-1 text-xs text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                            />
                                            <span className="text-slate-500 dark:text-slate-400">–</span>
                                            <input
                                                type="number"
                                                placeholder={t('max')}
                                                aria-label={`${tLabel(f.label)} ${t('max')}`}
                                                value={rangeDraft[`${f.name}_max`] ?? ''}
                                                onChange={(e) =>
                                                    handleRangeChange(`${f.name}_max`, e.target.value, 300)
                                                }
                                                className="w-24 rounded-md border border-slate-300 bg-white px-2 py-1 text-xs text-slate-700 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                            />
                                        </div>
                                    );
                                })}
                                {hasActiveRangeFilters && (
                                    <button
                                        type="button"
                                        onClick={clearRangeFilters}
                                        className="inline-flex items-center gap-1 rounded-md border border-slate-300 bg-white px-2 py-1 text-xs font-medium text-slate-600 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300"
                                    >
                                        <X className="h-3 w-3" />
                                        {t('clearFilters')}
                                    </button>
                                )}
                            </div>
                        )}

                        {/* Query Builder Panel */}
                        {qbFilter && (
                            <QueryBuilderBar
                                constraints={qbFilter.constraints ?? []}
                                value={query.filters?.[qbFilter.name] ?? ''}
                                open={qbOpen}
                                onApply={(encoded) =>
                                    visitWithParams({ [`filter_${qbFilter.name}`]: encoded, page: 1 })
                                }
                                onClose={() => setQbOpen(false)}
                            />
                        )}

                        {/* Table / Grid */}
                        {layout === 'grid' ? (
                            rows.length === 0 ? (
                                <div className="px-4 py-12 text-center text-sm text-slate-500 dark:text-slate-400">
                                    {t('noMatchingRecords')}
                                </div>
                            ) : (
                                <div className="grid grid-cols-1 gap-x-[var(--asaka-grid-gap-x,16px)] gap-y-[var(--asaka-grid-gap-y,16px)] p-4 sm:grid-cols-2 lg:grid-cols-3">
                                    {rows.map((row) => {
                                        const id = recordKey(row.id);
                                        const checked = isSelected(id);
                                        const primaryCol = visibleColumns[0];
                                        const detailCols = visibleColumns.slice(1);
                                        return (
                                            <div
                                                key={id}
                                                className={`focus-visible:ring-2 focus-visible:ring-cyan-500 flex flex-col justify-between rounded-xl border border-slate-200 bg-white p-4 shadow-xs transition hover:border-cyan-400/70 hover:shadow-sm dark:border-slate-800 dark:bg-slate-900/70 dark:hover:border-cyan-600/60 ${
                                                    permissions.update ? 'relative' : ''
                                                }`}
                                            >
                                                <div>
                                                    <div className="mb-3 flex items-start justify-between gap-2">
                                                        <div className="min-w-0 flex-1">
                                                            {primaryCol && (
                                                                <>
                                                                    <div className="text-[11px] font-semibold tracking-wider text-slate-500 dark:text-slate-400 uppercase">
                                                                        {tLabel(primaryCol.label)}
                                                                    </div>
                                                                    <div className="mt-0.5 truncate text-sm font-bold text-slate-900 dark:text-slate-100">
                                                                        {permissions.update ? (
                                                                            <button
                                                                                type="button"
                                                                                onClick={() => openEdit(row)}
                                                                                className="text-start after:absolute after:inset-0 after:rounded-xl focus-visible:after:ring-2 focus-visible:after:ring-cyan-500"
                                                                            >
                                                                                <span className="sr-only">
                                                                                    {t('edit')} #{id}:{' '}
                                                                                </span>
                                                                                {renderGridCardValue(row, primaryCol)}
                                                                            </button>
                                                                        ) : (
                                                                            renderGridCardValue(row, primaryCol)
                                                                        )}
                                                                    </div>
                                                                </>
                                                            )}
                                                        </div>
                                                        {hasCheckboxes && (
                                                            <div
                                                                className="relative z-10"
                                                                onClick={(e) => e.stopPropagation()}
                                                            >
                                                                <input
                                                                    type="checkbox"
                                                                    aria-label={t('selectRow', { id })}
                                                                    checked={checked}
                                                                    onChange={(e) => toggleRow(id, e.target.checked)}
                                                                    className="h-4 w-4 rounded border-slate-300 text-cyan-700 dark:text-cyan-400"
                                                                />
                                                            </div>
                                                        )}
                                                    </div>
                                                    <dl className="space-y-1.5 text-xs">
                                                        {detailCols.map((col) => (
                                                            <div
                                                                key={col.name}
                                                                className="flex items-center justify-between gap-2"
                                                            >
                                                                <dt className="shrink-0 text-slate-500 dark:text-slate-400">
                                                                    {tLabel(col.label)}
                                                                </dt>
                                                                <dd className="min-w-0 truncate text-end font-medium text-slate-800 dark:text-slate-200">
                                                                    {renderGridCardValue(row, col)}
                                                                </dd>
                                                            </div>
                                                        ))}
                                                    </dl>
                                                </div>
                                                {(permissions.update || permissions.delete || schema.has_view_page) && (
                                                    <div
                                                        onClick={(e) => e.stopPropagation()}
                                                        className="relative z-10 mt-4 flex items-center justify-end border-t border-slate-100 pt-3 dark:border-slate-800"
                                                    >
                                                        {renderRowActionControls(row, id)}
                                                    </div>
                                                )}
                                            </div>
                                        );
                                    })}
                                </div>
                            )
                        ) : (
                            <div className="overflow-x-auto">
                                <table className="w-full border-collapse text-start text-[length:var(--asaka-table-font-size,14px)] [&_th]:px-[var(--asaka-table-px,12px)] [&_th]:py-[var(--asaka-table-py,8px)]">
                                    <thead>
                                        <tr className="border-b border-slate-200 bg-slate-50/80 text-[length:var(--asaka-table-header-font-size,12px)] font-semibold text-slate-500 dark:text-slate-400 uppercase dark:border-slate-800 dark:bg-slate-800/50">
                                            {canReorder && <th className="w-8 px-2 py-3" />}
                                            {hasCheckboxes && (
                                                <th className="w-10 px-4 py-3">
                                                    <input
                                                        type="checkbox"
                                                        aria-label={t('selectPageRows')}
                                                        checked={allSelected}
                                                        onChange={(e) => {
                                                            if (e.target.checked) {
                                                                setAllMatching(false);
                                                                setExceptIds([]);
                                                                setSelectedIds(allRowIds);
                                                            } else {
                                                                clearSelection();
                                                            }
                                                        }}
                                                        className="h-4 w-4 rounded border-slate-300 text-cyan-700 dark:text-cyan-400"
                                                    />
                                                </th>
                                            )}
                                            {visibleColumns.map((col) => (
                                                <th
                                                    key={col.name}
                                                    className={`px-4 py-3 ${col.align === 'right' ? 'text-end' : ''}`}
                                                >
                                                    {col.sortable ? (
                                                        <button
                                                            type="button"
                                                            onClick={() => toggleSort(col.name)}
                                                            className="inline-flex items-center gap-1 hover:text-slate-900 dark:hover:text-white"
                                                        >
                                                            {tLabel(col.label)}
                                                            {query.sort === col.name ? (
                                                                query.dir === 'asc' ? (
                                                                    <ArrowUp className="h-3.5 w-3.5 text-cyan-700 dark:text-cyan-400" />
                                                                ) : (
                                                                    <ArrowDown className="h-3.5 w-3.5 text-cyan-700 dark:text-cyan-400" />
                                                                )
                                                            ) : (
                                                                <ArrowUpDown className="h-3.5 w-3.5 opacity-40" />
                                                            )}
                                                        </button>
                                                    ) : (
                                                        tLabel(col.label)
                                                    )}
                                                </th>
                                            ))}
                                            {(permissions.update || permissions.delete) && (
                                                <th className="px-4 py-3 text-end">{t('actions')}</th>
                                            )}
                                        </tr>
                                    </thead>
                                    <tbody className="[&_td]:px-[var(--asaka-table-px,12px)] [&_td]:py-[var(--asaka-table-py,8px)] [&_td]:whitespace-nowrap divide-y divide-slate-100 dark:divide-slate-800">
                                        {rows.length === 0 ? (
                                            <tr>
                                                <td
                                                    colSpan={totalColSpan}
                                                    className="px-4 !py-12 text-center text-slate-500 dark:text-slate-400"
                                                >
                                                    {t('noMatchingRecords')}
                                                </td>
                                            </tr>
                                        ) : (
                                            (() => {
                                                const renderRow = (row: Record<string, unknown>) => {
                                                    const id = recordKey(row.id);
                                                    const checked = isSelected(id);
                                                    return (
                                                        <tr
                                                            key={id}
                                                            draggable={canReorder}
                                                            onDragStart={
                                                                canReorder
                                                                    ? (e) => {
                                                                          setDraggedId(id);
                                                                          e.dataTransfer.effectAllowed = 'move';
                                                                          e.dataTransfer.setData(
                                                                              'text/plain',
                                                                              String(id),
                                                                          );
                                                                      }
                                                                    : undefined
                                                            }
                                                            onDragOver={
                                                                canReorder
                                                                    ? (e) => {
                                                                          e.preventDefault();
                                                                          e.dataTransfer.dropEffect = 'move';
                                                                          if (dragOverId !== id) setDragOverId(id);
                                                                      }
                                                                    : undefined
                                                            }
                                                            onDragEnd={
                                                                canReorder
                                                                    ? () => {
                                                                          setDraggedId(null);
                                                                          setDragOverId(null);
                                                                      }
                                                                    : undefined
                                                            }
                                                            onDrop={
                                                                canReorder
                                                                    ? (e) => {
                                                                          e.preventDefault();
                                                                          void handleRowDrop(id);
                                                                      }
                                                                    : undefined
                                                            }
                                                            role="row"
                                                            tabIndex={permissions.update ? 0 : undefined}
                                                            onKeyDown={(e) => {
                                                                if (
                                                                    permissions.update &&
                                                                    e.target === e.currentTarget &&
                                                                    (e.key === 'Enter' || e.key === ' ')
                                                                ) {
                                                                    e.preventDefault();
                                                                    openEdit(row);
                                                                }
                                                            }}
                                                            onClick={
                                                                permissions.update ? () => openEdit(row) : undefined
                                                            }
                                                            className={`focus-visible:ring-2 focus-visible:ring-cyan-500 ${permissions.update ? 'cursor-pointer ' : ''}${
                                                                dragOverId === id && draggedId !== id
                                                                    ? 'border-t-2 border-t-cyan-500 '
                                                                    : ''
                                                            }${draggedId === id ? 'opacity-50 ' : ''}transition hover:bg-cyan-50/50 dark:hover:bg-slate-800/60`}
                                                        >
                                                            {canReorder && (
                                                                <td
                                                                    className="w-8 cursor-grab px-2 py-3 text-slate-500 dark:text-slate-400 hover:text-slate-600 active:cursor-grabbing dark:hover:text-slate-200"
                                                                    onClick={(e) => e.stopPropagation()}
                                                                    title={t('dragToReorder')}
                                                                >
                                                                    <GripVertical className="h-4 w-4" />
                                                                </td>
                                                            )}
                                                            {hasCheckboxes && (
                                                                <td
                                                                    className="px-4 py-3"
                                                                    onClick={(e) => e.stopPropagation()}
                                                                >
                                                                    <input
                                                                        type="checkbox"
                                                                        aria-label={t('selectRow', { id })}
                                                                        checked={checked}
                                                                        onChange={(e) =>
                                                                            toggleRow(id, e.target.checked)
                                                                        }
                                                                        className="h-4 w-4 rounded border-slate-300 text-cyan-700 dark:text-cyan-400"
                                                                    />
                                                                </td>
                                                            )}
                                                            {visibleColumns.map((col) => {
                                                                const val = row[col.name];
                                                                const isEditingThis =
                                                                    editingCell?.rowId === id &&
                                                                    editingCell?.colName === col.name;

                                                                if (col.type === 'badge') {
                                                                    const key = valueToString(val ?? '');
                                                                    const color = col.colors?.[key] ?? 'default';
                                                                    const label = col.labels?.[key] ?? key;
                                                                    return (
                                                                        <td key={col.name} className="px-4 py-3">
                                                                            {permissions.update ? (
                                                                                <button
                                                                                    type="button"
                                                                                    title={t('clickBadgeHint')}
                                                                                    onClick={(e) =>
                                                                                        cycleBadgeInline(
                                                                                            e,
                                                                                            id,
                                                                                            col,
                                                                                            key,
                                                                                        )
                                                                                    }
                                                                                    className={`inline-flex cursor-pointer rounded-full px-2.5 py-0.5 text-xs font-semibold transition hover:scale-105 ${
                                                                                        BADGE_CLASSES[color] ??
                                                                                        BADGE_CLASSES.default
                                                                                    }`}
                                                                                >
                                                                                    {tLabel(label)}
                                                                                </button>
                                                                            ) : (
                                                                                <span
                                                                                    className={`inline-flex rounded-full px-2.5 py-0.5 text-xs font-semibold ${
                                                                                        BADGE_CLASSES[color] ??
                                                                                        BADGE_CLASSES.default
                                                                                    }`}
                                                                                >
                                                                                    {tLabel(label)}
                                                                                </span>
                                                                            )}
                                                                        </td>
                                                                    );
                                                                }
                                                                if (col.type === 'belongs_to') {
                                                                    const relLabel = valueToString(
                                                                        row[`${col.name}__label`] ?? val ?? '',
                                                                    );
                                                                    return (
                                                                        <td
                                                                            key={col.name}
                                                                            title={relLabel || undefined}
                                                                            className="max-w-[8.5rem] min-[1400px]:max-w-[11.5rem] truncate px-4 py-3 font-medium text-slate-800 dark:text-slate-200"
                                                                        >
                                                                            {relLabel}
                                                                        </td>
                                                                    );
                                                                }
                                                                if (col.type === 'boolean' || col.type === 'icon') {
                                                                    const truthy =
                                                                        val === true ||
                                                                        val === 'true' ||
                                                                        val === 1 ||
                                                                        val === '1';
                                                                    return (
                                                                        <td
                                                                            key={col.name}
                                                                            className="px-4 py-3 text-center"
                                                                        >
                                                                            {truthy ? (
                                                                                <CheckCircle2 className="mx-auto h-4 w-4 text-emerald-500" />
                                                                            ) : (
                                                                                <XCircle className="mx-auto h-4 w-4 text-slate-300 dark:text-slate-600" />
                                                                            )}
                                                                        </td>
                                                                    );
                                                                }
                                                                if (col.type === 'image') {
                                                                    return (
                                                                        <td key={col.name} className="px-4 py-2">
                                                                            {val ? (
                                                                                <img
                                                                                    src={valueToString(val)}
                                                                                    alt={col.label}
                                                                                    className={`h-8 w-8 object-cover ring-1 ring-slate-200 dark:ring-slate-700 ${
                                                                                        col.circular
                                                                                            ? 'rounded-full'
                                                                                            : 'rounded-md'
                                                                                    }`}
                                                                                />
                                                                            ) : (
                                                                                <span className="text-xs text-slate-500 dark:text-slate-400">
                                                                                    —
                                                                                </span>
                                                                            )}
                                                                        </td>
                                                                    );
                                                                }
                                                                if (col.type === 'color') {
                                                                    const hex = valueToString(val ?? '');
                                                                    return (
                                                                        <td key={col.name} className="px-4 py-3">
                                                                            {hex ? (
                                                                                <span className="inline-flex items-center gap-2 font-mono text-xs">
                                                                                    <span
                                                                                        className="h-4 w-4 rounded border border-slate-300"
                                                                                        style={{ backgroundColor: hex }}
                                                                                    />
                                                                                    {hex}
                                                                                </span>
                                                                            ) : (
                                                                                <span className="text-xs text-slate-500 dark:text-slate-400">
                                                                                    —
                                                                                </span>
                                                                            )}
                                                                        </td>
                                                                    );
                                                                }
                                                                if (col.type === 'toggle' || col.type === 'checkbox') {
                                                                    const checked =
                                                                        val === true ||
                                                                        val === 'true' ||
                                                                        val === 1 ||
                                                                        val === '1';
                                                                    return (
                                                                        <td
                                                                            key={col.name}
                                                                            className="px-4 py-3 text-center"
                                                                            onClick={(e) => e.stopPropagation()}
                                                                        >
                                                                            <input
                                                                                type="checkbox"
                                                                                checked={checked}
                                                                                disabled={!permissions.update}
                                                                                onChange={async (e) => {
                                                                                    const next = e.target.checked;
                                                                                    setRows((prev) =>
                                                                                        prev.map((r) =>
                                                                                            recordKey(r.id) === id
                                                                                                ? {
                                                                                                      ...r,
                                                                                                      [col.name]: next,
                                                                                                  }
                                                                                                : r,
                                                                                        ),
                                                                                    );
                                                                                    const resp = await fetch(
                                                                                        `${baseUrl}/${id}/inline`,
                                                                                        {
                                                                                            method: 'PATCH',
                                                                                            headers: {
                                                                                                'Content-Type':
                                                                                                    'application/json',
                                                                                                'X-XSRF-TOKEN':
                                                                                                    getXsrfToken(),
                                                                                            },
                                                                                            body: JSON.stringify({
                                                                                                field: col.name,
                                                                                                value: next,
                                                                                                expected: val,
                                                                                            }),
                                                                                        },
                                                                                    );
                                                                                    if (resp.status === 409) {
                                                                                        await showInlineConflict(
                                                                                            resp,
                                                                                            id,
                                                                                            col.name,
                                                                                            val,
                                                                                        );
                                                                                    }
                                                                                }}
                                                                                className="h-4 w-4 rounded border-slate-300 text-cyan-700 focus:ring-cyan-500 dark:text-cyan-400 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                                            />
                                                                        </td>
                                                                    );
                                                                }
                                                                if (col.type === 'money') {
                                                                    const canInlineEdit = Boolean(
                                                                        col.editable && permissions.update,
                                                                    );
                                                                    return (
                                                                        <td
                                                                            key={col.name}
                                                                            role="cell"
                                                                            tabIndex={
                                                                                canInlineEdit
                                                                                    ? isEditingThis
                                                                                        ? -1
                                                                                        : 0
                                                                                    : undefined
                                                                            }
                                                                            onKeyDown={(e) => {
                                                                                if (
                                                                                    canInlineEdit &&
                                                                                    e.target === e.currentTarget &&
                                                                                    (e.key === 'Enter' || e.key === ' ')
                                                                                ) {
                                                                                    e.preventDefault();
                                                                                    e.currentTarget.click();
                                                                                }
                                                                            }}
                                                                            onClick={
                                                                                canInlineEdit
                                                                                    ? (e) => {
                                                                                          e.stopPropagation();
                                                                                          if (isEditingThis) return;
                                                                                          const s = valueToString(
                                                                                              val ?? 0,
                                                                                          );
                                                                                          cancelInlineRef.current = false;
                                                                                          setEditingCell({
                                                                                              rowId: id,
                                                                                              colName: col.name,
                                                                                              colType: col.type,
                                                                                              value: s,
                                                                                              originalValue: s,
                                                                                              expected: val,
                                                                                          });
                                                                                      }
                                                                                    : undefined
                                                                            }
                                                                            title={
                                                                                canInlineEdit
                                                                                    ? t('clickAmountHint')
                                                                                    : undefined
                                                                            }
                                                                            className={`focus-visible:ring-2 focus-visible:ring-cyan-500 px-4 py-3 text-end font-mono font-semibold tabular-nums ${
                                                                                canInlineEdit
                                                                                    ? 'cursor-text hover:bg-cyan-50/70 dark:hover:bg-slate-800'
                                                                                    : ''
                                                                            }`}
                                                                        >
                                                                            {isEditingThis ? (
                                                                                <input
                                                                                    type="number"
                                                                                    autoFocus
                                                                                    value={editingCell.value}
                                                                                    onClick={(e) => e.stopPropagation()}
                                                                                    onChange={(e) =>
                                                                                        setEditingCell((prev) =>
                                                                                            prev
                                                                                                ? {
                                                                                                      ...prev,
                                                                                                      value: e.target
                                                                                                          .value,
                                                                                                  }
                                                                                                : null,
                                                                                        )
                                                                                    }
                                                                                    onBlur={() =>
                                                                                        void commitInlineEdit()
                                                                                    }
                                                                                    onKeyDown={(e) => {
                                                                                        if (e.key === 'Enter') {
                                                                                            e.preventDefault();
                                                                                            e.currentTarget
                                                                                                .closest('td')
                                                                                                ?.focus();
                                                                                        } else if (e.key === 'Escape') {
                                                                                            e.preventDefault();
                                                                                            cancelInlineRef.current = true;
                                                                                            e.currentTarget
                                                                                                .closest('td')
                                                                                                ?.focus();
                                                                                            setEditingCell(null);
                                                                                        }
                                                                                    }}
                                                                                    className="w-28 rounded border border-cyan-500 bg-white px-2 py-0.5 text-end font-mono text-sm font-semibold focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:bg-slate-900"
                                                                                />
                                                                            ) : (
                                                                                <span
                                                                                    className={
                                                                                        canInlineEdit
                                                                                            ? 'decoration-slate-300 decoration-dashed underline-offset-4 hover:underline dark:decoration-slate-600'
                                                                                            : ''
                                                                                    }
                                                                                >
                                                                                    {formatMoney(val, col)}
                                                                                </span>
                                                                            )}
                                                                        </td>
                                                                    );
                                                                }
                                                                const canInlineEditText = Boolean(
                                                                    col.editable && permissions.update,
                                                                );
                                                                return (
                                                                    <td
                                                                        key={col.name}
                                                                        role="cell"
                                                                        tabIndex={
                                                                            canInlineEditText
                                                                                ? isEditingThis
                                                                                    ? -1
                                                                                    : 0
                                                                                : undefined
                                                                        }
                                                                        onKeyDown={(e) => {
                                                                            if (
                                                                                canInlineEditText &&
                                                                                e.target === e.currentTarget &&
                                                                                (e.key === 'Enter' || e.key === ' ')
                                                                            ) {
                                                                                e.preventDefault();
                                                                                e.currentTarget.click();
                                                                            }
                                                                        }}
                                                                        onClick={
                                                                            canInlineEditText
                                                                                ? (e) => {
                                                                                      e.stopPropagation();
                                                                                      if (isEditingThis) return;
                                                                                      const s = valueToString(
                                                                                          val ?? '',
                                                                                      );
                                                                                      cancelInlineRef.current = false;
                                                                                      setEditingCell({
                                                                                          rowId: id,
                                                                                          colName: col.name,
                                                                                          colType: col.type,
                                                                                          value: s,
                                                                                          originalValue: s,
                                                                                          expected: val,
                                                                                      });
                                                                                  }
                                                                                : undefined
                                                                        }
                                                                        title={
                                                                            canInlineEditText
                                                                                ? t('clickFieldHint', {
                                                                                      label: tLabel(
                                                                                          col.label,
                                                                                      ).toLowerCase(),
                                                                                  })
                                                                                : val === null ||
                                                                                    val === undefined ||
                                                                                    val === ''
                                                                                  ? undefined
                                                                                  : valueToString(val)
                                                                        }
                                                                        className={`focus-visible:ring-2 focus-visible:ring-cyan-500 px-4 py-3 font-medium text-slate-800 dark:text-slate-200 ${
                                                                            col.type === 'date' ||
                                                                            col.name === 'order_number'
                                                                                ? 'whitespace-nowrap font-mono text-xs'
                                                                                : 'max-w-[8.5rem] min-[1400px]:max-w-[11.5rem] truncate'
                                                                        } ${
                                                                            canInlineEditText
                                                                                ? 'cursor-text hover:bg-cyan-50/70 dark:hover:bg-slate-800'
                                                                                : ''
                                                                        }`}
                                                                    >
                                                                        {isEditingThis ? (
                                                                            <input
                                                                                type={
                                                                                    col.type === 'date'
                                                                                        ? 'date'
                                                                                        : 'text'
                                                                                }
                                                                                autoFocus
                                                                                value={editingCell.value}
                                                                                onClick={(e) => e.stopPropagation()}
                                                                                onChange={(e) =>
                                                                                    setEditingCell((prev) =>
                                                                                        prev
                                                                                            ? {
                                                                                                  ...prev,
                                                                                                  value: e.target.value,
                                                                                              }
                                                                                            : null,
                                                                                    )
                                                                                }
                                                                                onBlur={() => void commitInlineEdit()}
                                                                                onKeyDown={(e) => {
                                                                                    if (e.key === 'Enter') {
                                                                                        e.preventDefault();
                                                                                        e.currentTarget
                                                                                            .closest('td')
                                                                                            ?.focus();
                                                                                    } else if (e.key === 'Escape') {
                                                                                        e.preventDefault();
                                                                                        cancelInlineRef.current = true;
                                                                                        e.currentTarget
                                                                                            .closest('td')
                                                                                            ?.focus();
                                                                                        setEditingCell(null);
                                                                                    }
                                                                                }}
                                                                                className="rounded border border-cyan-500 bg-white px-2 py-0.5 font-mono text-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:bg-slate-900"
                                                                            />
                                                                        ) : (
                                                                            <span
                                                                                className={
                                                                                    canInlineEditText
                                                                                        ? 'decoration-slate-300 decoration-dashed underline-offset-4 hover:underline dark:decoration-slate-600'
                                                                                        : ''
                                                                                }
                                                                            >
                                                                                {typeof val === 'object' && val !== null
                                                                                    ? JSON.stringify(val)
                                                                                    : col.type === 'date' && val
                                                                                      ? fmt.dateAuto(val)
                                                                                      : valueToString(val ?? '')}
                                                                            </span>
                                                                        )}
                                                                    </td>
                                                                );
                                                            })}
                                                            {(permissions.update || permissions.delete) && (
                                                                <td
                                                                    className="px-4 py-3 text-end"
                                                                    onClick={(e) => e.stopPropagation()}
                                                                >
                                                                    {renderRowActionControls(row, id)}
                                                                </td>
                                                            )}
                                                        </tr>
                                                    );
                                                };

                                                if (groupedRows) {
                                                    return groupedRows.map((grp) => {
                                                        const isCollapsed = Boolean(collapsedGroups[grp.key]);
                                                        const groupSummary = group_summaries[grp.key];
                                                        return (
                                                            <Fragment key={`group-${grp.key}`}>
                                                                <tr
                                                                    onClick={() =>
                                                                        setCollapsedGroups((prev) => ({
                                                                            ...prev,
                                                                            [grp.key]: !prev[grp.key],
                                                                        }))
                                                                    }
                                                                    className="cursor-pointer bg-slate-50/90 transition hover:bg-slate-100/80 dark:bg-slate-800/60 dark:hover:bg-slate-800"
                                                                >
                                                                    <td
                                                                        colSpan={totalColSpan}
                                                                        className="px-4 py-2 text-xs font-bold text-slate-700 dark:text-slate-200"
                                                                    >
                                                                        <button
                                                                            type="button"
                                                                            aria-expanded={!isCollapsed}
                                                                            onClick={(e) => {
                                                                                e.stopPropagation();
                                                                                setCollapsedGroups((prev) => ({
                                                                                    ...prev,
                                                                                    [grp.key]: !prev[grp.key],
                                                                                }));
                                                                            }}
                                                                            className="flex w-full items-center gap-2 text-start focus-visible:ring-2 focus-visible:ring-cyan-500"
                                                                        >
                                                                            {isCollapsed ? (
                                                                                <ChevronRight className="h-3.5 w-3.5 text-slate-500 rtl:rotate-180 dark:text-slate-400" />
                                                                            ) : (
                                                                                <ChevronDown className="h-3.5 w-3.5 text-slate-500 dark:text-slate-400" />
                                                                            )}
                                                                            <span>{grp.label}</span>
                                                                            <span className="rounded-full bg-slate-200/80 px-2 py-0.5 text-[10px] font-semibold text-slate-600 dark:bg-slate-700 dark:text-slate-300">
                                                                                {groupSummary
                                                                                    ? t('groupCountOfAll', {
                                                                                          page: fmt.number(
                                                                                              grp.rows.length,
                                                                                          ),
                                                                                          all: fmt.number(
                                                                                              groupSummary.count,
                                                                                          ),
                                                                                      })
                                                                                    : grp.rows.length}
                                                                            </span>
                                                                            {groupSummary &&
                                                                                visibleColumns
                                                                                    .filter((c) => c.summarize)
                                                                                    .map((c) => {
                                                                                        const range =
                                                                                            groupSummary.ranges?.[
                                                                                                c.name
                                                                                            ];
                                                                                        const value =
                                                                                            groupSummary.values?.[
                                                                                                c.name
                                                                                            ];
                                                                                        if (
                                                                                            c.summarize === 'range'
                                                                                                ? !range
                                                                                                : value === undefined
                                                                                        ) {
                                                                                            return null;
                                                                                        }
                                                                                        const shown = range
                                                                                            ? c.type === 'money'
                                                                                                ? `${formatMoney(range.min, c)} – ${formatMoney(range.max, c)}`
                                                                                                : `${fmt.number(range.min)} – ${fmt.number(range.max)}`
                                                                                            : c.type === 'money'
                                                                                              ? formatMoney(
                                                                                                    Math.round(
                                                                                                        value ?? 0,
                                                                                                    ),
                                                                                                    c,
                                                                                                )
                                                                                              : fmt.number(value ?? 0);
                                                                                        return (
                                                                                            <span
                                                                                                key={c.name}
                                                                                                className="text-[10px] font-semibold text-slate-500 dark:text-slate-400"
                                                                                            >
                                                                                                {tLabel(c.label)}{' '}
                                                                                                {t(
                                                                                                    AGG_LABEL_KEYS[
                                                                                                        c.summarize ??
                                                                                                            'sum'
                                                                                                    ],
                                                                                                )}
                                                                                                :{' '}
                                                                                                <bdi className="font-mono tabular-nums text-emerald-700 dark:text-emerald-300">
                                                                                                    {shown}
                                                                                                </bdi>
                                                                                            </span>
                                                                                        );
                                                                                    })}
                                                                        </button>
                                                                    </td>
                                                                </tr>
                                                                {!isCollapsed && grp.rows.map((r) => renderRow(r))}
                                                            </Fragment>
                                                        );
                                                    });
                                                }

                                                return rows.map((r) => renderRow(r));
                                            })()
                                        )}
                                    </tbody>
                                    {hasSummaries && (
                                        <tfoot>
                                            <tr className="border-t-2 border-slate-200 bg-slate-50/90 text-xs font-bold text-slate-700 [&_td]:px-[var(--asaka-table-px,12px)] [&_td]:py-[var(--asaka-table-py,8px)] dark:border-slate-700 dark:bg-slate-800/70 dark:text-slate-200">
                                                {canReorder && <td className="px-2 py-3" />}
                                                {hasCheckboxes && <td className="px-4 py-3" />}
                                                {visibleColumns.map((col, idx) => {
                                                    const hasVal = Object.prototype.hasOwnProperty.call(
                                                        summaries,
                                                        col.name,
                                                    );
                                                    if (hasVal) {
                                                        const rawSum = summaries[col.name] ?? 0;
                                                        const detail = summary_details[col.name];
                                                        const formatted = detail
                                                            ? col.type === 'money'
                                                                ? `${formatMoney(detail.min, col)} – ${formatMoney(detail.max, col)}`
                                                                : `${fmt.number(detail.min)} – ${fmt.number(detail.max)}`
                                                            : typeof rawSum === 'string'
                                                              ? rawSum
                                                              : col.type === 'money'
                                                                ? formatMoney(Math.round(rawSum), col)
                                                                : fmt.number(rawSum, { maximumFractionDigits: 2 });
                                                        return (
                                                            <td
                                                                key={col.name}
                                                                className={`px-4 py-3 font-mono tabular-nums ${
                                                                    col.align === 'right' ? 'text-end' : ''
                                                                }`}
                                                            >
                                                                <span className="me-1.5 text-[10px] font-semibold tracking-wider text-slate-500 dark:text-slate-400 uppercase">
                                                                    {col.summarize === 'avg'
                                                                        ? t('summaryAvg')
                                                                        : t('summaryTotal')}
                                                                </span>
                                                                <span className="text-emerald-700 dark:text-emerald-300">
                                                                    {formatted}
                                                                </span>
                                                            </td>
                                                        );
                                                    }
                                                    return (
                                                        <td key={col.name} className="px-4 py-3">
                                                            {idx === 0 ? (
                                                                <span className="text-[11px] font-semibold tracking-wider text-slate-500 uppercase dark:text-slate-400">
                                                                    {meta.pagination_mode &&
                                                                    meta.pagination_mode !== 'offset'
                                                                        ? t('summaryTotalAll')
                                                                        : t('summaryTotalMatching', {
                                                                              count: fmt.number(meta.total),
                                                                          })}
                                                                </span>
                                                            ) : null}
                                                        </td>
                                                    );
                                                })}
                                                {(permissions.update || permissions.delete) && (
                                                    <td className="px-4 py-3" />
                                                )}
                                            </tr>
                                        </tfoot>
                                    )}
                                </table>
                            </div>
                        )}

                        {/* Pagination */}
                        <div className="flex items-center justify-between border-t border-slate-200 px-4 py-3 text-xs text-slate-500 dark:text-slate-400 dark:border-slate-800">
                            <div>
                                {meta.pagination_mode === 'cursor'
                                    ? t('showingCursorPagination', {
                                          shown: fmt.number(rows.length),
                                      })
                                    : meta.pagination_mode === 'simple'
                                      ? t('showingSimplePagination', {
                                            shown: fmt.number(rows.length),
                                            page: meta.current_page,
                                        })
                                      : t('showingPagination', {
                                            shown: fmt.number(rows.length),
                                            total: fmt.number(meta.total),
                                            page: meta.current_page,
                                            lastPage: meta.last_page,
                                        })}
                            </div>
                            <div className="flex items-center gap-1.5">
                                {meta.pagination_mode === 'cursor' ? (
                                    <>
                                        <button
                                            type="button"
                                            disabled={!meta.has_prev || !meta.prev_cursor}
                                            onClick={() =>
                                                visitWithParams({ cursor: meta.prev_cursor, page: undefined })
                                            }
                                            className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1 font-medium disabled:opacity-40 dark:border-slate-700"
                                        >
                                            <ChevronLeft className="h-3.5 w-3.5 rtl:rotate-180" /> {t('prev')}
                                        </button>
                                        <button
                                            type="button"
                                            disabled={!meta.has_next || !meta.next_cursor}
                                            onClick={() =>
                                                visitWithParams({ cursor: meta.next_cursor, page: undefined })
                                            }
                                            className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1 font-medium disabled:opacity-40 dark:border-slate-700"
                                        >
                                            {t('next')} <ChevronRight className="h-3.5 w-3.5 rtl:rotate-180" />
                                        </button>
                                    </>
                                ) : (
                                    <>
                                        <button
                                            type="button"
                                            disabled={
                                                meta.pagination_mode === 'simple'
                                                    ? !meta.has_prev
                                                    : meta.current_page <= 1
                                            }
                                            onClick={() => visitWithParams({ page: meta.current_page - 1 })}
                                            className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1 font-medium disabled:opacity-40 dark:border-slate-700"
                                        >
                                            <ChevronLeft className="h-3.5 w-3.5 rtl:rotate-180" /> {t('prev')}
                                        </button>
                                        <button
                                            type="button"
                                            disabled={
                                                meta.pagination_mode === 'simple'
                                                    ? !meta.has_next
                                                    : meta.current_page >= meta.last_page
                                            }
                                            onClick={() => visitWithParams({ page: meta.current_page + 1 })}
                                            className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1 font-medium disabled:opacity-40 dark:border-slate-700"
                                        >
                                            {t('next')} <ChevronRight className="h-3.5 w-3.5 rtl:rotate-180" />
                                        </button>
                                    </>
                                )}
                            </div>
                        </div>
                        {meta.query_sql && (
                            <div className="border-t border-slate-100 bg-slate-50/70 px-4 py-2 text-xs dark:border-slate-800/80 dark:bg-slate-900/50">
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                    <button
                                        type="button"
                                        onClick={() => setSqlOpen((o) => !o)}
                                        className="inline-flex items-center gap-2 font-mono text-[11px] font-semibold text-slate-600 transition hover:text-cyan-700 dark:text-slate-300 dark:hover:text-cyan-400"
                                    >
                                        <span className="inline-flex items-center rounded bg-emerald-500/15 px-1.5 py-0.5 text-[10px] font-bold text-emerald-700 dark:text-emerald-300">
                                            LIVE SQL
                                        </span>
                                        <span>
                                            {typeof meta.query_ms === 'number' ? `${meta.query_ms.toFixed(2)} ms` : ''}
                                        </span>
                                        <span className="text-slate-500 dark:text-slate-400">
                                            {meta.ran_count_query === false ? t('sqlNoCount') : t('sqlWithCount')}
                                        </span>
                                        <span className="text-cyan-700 dark:text-cyan-400">
                                            {sqlOpen ? t('hide') : t('inspect')}
                                        </span>
                                    </button>
                                </div>
                                {sqlOpen && (
                                    <pre className="mt-2 overflow-x-auto rounded-lg bg-slate-950 p-2.5 font-mono text-[11px] leading-relaxed text-emerald-300">
                                        {meta.query_sql}
                                    </pre>
                                )}
                            </div>
                        )}
                    </div>

                    {footerWidgets && footerWidgets.length > 0 && <WidgetRenderer widgets={footerWidgets} />}
                </div>
            </AdminLayout>

            {/* Centered Create/Edit Modal */}
            {drawerOpen && (
                <div
                    onClick={() => setDrawerOpen(false)}
                    className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-4 backdrop-blur-xs"
                >
                    <div
                        onClick={(e) => e.stopPropagation()}
                        ref={drawerRef}
                        role="dialog"
                        aria-modal="true"
                        aria-labelledby="asaka-record-title"
                        tabIndex={-1}
                        className="flex max-h-[90vh] w-full max-w-2xl flex-col overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl dark:border-slate-800 dark:bg-slate-900"
                    >
                        <div className="flex items-center justify-between border-b border-slate-200 px-6 py-4 dark:border-slate-800">
                            <h2 id="asaka-record-title" className="text-lg font-bold">
                                {editingId
                                    ? t('editRecord', { label: tLabel(schema.singular_label), id: editingId })
                                    : t('newRecord', { label: tLabel(schema.singular_label) })}
                            </h2>
                            <button
                                aria-label={t('close')}
                                type="button"
                                onClick={() => setDrawerOpen(false)}
                                className="rounded-lg p-1.5 text-slate-500 dark:text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                            >
                                <X className="h-5 w-5" />
                            </button>
                        </div>

                        {editingId !== null && (schema.relations?.length ?? 0) > 0 && (
                            <div className="flex items-center gap-1 border-b border-slate-200 bg-slate-50/70 px-6 pt-2 dark:border-slate-800 dark:bg-slate-900/50">
                                <button
                                    type="button"
                                    aria-pressed={activeTab === 'details'}
                                    onClick={() => setActiveTab('details')}
                                    className={`focus-visible:ring-2 focus-visible:ring-cyan-500 border-b-2 px-3.5 py-2 text-xs font-semibold transition ${
                                        activeTab === 'details'
                                            ? 'border-cyan-600 text-cyan-700 dark:text-cyan-300'
                                            : 'border-transparent text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'
                                    }`}
                                >
                                    {t('details')}
                                </button>
                                {(schema.relations ?? []).map((rel) => {
                                    const state = relatedMap[rel.slug];
                                    const isActive = activeTab === rel.slug;
                                    return (
                                        <button
                                            key={rel.slug}
                                            type="button"
                                            aria-pressed={isActive}
                                            onClick={() => {
                                                setActiveTab(rel.slug);
                                                if (editingId !== null) {
                                                    void fetchRelated(editingId, rel.slug);
                                                }
                                            }}
                                            className={`focus-visible:ring-2 focus-visible:ring-cyan-500 inline-flex items-center gap-1.5 border-b-2 px-3.5 py-2 text-xs font-semibold transition ${
                                                isActive
                                                    ? 'border-cyan-600 text-cyan-700 dark:text-cyan-300'
                                                    : 'border-transparent text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'
                                            }`}
                                        >
                                            <span>{tLabel(rel.label)}</span>
                                            {state && !state.loading && (
                                                <span
                                                    className={`rounded-full px-1.5 py-0.5 text-[10px] font-bold ${
                                                        isActive
                                                            ? 'bg-cyan-500/15 text-cyan-700 dark:text-cyan-300'
                                                            : 'bg-slate-200/80 text-slate-600 dark:bg-slate-800 dark:text-slate-300'
                                                    }`}
                                                >
                                                    {fmt.number(state.total)}
                                                </span>
                                            )}
                                        </button>
                                    );
                                })}
                            </div>
                        )}

                        {activeTab === 'details' ? (
                            <ScreenContext.Provider value={editingId ? 'edit' : 'create'}>
                                <form onSubmit={handleSave} className="flex flex-1 flex-col overflow-y-auto p-6">
                                    {formErrors._form && (
                                        <div
                                            role="alert"
                                            className="mb-4 rounded-lg border border-rose-500/30 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:bg-rose-950/40 dark:text-rose-300"
                                        >
                                            {formErrors._form}
                                        </div>
                                    )}
                                    {schema.form_schema && schema.form_schema.length > 0 ? (
                                        <SchemaRenderer
                                            key={`${schema.slug}-${editingId ?? 'new'}`}
                                            nodes={schema.form_schema}
                                            formValues={formValues}
                                            formErrors={formErrors}
                                            relationOptions={relationOptions}
                                            onChange={(name, value) =>
                                                setFormValues((prev) => ({ ...prev, [name]: value }))
                                            }
                                            t={t}
                                            tLabel={tLabel}
                                            prefix={prefix}
                                            resourceSlug={schema.slug}
                                        />
                                    ) : (
                                        <div className="space-y-6">
                                            {fieldSections.map((sec, secIdx) => (
                                                <div key={sec.name || `section-${secIdx}`}>
                                                    {sec.name && (
                                                        <div className="mb-3.5 border-b border-slate-200 pb-2 text-xs font-semibold tracking-wider text-slate-500 uppercase dark:border-slate-800 dark:text-slate-400">
                                                            {tLabel(sec.name)}
                                                        </div>
                                                    )}
                                                    <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                                                        {sec.fields.map((f) => {
                                                            const selectOptions =
                                                                f.type === 'belongs_to'
                                                                    ? (relationOptions[f.name] ?? [])
                                                                    : (f.options ?? []);
                                                            return (
                                                                <div
                                                                    key={f.name}
                                                                    className={f.span_full ? 'sm:col-span-2' : ''}
                                                                >
                                                                    <label className="mb-1.5 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                                                                        {tLabel(f.label)}
                                                                        {f.required && (
                                                                            <span className="ms-1 text-rose-500">
                                                                                *
                                                                            </span>
                                                                        )}
                                                                    </label>
                                                                    {f.type === 'select' || f.type === 'belongs_to' ? (
                                                                        <select
                                                                            required={f.required}
                                                                            value={valueToString(
                                                                                formValues[f.name] ?? '',
                                                                            )}
                                                                            onChange={(e) =>
                                                                                setFormValues((prev) => ({
                                                                                    ...prev,
                                                                                    [f.name]: e.target.value,
                                                                                }))
                                                                            }
                                                                            className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                                        >
                                                                            {f.type === 'belongs_to' && (
                                                                                <option value="">
                                                                                    {t('selectPlaceholder', {
                                                                                        label: tLabel(f.label),
                                                                                    })}
                                                                                </option>
                                                                            )}
                                                                            {selectOptions.map((opt) => (
                                                                                <option
                                                                                    key={opt.value}
                                                                                    value={opt.value}
                                                                                >
                                                                                    {f.type === 'select'
                                                                                        ? tLabel(opt.label)
                                                                                        : opt.label}
                                                                                </option>
                                                                            ))}
                                                                        </select>
                                                                    ) : f.type === 'textarea' ? (
                                                                        <textarea
                                                                            rows={3}
                                                                            value={valueToString(
                                                                                formValues[f.name] ?? '',
                                                                            )}
                                                                            placeholder={f.placeholder}
                                                                            onChange={(e) =>
                                                                                setFormValues((prev) => ({
                                                                                    ...prev,
                                                                                    [f.name]: e.target.value,
                                                                                }))
                                                                            }
                                                                            className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                                        />
                                                                    ) : (
                                                                        <input
                                                                            type={f.type}
                                                                            required={f.required}
                                                                            placeholder={f.placeholder}
                                                                            value={valueToString(
                                                                                formValues[f.name] ?? '',
                                                                            )}
                                                                            onChange={(e) =>
                                                                                setFormValues((prev) => ({
                                                                                    ...prev,
                                                                                    [f.name]: e.target.value,
                                                                                }))
                                                                            }
                                                                            className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                                        />
                                                                    )}
                                                                    {formErrors[f.name] && (
                                                                        <p className="mt-1 text-xs text-rose-600">
                                                                            {formErrors[f.name]}
                                                                        </p>
                                                                    )}
                                                                </div>
                                                            );
                                                        })}
                                                    </div>
                                                </div>
                                            ))}
                                        </div>
                                    )}

                                    <div className="mt-6 flex items-center justify-end gap-2.5 border-t border-slate-200 pt-5 dark:border-slate-800">
                                        <button
                                            type="button"
                                            onClick={() => setDrawerOpen(false)}
                                            className="rounded-lg border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300"
                                        >
                                            {t('cancel')}
                                        </button>
                                        <button
                                            type="submit"
                                            disabled={submitting}
                                            className="rounded-lg bg-cyan-700 px-5 py-2 text-sm font-semibold text-white hover:bg-cyan-800 disabled:opacity-50"
                                        >
                                            {submitting ? t('saving') : t('saveChanges')}
                                        </button>
                                    </div>
                                </form>
                            </ScreenContext.Provider>
                        ) : (
                            (() => {
                                const rel = (schema.relations ?? []).find((r) => r.slug === activeTab);
                                const state = rel ? relatedMap[rel.slug] : undefined;
                                if (!rel) return null;
                                return (
                                    <div className="flex flex-1 flex-col overflow-hidden p-6">
                                        <div className="mb-3 flex items-center justify-between">
                                            <div className="text-xs font-medium text-slate-500 dark:text-slate-400">
                                                {state?.loading
                                                    ? t('loadingRelated')
                                                    : t('showingRelated', {
                                                          shown: state?.records.length ?? 0,
                                                          total: fmt.number(state?.total ?? 0),
                                                      })}
                                            </div>
                                            {state && !state.loading && (
                                                <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/12 px-2.5 py-0.5 font-mono text-xs font-bold text-emerald-700 ring-1 ring-emerald-500/30 dark:text-emerald-300">
                                                    <Zap className="h-3 w-3" />
                                                    {state.server_ms.toFixed(1)} ms
                                                </span>
                                            )}
                                        </div>

                                        <div className="flex-1 overflow-auto rounded-xl border border-slate-200 dark:border-slate-800">
                                            <table className="w-full border-collapse text-start text-xs">
                                                <thead className="sticky top-0 bg-slate-50 dark:bg-slate-800/90">
                                                    <tr className="border-b border-slate-200 text-[11px] font-semibold text-slate-500 dark:text-slate-400 uppercase dark:border-slate-800">
                                                        {rel.columns.map((c) => (
                                                            <th
                                                                key={c.name}
                                                                className={`px-3 py-2.5 ${c.align === 'right' ? 'text-end' : ''}`}
                                                            >
                                                                {tLabel(c.label)}
                                                            </th>
                                                        ))}
                                                    </tr>
                                                </thead>
                                                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                                                    {state?.loading ? (
                                                        <tr>
                                                            <td
                                                                colSpan={rel.columns.length}
                                                                className="px-3 py-10 text-center text-slate-500 dark:text-slate-400"
                                                            >
                                                                {t('loading')}
                                                            </td>
                                                        </tr>
                                                    ) : (state?.records.length ?? 0) === 0 ? (
                                                        <tr>
                                                            <td
                                                                colSpan={rel.columns.length}
                                                                className="px-3 py-10 text-center text-slate-500 dark:text-slate-400"
                                                            >
                                                                {t('noRelatedRecords')}
                                                            </td>
                                                        </tr>
                                                    ) : (
                                                        (state?.records ?? []).map((rRow) => (
                                                            <tr
                                                                key={recordKey(rRow.id)}
                                                                className="hover:bg-slate-50/80 dark:hover:bg-slate-800/40"
                                                            >
                                                                {rel.columns.map((c) => {
                                                                    const v = rRow[c.name];
                                                                    if (c.type === 'badge') {
                                                                        const k = valueToString(v ?? '');
                                                                        const color = c.colors?.[k] ?? 'default';
                                                                        const label = c.labels?.[k] ?? k;
                                                                        return (
                                                                            <td key={c.name} className="px-3 py-2">
                                                                                <span
                                                                                    className={`inline-flex rounded-full px-2 py-0.5 text-[11px] font-semibold ${
                                                                                        BADGE_CLASSES[color] ??
                                                                                        BADGE_CLASSES.default
                                                                                    }`}
                                                                                >
                                                                                    {tLabel(label)}
                                                                                </span>
                                                                            </td>
                                                                        );
                                                                    }
                                                                    if (c.type === 'money') {
                                                                        return (
                                                                            <td
                                                                                key={c.name}
                                                                                className="px-3 py-2 text-end font-mono font-semibold tabular-nums"
                                                                            >
                                                                                {formatMoney(v, c)}
                                                                            </td>
                                                                        );
                                                                    }
                                                                    return (
                                                                        <td
                                                                            key={c.name}
                                                                            className={`px-3 py-2 text-slate-700 dark:text-slate-300 ${
                                                                                c.type === 'date' ||
                                                                                c.name === 'order_number'
                                                                                    ? 'whitespace-nowrap font-mono'
                                                                                    : ''
                                                                            }`}
                                                                        >
                                                                            {c.type === 'date' && v
                                                                                ? fmt.dateAuto(v)
                                                                                : valueToString(v ?? '')}
                                                                        </td>
                                                                    );
                                                                })}
                                                            </tr>
                                                        ))
                                                    )}
                                                </tbody>
                                            </table>
                                        </div>

                                        <div className="mt-4 flex justify-end border-t border-slate-200 pt-4 dark:border-slate-800">
                                            <button
                                                type="button"
                                                onClick={() => setDrawerOpen(false)}
                                                className="rounded-lg border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300"
                                            >
                                                {t('close')}
                                            </button>
                                        </div>
                                    </div>
                                );
                            })()
                        )}
                    </div>
                </div>
            )}

            {/* CSV Import Modal */}
            {importOpen && (
                <div
                    onClick={() => setImportOpen(false)}
                    className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-4 backdrop-blur-xs"
                >
                    <div
                        onClick={(e) => e.stopPropagation()}
                        ref={importRef}
                        role="dialog"
                        aria-modal="true"
                        aria-labelledby="asaka-import-title"
                        tabIndex={-1}
                        className="flex max-h-[90vh] w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl dark:border-slate-800 dark:bg-slate-900"
                    >
                        <div className="flex items-center justify-between border-b border-slate-200 px-6 py-4 dark:border-slate-800">
                            <div>
                                <h2 id="asaka-import-title" className="text-lg font-bold">
                                    {t('importCsvTitle', { label: tLabel(schema.label) })}
                                </h2>
                                <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                                    {t('importCsvSubtitle')}
                                </p>
                            </div>
                            <button
                                aria-label={t('close')}
                                type="button"
                                onClick={() => setImportOpen(false)}
                                className="rounded-lg p-1.5 text-slate-500 dark:text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                            >
                                <X className="h-5 w-5" />
                            </button>
                        </div>

                        <form onSubmit={handleImportSubmit} className="space-y-4 overflow-y-auto p-6">
                            <div>
                                <label className="mb-1.5 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                                    {t('importCsvFileLabel')}
                                </label>
                                <input
                                    type="file"
                                    accept=".csv,text/csv"
                                    onChange={async (e) => {
                                        const file = e.target.files?.[0] ?? null;
                                        setImportFile(file);
                                        if (file) {
                                            const text = await file.text();
                                            setImportCsvRaw(text);
                                            initImportHeadersFromCsv(text);
                                        } else {
                                            setImportCsvRaw('');
                                            initImportHeadersFromCsv(importText);
                                        }
                                    }}
                                    className="block w-full rounded-lg border border-slate-300 bg-slate-50 px-3 py-2 text-xs text-slate-700 file:me-3 file:rounded-md file:border-0 file:bg-cyan-700 file:px-3 file:py-1 file:text-xs file:font-semibold file:text-white hover:file:bg-cyan-800 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                                />
                            </div>

                            <div>
                                <label className="mb-1.5 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                                    {t('importCsvPasteLabel')}
                                </label>
                                <textarea
                                    rows={5}
                                    value={importText}
                                    onChange={(e) => {
                                        const val = e.target.value;
                                        setImportText(val);
                                        if (!importFile) {
                                            setImportCsvRaw(val);
                                            initImportHeadersFromCsv(val);
                                        }
                                    }}
                                    placeholder={t('importCsvPastePlaceholder')}
                                    className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-xs focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                />
                            </div>

                            {importHeaders.length > 0 && (
                                <div className="rounded-xl border border-slate-200 bg-slate-50/80 p-3.5 dark:border-slate-800 dark:bg-slate-800/40">
                                    <div className="mb-2.5 flex items-center justify-between">
                                        <span className="text-xs font-semibold text-slate-700 dark:text-slate-200">
                                            {t('columnMapping')}
                                        </span>
                                        <span className="text-[11px] text-slate-500 dark:text-slate-400">
                                            {t('columnsMapped', {
                                                mapped: Object.values(importMapping).filter(Boolean).length,
                                                total: importHeaders.length,
                                            })}
                                        </span>
                                    </div>
                                    <div className="max-h-48 space-y-2 overflow-y-auto pe-1">
                                        {importHeaders.map((header) => (
                                            <div key={header} className="grid grid-cols-12 items-center gap-2 text-xs">
                                                <div
                                                    className="col-span-5 truncate rounded-md border border-slate-200 bg-white px-2.5 py-1.5 font-mono text-[11px] font-medium text-slate-700 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                                                    title={header}
                                                >
                                                    {header}
                                                </div>
                                                <div className="col-span-1 text-center text-slate-500 dark:text-slate-400">
                                                    →
                                                </div>
                                                <div className="col-span-6">
                                                    <select
                                                        value={importMapping[header] ?? ''}
                                                        onChange={(e) =>
                                                            setImportMapping((prev) => ({
                                                                ...prev,
                                                                [header]: e.target.value,
                                                            }))
                                                        }
                                                        className="w-full rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-800 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                    >
                                                        <option value="">{t('skipColumn')}</option>
                                                        {effectiveFields.map((f) => (
                                                            <option key={f.name} value={f.name}>
                                                                {tLabel(f.label)} ({f.name})
                                                            </option>
                                                        ))}
                                                    </select>
                                                </div>
                                            </div>
                                        ))}
                                    </div>
                                </div>
                            )}

                            {sampleCsv && (
                                <div className="rounded-xl border border-slate-200 bg-slate-50 p-3 dark:border-slate-800 dark:bg-slate-800/50">
                                    <div className="mb-1.5 flex items-center justify-between">
                                        <span className="text-[11px] font-semibold text-slate-500 dark:text-slate-400">
                                            {t('importCsvSampleLabel', { label: tLabel(schema.label) })}
                                        </span>
                                        <button
                                            type="button"
                                            onClick={() => {
                                                setImportFile(null);
                                                setImportText(sampleCsv);
                                                setImportCsvRaw(sampleCsv);
                                                initImportHeadersFromCsv(sampleCsv);
                                            }}
                                            className="rounded-md bg-cyan-500/12 px-2 py-0.5 text-[11px] font-semibold text-cyan-700 hover:bg-cyan-500/20 dark:text-cyan-300"
                                        >
                                            {t('importCsvUseSample')}
                                        </button>
                                    </div>
                                    <pre className="overflow-x-auto font-mono text-[11px] text-slate-600 dark:text-slate-300">
                                        {sampleCsv}
                                    </pre>
                                </div>
                            )}

                            <div className="flex flex-wrap items-center justify-end gap-2.5 border-t border-slate-200 pt-4 dark:border-slate-800">
                                <button
                                    type="button"
                                    onClick={() => setImportOpen(false)}
                                    className="rounded-lg border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                                >
                                    {t('cancel')}
                                </button>
                                <button
                                    type="button"
                                    disabled={
                                        importing || importingAsync || (!importCsvRaw.trim() && !importText.trim())
                                    }
                                    onClick={() => void handleImportAsync()}
                                    className="inline-flex items-center gap-1.5 rounded-lg border border-cyan-300 bg-cyan-50 px-4 py-2 text-sm font-semibold text-cyan-800 transition hover:bg-cyan-100 disabled:opacity-50 dark:border-cyan-800 dark:bg-cyan-950/60 dark:text-cyan-300 dark:hover:bg-cyan-900/60"
                                >
                                    <Zap className="h-4 w-4" />
                                    {importingAsync ? t('queuing') : t('importBackground')}
                                </button>
                                <button
                                    type="submit"
                                    disabled={importing || importingAsync || (!importFile && !importText.trim())}
                                    className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-700 px-5 py-2 text-sm font-semibold text-white hover:bg-cyan-800 disabled:opacity-50"
                                >
                                    <Upload className="h-4 w-4" />
                                    {importing ? t('importing') : t('importCsvSubmit')}
                                </button>
                            </div>
                        </form>
                    </div>
                </div>
            )}
        </>
    );
}
