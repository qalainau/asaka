import CodeEditorField from '@/components/CodeEditorField';
import PermissionMatrixField from '@/components/PermissionMatrixField';
import {
    ArrowDown,
    ArrowUp,
    Bold,
    Check,
    ChevronDown,
    ChevronRight,
    Code,
    Copy,
    Eye,
    EyeOff,
    FileText,
    Heading2,
    Heading3,
    Italic,
    Link2,
    List,
    ListOrdered,
    Loader2,
    Plus,
    Quote,
    RemoveFormatting,
    Save,
    Search,
    Star,
    Strikethrough,
    Trash2,
    Underline,
    UploadCloud,
    X,
} from 'lucide-react';
import {
    type ClipboardEvent,
    type ComponentType,
    createContext,
    type ReactNode,
    useContext,
    useEffect,
    useId,
    useMemo,
    useRef,
    useState,
} from 'react';

import AssistantChat, { AssistantSectionContext } from '@/components/AssistantChat';
import { CollabContext, FieldCollaborationBadges } from '@/components/Collaboration';

import { useDialogFocus, usePopoverFocus } from '@/lib/useDialogFocus';
import { formatAriaLabel, formatPluralMessage } from '@/lib/a11y';
import { asakaHeaders } from '@/lib/csrf';
import { evaluateExpressionBool, evaluateExpressionString, type Expression } from '@/lib/expression';
import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';
import { isHiddenSchemaComponent } from '@/lib/schemaPatch';
import { valueToString } from '@/lib/string';

export type SchemaOption = {
    value: string;
    label: string;
    color?: string;
    group?: string;
};

export type SchemaCondition = {
    field: string;
    op: string;
    value?: string;
    values?: string[];
};

export type SchemaBuilderBlock = {
    type: string;
    label: string;
    fields: SchemaField[];
};

export type SchemaFieldType =
    | 'text'
    | 'email'
    | 'url'
    | 'tel'
    | 'number'
    | 'password'
    | 'select'
    | 'belongs_to'
    | 'textarea'
    | 'repeater'
    | 'date'
    | 'datetime'
    | 'time'
    | 'checkbox'
    | 'toggle'
    | 'checkbox_list'
    | 'radio'
    | 'file_upload'
    | 'media'
    | 'rich_editor'
    | 'markdown_editor'
    | 'builder'
    | 'tags'
    | 'key_value'
    | 'color'
    | 'toggle_buttons'
    | 'slider'
    | 'permission_matrix'
    | 'code_editor'
    | 'hidden'
    | 'custom';

export type SchemaField = {
    name: string;
    label: string;
    type: SchemaFieldType;
    required: boolean;
    searchable?: boolean;
    multiple?: boolean;
    inline?: boolean;
    columns?: number;
    min?: number;
    max?: number;
    step?: number;
    placeholder?: string;
    helper_text?: string;
    hint?: string;
    prefix?: string;
    suffix?: string;
    // ISO 4217 code for the money a field shows (a repeater's subtotal); USD when absent.
    currency?: string;
    disabled?: boolean;
    read_only?: boolean;
    not_editable?: boolean;
    live?: boolean;
    async_search?: boolean;
    create_option_form?: SchemaNode[];
    default?: unknown;
    options?: SchemaOption[];
    suggestions?: string[];
    accept?: string;
    max_size_kb?: number;
    translatable?: boolean;
    shared_tags_pool?: string;
    media_collection?: string;
    media_image?: boolean;
    media_max_files?: number;
    key_label?: string;
    value_label?: string;
    language?: string;
    custom_component?: string;
    span_full?: boolean;
    section?: string;
    relation_table?: string;
    relation_label_col?: string;
    sub_fields?: SchemaField[];
    blocks?: SchemaBuilderBlock[];
    add_label?: string;
    addable?: boolean;
    deletable?: boolean;
    duplicable?: boolean;
    reorderable?: boolean;
    min_items?: number;
    max_items?: number;
    compact?: boolean;
    column_width?: string;
    hidden_when?: Expression;
    required_expr?: Expression;
    disabled_expr?: Expression;
    label_expr?: Expression;
};

export type SchemaNode = {
    kind:
        | 'assistant'
        | 'section'
        | 'tabs'
        | 'tab'
        | 'grid'
        | 'wizard'
        | 'step'
        | 'fieldset'
        | 'split'
        | 'callout'
        | 'placeholder'
        | 'field';
    type?: string;
    hidden?: boolean;
    props?: Record<string, unknown>;
    label?: string;
    description?: string;
    icon?: string;
    tone?: string;
    content?: string;
    columns?: number;
    collapsible?: boolean;
    collapsed?: boolean;
    aside?: boolean;
    field?: SchemaField;
    children?: SchemaNode[];
    visible_when?: SchemaCondition;
    required_when?: SchemaCondition;
    disabled_when?: SchemaCondition;
    hidden_when?: Expression;
    required_expr?: Expression;
    disabled_expr?: Expression;
    label_expr?: Expression;
    // A section with a save button saves its own fields on the edit page; key names it to the server.
    key?: string;
    save_button?: boolean;
};

export type AsakaCustomFieldProps = {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    onChange: (value: unknown) => void;
    error?: string;
    formValues: Record<string, unknown>;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
};

export type AsakaCustomFieldComponent = ComponentType<AsakaCustomFieldProps>;

const customFieldRegistry = new Map<string, AsakaCustomFieldComponent>();

export function registerAsakaField(name: string, component: AsakaCustomFieldComponent): void {
    customFieldRegistry.set(name, component);
}

export function getAsakaField(name: string): AsakaCustomFieldComponent | undefined {
    return customFieldRegistry.get(name);
}

// Built-in demo custom field: interactive 1-5 Star Rating
function StarRatingCustomField({ id, labelId, value, onChange }: AsakaCustomFieldProps) {
    const { t } = useI18n();
    const rating = Math.max(0, Math.min(5, Number(value ?? 0) || 0));
    const [hover, setHover] = useState<number | null>(null);
    const active = hover ?? rating;
    const labels = [
        t('ratingUnrated'),
        t('ratingNeedsWork'),
        t('ratingFair'),
        t('ratingGood'),
        t('ratingVeryGood'),
        t('ratingOutstanding'),
    ];

    return (
        <div
            id={id}
            role="group"
            aria-labelledby={labelId}
            className="flex flex-wrap items-center gap-3 rounded-xl border border-slate-200 bg-white px-3.5 py-2.5 dark:border-slate-700 dark:bg-slate-800/80"
        >
            <div className="flex items-center gap-1" onMouseLeave={() => setHover(null)}>
                {[1, 2, 3, 4, 5].map((star) => {
                    const filled = star <= active;
                    return (
                        <button
                            key={star}
                            type="button"
                            onMouseEnter={() => setHover(star)}
                            onClick={() => onChange(star)}
                            aria-label={t('rateStars', { star })}
                            className="rounded-md p-1 transition hover:scale-110 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500"
                        >
                            <Star
                                className={`h-5 w-5 transition ${
                                    filled ? 'fill-amber-400 text-amber-400' : 'text-slate-300 dark:text-slate-600'
                                }`}
                            />
                        </button>
                    );
                })}
            </div>
            <span className="rounded-full bg-amber-50 px-2.5 py-0.5 text-xs font-semibold text-amber-800 dark:bg-amber-950/60 dark:text-amber-300">
                {active} / 5 · {labels[active] ?? ''}
            </span>
        </div>
    );
}

registerAsakaField('star_rating', StarRatingCustomField);

export function evaluateCondition(cond: SchemaCondition | undefined, values: Record<string, unknown>): boolean {
    if (!cond) return true;
    const raw = values[cond.field];
    const actual = valueToString(raw ?? '');
    const target = cond.value ?? '';
    switch (cond.op) {
        case '==':
            return actual === target;
        case '!=':
            return actual !== target;
        case 'in':
            return (cond.values ?? []).includes(actual);
        case 'not_in':
            return !(cond.values ?? []).includes(actual);
        case '>':
            return Number(raw) > Number(target);
        case '<':
            return Number(raw) < Number(target);
        case '>=':
            return Number(raw) >= Number(target);
        case '<=':
            return Number(raw) <= Number(target);
        case 'truthy':
            return Boolean(raw) && raw !== 'false' && raw !== '0';
        case 'falsy':
            return !raw || raw === 'false' || raw === '0';
        default:
            return true;
    }
}

export function isNodeVisible(node: SchemaNode, values: Record<string, unknown>): boolean {
    if (!evaluateCondition(node.visible_when, values)) return false;
    if (node.hidden_when && evaluateExpressionBool(node.hidden_when, values)) return false;
    if (node.field?.hidden_when && evaluateExpressionBool(node.field.hidden_when, values)) return false;
    return true;
}

// withoutReadOnly is the values of a form without the fields that the user may
// not edit: they are shown, never sent, so a save cannot change them.
export function withoutReadOnly(
    values: Record<string, unknown>,
    nodes: SchemaNode[] | undefined,
): Record<string, unknown> {
    const readOnly = new Set(
        collectFieldsFromSchema(nodes)
            .filter((f) => f.not_editable)
            .map((f) => f.name),
    );
    if (readOnly.size === 0) return values;
    return Object.fromEntries(Object.entries(values).filter(([name]) => !readOnly.has(name)));
}

export function collectFieldsFromSchema(nodes: SchemaNode[] | undefined): SchemaField[] {
    if (!nodes || nodes.length === 0) return [];
    const out: SchemaField[] = [];
    const walk = (list: SchemaNode[]) => {
        for (const node of list) {
            if (node.kind === 'field' && node.field) {
                out.push(node.field);
            }
            if (node.children && node.children.length > 0) {
                walk(node.children);
            }
        }
    };
    walk(nodes);
    return out;
}

export function parseRepeaterItems(raw: unknown): Record<string, unknown>[] {
    if (Array.isArray(raw)) {
        return raw.filter((item): item is Record<string, unknown> => item !== null && typeof item === 'object');
    }
    if (typeof raw === 'string') {
        const trimmed = raw.trim();
        if (trimmed.startsWith('[')) {
            try {
                const parsed = JSON.parse(trimmed);
                if (Array.isArray(parsed)) {
                    return parsed.filter(
                        (item): item is Record<string, unknown> => item !== null && typeof item === 'object',
                    );
                }
            } catch {
                // ignore malformed json
            }
        }
    }
    return [];
}

export function parseStringArray(raw: unknown): string[] {
    if (Array.isArray(raw)) {
        return raw.map((v) => (v === null || v === undefined ? '' : String(v).trim())).filter(Boolean);
    }
    if (typeof raw === 'string') {
        const trimmed = raw.trim();
        if (!trimmed) return [];
        if (trimmed.startsWith('[')) {
            try {
                const parsed = JSON.parse(trimmed);
                if (Array.isArray(parsed)) {
                    return parsed.map((v) => (v === null || v === undefined ? '' : String(v).trim())).filter(Boolean);
                }
            } catch {
                // fall through
            }
        }
        return trimmed
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean);
    }
    return [];
}

export function parseKeyValueObject(raw: unknown): Record<string, string> {
    if (raw && typeof raw === 'object' && !Array.isArray(raw)) {
        const out: Record<string, string> = {};
        for (const [k, v] of Object.entries(raw as Record<string, unknown>)) {
            if (k.trim() !== '') {
                out[k] = v === null || v === undefined ? '' : valueToString(v);
            }
        }
        return out;
    }
    if (typeof raw === 'string') {
        const trimmed = raw.trim();
        if (trimmed.startsWith('{')) {
            try {
                const parsed = JSON.parse(trimmed);
                if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
                    return parseKeyValueObject(parsed);
                }
            } catch {
                // ignore malformed json
            }
        }
    }
    return {};
}

export type BuilderItem = {
    type: string;
    data: Record<string, unknown>;
};

export function parseBuilderItems(raw: unknown): BuilderItem[] {
    const arr = parseRepeaterItems(raw);
    return arr
        .map((item) => ({
            type: valueToString(item.type ?? ''),
            data:
                item.data && typeof item.data === 'object' && !Array.isArray(item.data)
                    ? (item.data as Record<string, unknown>)
                    : {},
        }))
        .filter((b) => b.type !== '');
}

export function parseBoolValue(raw: unknown): boolean {
    if (typeof raw === 'boolean') return raw;
    if (typeof raw === 'number') return raw !== 0;
    if (typeof raw === 'string') {
        const s = raw.trim().toLowerCase();
        return s === 'true' || s === '1' || s === 'yes' || s === 'on';
    }
    return false;
}

function normalizeDateTimeLocal(raw: unknown): string {
    const s = valueToString(raw ?? '').trim();
    if (!s) return '';
    // Convert "YYYY-MM-DD HH:MM:SS" -> "YYYY-MM-DDTHH:MM"
    if (/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}/.test(s)) {
        return s.slice(0, 16).replace(' ', 'T');
    }
    if (/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(s)) {
        return s.slice(0, 16);
    }
    return s;
}

function getXsrfToken(): string {
    if (typeof document === 'undefined') return '';
    const m = document.cookie.match(/(?:^|; )XSRF-TOKEN=([^;]+)/);
    return m ? decodeURIComponent(m[1]) : '';
}

function isImageUrl(url: string): boolean {
    return /\.(png|jpe?g|gif|webp|svg)(\?.*)?$/i.test(url);
}

function nodeHasError(node: SchemaNode, errors: Record<string, string>): boolean {
    if (node.kind === 'field' && node.field && errors[node.field.name]) {
        return true;
    }
    if (node.children) {
        return node.children.some((child) => nodeHasError(child, errors));
    }
    return false;
}

const FIELD_INPUT_CLASS =
    'w-full rounded-[var(--asaka-field-radius,8px)] border border-slate-300 bg-white px-[var(--asaka-field-px,12px)] py-[var(--asaka-field-py,8px)] text-[length:var(--asaka-field-font-size,14px)] focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400';

const FIELD_LABEL_CLASS =
    'mb-1.5 block text-[length:var(--asaka-label-font-size,12px)] font-semibold text-slate-700 dark:text-slate-300';

function gridColsClass(columns?: number): string {
    if (columns === 4) return 'grid grid-cols-1 gap-[var(--asaka-field-gap,16px)] sm:grid-cols-2 lg:grid-cols-4';
    if (columns === 3) return 'grid grid-cols-1 gap-[var(--asaka-field-gap,16px)] sm:grid-cols-2 lg:grid-cols-3';
    if (columns === 2) return 'grid grid-cols-1 gap-[var(--asaka-field-gap,16px)] sm:grid-cols-2';
    return 'grid grid-cols-1 gap-[var(--asaka-field-gap,16px)]';
}

function escapeHtml(text: string): string {
    return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

const ALLOWED_RICH_TAGS = new Set([
    'p',
    'br',
    'b',
    'strong',
    'i',
    'em',
    'u',
    's',
    'strike',
    'h1',
    'h2',
    'h3',
    'h4',
    'ul',
    'ol',
    'li',
    'blockquote',
    'a',
    'code',
    'pre',
    'span',
    'div',
]);

const STRIP_SUBTREE_TAGS = new Set([
    'script',
    'style',
    'iframe',
    'object',
    'embed',
    'svg',
    'math',
    'form',
    'noscript',
    'template',
]);

export function sanitizeRichHTML(html: string): string {
    if (!html) return '';
    if (typeof DOMParser === 'undefined') {
        return escapeHtml(html);
    }

    const doc = new DOMParser().parseFromString(html, 'text/html');

    const sanitizeNode = (node: Node): Node | DocumentFragment | null => {
        if (node.nodeType === Node.TEXT_NODE) {
            return doc.createTextNode(node.textContent ?? '');
        }
        if (node.nodeType !== Node.ELEMENT_NODE) {
            return null;
        }

        const el = node as Element;
        const tag = el.tagName.toLowerCase();

        if (STRIP_SUBTREE_TAGS.has(tag)) {
            return null;
        }

        if (!ALLOWED_RICH_TAGS.has(tag)) {
            const frag = doc.createDocumentFragment();
            for (const child of Array.from(el.childNodes)) {
                const cleanChild = sanitizeNode(child);
                if (cleanChild) frag.appendChild(cleanChild);
            }
            return frag;
        }

        const cleanEl = doc.createElement(tag);
        if (tag === 'a') {
            const rawHref = (el.getAttribute('href') ?? '').trim();
            if (/^(?:https?:\/\/|mailto:|\/(?!\/))/i.test(rawHref)) {
                cleanEl.setAttribute('href', rawHref);
            }
            cleanEl.setAttribute('rel', 'noopener noreferrer');
        }

        for (const child of Array.from(el.childNodes)) {
            const cleanChild = sanitizeNode(child);
            if (cleanChild) cleanEl.appendChild(cleanChild);
        }
        return cleanEl;
    };

    const out = doc.createElement('div');
    for (const child of Array.from(doc.body.childNodes)) {
        const cleanChild = sanitizeNode(child);
        if (cleanChild) out.appendChild(cleanChild);
    }
    return out.innerHTML;
}

function renderInlineMarkdown(line: string): string {
    let out = escapeHtml(line);
    out = out.replace(
        /`([^`]+)`/g,
        '<code class="rounded bg-slate-200/80 px-1 py-0.5 font-mono text-xs dark:bg-slate-700">$1</code>',
    );
    out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    out = out.replace(/\*([^*]+)\*/g, '<em>$1</em>');
    out = out.replace(/~~([^~]+)~~/g, '<del>$1</del>');
    out = out.replace(
        /\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g,
        '<a href="$2" target="_blank" rel="noopener noreferrer" class="text-cyan-700 underline dark:text-cyan-400">$1</a>',
    );
    return out;
}

function renderMarkdownToHtml(md: string): string {
    const lines = md.replace(/\r\n/g, '\n').split('\n');
    const html: string[] = [];
    let inCode = false;
    let codeBuf: string[] = [];
    let inUl = false;
    let inOl = false;

    const closeLists = () => {
        if (inUl) {
            html.push('</ul>');
            inUl = false;
        }
        if (inOl) {
            html.push('</ol>');
            inOl = false;
        }
    };

    for (const line of lines) {
        if (line.trim().startsWith('```')) {
            closeLists();
            if (inCode) {
                html.push(
                    `<pre class="my-2 overflow-x-auto rounded-lg bg-slate-900 p-3 font-mono text-xs text-slate-100"><code>${escapeHtml(codeBuf.join('\n'))}</code></pre>`,
                );
                codeBuf = [];
                inCode = false;
            } else {
                inCode = true;
            }
            continue;
        }
        if (inCode) {
            codeBuf.push(line);
            continue;
        }

        const trimmed = line.trim();
        if (!trimmed) {
            closeLists();
            continue;
        }

        if (/^---+$/.test(trimmed)) {
            closeLists();
            html.push('<hr class="my-3 border-slate-200 dark:border-slate-700" />');
            continue;
        }

        const hMatch = trimmed.match(/^(#{1,3})\s+(.*)$/);
        if (hMatch) {
            closeLists();
            const level = hMatch[1].length;
            const cls =
                level === 1
                    ? 'mb-2 mt-3 text-base font-bold text-slate-900 dark:text-white'
                    : level === 2
                      ? 'mb-1.5 mt-2.5 text-sm font-bold text-slate-900 dark:text-white'
                      : 'mb-1 mt-2 text-xs font-bold uppercase tracking-wide text-slate-700 dark:text-slate-200';
            html.push(`<h${level} class="${cls}">${renderInlineMarkdown(hMatch[2])}</h${level}>`);
            continue;
        }

        if (trimmed.startsWith('> ')) {
            closeLists();
            html.push(
                `<blockquote class="my-2 border-s-3 border-cyan-500 ps-3 text-xs italic text-slate-600 dark:text-slate-300">${renderInlineMarkdown(trimmed.slice(2))}</blockquote>`,
            );
            continue;
        }

        const ulMatch = trimmed.match(/^[-*]\s+(.*)$/);
        if (ulMatch) {
            if (inOl) {
                html.push('</ol>');
                inOl = false;
            }
            if (!inUl) {
                html.push('<ul class="my-1.5 list-disc space-y-1 ps-5 text-xs">');
                inUl = true;
            }
            html.push(`<li>${renderInlineMarkdown(ulMatch[1])}</li>`);
            continue;
        }

        const olMatch = trimmed.match(/^\d+\.\s+(.*)$/);
        if (olMatch) {
            if (inUl) {
                html.push('</ul>');
                inUl = false;
            }
            if (!inOl) {
                html.push('<ol class="my-1.5 list-decimal space-y-1 ps-5 text-xs">');
                inOl = true;
            }
            html.push(`<li>${renderInlineMarkdown(olMatch[1])}</li>`);
            continue;
        }

        closeLists();
        html.push(`<p class="my-1.5 text-xs leading-relaxed">${renderInlineMarkdown(trimmed)}</p>`);
    }

    closeLists();
    if (inCode && codeBuf.length > 0) {
        html.push(
            `<pre class="my-2 overflow-x-auto rounded-lg bg-slate-900 p-3 font-mono text-xs text-slate-100"><code>${escapeHtml(codeBuf.join('\n'))}</code></pre>`,
        );
    }

    return html.join('');
}

type RendererProps = {
    nodes: SchemaNode[];
    formValues?: Record<string, unknown>;
    formData?: Record<string, unknown>;
    formErrors: Record<string, string>;
    relationOptions: Record<string, SchemaOption[]>;
    onChange: (name: string, value: unknown) => void;
    t?: (key: string, vars?: Record<string, string | number>) => string;
    tLabel?: (enText: string) => string;
    prefix?: string;
    resourceSlug?: string;
    uploadEndpoint?: string;
};

type InternalRendererProps = {
    nodes: SchemaNode[];
    formValues: Record<string, unknown>;
    formErrors: Record<string, string>;
    relationOptions: Record<string, SchemaOption[]>;
    onChange: (name: string, value: unknown) => void;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
    prefix?: string;
    resourceSlug?: string;
    fieldAddon?: (fieldName: string) => ReactNode;
};

const COLOR_PRESETS = ['#06b6d4', '#10b981', '#3b82f6', '#6366f1', '#8b5cf6', '#f59e0b', '#f43f5e', '#0f172a'];

function PasswordInputField({
    id,
    invalid,
    field,
    value,
    onChange,
}: {
    field: SchemaField;
    value: string;
    onChange: (val: string) => void;
    id: string;
    invalid?: boolean;
}) {
    const { t } = useI18n();
    const [visible, setVisible] = useState(false);
    return (
        <div className="relative" dir="ltr">
            <input
                id={id}
                name={field.name}
                aria-invalid={invalid || undefined}
                readOnly={field.read_only}
                type={visible ? 'text' : 'password'}
                dir="ltr"
                required={field.required}
                placeholder={field.placeholder}
                value={value}
                onChange={(e) => onChange(e.target.value)}
                className="w-full rounded-[var(--asaka-field-radius,8px)] border border-slate-300 bg-white py-[var(--asaka-field-py,8px)] pe-9 ps-[var(--asaka-field-px,12px)] text-[length:var(--asaka-field-font-size,14px)] focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
            />
            <button
                type="button"
                onClick={() => setVisible((v) => !v)}
                aria-label={visible ? t('hidePassword') : t('showPassword')}
                className="absolute top-1/2 end-2.5 -translate-y-1/2 text-slate-500 transition hover:text-slate-600 dark:hover:text-slate-200 dark:text-slate-400"
            >
                {visible ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
            </button>
        </div>
    );
}

function SearchableSelect({
    id,
    labelId,
    field,
    options,
    value,
    onChange,
    t,
    tLabel,
    asyncEndpoint,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    options: SchemaOption[];
    value: string;
    onChange: (val: string) => void;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
    asyncEndpoint?: string;
}) {
    const [open, setOpen] = useState(false);
    const popoverRef = usePopoverFocus(open, () => {
        setOpen(false);
        setQuery('');
    });
    const [query, setQuery] = useState('');
    const [remoteOptions, setRemoteOptions] = useState<SchemaOption[]>([]);
    const [loadingRemote, setLoadingRemote] = useState(false);
    const [hasRemoteResult, setHasRemoteResult] = useState(false);
    const containerRef = useRef<HTMLDivElement | null>(null);
    const inputRef = useRef<HTMLInputElement | null>(null);
    const triggerRef = useRef<HTMLButtonElement | null>(null);

    const displayLabel = (opt: SchemaOption) => (field.type === 'select' ? tLabel(opt.label) : opt.label);

    const mergedOptions = useMemo(() => {
        if (remoteOptions.length === 0) return options;
        const map = new Map<string, SchemaOption>();
        for (const opt of options) map.set(opt.value, opt);
        for (const opt of remoteOptions) map.set(opt.value, opt);
        return Array.from(map.values());
    }, [options, remoteOptions]);

    const selectedOption = useMemo(() => mergedOptions.find((opt) => opt.value === value), [mergedOptions, value]);

    useEffect(() => {
        if (!open || !asyncEndpoint) return;
        const controller = new AbortController();
        const timer = window.setTimeout(async () => {
            setLoadingRemote(true);
            try {
                const resp = await fetch(`${asyncEndpoint}?q=${encodeURIComponent(query.trim())}`, {
                    signal: controller.signal,
                    headers: { Accept: 'application/json' },
                });
                if (resp.ok) {
                    const data = (await resp.json()) as SchemaOption[] | { options?: SchemaOption[] };
                    const list = Array.isArray(data) ? data : (data.options ?? []);
                    const normalized = list.map((o) => ({
                        value: String(o.value),
                        label: String(o.label),
                        color: o.color,
                    }));
                    setRemoteOptions(normalized);
                    setHasRemoteResult(true);
                }
            } catch {
                // ignore abort or network error
            } finally {
                if (!controller.signal.aborted) {
                    setLoadingRemote(false);
                }
            }
        }, 200);
        return () => {
            window.clearTimeout(timer);
            controller.abort();
        };
    }, [open, asyncEndpoint, query]);

    const filteredOptions = useMemo(() => {
        if (asyncEndpoint && hasRemoteResult) {
            return remoteOptions;
        }
        const q = query.trim().toLowerCase();
        if (!q) return mergedOptions;
        return mergedOptions.filter((opt) => {
            const label = displayLabel(opt).toLowerCase();
            return label.includes(q) || opt.label.toLowerCase().includes(q) || opt.value.toLowerCase().includes(q);
        });
    }, [asyncEndpoint, hasRemoteResult, remoteOptions, mergedOptions, query, field.type, tLabel]);

    useEffect(() => {
        if (!open) return;
        const timer = window.setTimeout(() => {
            inputRef.current?.focus();
        }, 0);

        const onMouseDown = (e: MouseEvent) => {
            if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
                setOpen(false);
                setQuery('');
            }
        };
        document.addEventListener('mousedown', onMouseDown);
        return () => {
            window.clearTimeout(timer);
            document.removeEventListener('mousedown', onMouseDown);
        };
    }, [open]);

    const placeholderText = t('selectPlaceholder', { label: tLabel(field.label) });

    return (
        <div ref={containerRef} className="relative">
            {field.required && (
                <input
                    tabIndex={-1}
                    aria-hidden="true"
                    required
                    value={value}
                    onChange={() => {}}
                    className="pointer-events-none absolute inset-0 h-full w-full opacity-0"
                />
            )}
            <div className="flex items-center gap-1">
                <button
                    data-asaka-trigger
                    ref={triggerRef}
                    type="button"
                    aria-haspopup="listbox"
                    aria-expanded={open}
                    id={id}
                    aria-labelledby={`${labelId} ${id}-value`}
                    onClick={() => {
                        setOpen((prev) => {
                            if (prev) setQuery('');
                            return !prev;
                        });
                    }}
                    className="flex w-full items-center justify-between gap-2 rounded-[var(--asaka-field-radius,8px)] border border-slate-300 bg-white px-[var(--asaka-field-px,12px)] py-[var(--asaka-field-py,8px)] text-start text-[length:var(--asaka-field-font-size,14px)] transition hover:border-slate-400 focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:hover:border-slate-600 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                >
                    <span
                        id={`${id}-value`}
                        className={
                            selectedOption
                                ? 'truncate text-slate-900 dark:text-slate-100'
                                : 'truncate text-slate-500 dark:text-slate-400'
                        }
                    >
                        {selectedOption ? displayLabel(selectedOption) : placeholderText}
                    </span>
                    <ChevronDown
                        className={`h-4 w-4 shrink-0 text-slate-500 dark:text-slate-400 transition-transform ${open ? 'rotate-180' : ''}`}
                    />
                </button>
                {!field.required && value !== '' && (
                    <button
                        type="button"
                        data-asaka-clear-selection
                        aria-label={formatAriaLabel('Clear :label', tLabel(field.label))}
                        onClick={() => onChange('')}
                        className="rounded-lg border border-slate-300 p-2 text-slate-500 hover:bg-slate-100 hover:text-slate-700 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                    >
                        <X className="h-3.5 w-3.5" />
                    </button>
                )}
            </div>

            {open && (
                <div
                    ref={popoverRef}
                    className="absolute start-0 z-50 mt-1.5 w-full overflow-hidden rounded-xl border border-slate-200 bg-white shadow-xl dark:border-slate-700 dark:bg-slate-900"
                >
                    <div className="flex items-center gap-2 border-b border-slate-100 px-3 py-2 dark:border-slate-800">
                        <Search className="h-3.5 w-3.5 shrink-0 text-slate-500 dark:text-slate-400" />
                        <input
                            data-asaka-search
                            ref={inputRef}
                            aria-label={formatAriaLabel('Search :label', tLabel(field.label))}
                            type="text"
                            value={query}
                            onChange={(e) => setQuery(e.target.value)}
                            placeholder={t('searchOptionsPlaceholder')}
                            className="w-full bg-transparent text-xs text-slate-800 placeholder:text-slate-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-slate-100 dark:placeholder:text-slate-400"
                        />
                        {loadingRemote && (
                            <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-slate-500 dark:text-slate-400" />
                        )}
                    </div>
                    <div role="status" aria-live="polite" aria-atomic="true" className="sr-only">
                        {loadingRemote
                            ? ''
                            : formatPluralMessage(
                                  filteredOptions.length,
                                  {
                                      zero: 'No results for :label',
                                      one: '1 result for :label',
                                      other: ':count results for :label',
                                  },
                                  { label: tLabel(field.label) },
                              )}
                    </div>
                    <ul role="listbox" className="max-h-56 overflow-y-auto p-1">
                        {filteredOptions.length === 0 ? (
                            <li className="px-3 py-4 text-center text-xs text-slate-500 dark:text-slate-400">
                                {t('noMatches')}
                            </li>
                        ) : (
                            filteredOptions.map((opt) => {
                                const isSelected = opt.value === value;
                                return (
                                    <li key={opt.value}>
                                        <button
                                            type="button"
                                            data-asaka-option={opt.value}
                                            data-asaka-search-option={opt.value}
                                            role="option"
                                            aria-selected={isSelected}
                                            onClick={() => {
                                                onChange(opt.value);
                                                setOpen(false);
                                                setQuery('');
                                                triggerRef.current?.focus();
                                            }}
                                            className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-start text-xs transition ${
                                                isSelected
                                                    ? 'bg-cyan-50 font-semibold text-cyan-800 dark:bg-cyan-950/60 dark:text-cyan-200'
                                                    : 'text-slate-700 hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800'
                                            }`}
                                        >
                                            <span className="truncate">{displayLabel(opt)}</span>
                                            {isSelected && (
                                                <Check className="h-3.5 w-3.5 shrink-0 text-cyan-700 dark:text-cyan-400" />
                                            )}
                                        </button>
                                    </li>
                                );
                            })
                        )}
                    </ul>
                </div>
            )}
        </div>
    );
}

function MultiSelectField({
    id,
    labelId,
    field,
    options,
    value,
    onChange,
    t,
    tLabel,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    options: SchemaOption[];
    value: unknown;
    onChange: (vals: string[]) => void;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
}) {
    const selected = useMemo(() => parseStringArray(value), [value]);
    const [open, setOpen] = useState(false);
    const popoverRef = usePopoverFocus(open, () => {
        setOpen(false);
        setQuery('');
    });
    const [query, setQuery] = useState('');
    const containerRef = useRef<HTMLDivElement | null>(null);
    const inputRef = useRef<HTMLInputElement | null>(null);
    const removeButtonRefs = useRef(new Map<string, HTMLButtonElement>());
    const toggleRef = useRef<HTMLButtonElement | null>(null);

    const optByVal = useMemo(() => new Map(options.map((o) => [o.value, o])), [options]);

    const filteredOptions = useMemo(() => {
        const q = query.trim().toLowerCase();
        if (!q) return options;
        return options.filter(
            (opt) =>
                tLabel(opt.label).toLowerCase().includes(q) ||
                opt.label.toLowerCase().includes(q) ||
                opt.value.toLowerCase().includes(q),
        );
    }, [options, query, tLabel]);

    useEffect(() => {
        if (!open) return;
        const onMouseDown = (e: MouseEvent) => {
            if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
                setOpen(false);
                setQuery('');
            }
        };
        document.addEventListener('mousedown', onMouseDown);
        return () => document.removeEventListener('mousedown', onMouseDown);
    }, [open]);

    function toggleOption(val: string) {
        if (selected.includes(val)) {
            onChange(selected.filter((v) => v !== val));
        } else {
            onChange([...selected, val]);
        }
    }

    return (
        <div ref={containerRef} className="relative">
            <div
                onClick={() => {
                    if (!open) {
                        document.getElementById(id ?? '')?.focus();
                        setOpen(true);
                    }
                }}
                className="flex min-h-[38px] w-full cursor-pointer flex-wrap items-center gap-1.5 rounded-[var(--asaka-field-radius,8px)] border border-slate-300 bg-white px-[var(--asaka-field-px,12px)] py-[var(--asaka-field-py,8px)] text-[length:var(--asaka-field-font-size,14px)] transition hover:border-slate-400 focus-within:border-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
            >
                {selected.length > 0 &&
                    selected.map((val, index) => {
                        const opt = optByVal.get(val);
                        return (
                            <span
                                key={val}
                                className="inline-flex items-center gap-1 rounded-md bg-cyan-50 px-2 py-0.5 text-xs font-medium text-cyan-800 ring-1 ring-cyan-500/25 dark:bg-cyan-950/60 dark:text-cyan-200"
                            >
                                <span>{opt ? tLabel(opt.label) : val}</span>
                                <button
                                    type="button"
                                    data-asaka-remove-value={val}
                                    ref={(button) => {
                                        if (button) removeButtonRefs.current.set(val, button);
                                        else removeButtonRefs.current.delete(val);
                                    }}
                                    onClick={(e) => {
                                        e.stopPropagation();
                                        if (document.activeElement === e.currentTarget) {
                                            const next =
                                                removeButtonRefs.current.get(selected[index + 1]) ??
                                                removeButtonRefs.current.get(selected[index - 1]) ??
                                                toggleRef.current;
                                            next?.focus();
                                        }
                                        toggleOption(val);
                                    }}
                                    className="rounded hover:text-rose-600"
                                    aria-label={formatAriaLabel('Remove :label', opt ? tLabel(opt.label) : val)}
                                >
                                    <X className="h-3 w-3" />
                                </button>
                            </span>
                        );
                    })}
                <button
                    data-asaka-trigger
                    ref={toggleRef}
                    type="button"
                    aria-expanded={open}
                    id={id}
                    aria-labelledby={
                        [labelId, selected.length === 0 ? `${id}-placeholder` : undefined].filter(Boolean).join(' ') ||
                        undefined
                    }
                    aria-label={t('selectPlaceholder', { label: tLabel(field.label) })}
                    onClick={(e) => {
                        e.stopPropagation();
                        setOpen((prev) => !prev);
                    }}
                    className="flex min-w-4 flex-1 items-center justify-between self-stretch rounded text-start focus-visible:ring-2 focus-visible:ring-cyan-500"
                >
                    {selected.length === 0 && (
                        <span id={`${id}-placeholder`} className="px-0.5 text-slate-500 dark:text-slate-400">
                            {t('selectPlaceholder', { label: tLabel(field.label) })}
                        </span>
                    )}
                    <ChevronDown
                        className={`ms-auto h-4 w-4 shrink-0 text-slate-500 dark:text-slate-400 transition-transform ${open ? 'rotate-180' : ''}`}
                    />
                </button>
            </div>

            {open && (
                <div
                    ref={popoverRef}
                    className="absolute start-0 z-50 mt-1.5 w-full overflow-hidden rounded-xl border border-slate-200 bg-white shadow-xl dark:border-slate-700 dark:bg-slate-900"
                >
                    {field.searchable && (
                        <div className="flex items-center gap-2 border-b border-slate-100 px-3 py-2 dark:border-slate-800">
                            <Search className="h-3.5 w-3.5 shrink-0 text-slate-500 dark:text-slate-400" />
                            <input
                                data-asaka-search
                                ref={inputRef}
                                aria-label={formatAriaLabel('Search :label', tLabel(field.label))}
                                type="text"
                                value={query}
                                onChange={(e) => setQuery(e.target.value)}
                                placeholder={t('searchOptionsPlaceholder')}
                                className="w-full bg-transparent text-xs text-slate-800 placeholder:text-slate-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-slate-100 dark:placeholder:text-slate-400"
                            />
                        </div>
                    )}
                    <div role="status" aria-live="polite" aria-atomic="true" className="sr-only">
                        {formatPluralMessage(
                            filteredOptions.length,
                            {
                                zero: 'No results for :label',
                                one: '1 result for :label',
                                other: ':count results for :label',
                            },
                            { label: tLabel(field.label) },
                        )}
                    </div>
                    <ul className="max-h-56 overflow-y-auto p-1">
                        {filteredOptions.length === 0 ? (
                            <li className="px-3 py-4 text-center text-xs text-slate-500 dark:text-slate-400">
                                {t('noMatches')}
                            </li>
                        ) : (
                            filteredOptions.map((opt) => {
                                const isSel = selected.includes(opt.value);
                                return (
                                    <li key={opt.value}>
                                        <button
                                            type="button"
                                            data-asaka-option={opt.value}
                                            data-asaka-search-option={opt.value}
                                            onClick={() => toggleOption(opt.value)}
                                            className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-start text-xs transition ${
                                                isSel
                                                    ? 'bg-cyan-50 font-semibold text-cyan-800 dark:bg-cyan-950/60 dark:text-cyan-200'
                                                    : 'text-slate-700 hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800'
                                            }`}
                                        >
                                            <span>{tLabel(opt.label)}</span>
                                            {isSel && (
                                                <Check className="h-3.5 w-3.5 text-cyan-700 dark:text-cyan-400" />
                                            )}
                                        </button>
                                    </li>
                                );
                            })
                        )}
                    </ul>
                </div>
            )}
        </div>
    );
}

function CheckboxField({
    id,
    labelId,
    field,
    checked,
    onChange,
    tLabel,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    checked: boolean;
    onChange: (val: boolean) => void;
    tLabel: (enText: string) => string;
}) {
    return (
        <label
            id={labelId}
            className="flex cursor-pointer items-center gap-3 rounded-[var(--asaka-field-radius,8px)] border border-slate-200 bg-white px-[var(--asaka-field-px,12px)] py-[var(--asaka-field-py,8px)] transition hover:border-slate-300 dark:border-slate-700 dark:bg-slate-800/80 dark:hover:border-slate-600"
        >
            <input
                id={id}
                aria-labelledby={labelId}
                type="checkbox"
                checked={checked}
                required={field.required}
                onChange={(e) => onChange(e.target.checked)}
                className="h-4 w-4 rounded border-slate-300 text-cyan-700 focus:ring-cyan-500 dark:border-slate-600 dark:bg-slate-900 dark:text-cyan-400 placeholder:text-slate-500 dark:placeholder:text-slate-400"
            />
            <span className="text-sm font-medium text-slate-800 dark:text-slate-200">
                {tLabel(field.label)}
                {field.required && <span className="ms-1 text-rose-500">*</span>}
            </span>
        </label>
    );
}

function ToggleField({
    id,
    labelId,
    field,
    checked,
    onChange,
    tLabel,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    checked: boolean;
    onChange: (val: boolean) => void;
    tLabel: (enText: string) => string;
}) {
    return (
        <div className="flex items-center justify-between gap-3 rounded-[var(--asaka-field-radius,8px)] border border-slate-200 bg-white px-[var(--asaka-field-px,12px)] py-[var(--asaka-field-py,8px)] dark:border-slate-700 dark:bg-slate-800/80">
            <span
                id={labelId}
                className="text-[length:var(--asaka-field-font-size,14px)] font-medium text-slate-800 dark:text-slate-200"
            >
                {tLabel(field.label)}
                {field.required && <span className="ms-1 text-rose-500">*</span>}
            </span>
            <button
                type="button"
                role="switch"
                id={id}
                aria-labelledby={labelId}
                aria-checked={checked}
                onClick={() => onChange(!checked)}
                className={`relative inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full transition-colors duration-200 focus:ring-2 focus:ring-cyan-500 focus:ring-offset-1 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:focus:ring-offset-slate-900 ${
                    checked ? 'bg-emerald-500 dark:bg-emerald-500' : 'bg-slate-300 dark:bg-slate-600'
                }`}
            >
                <span
                    className={`inline-block h-4.5 w-4.5 transform rounded-full bg-white shadow-xs transition duration-200 ${
                        checked ? 'translate-x-5.5 rtl:-translate-x-5.5' : 'translate-x-0.5 rtl:-translate-x-0.5'
                    }`}
                />
            </button>
        </div>
    );
}

function CheckboxListField({
    id,
    labelId,
    field,
    value,
    onChange,
    tLabel,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    onChange: (vals: string[]) => void;
    tLabel: (enText: string) => string;
}) {
    const selected = useMemo(() => parseStringArray(value), [value]);
    const options = field.options ?? [];

    function toggle(val: string) {
        if (selected.includes(val)) {
            onChange(selected.filter((s) => s !== val));
        } else {
            onChange([...selected, val]);
        }
    }

    return (
        <div id={id} role="group" aria-labelledby={labelId} className={gridColsClass(field.columns ?? 2)}>
            {options.map((opt) => {
                const isChecked = selected.includes(opt.value);
                return (
                    <label
                        key={opt.value}
                        className={`flex cursor-pointer items-center gap-2.5 rounded-[var(--asaka-field-radius,8px)] border px-[var(--asaka-field-px,12px)] py-[var(--asaka-field-py,8px)] text-[length:var(--asaka-field-font-size,14px)] font-medium transition ${
                            isChecked
                                ? 'border-cyan-400 bg-cyan-50/70 text-cyan-900 dark:border-cyan-700 dark:bg-cyan-950/40 dark:text-cyan-100'
                                : 'border-slate-200 bg-white text-slate-700 hover:border-slate-300 dark:border-slate-700 dark:bg-slate-800/70 dark:text-slate-200'
                        }`}
                    >
                        <input
                            type="checkbox"
                            checked={isChecked}
                            onChange={() => toggle(opt.value)}
                            className="h-3.5 w-3.5 rounded border-slate-300 text-cyan-700 focus:ring-cyan-500 dark:text-cyan-400 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                        />
                        <span>{tLabel(opt.label)}</span>
                    </label>
                );
            })}
        </div>
    );
}

function RadioField({
    id,
    labelId,
    field,
    value,
    onChange,
    tLabel,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: string;
    onChange: (val: string) => void;
    tLabel: (enText: string) => string;
}) {
    const options = field.options ?? [];
    return (
        <div
            id={id}
            role="group"
            aria-labelledby={labelId}
            className={field.inline ? 'flex flex-wrap items-center gap-3' : 'space-y-2'}
        >
            {options.map((opt) => {
                const isSelected = value === opt.value;
                return (
                    <label
                        key={opt.value}
                        className={`flex cursor-pointer items-center gap-2 rounded-[var(--asaka-field-radius,8px)] border px-[var(--asaka-field-px,12px)] py-[var(--asaka-field-py,8px)] text-[length:var(--asaka-field-font-size,14px)] font-medium transition ${
                            isSelected
                                ? 'border-cyan-500 bg-cyan-50/70 text-cyan-900 dark:border-cyan-600 dark:bg-cyan-950/40 dark:text-cyan-100'
                                : 'border-slate-200 bg-white text-slate-700 hover:border-slate-300 dark:border-slate-700 dark:bg-slate-800/70 dark:text-slate-200'
                        }`}
                    >
                        <input
                            type="radio"
                            name={`asaka-radio-${field.name}`}
                            value={opt.value}
                            checked={isSelected}
                            onChange={() => onChange(opt.value)}
                            className="h-3.5 w-3.5 border-slate-300 text-cyan-700 focus:ring-cyan-500 dark:text-cyan-400 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                        />
                        <span>{tLabel(opt.label)}</span>
                    </label>
                );
            })}
        </div>
    );
}

function ToggleButtonsField({
    id,
    labelId,
    field,
    value,
    onChange,
    tLabel,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    onChange: (val: unknown) => void;
    tLabel: (enText: string) => string;
}) {
    const options = field.options ?? [];
    const selectedArr = useMemo(() => (field.multiple ? parseStringArray(value) : []), [field.multiple, value]);
    const singleVal = valueToString(value ?? '');

    function handleClick(optVal: string) {
        if (field.multiple) {
            if (selectedArr.includes(optVal)) {
                onChange(selectedArr.filter((v) => v !== optVal));
            } else {
                onChange([...selectedArr, optVal]);
            }
        } else {
            onChange(optVal);
        }
    }

    return (
        <div
            id={id}
            role="group"
            aria-labelledby={labelId}
            className="inline-flex flex-wrap gap-1 rounded-[var(--asaka-field-radius,8px)] border border-slate-200 bg-slate-100/80 p-1 dark:border-slate-700 dark:bg-slate-800/80"
        >
            {options.map((opt) => {
                const isActive = field.multiple ? selectedArr.includes(opt.value) : singleVal === opt.value;
                return (
                    <button
                        key={opt.value}
                        type="button"
                        onClick={() => handleClick(opt.value)}
                        className={`rounded-lg px-3 py-1.5 text-xs font-semibold transition ${
                            isActive
                                ? 'bg-emerald-700 text-white shadow-xs dark:bg-emerald-500 dark:text-slate-950'
                                : 'text-slate-600 hover:bg-white/70 hover:text-slate-900 dark:text-slate-300 dark:hover:bg-slate-700/70'
                        }`}
                    >
                        {tLabel(opt.label)}
                    </button>
                );
            })}
        </div>
    );
}

function SliderField({
    id,
    labelId,
    field,
    value,
    onChange,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    onChange: (val: number) => void;
}) {
    const min = field.min ?? 0;
    const max = field.max ?? 100;
    const step = field.step ?? 1;
    const numVal =
        Number.isFinite(Number(value)) && value !== '' && value !== null && value !== undefined ? Number(value) : min;

    return (
        <div className="rounded-[var(--asaka-field-radius,8px)] border border-slate-200 bg-white px-[var(--asaka-field-px,12px)] py-[var(--asaka-field-py,8px)] dark:border-slate-700 dark:bg-slate-800/80">
            <div className="mb-2 flex items-center justify-between gap-2">
                <span className="text-[11px] font-medium text-slate-500 tabular-nums dark:text-slate-400">{min}</span>
                <span className="rounded-full bg-cyan-50 px-2.5 py-0.5 text-xs font-bold text-cyan-700 tabular-nums ring-1 ring-cyan-500/25 dark:bg-cyan-950/60 dark:text-cyan-300">
                    {numVal}
                </span>
                <span className="text-[11px] font-medium text-slate-500 tabular-nums dark:text-slate-400">{max}</span>
            </div>
            <input
                id={id}
                aria-labelledby={labelId}
                type="range"
                min={min}
                max={max}
                step={step}
                value={numVal}
                onChange={(e) => onChange(Number(e.target.value))}
                className="h-2 w-full cursor-pointer appearance-none rounded-lg bg-slate-200 accent-cyan-600 dark:bg-slate-700"
            />
        </div>
    );
}

function ColorPickerField({
    id,
    labelId,
    value,
    onChange,
}: {
    id?: string;
    labelId?: string;
    value: string;
    onChange: (val: string) => void;
}) {
    const safeColor = /^#[0-9a-fA-F]{6}$/.test(value) ? value : '#06b6d4';

    return (
        <div className="space-y-2 rounded-[var(--asaka-field-radius,8px)] border border-slate-200 bg-white p-2.5 dark:border-slate-700 dark:bg-slate-800/80">
            <div className="flex items-center gap-2">
                <input
                    id={id}
                    aria-labelledby={labelId}
                    type="color"
                    value={safeColor}
                    onChange={(e) => onChange(e.target.value)}
                    className="h-8 w-10 cursor-pointer rounded-md border border-slate-300 bg-transparent p-0.5 dark:border-slate-600"
                />
                <input
                    aria-labelledby={labelId}
                    type="text"
                    value={value}
                    onChange={(e) => onChange(e.target.value)}
                    placeholder="#06b6d4"
                    className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-mono text-xs focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-900 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                />
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
                {COLOR_PRESETS.map((preset) => (
                    <button
                        key={preset}
                        type="button"
                        title={preset}
                        onClick={() => onChange(preset)}
                        className={`h-5 w-5 rounded-full border transition hover:scale-110 ${
                            value.toLowerCase() === preset.toLowerCase()
                                ? 'ring-2 ring-cyan-500 ring-offset-1 dark:ring-offset-slate-800'
                                : 'border-slate-300/70 dark:border-slate-600'
                        }`}
                        style={{ backgroundColor: preset }}
                    />
                ))}
            </div>
        </div>
    );
}

function FileUploadField({
    id,
    labelId,
    field,
    value,
    onChange,
    prefix,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    onChange: (val: unknown) => void;
    prefix: string;
}) {
    const { t } = useI18n();
    const fileInputRef = useRef<HTMLInputElement | null>(null);
    const [uploading, setUploading] = useState(false);
    const [dragActive, setDragActive] = useState(false);
    const [uploadErr, setUploadErr] = useState('');

    const urls = useMemo(() => {
        if (field.multiple) return parseStringArray(value);
        const s = valueToString(value ?? '').trim();
        return s ? [s] : [];
    }, [field.multiple, value]);

    async function handleFiles(fileList: FileList | null) {
        if (!fileList || fileList.length === 0) return;
        setUploadErr('');
        setUploading(true);

        const uploaded: string[] = [];
        try {
            const filesToSend = field.multiple ? Array.from(fileList) : [fileList[0]];
            for (const file of filesToSend) {
                const fd = new FormData();
                fd.append('file', file);
                if (field.max_size_kb) {
                    fd.append('max_size_kb', String(field.max_size_kb));
                }
                const resp = await fetch(`${prefix}/upload`, {
                    method: 'POST',
                    headers: {
                        Accept: 'application/json',
                        'X-XSRF-TOKEN': getXsrfToken(),
                    },
                    body: fd,
                });
                // A form over the server's limit is refused before Asaka answers, and not always in JSON.
                if (resp.status === 413) {
                    setUploadErr(t('uploadTooLarge'));
                    break;
                }
                if (!(resp.headers.get('content-type') ?? '').includes('json')) {
                    setUploadErr(t('uploadFailedStatus', { status: resp.status }));
                    break;
                }
                const json = (await resp.json()) as { url?: string; error?: string };
                if (!resp.ok || !json.url) {
                    setUploadErr(json.error || t('uploadFailed'));
                    break;
                }
                uploaded.push(json.url);
            }
            if (uploaded.length > 0) {
                if (field.multiple) {
                    onChange([...urls, ...uploaded]);
                } else {
                    onChange(uploaded[0]);
                }
            }
        } catch {
            setUploadErr(t('uploadNetworkError'));
        } finally {
            setUploading(false);
            if (fileInputRef.current) fileInputRef.current.value = '';
        }
    }

    function removeUrl(target: string) {
        if (field.multiple) {
            onChange(urls.filter((u) => u !== target));
        } else {
            onChange('');
        }
    }

    return (
        <div className="space-y-2.5">
            <div
                onDragOver={(e) => {
                    e.preventDefault();
                    setDragActive(true);
                }}
                onDragLeave={() => setDragActive(false)}
                onDrop={(e) => {
                    e.preventDefault();
                    setDragActive(false);
                    void handleFiles(e.dataTransfer.files);
                }}
                role="button"
                tabIndex={0}
                aria-describedby={labelId}
                onKeyDown={(e) => {
                    if (e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ')) {
                        e.preventDefault();
                        fileInputRef.current?.click();
                    }
                }}
                onClick={() => fileInputRef.current?.click()}
                className={`focus-visible:ring-2 focus-visible:ring-cyan-500 flex cursor-pointer flex-col items-center justify-center gap-1.5 rounded-[var(--asaka-field-radius,8px)] border-2 border-dashed px-4 py-5 text-center transition ${
                    dragActive
                        ? 'border-cyan-500 bg-cyan-50/70 dark:bg-cyan-950/30'
                        : 'border-slate-300 bg-slate-50/70 hover:border-cyan-400 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900/40 dark:hover:border-cyan-600'
                }`}
            >
                <input
                    data-asaka-file-input
                    ref={fileInputRef}
                    id={id}
                    aria-labelledby={labelId}
                    type="file"
                    accept={field.accept}
                    multiple={field.multiple}
                    onChange={(e) => void handleFiles(e.target.files)}
                    className="hidden"
                />
                {uploading ? (
                    <Loader2 className="h-5 w-5 animate-spin text-cyan-700 dark:text-cyan-400" />
                ) : (
                    <UploadCloud className="h-5 w-5 text-slate-500 dark:text-slate-400" />
                )}
                <p id={`${id}-drop`} className="text-xs font-semibold text-slate-700 dark:text-slate-200">
                    {uploading ? t('uploading') : t('dropFiles')}
                </p>
                <p id={`${id}-drop-description`} className="text-[11px] text-slate-500 dark:text-slate-400">
                    {field.accept ? t('uploadAccepted', { accept: field.accept }) : t('uploadDefaultTypes')}
                    {field.max_size_kb ? ` · ${t('uploadMax', { mb: Math.round(field.max_size_kb / 1024) })}` : ''}
                </p>
            </div>

            {uploadErr && <p className="text-xs text-rose-600">{uploadErr}</p>}

            {urls.length > 0 && (
                <div className="flex flex-wrap gap-2.5">
                    {urls.map((url) => {
                        const fileName = url.split('/').pop() || url;
                        return isImageUrl(url) ? (
                            <div
                                key={url}
                                data-asaka-uploaded-file={url}
                                className="group relative h-20 w-24 overflow-hidden rounded-lg border border-slate-200 bg-slate-100 dark:border-slate-700 dark:bg-slate-800"
                            >
                                <img src={url} alt={fileName} className="h-full w-full object-cover" />
                                <button
                                    type="button"
                                    onClick={() => removeUrl(url)}
                                    aria-label={t('removeNamed', { name: fileName })}
                                    className="absolute top-1 end-1 rounded-full bg-slate-900/75 p-1 text-white opacity-90 transition hover:bg-rose-600"
                                >
                                    <X className="h-3 w-3" />
                                </button>
                            </div>
                        ) : (
                            <div
                                key={url}
                                data-asaka-uploaded-file={url}
                                className="inline-flex items-center gap-2 rounded-lg border border-slate-200 bg-white px-2.5 py-1.5 text-xs text-slate-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                            >
                                <FileText className="h-3.5 w-3.5 text-cyan-700 dark:text-cyan-400" />
                                <a
                                    href={url}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className="max-w-[200px] truncate hover:underline"
                                >
                                    {fileName}
                                </a>
                                <button
                                    type="button"
                                    onClick={() => removeUrl(url)}
                                    aria-label={t('removeNamed', { name: fileName })}
                                    className="text-slate-500 hover:text-rose-600 dark:text-slate-400"
                                >
                                    <X className="h-3.5 w-3.5" />
                                </button>
                            </div>
                        );
                    })}
                </div>
            )}
        </div>
    );
}

function RichEditorField({
    id,
    labelId,
    value,
    onChange,
}: {
    id?: string;
    labelId?: string;
    value: string;
    onChange: (html: string) => void;
}) {
    const { t } = useI18n();
    const editorRef = useRef<HTMLDivElement | null>(null);
    const lastInternalHtml = useRef<string>('');

    useEffect(() => {
        const clean = sanitizeRichHTML(value);
        const el = editorRef.current;
        if (el && clean !== lastInternalHtml.current && el.innerHTML !== clean) {
            let savedOffset: number | null = null;
            if (
                typeof document !== 'undefined' &&
                document.activeElement === el &&
                typeof window.getSelection === 'function'
            ) {
                const sel = window.getSelection();
                if (sel && sel.rangeCount > 0 && el.contains(sel.anchorNode)) {
                    const pre = sel.getRangeAt(0).cloneRange();
                    pre.selectNodeContents(el);
                    pre.setEnd(sel.anchorNode!, sel.anchorOffset);
                    savedOffset = pre.toString().length;
                }
            }
            el.innerHTML = clean;
            lastInternalHtml.current = clean;
            if (savedOffset !== null && typeof window.getSelection === 'function') {
                const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
                let remaining = savedOffset;
                let targetNode: Node | null = null;
                let targetPos = 0;
                while (walker.nextNode()) {
                    const node = walker.currentNode;
                    const len = (node.textContent ?? '').length;
                    if (remaining <= len) {
                        targetNode = node;
                        targetPos = remaining;
                        break;
                    }
                    remaining -= len;
                    targetNode = node;
                    targetPos = len;
                }
                if (targetNode) {
                    const range = document.createRange();
                    range.setStart(targetNode, targetPos);
                    range.collapse(true);
                    const sel = window.getSelection();
                    sel?.removeAllRanges();
                    sel?.addRange(range);
                }
            }
        }
    }, [value]);

    function emitHtml() {
        if (!editorRef.current) return;
        const clean = sanitizeRichHTML(editorRef.current.innerHTML);
        lastInternalHtml.current = clean;
        onChange(clean);
    }

    function handleBlur() {
        if (!editorRef.current) return;
        const clean = sanitizeRichHTML(editorRef.current.innerHTML);
        if (editorRef.current.innerHTML !== clean) {
            editorRef.current.innerHTML = clean;
        }
        lastInternalHtml.current = clean;
        onChange(clean);
    }

    function handlePaste(e: ClipboardEvent<HTMLDivElement>) {
        e.preventDefault();
        const htmlData = e.clipboardData.getData('text/html');
        const textData = e.clipboardData.getData('text/plain');
        if (htmlData) {
            const clean = sanitizeRichHTML(htmlData);
            document.execCommand('insertHTML', false, clean);
        } else if (textData) {
            document.execCommand('insertText', false, textData);
        }
        emitHtml();
    }

    function exec(cmd: string, arg?: string) {
        editorRef.current?.focus();
        document.execCommand(cmd, false, arg);
        emitHtml();
    }

    function insertLink() {
        const url = window.prompt(t('enterUrl'));
        if (url && /^https?:\/\//i.test(url.trim())) {
            exec('createLink', url.trim());
        }
    }

    const btnClass =
        'rounded-md p-1.5 text-slate-600 transition hover:bg-slate-200/70 hover:text-slate-900 dark:text-slate-300 dark:hover:bg-slate-700 dark:hover:text-white';

    return (
        <div className="overflow-hidden rounded-[var(--asaka-field-radius,8px)] border border-slate-300 bg-white focus-within:border-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400">
            <div className="flex flex-wrap items-center gap-0.5 border-b border-slate-200 bg-slate-50 px-2 py-1.5 dark:border-slate-700 dark:bg-slate-900/70">
                <button type="button" title={t('fmtBold')} onClick={() => exec('bold')} className={btnClass}>
                    <Bold className="h-3.5 w-3.5" />
                </button>
                <button type="button" title={t('fmtItalic')} onClick={() => exec('italic')} className={btnClass}>
                    <Italic className="h-3.5 w-3.5" />
                </button>
                <button type="button" title={t('fmtUnderline')} onClick={() => exec('underline')} className={btnClass}>
                    <Underline className="h-3.5 w-3.5" />
                </button>
                <button
                    type="button"
                    title={t('fmtStrikethrough')}
                    onClick={() => exec('strikeThrough')}
                    className={btnClass}
                >
                    <Strikethrough className="h-3.5 w-3.5" />
                </button>
                <span className="mx-1 h-4 w-px bg-slate-200 dark:bg-slate-700" />
                <button
                    type="button"
                    title={t('fmtHeading2')}
                    onClick={() => exec('formatBlock', 'H2')}
                    className={btnClass}
                >
                    <Heading2 className="h-3.5 w-3.5" />
                </button>
                <button
                    type="button"
                    title={t('fmtHeading3')}
                    onClick={() => exec('formatBlock', 'H3')}
                    className={btnClass}
                >
                    <Heading3 className="h-3.5 w-3.5" />
                </button>
                <span className="mx-1 h-4 w-px bg-slate-200 dark:bg-slate-700" />
                <button
                    type="button"
                    title={t('fmtBulletList')}
                    onClick={() => exec('insertUnorderedList')}
                    className={btnClass}
                >
                    <List className="h-3.5 w-3.5" />
                </button>
                <button
                    type="button"
                    title={t('fmtOrderedList')}
                    onClick={() => exec('insertOrderedList')}
                    className={btnClass}
                >
                    <ListOrdered className="h-3.5 w-3.5" />
                </button>
                <button
                    type="button"
                    title={t('fmtBlockquote')}
                    onClick={() => exec('formatBlock', 'BLOCKQUOTE')}
                    className={btnClass}
                >
                    <Quote className="h-3.5 w-3.5" />
                </button>
                <span className="mx-1 h-4 w-px bg-slate-200 dark:bg-slate-700" />
                <button type="button" title={t('fmtLink')} onClick={insertLink} className={btnClass}>
                    <Link2 className="h-3.5 w-3.5" />
                </button>
                <button
                    type="button"
                    title={t('fmtCodeBlock')}
                    onClick={() => exec('formatBlock', 'PRE')}
                    className={btnClass}
                >
                    <Code className="h-3.5 w-3.5" />
                </button>
                <button
                    type="button"
                    title={t('fmtClearFormatting')}
                    onClick={() => exec('removeFormat')}
                    className={btnClass}
                >
                    <RemoveFormatting className="h-3.5 w-3.5" />
                </button>
            </div>
            <div
                ref={editorRef}
                id={id}
                role="textbox"
                aria-multiline="true"
                aria-labelledby={labelId}
                contentEditable
                data-asaka-editor
                suppressContentEditableWarning
                onInput={emitHtml}
                onBlur={handleBlur}
                onPaste={handlePaste}
                className="min-h-[130px] px-3.5 py-2.5 text-sm text-slate-800 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-slate-100 [&_blockquote]:border-s-2 [&_blockquote]:border-cyan-500 [&_blockquote]:ps-3 [&_h2]:text-base [&_h2]:font-bold [&_h3]:text-sm [&_h3]:font-semibold [&_ol]:list-decimal [&_ol]:ps-5 [&_pre]:rounded [&_pre]:bg-slate-900 [&_pre]:p-2 [&_pre]:font-mono [&_pre]:text-xs [&_pre]:text-slate-100 [&_ul]:list-disc [&_ul]:ps-5"
            />
        </div>
    );
}

function MarkdownEditorField({
    id,
    labelId,
    field,
    value,
    onChange,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: string;
    onChange: (val: string) => void;
}) {
    const { t } = useI18n();
    const [tab, setTab] = useState<'write' | 'preview'>('write');
    const taRef = useRef<HTMLTextAreaElement | null>(null);

    function wrapSelection(before: string, after = '') {
        const el = taRef.current;
        if (!el) return;
        const start = el.selectionStart;
        const end = el.selectionEnd;
        const selected = value.slice(start, end) || 'text';
        const next = value.slice(0, start) + before + selected + after + value.slice(end);
        onChange(next);
        window.setTimeout(() => {
            el.focus();
            el.setSelectionRange(start + before.length, start + before.length + selected.length);
        }, 0);
    }

    const previewHtml = useMemo(() => (tab === 'preview' ? renderMarkdownToHtml(value) : ''), [tab, value]);
    const btnClass =
        'rounded-md p-1.5 text-slate-600 transition hover:bg-slate-200/70 hover:text-slate-900 dark:text-slate-300 dark:hover:bg-slate-700 dark:hover:text-white';

    return (
        <div className="overflow-hidden rounded-[var(--asaka-field-radius,8px)] border border-slate-300 bg-white focus-within:border-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 bg-slate-50 px-2 py-1.5 dark:border-slate-700 dark:bg-slate-900/70">
                <div className="flex items-center gap-1">
                    <button
                        type="button"
                        aria-pressed={tab === 'write'}
                        onClick={() => setTab('write')}
                        className={`rounded-md px-2.5 py-1 text-xs font-semibold transition ${
                            tab === 'write'
                                ? 'bg-white text-cyan-700 shadow-xs dark:bg-slate-800 dark:text-cyan-300'
                                : 'text-slate-500 hover:text-slate-800 dark:text-slate-400'
                        }`}
                    >
                        {t('mdWrite')}
                    </button>
                    <button
                        type="button"
                        aria-pressed={tab === 'preview'}
                        onClick={() => setTab('preview')}
                        className={`rounded-md px-2.5 py-1 text-xs font-semibold transition ${
                            tab === 'preview'
                                ? 'bg-white text-cyan-700 shadow-xs dark:bg-slate-800 dark:text-cyan-300'
                                : 'text-slate-500 hover:text-slate-800 dark:text-slate-400'
                        }`}
                    >
                        {t('mdPreview')}
                    </button>
                </div>
                {tab === 'write' && (
                    <div className="flex items-center gap-0.5">
                        <button
                            type="button"
                            title={t('fmtBold')}
                            onClick={() => wrapSelection('**', '**')}
                            className={btnClass}
                        >
                            <Bold className="h-3.5 w-3.5" />
                        </button>
                        <button
                            type="button"
                            title={t('fmtItalic')}
                            onClick={() => wrapSelection('*', '*')}
                            className={btnClass}
                        >
                            <Italic className="h-3.5 w-3.5" />
                        </button>
                        <button
                            type="button"
                            title={t('fmtHeading')}
                            onClick={() => wrapSelection('## ', '')}
                            className={btnClass}
                        >
                            <Heading2 className="h-3.5 w-3.5" />
                        </button>
                        <button
                            type="button"
                            title={t('fmtLink')}
                            onClick={() => wrapSelection('[', '](https://example.com)')}
                            className={btnClass}
                        >
                            <Link2 className="h-3.5 w-3.5" />
                        </button>
                        <button
                            type="button"
                            title={t('fmtCode')}
                            onClick={() => wrapSelection('`', '`')}
                            className={btnClass}
                        >
                            <Code className="h-3.5 w-3.5" />
                        </button>
                        <button
                            type="button"
                            title={t('fmtList')}
                            onClick={() => wrapSelection('- ', '')}
                            className={btnClass}
                        >
                            <List className="h-3.5 w-3.5" />
                        </button>
                        <button
                            type="button"
                            title={t('fmtQuote')}
                            onClick={() => wrapSelection('> ', '')}
                            className={btnClass}
                        >
                            <Quote className="h-3.5 w-3.5" />
                        </button>
                    </div>
                )}
            </div>

            {tab === 'write' ? (
                <textarea
                    data-asaka-editor
                    id={id}
                    aria-labelledby={labelId}
                    ref={taRef}
                    rows={6}
                    required={field.required}
                    placeholder={field.placeholder}
                    value={value}
                    onChange={(e) => onChange(e.target.value)}
                    className="w-full resize-y bg-transparent px-3.5 py-2.5 font-mono text-xs text-slate-800 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-slate-100"
                />
            ) : (
                <div
                    className="min-h-[140px] px-4 py-3 text-slate-700 dark:text-slate-200"
                    dangerouslySetInnerHTML={{
                        __html:
                            previewHtml ||
                            `<p class="text-xs text-slate-500 dark:text-slate-400">${escapeHtml(t('nothingToPreview'))}</p>`,
                    }}
                />
            )}
        </div>
    );
}

type MediaLibraryItem = {
    id?: number;
    path?: string;
    thumb_path?: string;
    preview_path?: string;
    filename: string;
    mime_type?: string;
    size_bytes?: number;
    width?: number;
    height?: number;
    alt?: string;
    url?: string;
    thumb?: string;
    upload_token?: string;
};

function MediaLibraryField({
    id,
    field,
    value,
    onChange,
    prefix,
    resourceSlug,
}: {
    id?: string;
    field: SchemaField;
    value: unknown;
    onChange: (items: MediaLibraryItem[]) => void;
    prefix?: string;
    resourceSlug?: string;
}) {
    const items: MediaLibraryItem[] = Array.isArray(value) ? (value as MediaLibraryItem[]) : [];
    const maxFiles = field.media_max_files && field.media_max_files > 0 ? field.media_max_files : 1;
    const [uploading, setUploading] = useState(false);
    const [uploadErr, setUploadErr] = useState<string | null>(null);

    async function handleFiles(files: FileList | null) {
        if (!files || files.length === 0 || !prefix || !resourceSlug) return;
        setUploading(true);
        setUploadErr(null);
        const next = [...items];
        try {
            for (const f of Array.from(files)) {
                if (next.length >= maxFiles) break;
                const fd = new FormData();
                fd.append('file', f);
                const resp = await fetch(
                    `${prefix}/_media/upload?resource=${encodeURIComponent(resourceSlug)}&field=${encodeURIComponent(field.name)}`,
                    { method: 'POST', headers: asakaHeaders(false), body: fd },
                );
                const data = await resp.json();
                if (!resp.ok) {
                    setUploadErr(data.message || 'Upload failed.');
                    break;
                }
                next.push(data as MediaLibraryItem);
            }
            onChange(next);
        } finally {
            setUploading(false);
        }
    }

    function updateAlt(idx: number, alt: string) {
        const next = items.map((it, i) => (i === idx ? { ...it, alt } : it));
        onChange(next);
    }

    function moveItem(idx: number, dir: -1 | 1) {
        const target = idx + dir;
        if (target < 0 || target >= items.length) return;
        const next = [...items];
        [next[idx], next[target]] = [next[target], next[idx]];
        onChange(next);
    }

    return (
        <div className="space-y-2">
            {items.length > 0 && (
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    {items.map((it, idx) => (
                        <div
                            key={`${it.id ?? it.path ?? idx}`}
                            className="flex items-center gap-2 rounded-lg border border-slate-200 bg-slate-50 p-2 dark:border-slate-700 dark:bg-slate-800/60"
                        >
                            {(it.thumb || it.url) && it.mime_type?.startsWith('image/') ? (
                                <img
                                    src={it.thumb || it.url}
                                    alt={it.alt || it.filename}
                                    className="h-12 w-12 rounded object-cover"
                                />
                            ) : (
                                <div className="flex h-12 w-12 items-center justify-center rounded bg-slate-200 text-[10px] font-medium text-slate-600 dark:bg-slate-700 dark:text-slate-300">
                                    FILE
                                </div>
                            )}
                            <div className="min-w-0 flex-1 space-y-1">
                                <div className="truncate text-xs font-medium text-slate-800 dark:text-slate-100">
                                    {it.filename}
                                </div>
                                <input
                                    type="text"
                                    value={it.alt ?? ''}
                                    onChange={(e) => updateAlt(idx, e.target.value)}
                                    placeholder="Alt text"
                                    className="w-full rounded border border-slate-300 bg-white px-1.5 py-0.5 text-[11px] dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
                                />
                            </div>
                            <div className="flex flex-col gap-1">
                                <button
                                    type="button"
                                    onClick={() => moveItem(idx, -1)}
                                    disabled={idx === 0}
                                    className="text-[10px] text-slate-500 disabled:opacity-30"
                                >
                                    ▲
                                </button>
                                <button
                                    type="button"
                                    onClick={() => moveItem(idx, 1)}
                                    disabled={idx === items.length - 1}
                                    className="text-[10px] text-slate-500 disabled:opacity-30"
                                >
                                    ▼
                                </button>
                                <button
                                    type="button"
                                    onClick={() => onChange(items.filter((_, i) => i !== idx))}
                                    className="text-[10px] text-rose-600"
                                >
                                    ✕
                                </button>
                            </div>
                        </div>
                    ))}
                </div>
            )}
            {items.length < maxFiles && (
                <input
                    id={id}
                    type="file"
                    accept={field.media_image ? 'image/*' : field.accept}
                    multiple={maxFiles > 1}
                    disabled={uploading}
                    onChange={(e) => void handleFiles(e.target.files)}
                    className="block w-full text-xs text-slate-600 file:mr-2 file:rounded-md file:border-0 file:bg-cyan-50 file:px-2.5 file:py-1.5 file:text-xs file:font-medium file:text-cyan-700 hover:file:bg-cyan-100 dark:text-slate-300"
                />
            )}
            {uploadErr && <p className="text-xs text-rose-600">{uploadErr}</p>}
        </div>
    );
}

function TagsInputField({
    id,
    labelId,
    field,
    value,
    onChange,
    prefix,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    onChange: (tags: string[]) => void;
    prefix?: string;
}) {
    const { t } = useI18n();
    const tags = useMemo(() => parseStringArray(value), [value]);
    const [draft, setDraft] = useState('');
    const [remoteSuggestions, setRemoteSuggestions] = useState<string[]>([]);

    useEffect(() => {
        if (!field.shared_tags_pool || !prefix) return;
        const ctrl = new AbortController();
        const url = `${prefix}/_tags/${encodeURIComponent(field.shared_tags_pool)}?q=${encodeURIComponent(draft.trim())}`;
        fetch(url, { headers: { Accept: 'application/json' }, signal: ctrl.signal })
            .then((r) => (r.ok ? r.json() : null))
            .then((d) => {
                if (d && Array.isArray(d.tags)) setRemoteSuggestions(d.tags);
            })
            .catch(() => {});
        return () => ctrl.abort();
    }, [draft, field.shared_tags_pool, prefix]);

    function addTag(raw: string) {
        const cleaned = raw.trim();
        if (!cleaned) return;
        if (!tags.includes(cleaned)) {
            onChange([...tags, cleaned]);
        }
        setDraft('');
    }

    function removeTag(tag: string) {
        onChange(tags.filter((t) => t !== tag));
    }

    const mergedSuggestions = useMemo(() => {
        const seen = new Set<string>(tags.map((x) => x.toLowerCase()));
        const out: string[] = [];
        for (const s of [...remoteSuggestions, ...(field.suggestions ?? [])]) {
            const k = s.toLowerCase();
            if (!seen.has(k)) {
                seen.add(k);
                out.push(s);
            }
        }
        return out;
    }, [remoteSuggestions, field.suggestions, tags]);
    const availableSuggestions = mergedSuggestions;

    return (
        <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 focus-within:border-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400">
                {tags.map((tag) => (
                    <span
                        key={tag}
                        className="inline-flex items-center gap-1 rounded-md bg-slate-100 px-2 py-0.5 text-xs font-medium text-slate-800 ring-1 ring-slate-200 dark:bg-slate-700 dark:text-slate-100 dark:ring-slate-600"
                    >
                        <span>{tag}</span>
                        <button
                            type="button"
                            onClick={() => removeTag(tag)}
                            aria-label={t('removeTag', { tag })}
                            className="text-slate-500 hover:text-rose-600 dark:text-slate-400"
                        >
                            <X className="h-3 w-3" />
                        </button>
                    </span>
                ))}
                <input
                    id={id}
                    aria-labelledby={labelId}
                    type="text"
                    value={draft}
                    onChange={(e) => setDraft(e.target.value)}
                    onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ',') {
                            e.preventDefault();
                            addTag(draft);
                        } else if (e.key === 'Backspace' && draft === '' && tags.length > 0) {
                            removeTag(tags[tags.length - 1]);
                        }
                    }}
                    onBlur={() => {
                        if (draft.trim()) addTag(draft);
                    }}
                    placeholder={field.placeholder || t('tagPlaceholder')}
                    className="min-w-[140px] flex-1 bg-transparent py-0.5 text-xs text-slate-800 placeholder:text-slate-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-slate-100 dark:placeholder:text-slate-400"
                />
            </div>

            {availableSuggestions.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[11px] text-slate-500 dark:text-slate-400">{t('suggestions')}</span>
                    {availableSuggestions.map((s) => (
                        <button
                            key={s}
                            type="button"
                            onClick={() => addTag(s)}
                            className="rounded-full border border-slate-200 bg-slate-50 px-2 py-0.5 text-[11px] font-medium text-slate-600 transition hover:border-cyan-400 hover:bg-cyan-50 hover:text-cyan-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:border-cyan-600"
                        >
                            + {s}
                        </button>
                    ))}
                </div>
            )}
        </div>
    );
}

function KeyValueField({
    id,
    labelId,
    field,
    value,
    onChange,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    onChange: (obj: Record<string, string>) => void;
}) {
    const { t, tLabel } = useI18n();
    const initialObj = useMemo(() => parseKeyValueObject(value), [value]);
    const [rows, setRows] = useState<{ k: string; v: string }[]>(() => {
        const entries = Object.entries(initialObj).map(([k, v]) => ({ k, v }));
        return entries.length > 0 ? entries : [{ k: '', v: '' }];
    });

    function sync(nextRows: { k: string; v: string }[]) {
        setRows(nextRows);
        const obj: Record<string, string> = {};
        for (const r of nextRows) {
            if (r.k.trim() !== '') {
                obj[r.k.trim()] = r.v;
            }
        }
        onChange(obj);
    }

    return (
        <div
            id={id}
            role="group"
            aria-labelledby={labelId}
            className="overflow-hidden rounded-xl border border-slate-200 bg-white dark:border-slate-700 dark:bg-slate-900/50"
        >
            <div className="grid grid-cols-[1fr_1fr_auto] gap-2 border-b border-slate-200 bg-slate-50 px-3 py-2 text-[11px] font-semibold tracking-wider text-slate-500 uppercase dark:border-slate-800 dark:bg-slate-900 dark:text-slate-400">
                <span>{field.key_label ? tLabel(field.key_label) : t('kvKeyPlaceholder')}</span>
                <span>{field.value_label ? tLabel(field.value_label) : t('kvValuePlaceholder')}</span>
                <span className="w-7" />
            </div>
            <div className="divide-y divide-slate-100 dark:divide-slate-800">
                {rows.map((row, idx) => (
                    <div
                        data-asaka-row={idx}
                        key={idx}
                        className="grid grid-cols-[1fr_1fr_auto] items-center gap-2 px-2.5 py-2"
                    >
                        <input
                            type="text"
                            aria-label={field.key_label ? tLabel(field.key_label) : t('kvKeyPlaceholder')}
                            value={row.k}
                            placeholder={t('kvKeyPlaceholder')}
                            onChange={(e) => {
                                const next = rows.map((r, i) => (i === idx ? { ...r, k: e.target.value } : r));
                                sync(next);
                            }}
                            className="w-full rounded-md border border-slate-200 bg-white px-2.5 py-1.5 font-mono text-xs focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                        />
                        <input
                            type="text"
                            aria-label={field.value_label ? tLabel(field.value_label) : t('kvValuePlaceholder')}
                            value={row.v}
                            placeholder={t('kvValuePlaceholder')}
                            onChange={(e) => {
                                const next = rows.map((r, i) => (i === idx ? { ...r, v: e.target.value } : r));
                                sync(next);
                            }}
                            className="w-full rounded-md border border-slate-200 bg-white px-2.5 py-1.5 text-xs focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                        />
                        <button
                            type="button"
                            data-asaka-remove-row
                            onClick={() => {
                                const next = rows.filter((_, i) => i !== idx);
                                sync(next.length > 0 ? next : [{ k: '', v: '' }]);
                            }}
                            className="rounded-md p-1.5 text-slate-500 hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:text-slate-400"
                            aria-label={t('removeRow')}
                        >
                            <Trash2 className="h-3.5 w-3.5" />
                        </button>
                    </div>
                ))}
            </div>
            <div className="border-t border-slate-100 bg-slate-50/60 px-3 py-2 dark:border-slate-800 dark:bg-slate-900/40">
                <button
                    type="button"
                    data-asaka-add-row
                    onClick={() => sync([...rows, { k: '', v: '' }])}
                    className="inline-flex items-center gap-1 text-xs font-semibold text-cyan-700 hover:text-cyan-600 dark:text-cyan-400"
                >
                    <Plus className="h-3.5 w-3.5" />
                    <span>{t('addRow')}</span>
                </button>
            </div>
        </div>
    );
}

function BuilderField({
    id,
    labelId,
    field,
    value,
    onChange,
    t,
    tLabel,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    onChange: (items: BuilderItem[]) => void;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
}) {
    const blocksDef = field.blocks ?? [];
    const blockMap = useMemo(() => new Map(blocksDef.map((b) => [b.type, b])), [blocksDef]);
    const items = useMemo(() => parseBuilderItems(value), [value]);
    const [collapsed, setCollapsed] = useState<Record<number, boolean>>({});

    function addBlock(block: SchemaBuilderBlock) {
        const data: Record<string, unknown> = {};
        for (const f of block.fields) {
            if (f.type === 'checkbox' || f.type === 'toggle') {
                data[f.name] = parseBoolValue(f.default);
            } else {
                data[f.name] = f.default !== undefined ? f.default : '';
            }
        }
        onChange([...items, { type: block.type, data }]);
    }

    function updateBlockField(idx: number, fieldName: string, fieldVal: unknown) {
        const next = items.map((item, i) =>
            i === idx ? { ...item, data: { ...item.data, [fieldName]: fieldVal } } : item,
        );
        onChange(next);
    }

    function moveBlock(idx: number, dir: -1 | 1) {
        const target = idx + dir;
        if (target < 0 || target >= items.length) return;
        const next = [...items];
        const tmp = next[idx];
        next[idx] = next[target];
        next[target] = tmp;
        onChange(next);
    }

    function removeBlock(idx: number) {
        onChange(items.filter((_, i) => i !== idx));
    }

    return (
        <div id={id} role="group" aria-labelledby={labelId} className="space-y-3">
            {items.length === 0 ? (
                <div className="rounded-xl border border-dashed border-slate-300 bg-slate-50/60 px-4 py-6 text-center text-xs text-slate-500 dark:border-slate-700 dark:bg-slate-900/40 dark:text-slate-400">
                    {t('builderEmpty')}
                </div>
            ) : (
                <div className="space-y-2.5">
                    {items.map((item, idx) => {
                        const def = blockMap.get(item.type);
                        const isCollapsed = Boolean(collapsed[idx]);
                        return (
                            <div
                                key={idx}
                                data-asaka-row={idx}
                                className="overflow-hidden rounded-xl border border-slate-200 bg-white shadow-xs dark:border-slate-800 dark:bg-slate-900/70"
                            >
                                <div className="flex items-center justify-between gap-2 border-b border-slate-100 bg-slate-50/70 px-3 py-2 dark:border-slate-800 dark:bg-slate-900">
                                    <button
                                        type="button"
                                        onClick={() => setCollapsed((prev) => ({ ...prev, [idx]: !prev[idx] }))}
                                        className="flex items-center gap-2 text-start text-xs font-semibold text-slate-700 dark:text-slate-200"
                                    >
                                        {isCollapsed ? (
                                            <ChevronRight className="h-3.5 w-3.5 text-slate-500 rtl:rotate-180 dark:text-slate-400" />
                                        ) : (
                                            <ChevronDown className="h-3.5 w-3.5 text-slate-500 dark:text-slate-400" />
                                        )}
                                        <span className="rounded bg-cyan-50 px-1.5 py-0.5 text-[10px] font-bold tracking-wide text-cyan-700 uppercase dark:bg-cyan-950/60 dark:text-cyan-300">
                                            {def ? tLabel(def.label) : item.type}
                                        </span>
                                        <span className="text-[11px] font-normal text-slate-500 dark:text-slate-400">
                                            #{idx + 1}
                                        </span>
                                    </button>
                                    <div className="flex items-center gap-1">
                                        <button
                                            type="button"
                                            title={t('moveUp')}
                                            disabled={idx === 0}
                                            onClick={() => moveBlock(idx, -1)}
                                            className="rounded-md p-1 text-slate-500 hover:bg-slate-200/70 hover:text-slate-700 disabled:opacity-30 dark:hover:bg-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                                        >
                                            <ArrowUp className="h-3.5 w-3.5" />
                                        </button>
                                        <button
                                            type="button"
                                            title={t('moveDown')}
                                            disabled={idx === items.length - 1}
                                            onClick={() => moveBlock(idx, 1)}
                                            className="rounded-md p-1 text-slate-500 hover:bg-slate-200/70 hover:text-slate-700 disabled:opacity-30 dark:hover:bg-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                                        >
                                            <ArrowDown className="h-3.5 w-3.5" />
                                        </button>
                                        <button
                                            type="button"
                                            title={t('removeItem')}
                                            data-asaka-remove-row
                                            onClick={() => removeBlock(idx)}
                                            className="rounded-md p-1 text-slate-500 hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:text-slate-400"
                                        >
                                            <Trash2 className="h-3.5 w-3.5" />
                                        </button>
                                    </div>
                                </div>

                                {!isCollapsed && def && (
                                    <div className="grid grid-cols-1 gap-[var(--asaka-field-gap,16px)] p-3.5 sm:grid-cols-2">
                                        {def.fields.map((bf) => (
                                            <div
                                                key={bf.name}
                                                className={
                                                    bf.span_full || bf.type === 'textarea' ? 'sm:col-span-2' : ''
                                                }
                                            >
                                                <label className="mb-1 block text-[11px] font-semibold text-slate-600 dark:text-slate-400">
                                                    {tLabel(bf.label)}
                                                    {bf.required && <span className="ms-0.5 text-rose-500">*</span>}
                                                </label>
                                                {bf.type === 'select' ? (
                                                    <select
                                                        aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(bf.label)}`}
                                                        required={bf.required}
                                                        value={valueToString(item.data[bf.name] ?? '')}
                                                        onChange={(e) => updateBlockField(idx, bf.name, e.target.value)}
                                                        className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                    >
                                                        {(bf.options ?? []).map((opt) => (
                                                            <option key={opt.value} value={opt.value}>
                                                                {tLabel(opt.label)}
                                                            </option>
                                                        ))}
                                                    </select>
                                                ) : bf.type === 'textarea' ? (
                                                    <textarea
                                                        aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(bf.label)}`}
                                                        rows={2}
                                                        required={bf.required}
                                                        placeholder={bf.placeholder}
                                                        value={valueToString(item.data[bf.name] ?? '')}
                                                        onChange={(e) => updateBlockField(idx, bf.name, e.target.value)}
                                                        className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                    />
                                                ) : bf.type === 'checkbox' || bf.type === 'toggle' ? (
                                                    <input
                                                        aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(bf.label)}`}
                                                        type="checkbox"
                                                        checked={parseBoolValue(item.data[bf.name])}
                                                        onChange={(e) =>
                                                            updateBlockField(idx, bf.name, e.target.checked)
                                                        }
                                                        className="h-4 w-4 rounded border-slate-300 text-cyan-700 dark:text-cyan-400"
                                                    />
                                                ) : (
                                                    <input
                                                        aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(bf.label)}`}
                                                        type={
                                                            bf.type === 'number' || bf.type === 'date'
                                                                ? bf.type
                                                                : 'text'
                                                        }
                                                        required={bf.required}
                                                        placeholder={bf.placeholder}
                                                        value={valueToString(item.data[bf.name] ?? '')}
                                                        onChange={(e) => updateBlockField(idx, bf.name, e.target.value)}
                                                        className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                    />
                                                )}
                                            </div>
                                        ))}
                                    </div>
                                )}
                            </div>
                        );
                    })}
                </div>
            )}

            <div className="flex flex-wrap items-center gap-2 pt-1">
                {blocksDef.map((block) => (
                    <button
                        key={block.type}
                        data-asaka-add-row={block.type}
                        type="button"
                        onClick={() => addBlock(block)}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-dashed border-cyan-400 bg-cyan-50/70 px-3 py-1.5 text-xs font-semibold text-cyan-700 transition hover:bg-cyan-100/80 dark:border-cyan-800 dark:bg-cyan-950/40 dark:text-cyan-300 dark:hover:bg-cyan-950/70"
                    >
                        <Plus className="h-3.5 w-3.5" />
                        <span>{tLabel(block.label)}</span>
                    </button>
                ))}
            </div>
        </div>
    );
}

function nextRepeaterKey(existing: Record<string, unknown>[]): string {
    const used = new Set(existing.map((r) => valueToString(r._key ?? '')));
    let key = '';
    do {
        key = `k${Math.random().toString(36).slice(2, 6)}`;
    } while (used.has(key) || key.length < 2);
    return key;
}

function RepeaterField({
    id,
    labelId,
    field,
    value,
    formErrors,
    onChange,
    t,
    tLabel,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    formErrors?: Record<string, string>;
    onChange: (items: Record<string, unknown>[]) => void;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
}) {
    const fmt = useFormat();
    const formatMoney = (n: number) => fmt.money(Number.isFinite(n) ? Math.round(n) : 0, field.currency || 'USD');
    const subFields = field.sub_fields ?? [];
    const items = useMemo(() => {
        const parsed = parseRepeaterItems(value);
        return parsed.map((row, idx) =>
            typeof row._key === 'string' && row._key.trim() !== '' ? row : { ...row, _key: `k${idx + 1}` },
        );
    }, [value]);

    const addable = field.addable !== false && (!field.max_items || items.length < field.max_items);
    const deletable = field.deletable !== false && (!field.min_items || items.length > field.min_items);
    const duplicable = field.duplicable !== false && (!field.max_items || items.length < field.max_items);
    const reorderable = field.reorderable !== false;

    const hasPricingCalc = useMemo(() => {
        const names = new Set(subFields.map((sf) => sf.name));
        return names.has('qty') && names.has('unit_price');
    }, [subFields]);

    const totalAmount = useMemo(() => {
        if (!hasPricingCalc) return 0;
        return items.reduce((sum, row) => {
            const qty = Number(row.qty ?? 0);
            const price = Number(row.unit_price ?? 0);
            if (!Number.isFinite(qty) || !Number.isFinite(price)) return sum;
            return sum + qty * price;
        }, 0);
    }, [items, hasPricingCalc]);

    const subGridClass =
        subFields.length >= 4
            ? 'grid grid-cols-1 gap-[var(--asaka-field-gap,16px)] sm:grid-cols-2 lg:grid-cols-4'
            : subFields.length === 3
              ? 'grid grid-cols-1 gap-[var(--asaka-field-gap,16px)] sm:grid-cols-3'
              : 'grid grid-cols-1 gap-[var(--asaka-field-gap,16px)] sm:grid-cols-2';

    function makeNewRow(): Record<string, unknown> {
        const newRow: Record<string, unknown> = { _key: nextRepeaterKey(items) };
        for (const sf of subFields) {
            if (sf.type === 'checkbox' || sf.type === 'toggle') {
                newRow[sf.name] = parseBoolValue(sf.default);
            } else {
                newRow[sf.name] = sf.default !== undefined ? sf.default : '';
            }
        }
        return newRow;
    }

    function addRow() {
        if (!addable) return;
        onChange([...items, makeNewRow()]);
    }

    function addRowAfter(afterKey: string) {
        if (!addable) return;
        const idx = items.findIndex((r) => String(r._key) === afterKey);
        if (idx < 0) {
            addRow();
            return;
        }
        const next = [...items];
        next.splice(idx + 1, 0, makeNewRow());
        onChange(next);
    }

    function duplicateRow(itemKey: string) {
        if (!duplicable) return;
        const idx = items.findIndex((r) => String(r._key) === itemKey);
        if (idx < 0) return;
        const copy = { ...items[idx], _key: nextRepeaterKey(items) };
        const next = [...items];
        next.splice(idx + 1, 0, copy);
        onChange(next);
    }

    function updateRow(idx: number, subName: string, subVal: unknown) {
        const next = items.map((row, i) => (i === idx ? { ...row, [subName]: subVal } : row));
        onChange(next);
    }

    function moveRow(idx: number, dir: -1 | 1) {
        if (!reorderable) return;
        const target = idx + dir;
        if (target < 0 || target >= items.length) return;
        const next = [...items];
        const tmp = next[idx];
        next[idx] = next[target];
        next[target] = tmp;
        onChange(next);
    }

    function removeRow(idx: number) {
        if (!deletable) return;
        onChange(items.filter((_, i) => i !== idx));
    }

    if (field.compact) {
        return (
            <div
                id={id}
                role="group"
                aria-labelledby={labelId}
                className="overflow-hidden rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900/70"
            >
                <div className="overflow-x-auto">
                    <table className="w-full border-collapse text-start text-xs">
                        <thead>
                            <tr className="border-b border-slate-200 bg-slate-50/90 text-[11px] font-semibold text-slate-500 dark:border-slate-800 dark:bg-slate-800/60 dark:text-slate-400">
                                <th className="w-8 px-2 py-1.5 text-center">#</th>
                                {subFields.map((sf) => (
                                    <th
                                        key={sf.name}
                                        style={sf.column_width ? { width: sf.column_width } : undefined}
                                        className={`px-2 py-1.5 ${sf.type === 'number' ? 'text-end' : 'text-start'}`}
                                    >
                                        {tLabel(sf.label)}
                                        {sf.required && <span className="ms-0.5 text-rose-500">*</span>}
                                    </th>
                                ))}
                                {hasPricingCalc && (
                                    <th className="w-24 px-2 py-1.5 text-end">{t('repeaterSubtotal')}</th>
                                )}
                                <th className="w-20 px-1.5 py-1.5 text-end" />
                            </tr>
                        </thead>
                        <tbody className="divide-y divide-slate-100 dark:divide-slate-800/80">
                            {items.length === 0 ? (
                                <tr>
                                    <td
                                        colSpan={subFields.length + (hasPricingCalc ? 3 : 2)}
                                        className="px-3 py-4 text-center text-xs text-slate-500 dark:text-slate-400"
                                    >
                                        {t('repeaterEmpty')}
                                    </td>
                                </tr>
                            ) : (
                                items.map((row, idx) => {
                                    const rowSubtotal = hasPricingCalc
                                        ? Number(row.qty ?? 0) * Number(row.unit_price ?? 0)
                                        : 0;
                                    return (
                                        <tr
                                            key={idx}
                                            data-asaka-row={idx}
                                            className="group transition hover:bg-slate-50/70 dark:hover:bg-slate-800/40"
                                        >
                                            <td className="px-2 py-1 text-center font-mono text-[11px] text-slate-500 dark:text-slate-400">
                                                {idx + 1}
                                            </td>
                                            {subFields.map((sf) => (
                                                <td key={sf.name} className="px-1 py-1">
                                                    {sf.type === 'select' ? (
                                                        <select
                                                            aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(sf.label)}`}
                                                            required={sf.required}
                                                            value={valueToString(row[sf.name] ?? '')}
                                                            onChange={(e) => updateRow(idx, sf.name, e.target.value)}
                                                            className="h-7 w-full rounded border border-transparent bg-transparent px-1.5 text-xs hover:border-slate-200 focus:border-cyan-500 focus:bg-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:hover:border-slate-700 dark:focus:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                        >
                                                            {(sf.options ?? []).map((opt) => (
                                                                <option key={opt.value} value={opt.value}>
                                                                    {tLabel(opt.label)}
                                                                </option>
                                                            ))}
                                                        </select>
                                                    ) : sf.type === 'checkbox' || sf.type === 'toggle' ? (
                                                        <div className="flex justify-center">
                                                            <input
                                                                aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(sf.label)}`}
                                                                type="checkbox"
                                                                checked={parseBoolValue(row[sf.name])}
                                                                onChange={(e) =>
                                                                    updateRow(idx, sf.name, e.target.checked)
                                                                }
                                                                className="h-3.5 w-3.5 rounded border-slate-300 text-cyan-700 focus:ring-cyan-500 dark:text-cyan-400 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                            />
                                                        </div>
                                                    ) : (
                                                        <input
                                                            aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(sf.label)}`}
                                                            type={
                                                                sf.type === 'number' ||
                                                                sf.type === 'date' ||
                                                                sf.type === 'email'
                                                                    ? sf.type
                                                                    : 'text'
                                                            }
                                                            required={sf.required}
                                                            placeholder={sf.placeholder}
                                                            value={valueToString(row[sf.name] ?? '')}
                                                            onChange={(e) => updateRow(idx, sf.name, e.target.value)}
                                                            className={`h-7 w-full rounded border border-transparent bg-transparent px-1.5 text-xs hover:border-slate-200 focus:border-cyan-500 focus:bg-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:hover:border-slate-700 dark:focus:bg-slate-800 ${
                                                                sf.type === 'number' ? 'text-end tabular-nums' : ''
                                                            }`}
                                                        />
                                                    )}
                                                </td>
                                            ))}
                                            {hasPricingCalc && (
                                                <td className="px-2 py-1 text-end font-semibold text-slate-700 tabular-nums dark:text-slate-200">
                                                    {formatMoney(rowSubtotal)}
                                                </td>
                                            )}
                                            <td className="px-1.5 py-1 text-end">
                                                <div className="inline-flex items-center gap-0.5">
                                                    <button
                                                        type="button"
                                                        title={t('moveUp')}
                                                        disabled={idx === 0}
                                                        onClick={() => moveRow(idx, -1)}
                                                        className="rounded p-1 text-slate-500 transition hover:bg-slate-200/70 hover:text-slate-700 disabled:opacity-25 dark:hover:bg-slate-700 dark:hover:text-slate-200 dark:text-slate-400"
                                                    >
                                                        <ArrowUp className="h-3 w-3" />
                                                    </button>
                                                    <button
                                                        type="button"
                                                        title={t('moveDown')}
                                                        disabled={idx === items.length - 1}
                                                        onClick={() => moveRow(idx, 1)}
                                                        className="rounded p-1 text-slate-500 transition hover:bg-slate-200/70 hover:text-slate-700 disabled:opacity-25 dark:hover:bg-slate-700 dark:hover:text-slate-200 dark:text-slate-400"
                                                    >
                                                        <ArrowDown className="h-3 w-3" />
                                                    </button>
                                                    <button
                                                        type="button"
                                                        title={t('removeItem')}
                                                        data-asaka-remove-row
                                                        onClick={() => removeRow(idx)}
                                                        className="rounded p-1 text-slate-500 transition hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:hover:text-rose-400 dark:text-slate-400"
                                                    >
                                                        <Trash2 className="h-3 w-3" />
                                                    </button>
                                                </div>
                                            </td>
                                        </tr>
                                    );
                                })
                            )}
                        </tbody>
                    </table>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2 border-t border-slate-200 bg-slate-50/70 px-2.5 py-1.5 dark:border-slate-800 dark:bg-slate-900/50">
                    <button
                        type="button"
                        data-asaka-add-row
                        onClick={addRow}
                        className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-semibold text-cyan-700 transition hover:bg-cyan-50 dark:text-cyan-400 dark:hover:bg-cyan-950/50"
                    >
                        <Plus className="h-3.5 w-3.5" />
                        <span>{field.add_label ? tLabel(field.add_label) : t('addItem')}</span>
                    </button>
                    {hasPricingCalc && (
                        <div className="inline-flex items-center gap-2 text-xs">
                            <span className="font-medium text-slate-500 dark:text-slate-400">
                                {t('repeaterTotal')}:
                            </span>
                            <span className="font-bold text-emerald-700 tabular-nums dark:text-emerald-300">
                                {formatMoney(totalAmount)}
                            </span>
                        </div>
                    )}
                </div>
            </div>
        );
    }

    return (
        <div id={id} role="group" aria-labelledby={labelId} className="space-y-3">
            {items.length === 0 ? (
                <div className="rounded-xl border border-dashed border-slate-300 bg-slate-50/60 px-4 py-6 text-center text-xs text-slate-500 dark:border-slate-700 dark:bg-slate-900/40 dark:text-slate-400">
                    {t('repeaterEmpty')}
                </div>
            ) : (
                <div className="space-y-2.5">
                    {items.map((row, idx) => {
                        const itemKey = valueToString(row._key ?? `k${idx + 1}`);
                        const rowSubtotal = hasPricingCalc ? Number(row.qty ?? 0) * Number(row.unit_price ?? 0) : 0;

                        return (
                            <div
                                key={itemKey}
                                data-asaka-row={idx}
                                data-asaka-row-key={itemKey}
                                className="rounded-xl border border-slate-200 bg-white p-3.5 shadow-xs dark:border-slate-800 dark:bg-slate-900/70"
                            >
                                <div className="mb-2.5 flex items-center justify-between gap-2 border-b border-slate-100 pb-2 dark:border-slate-800">
                                    <div className="flex items-center gap-2">
                                        <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-md bg-slate-100 px-1.5 text-[11px] font-semibold text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                                            #{idx + 1}
                                        </span>
                                        {hasPricingCalc && (
                                            <span className="text-[11px] font-medium text-slate-500 dark:text-slate-400">
                                                {t('repeaterSubtotal')}:{' '}
                                                <span className="font-semibold text-slate-700 tabular-nums dark:text-slate-200">
                                                    {formatMoney(rowSubtotal)}
                                                </span>
                                            </span>
                                        )}
                                    </div>
                                    <div className="flex items-center gap-1">
                                        {addable && (
                                            <button
                                                type="button"
                                                title={t('addItem')}
                                                aria-label={formatAriaLabel(
                                                    'Insert after :label',
                                                    `${tLabel(field.label)} #${idx + 1}`,
                                                )}
                                                data-asaka-insert-after={itemKey}
                                                onClick={() => addRowAfter(itemKey)}
                                                className="rounded-md p-1 text-slate-500 transition hover:bg-slate-100 hover:text-cyan-700 dark:hover:bg-slate-800 dark:hover:text-cyan-300 dark:text-slate-400"
                                            >
                                                <Plus className="h-3.5 w-3.5" />
                                            </button>
                                        )}
                                        {duplicable && (
                                            <button
                                                type="button"
                                                title="Duplicate"
                                                aria-label={formatAriaLabel(
                                                    'Duplicate :label',
                                                    `${tLabel(field.label)} #${idx + 1}`,
                                                )}
                                                data-asaka-duplicate-row={itemKey}
                                                onClick={() => duplicateRow(itemKey)}
                                                className="rounded-md p-1 text-slate-500 transition hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200 dark:text-slate-400"
                                            >
                                                <Copy className="h-3.5 w-3.5" />
                                            </button>
                                        )}
                                        {reorderable && (
                                            <>
                                                <button
                                                    type="button"
                                                    title={t('moveUp')}
                                                    disabled={idx === 0}
                                                    onClick={() => moveRow(idx, -1)}
                                                    className="rounded-md p-1 text-slate-500 transition hover:bg-slate-100 hover:text-slate-700 disabled:opacity-30 dark:hover:bg-slate-800 dark:hover:text-slate-200 dark:text-slate-400"
                                                >
                                                    <ArrowUp className="h-3.5 w-3.5" />
                                                </button>
                                                <button
                                                    type="button"
                                                    title={t('moveDown')}
                                                    disabled={idx === items.length - 1}
                                                    onClick={() => moveRow(idx, 1)}
                                                    className="rounded-md p-1 text-slate-500 transition hover:bg-slate-100 hover:text-slate-700 disabled:opacity-30 dark:hover:bg-slate-800 dark:hover:text-slate-200 dark:text-slate-400"
                                                >
                                                    <ArrowDown className="h-3.5 w-3.5" />
                                                </button>
                                            </>
                                        )}
                                        {deletable && (
                                            <button
                                                type="button"
                                                title={t('removeItem')}
                                                aria-label={formatAriaLabel(
                                                    'Remove :label',
                                                    `${tLabel(field.label)} #${idx + 1}`,
                                                )}
                                                data-asaka-remove-row
                                                onClick={() => removeRow(idx)}
                                                className="rounded-md p-1 text-slate-500 transition hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/60 dark:hover:text-rose-400 dark:text-slate-400"
                                            >
                                                <Trash2 className="h-3.5 w-3.5" />
                                            </button>
                                        )}
                                    </div>
                                </div>

                                <div className={subGridClass}>
                                    {subFields.map((sf) => {
                                        const errKey = `${field.name}.${itemKey}.${sf.name}`;
                                        const subErr = formErrors?.[errKey];
                                        return (
                                            <div key={sf.name} data-asaka-error-wrapper={errKey}>
                                                <label className="mb-1 block text-[11px] font-semibold text-slate-600 dark:text-slate-400">
                                                    {tLabel(sf.label)}
                                                    {sf.required && <span className="ms-0.5 text-rose-500">*</span>}
                                                </label>
                                                {sf.type === 'select' ? (
                                                    <select
                                                        data-asaka-error-key={errKey}
                                                        aria-invalid={Boolean(subErr) || undefined}
                                                        aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(sf.label)}`}
                                                        required={sf.required}
                                                        value={valueToString(row[sf.name] ?? '')}
                                                        onChange={(e) => updateRow(idx, sf.name, e.target.value)}
                                                        className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                    >
                                                        {(sf.options ?? []).map((opt) => (
                                                            <option key={opt.value} value={opt.value}>
                                                                {tLabel(opt.label)}
                                                            </option>
                                                        ))}
                                                    </select>
                                                ) : sf.type === 'checkbox' || sf.type === 'toggle' ? (
                                                    <label className="inline-flex cursor-pointer items-center gap-2 py-1 text-xs text-slate-700 dark:text-slate-300">
                                                        <input
                                                            data-asaka-error-key={errKey}
                                                            aria-invalid={Boolean(subErr) || undefined}
                                                            aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(sf.label)}`}
                                                            type="checkbox"
                                                            checked={parseBoolValue(row[sf.name])}
                                                            onChange={(e) => updateRow(idx, sf.name, e.target.checked)}
                                                            className="h-4 w-4 rounded border-slate-300 text-cyan-700 focus:ring-cyan-500 dark:text-cyan-400 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                        />
                                                        <span>{parseBoolValue(row[sf.name]) ? t('yes') : t('no')}</span>
                                                    </label>
                                                ) : (
                                                    <input
                                                        data-asaka-error-key={errKey}
                                                        aria-invalid={Boolean(subErr) || undefined}
                                                        aria-label={`${tLabel(field.label)} ${idx + 1} ${tLabel(sf.label)}`}
                                                        type={
                                                            sf.type === 'number' ||
                                                            sf.type === 'date' ||
                                                            sf.type === 'email'
                                                                ? sf.type
                                                                : 'text'
                                                        }
                                                        required={sf.required}
                                                        placeholder={sf.placeholder}
                                                        value={valueToString(row[sf.name] ?? '')}
                                                        onChange={(e) => updateRow(idx, sf.name, e.target.value)}
                                                        className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs focus:border-cyan-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 placeholder:text-slate-500 dark:placeholder:text-slate-400"
                                                    />
                                                )}
                                                {subErr && (
                                                    <p
                                                        role="alert"
                                                        className="mt-1 text-xs text-rose-600 dark:text-rose-400"
                                                    >
                                                        {subErr}
                                                    </p>
                                                )}
                                            </div>
                                        );
                                    })}
                                </div>
                            </div>
                        );
                    })}
                </div>
            )}

            <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
                {addable && (
                    <button
                        type="button"
                        data-asaka-add-row
                        onClick={addRow}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-dashed border-cyan-400 bg-cyan-50/70 px-3 py-1.5 text-xs font-semibold text-cyan-700 transition hover:bg-cyan-100/80 dark:border-cyan-800 dark:bg-cyan-950/40 dark:text-cyan-300 dark:hover:bg-cyan-950/70"
                    >
                        <Plus className="h-3.5 w-3.5" />
                        <span>{field.add_label ? tLabel(field.add_label) : t('addItem')}</span>
                    </button>
                )}

                {hasPricingCalc && (
                    <div className="inline-flex items-center gap-2 rounded-lg border border-emerald-200 bg-emerald-50/80 px-3 py-1.5 text-xs dark:border-emerald-900/70 dark:bg-emerald-950/40">
                        <span className="font-medium text-emerald-700 dark:text-emerald-300">{t('repeaterTotal')}</span>
                        <span className="font-bold text-emerald-800 tabular-nums dark:text-emerald-200">
                            {formatMoney(totalAmount)}
                        </span>
                    </div>
                )}
            </div>
        </div>
    );
}

// ScreenContext says which screen a form is on, so that a new option made from
// it is allowed by the right permission: the page that creates a record, or the
// page (or modal) that edits one.
export const ScreenContext = createContext<'create' | 'edit' | undefined>(undefined);

// SectionSaveContext is given by the edit page: it saves the section whose
// button was pressed (key of the section being saved while it runs). The create
// page gives none, so a section's save button is not drawn there.
export type SectionSave = { saving: string | null; save: (node: SchemaNode) => void };
export const SectionSaveContext = createContext<SectionSave | undefined>(undefined);

function CreateOptionModal({
    field,
    prefix,
    resourceSlug,
    relationOptions,
    t,
    tLabel,
    onCreated,
    onClose,
}: {
    field: SchemaField;
    prefix: string;
    resourceSlug: string;
    relationOptions: Record<string, SchemaOption[]>;
    t: (key: string, vars?: Record<string, string | number>) => string;
    tLabel: (enText: string) => string;
    onCreated: (opt: SchemaOption) => void;
    onClose: () => void;
}) {
    const dialogTitleId = useId();
    const dialogRef = useDialogFocus(true, onClose);
    const formNodes = field.create_option_form ?? [];
    const [values, setValues] = useState<Record<string, unknown>>(() => {
        const init: Record<string, unknown> = {};
        for (const f of collectFieldsFromSchema(formNodes)) {
            if (f.default !== undefined) init[f.name] = f.default;
        }
        return init;
    });
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [submitting, setSubmitting] = useState(false);

    // The server allows a new option from the screen that asks: the create page needs Create, the edit page Update.
    const screen = useContext(ScreenContext);

    async function handleSubmit() {
        setSubmitting(true);
        setErrors({});
        try {
            const resp = await fetch(`${prefix}/${resourceSlug}/_api/options/${field.name}/create`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ ...values, ...(screen ? { _screen: screen } : {}) }),
            });
            if (resp.status === 422) {
                const body = (await resp.json()) as { errors?: Record<string, string> };
                setErrors(body.errors ?? {});
                setSubmitting(false);
                return;
            }
            if (!resp.ok) {
                setErrors({ _form: t('createOptionFailed') });
                setSubmitting(false);
                return;
            }
            const data = (await resp.json()) as { option?: { value: string | number; label: string } };
            if (data.option) {
                onCreated({
                    value: String(data.option.value),
                    label: String(data.option.label),
                });
            }
            onClose();
        } catch {
            setErrors({ _form: t('bulkRequestFailed') });
        } finally {
            setSubmitting(false);
        }
    }

    return (
        <div
            onClick={(e) => {
                e.stopPropagation();
                onClose();
            }}
            className="fixed inset-0 z-[60] flex items-center justify-center bg-slate-950/50 p-4 backdrop-blur-xs"
        >
            <div
                onClick={(e) => e.stopPropagation()}
                ref={dialogRef}
                role="dialog"
                aria-modal="true"
                aria-labelledby={dialogTitleId}
                tabIndex={-1}
                className="flex max-h-[85vh] w-full max-w-lg flex-col overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl dark:border-slate-800 dark:bg-slate-900"
            >
                <div className="flex items-center justify-between border-b border-slate-200 px-5 py-3.5 dark:border-slate-800">
                    <h3 id={dialogTitleId} className="text-sm font-bold text-slate-900 dark:text-slate-100">
                        {t('newRecord', { label: tLabel(field.label) })}
                    </h3>
                    <button
                        aria-label={t('close')}
                        type="button"
                        onClick={onClose}
                        className="rounded-lg p-1 text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                    >
                        <X className="h-4 w-4" />
                    </button>
                </div>
                <div className="flex-1 overflow-y-auto p-5">
                    {errors._form && (
                        <div className="mb-3 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300">
                            {errors._form}
                        </div>
                    )}
                    <SchemaRenderer
                        nodes={formNodes}
                        formValues={values}
                        formErrors={errors}
                        relationOptions={relationOptions}
                        onChange={(name, val) => setValues((prev) => ({ ...prev, [name]: val }))}
                        t={t}
                        tLabel={tLabel}
                        prefix={prefix}
                        resourceSlug={resourceSlug}
                    />
                </div>
                <div className="flex items-center justify-end gap-2 border-t border-slate-200 px-5 py-3 dark:border-slate-800">
                    <button
                        type="button"
                        onClick={onClose}
                        className="rounded-lg border border-slate-300 px-3.5 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                    >
                        {t('cancel')}
                    </button>
                    <button
                        type="button"
                        disabled={submitting}
                        onClick={() => void handleSubmit()}
                        className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-700 px-4 py-1.5 text-xs font-semibold text-white hover:bg-cyan-800 disabled:opacity-50"
                    >
                        {submitting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                        {submitting ? t('saving') : t('saveChanges')}
                    </button>
                </div>
            </div>
        </div>
    );
}

function schemaKey(node: SchemaNode, fallback: string): string {
    return node.children?.[0]?.label
        ? node.children[0].label
              .toLowerCase()
              .replace(/[^a-z0-9]+/g, '-')
              .replace(/^-+|-+$/g, '')
        : fallback;
}

function TabsNodeView({
    node,
    formValues,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
    prefix,
    resourceSlug,
    fieldAddon,
}: Omit<InternalRendererProps, 'nodes'> & { node: SchemaNode }) {
    const visibleTabs = (node.children ?? []).filter(
        (child) => child.kind === 'tab' && isNodeVisible(child, formValues),
    );
    const [activeIdx, setActiveIdx] = useState(0);

    if (visibleTabs.length === 0) return null;
    const safeIdx = activeIdx < visibleTabs.length ? activeIdx : 0;
    const activeTab = visibleTabs[safeIdx];

    return (
        <div data-asaka-tabs={schemaKey(node, 'tabs')} className="flex flex-col gap-[var(--asaka-field-gap,16px)]">
            <div
                role="group"
                className="flex flex-wrap items-center gap-1 border-b border-slate-200 dark:border-slate-800"
            >
                {visibleTabs.map((tab, idx) => {
                    const isActive = idx === safeIdx;
                    const hasErr = nodeHasError(tab, formErrors);
                    return (
                        <button
                            key={tab.label || `tab-${idx}`}
                            data-asaka-tab={node.children?.indexOf(tab)}
                            type="button"
                            aria-pressed={isActive}
                            onClick={() => setActiveIdx(idx)}
                            className={`focus-visible:ring-2 focus-visible:ring-cyan-500 inline-flex items-center gap-1.5 border-b-2 px-3 py-2 text-xs font-semibold transition ${
                                isActive
                                    ? 'border-cyan-600 text-cyan-700 dark:text-cyan-300'
                                    : 'border-transparent text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'
                            }`}
                        >
                            <span>{tLabel(tab.label || t('tabNumber', { n: idx + 1 }))}</span>
                            {hasErr && (
                                <span
                                    className="h-1.5 w-1.5 rounded-full bg-rose-500"
                                    aria-label={t('validationError')}
                                />
                            )}
                        </button>
                    );
                })}
            </div>
            <div
                data-asaka-tab-panel={node.children?.indexOf(activeTab)}
                className="flex flex-col gap-[var(--asaka-field-gap,16px)]"
            >
                {(activeTab.children ?? []).map((child, idx) => (
                    <SchemaNodeView
                        key={child.field?.name || child.label || `tab-child-${idx}`}
                        node={child}
                        formValues={formValues}
                        formErrors={formErrors}
                        relationOptions={relationOptions}
                        onChange={onChange}
                        t={t}
                        tLabel={tLabel}
                        prefix={prefix}
                        resourceSlug={resourceSlug}
                        fieldAddon={fieldAddon}
                    />
                ))}
            </div>
        </div>
    );
}

function FieldNodeView({
    field,
    formValues,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
    prefix = '/admin',
    resourceSlug,
    fieldAddon,
}: Omit<InternalRendererProps, 'nodes'> & { field: SchemaField }) {
    const fieldId = useId();
    const [extraOptions, setExtraOptions] = useState<SchemaOption[]>([]);
    const [createModalOpen, setCreateModalOpen] = useState(false);

    // Hidden field renders without taking visible layout space
    if (field.type === 'hidden') {
        return <input type="hidden" name={field.name} value={valueToString(formValues[field.name] ?? '')} />;
    }

    const baseSelectOptions = relationOptions[field.name] ?? field.options ?? [];
    const selectOptions =
        extraOptions.length > 0
            ? [...baseSelectOptions, ...extraOptions.filter((e) => !baseSelectOptions.some((b) => b.value === e.value))]
            : baseSelectOptions;
    const canCreateOption =
        field.type === 'belongs_to' &&
        Boolean(resourceSlug) &&
        Boolean(field.create_option_form && field.create_option_form.length > 0);
    const asyncEndpoint =
        field.type === 'belongs_to' && field.async_search && resourceSlug
            ? `${prefix}/${resourceSlug}/_api/options/${field.name}`
            : undefined;
    const selfLabeled = field.type === 'checkbox' || field.type === 'toggle';
    const LabelTag = [
        'checkbox_list',
        'radio',
        'toggle_buttons',
        'rich_editor',
        'key_value',
        'builder',
        'repeater',
        'permission_matrix',
        'custom',
    ].includes(field.type)
        ? 'div'
        : 'label';

    const CustomComp =
        field.type === 'custom' && field.custom_component ? getAsakaField(field.custom_component) : undefined;

    return (
        <div
            data-asaka-field={field.name}
            data-asaka-value={
                field.type === 'select' || field.type === 'belongs_to'
                    ? field.multiple
                        ? JSON.stringify(parseStringArray(formValues[field.name]))
                        : valueToString(formValues[field.name] ?? '')
                    : undefined
            }
            className={field.span_full ? 'col-span-full' : ''}
        >
            {!selfLabeled && (
                <LabelTag
                    id={`${fieldId}-label`}
                    htmlFor={LabelTag === 'label' ? fieldId : undefined}
                    className={FIELD_LABEL_CLASS}
                >
                    <bdi>{tLabel(field.label)}</bdi>
                    {field.required && <span className="ms-1 text-rose-500">*</span>}
                    {field.not_editable && (
                        <span className="ms-2 text-[10px] font-medium uppercase tracking-wide text-slate-500 dark:text-slate-400">
                            {t('readOnlyField')}
                        </span>
                    )}
                </LabelTag>
            )}
            {fieldAddon ? fieldAddon(field.name) : null}

            <fieldset
                disabled={field.not_editable || field.disabled}
                className={`m-0 min-w-0 border-0 p-0 ${field.not_editable ? 'opacity-70' : ''}`}
            >
                {field.type === 'checkbox' ? (
                    <CheckboxField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        checked={parseBoolValue(formValues[field.name])}
                        onChange={(val) => onChange(field.name, val)}
                        tLabel={tLabel}
                    />
                ) : field.type === 'toggle' ? (
                    <ToggleField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        checked={parseBoolValue(formValues[field.name])}
                        onChange={(val) => onChange(field.name, val)}
                        tLabel={tLabel}
                    />
                ) : field.type === 'checkbox_list' ? (
                    <CheckboxListField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={formValues[field.name]}
                        onChange={(vals) => onChange(field.name, vals)}
                        tLabel={tLabel}
                    />
                ) : field.type === 'radio' ? (
                    <RadioField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={valueToString(formValues[field.name] ?? '')}
                        onChange={(val) => onChange(field.name, val)}
                        tLabel={tLabel}
                    />
                ) : field.type === 'toggle_buttons' ? (
                    <ToggleButtonsField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={formValues[field.name]}
                        onChange={(val) => onChange(field.name, val)}
                        tLabel={tLabel}
                    />
                ) : field.type === 'slider' ? (
                    <SliderField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={formValues[field.name]}
                        onChange={(val) => onChange(field.name, val)}
                    />
                ) : field.type === 'color' ? (
                    <ColorPickerField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        value={valueToString(formValues[field.name] ?? '#06b6d4')}
                        onChange={(val) => onChange(field.name, val)}
                    />
                ) : field.type === 'file_upload' ? (
                    <FileUploadField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={formValues[field.name]}
                        onChange={(val) => onChange(field.name, val)}
                        prefix={prefix}
                    />
                ) : field.type === 'media' ? (
                    <MediaLibraryField
                        id={fieldId}
                        field={field}
                        value={formValues[field.name]}
                        onChange={(items) => onChange(field.name, items)}
                        prefix={prefix}
                        resourceSlug={resourceSlug}
                    />
                ) : field.type === 'rich_editor' ? (
                    <RichEditorField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        value={valueToString(formValues[field.name] ?? '')}
                        onChange={(html) => onChange(field.name, html)}
                    />
                ) : field.type === 'markdown_editor' ? (
                    <MarkdownEditorField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={valueToString(formValues[field.name] ?? '')}
                        onChange={(val) => onChange(field.name, val)}
                    />
                ) : field.type === 'builder' ? (
                    <BuilderField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={formValues[field.name]}
                        onChange={(items) => onChange(field.name, items)}
                        t={t}
                        tLabel={tLabel}
                    />
                ) : field.type === 'tags' ? (
                    <TagsInputField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={formValues[field.name]}
                        onChange={(tags) => onChange(field.name, tags)}
                        prefix={prefix}
                    />
                ) : field.type === 'key_value' ? (
                    <KeyValueField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={formValues[field.name]}
                        onChange={(obj) => onChange(field.name, obj)}
                    />
                ) : field.type === 'permission_matrix' ? (
                    <PermissionMatrixField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        value={formValues[field.name]}
                        options={field.options}
                        disabled={field.disabled || field.read_only || field.not_editable}
                        onChange={(val) => onChange(field.name, val)}
                    />
                ) : field.type === 'code_editor' ? (
                    <CodeEditorField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={formValues[field.name]}
                        onChange={(val) => onChange(field.name, val)}
                    />
                ) : field.type === 'repeater' ? (
                    <RepeaterField
                        id={fieldId}
                        labelId={`${fieldId}-label`}
                        field={field}
                        value={formValues[field.name]}
                        formErrors={formErrors}
                        onChange={(items) => onChange(field.name, items)}
                        t={t}
                        tLabel={tLabel}
                    />
                ) : field.type === 'custom' ? (
                    CustomComp ? (
                        <CustomComp
                            id={fieldId}
                            labelId={`${fieldId}-label`}
                            field={field}
                            value={formValues[field.name]}
                            onChange={(val) => onChange(field.name, val)}
                            error={formErrors[field.name]}
                            formValues={formValues}
                            t={t}
                            tLabel={tLabel}
                        />
                    ) : (
                        <div
                            data-asaka-custom-missing
                            className="rounded-lg border border-dashed border-amber-300 bg-amber-50/70 px-3 py-2 text-xs text-amber-800 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-200"
                        >
                            {t('customFieldMissing', { name: field.custom_component || '(unset)' })}
                        </div>
                    )
                ) : field.type === 'select' || field.type === 'belongs_to' ? (
                    <div className={canCreateOption ? 'flex items-center gap-1.5' : undefined}>
                        <div className={canCreateOption ? 'min-w-0 flex-1' : undefined}>
                            {field.multiple ? (
                                <MultiSelectField
                                    id={fieldId}
                                    labelId={`${fieldId}-label`}
                                    field={field}
                                    options={selectOptions}
                                    value={formValues[field.name]}
                                    onChange={(vals) => onChange(field.name, vals)}
                                    t={t}
                                    tLabel={tLabel}
                                />
                            ) : field.searchable || asyncEndpoint ? (
                                <SearchableSelect
                                    id={fieldId}
                                    labelId={`${fieldId}-label`}
                                    field={field}
                                    options={selectOptions}
                                    value={valueToString(formValues[field.name] ?? '')}
                                    onChange={(val) => onChange(field.name, val)}
                                    t={t}
                                    tLabel={tLabel}
                                    asyncEndpoint={asyncEndpoint}
                                />
                            ) : (
                                <select
                                    id={fieldId}
                                    name={field.name}
                                    aria-invalid={formErrors[field.name] ? true : undefined}
                                    required={field.required}
                                    value={valueToString(formValues[field.name] ?? '')}
                                    onChange={(e) => onChange(field.name, e.target.value)}
                                    className={FIELD_INPUT_CLASS}
                                >
                                    {field.type === 'belongs_to' && (
                                        <option value="">
                                            {t('selectPlaceholder', { label: tLabel(field.label) })}
                                        </option>
                                    )}
                                    {selectOptions.map((opt) => (
                                        <option key={opt.value} value={opt.value}>
                                            {field.type === 'select' ? tLabel(opt.label) : opt.label}
                                        </option>
                                    ))}
                                </select>
                            )}
                        </div>
                        {canCreateOption && (
                            <button
                                type="button"
                                onClick={() => setCreateModalOpen(true)}
                                title={t('newRecord', { label: tLabel(field.label) })}
                                className="inline-flex h-[38px] w-[38px] shrink-0 items-center justify-center rounded-lg border border-slate-300 bg-white text-slate-600 transition hover:border-cyan-500 hover:bg-cyan-50 hover:text-cyan-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:border-cyan-500 dark:hover:bg-slate-700"
                            >
                                <Plus className="h-4 w-4" />
                            </button>
                        )}
                        {createModalOpen && canCreateOption && resourceSlug && (
                            <CreateOptionModal
                                field={field}
                                prefix={prefix}
                                resourceSlug={resourceSlug}
                                relationOptions={relationOptions}
                                t={t}
                                tLabel={tLabel}
                                onCreated={(opt) => {
                                    setExtraOptions((prev) =>
                                        prev.some((p) => p.value === opt.value) ? prev : [...prev, opt],
                                    );
                                    if (field.multiple) {
                                        const cur = parseStringArray(formValues[field.name]);
                                        onChange(field.name, cur.includes(opt.value) ? cur : [...cur, opt.value]);
                                    } else {
                                        onChange(field.name, opt.value);
                                    }
                                }}
                                onClose={() => setCreateModalOpen(false)}
                            />
                        )}
                    </div>
                ) : field.type === 'textarea' ? (
                    <textarea
                        id={fieldId}
                        name={field.name}
                        aria-invalid={formErrors[field.name] ? true : undefined}
                        readOnly={field.read_only}
                        rows={3}
                        minLength={field.min}
                        maxLength={field.max}
                        required={field.required}
                        value={valueToString(formValues[field.name] ?? '')}
                        placeholder={field.placeholder}
                        onChange={(e) => onChange(field.name, e.target.value)}
                        className={FIELD_INPUT_CLASS}
                    />
                ) : field.type === 'password' ? (
                    <PasswordInputField
                        invalid={Boolean(formErrors[field.name])}
                        id={fieldId}
                        field={field}
                        value={valueToString(formValues[field.name] ?? '')}
                        onChange={(val) => onChange(field.name, val)}
                    />
                ) : field.type === 'datetime' ? (
                    <input
                        id={fieldId}
                        name={field.name}
                        aria-invalid={formErrors[field.name] ? true : undefined}
                        readOnly={field.read_only}
                        type="datetime-local"
                        required={field.required}
                        value={normalizeDateTimeLocal(formValues[field.name])}
                        onChange={(e) => onChange(field.name, e.target.value)}
                        className={FIELD_INPUT_CLASS}
                    />
                ) : (
                    <input
                        id={fieldId}
                        name={field.name}
                        aria-invalid={formErrors[field.name] ? true : undefined}
                        readOnly={field.read_only}
                        type={field.type}
                        dir={field.type === 'email' || field.type === 'url' || field.type === 'tel' ? 'ltr' : undefined}
                        required={field.required}
                        min={field.type === 'number' ? field.min : undefined}
                        max={field.type === 'number' ? field.max : undefined}
                        minLength={['text', 'email', 'url', 'tel'].includes(field.type) ? field.min : undefined}
                        maxLength={['text', 'email', 'url', 'tel'].includes(field.type) ? field.max : undefined}
                        step={field.step}
                        placeholder={field.placeholder}
                        value={valueToString(formValues[field.name] ?? '')}
                        onChange={(e) => onChange(field.name, e.target.value)}
                        className={FIELD_INPUT_CLASS}
                    />
                )}
            </fieldset>

            {field.helper_text && !formErrors[field.name] && (
                <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
                    <bdi>{field.helper_text}</bdi>
                </p>
            )}

            {formErrors[field.name] && (
                <p data-asaka-error={field.name} className="mt-1 text-xs text-rose-600">
                    <bdi>{tLabel(formErrors[field.name])}</bdi>
                </p>
            )}
        </div>
    );
}

function WizardNodeView({
    node,
    formValues,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
    prefix,
    resourceSlug,
    fieldAddon,
}: Omit<InternalRendererProps, 'nodes'> & { node: SchemaNode }) {
    const steps = (node.children ?? []).filter((s) => isNodeVisible(s, formValues));
    const [activeStep, setActiveStep] = useState(0);
    if (steps.length === 0) return null;
    const current = steps[Math.min(activeStep, steps.length - 1)];

    return (
        <div
            data-asaka-wizard={schemaKey(node, 'wizard')}
            className="rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900"
        >
            <div className="flex flex-wrap items-center gap-2 border-b border-slate-200 bg-slate-50/70 px-4 py-3 dark:border-slate-800 dark:bg-slate-800/40">
                {steps.map((step, idx) => {
                    const isCurrent = idx === activeStep;
                    const isDone = idx < activeStep;
                    return (
                        <button
                            key={idx}
                            type="button"
                            onClick={() => setActiveStep(idx)}
                            className={`inline-flex items-center gap-2 rounded-lg px-3 py-1.5 text-xs font-semibold transition ${
                                isCurrent
                                    ? 'bg-cyan-700 text-white shadow-xs'
                                    : isDone
                                      ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                                      : 'text-slate-500 hover:bg-slate-200/70 dark:text-slate-400 dark:hover:bg-slate-800'
                            }`}
                        >
                            <span className="flex h-5 w-5 items-center justify-center rounded-full bg-black/10 text-[11px]">
                                {idx + 1}
                            </span>
                            <bdi>{tLabel(step.label || t('stepNumber', { n: idx + 1 }))}</bdi>
                        </button>
                    );
                })}
            </div>
            <div data-asaka-step={node.children?.indexOf(current)} className="p-5">
                {current.description && (
                    <p className="mb-4 text-xs text-slate-500 dark:text-slate-400">
                        <bdi>{tLabel(current.description)}</bdi>
                    </p>
                )}
                <div className={gridColsClass(current.columns ?? 2)}>
                    {(current.children ?? []).map((child, idx) => (
                        <SchemaNodeView
                            key={child.field?.name || child.label || `wiz-${idx}`}
                            node={child}
                            formValues={formValues}
                            formErrors={formErrors}
                            relationOptions={relationOptions}
                            onChange={onChange}
                            t={t}
                            tLabel={tLabel}
                            prefix={prefix}
                            resourceSlug={resourceSlug}
                            fieldAddon={fieldAddon}
                        />
                    ))}
                </div>
            </div>
            <div className="flex items-center justify-between border-t border-slate-200 px-5 py-3 dark:border-slate-800">
                <button
                    type="button"
                    data-asaka-wizard-previous
                    disabled={activeStep === 0}
                    onClick={() => setActiveStep((s) => Math.max(0, s - 1))}
                    className="rounded-lg border border-slate-300 px-3 py-1.5 text-xs font-semibold text-slate-700 disabled:opacity-40 dark:border-slate-700 dark:text-slate-200"
                >
                    {t('previous')}
                </button>
                <span className="text-xs text-slate-500 dark:text-slate-400">
                    {t('stepOf', { step: activeStep + 1, total: steps.length })}
                </span>
                <button
                    type="button"
                    data-asaka-wizard-next
                    disabled={activeStep >= steps.length - 1}
                    onClick={() => setActiveStep((s) => Math.min(steps.length - 1, s + 1))}
                    className="rounded-lg bg-slate-900 px-3 py-1.5 text-xs font-semibold text-white disabled:opacity-40 dark:bg-cyan-700"
                >
                    {t('next')}
                </button>
            </div>
        </div>
    );
}

function CollapsibleSectionNodeView({
    node,
    formValues,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
    prefix,
    resourceSlug,
    fieldAddon,
}: Omit<InternalRendererProps, 'nodes'> & { node: SchemaNode }) {
    const [collapsed, setCollapsed] = useState(Boolean(node.collapsed));
    const sectionSave = useContext(SectionSaveContext);
    const children = (node.children ?? []).filter((child) => isNodeVisible(child, formValues));
    if (children.length === 1 && children[0].kind === 'assistant') {
        return (
            <AssistantSectionContext.Provider value={null}>
                <AssistantChat label={children[0].label} />
            </AssistantSectionContext.Provider>
        );
    }
    return (
        <div className="rounded-xl border border-slate-200 bg-slate-50/50 p-4 dark:border-slate-800 dark:bg-slate-900/40">
            {(node.label || node.description) && (
                <div
                    onClick={() => node.collapsible && setCollapsed((c) => !c)}
                    className={`focus-visible:ring-2 focus-visible:ring-cyan-500 flex items-center justify-between border-b border-slate-200 pb-2 dark:border-slate-800 ${
                        collapsed ? '' : 'mb-3.5'
                    } ${node.collapsible ? 'cursor-pointer select-none' : ''}`}
                >
                    <div>
                        {(node.label || node.collapsible) && (
                            <h3 className="text-xs font-semibold tracking-wider text-slate-600 uppercase dark:text-slate-300">
                                {node.collapsible ? (
                                    <button
                                        type="button"
                                        aria-expanded={!collapsed}
                                        onClick={(e) => {
                                            e.stopPropagation();
                                            setCollapsed((c) => !c);
                                        }}
                                        className="text-start focus-visible:ring-2 focus-visible:ring-cyan-500"
                                    >
                                        <bdi>{tLabel(node.label || node.description || '')}</bdi>
                                    </button>
                                ) : (
                                    <bdi>{tLabel(node.label || '')}</bdi>
                                )}
                            </h3>
                        )}
                        {node.description && (!node.collapsible || node.label) && (
                            <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                                <bdi>{tLabel(node.description)}</bdi>
                            </p>
                        )}
                    </div>
                    {node.collapsible &&
                        (collapsed ? (
                            <ChevronRight className="h-4 w-4 text-slate-500 rtl:rotate-180 dark:text-slate-400" />
                        ) : (
                            <ChevronDown className="h-4 w-4 text-slate-500 dark:text-slate-400" />
                        ))}
                </div>
            )}
            {!collapsed && (
                <AssistantSectionContext.Provider value={{ label: node.label }}>
                    <div className={gridColsClass(node.columns)}>
                        {children.map((child, idx) => (
                            <SchemaNodeView
                                key={child.field?.name || child.label || `sec-child-${idx}`}
                                node={child}
                                formValues={formValues}
                                formErrors={formErrors}
                                relationOptions={relationOptions}
                                onChange={onChange}
                                t={t}
                                tLabel={tLabel}
                                prefix={prefix}
                                resourceSlug={resourceSlug}
                                fieldAddon={fieldAddon}
                            />
                        ))}
                    </div>
                </AssistantSectionContext.Provider>
            )}
            {!collapsed && sectionSave && node.save_button && node.key && (
                <div className="mt-4 flex justify-end border-t border-slate-200 pt-3 dark:border-slate-800">
                    <button
                        type="button"
                        disabled={sectionSave.saving !== null}
                        onClick={() => sectionSave.save(node)}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-cyan-600 bg-white px-3.5 py-1.5 text-xs font-semibold text-cyan-700 hover:bg-cyan-50 disabled:opacity-50 dark:border-cyan-500 dark:bg-slate-900 dark:text-cyan-300 dark:hover:bg-slate-800"
                    >
                        {sectionSave.saving === node.key ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                            <Save className="h-3.5 w-3.5" />
                        )}
                        {t('saveSection')}
                    </button>
                </div>
            )}
        </div>
    );
}

function SchemaNodeView({
    node,
    formValues,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
    prefix,
    resourceSlug,
    fieldAddon,
}: Omit<InternalRendererProps, 'nodes'> & { node: SchemaNode }) {
    if (isHiddenSchemaComponent(node)) {
        return <div data-asaka-hidden-placeholder={node.key} hidden />;
    }
    if (!isNodeVisible(node, formValues)) {
        return null;
    }

    switch (node.kind) {
        case 'assistant':
            return <AssistantChat label={node.label} />;
        case 'tabs':
            return (
                <TabsNodeView
                    node={node}
                    formValues={formValues}
                    formErrors={formErrors}
                    relationOptions={relationOptions}
                    onChange={onChange}
                    t={t}
                    tLabel={tLabel}
                    prefix={prefix}
                    resourceSlug={resourceSlug}
                    fieldAddon={fieldAddon}
                />
            );

        case 'tab':
            return (
                <div className="flex flex-col gap-[var(--asaka-field-gap,16px)]">
                    {(node.children ?? []).map((child, idx) => (
                        <SchemaNodeView
                            key={child.field?.name || child.label || `tab-item-${idx}`}
                            node={child}
                            formValues={formValues}
                            formErrors={formErrors}
                            relationOptions={relationOptions}
                            onChange={onChange}
                            t={t}
                            tLabel={tLabel}
                            prefix={prefix}
                            resourceSlug={resourceSlug}
                            fieldAddon={fieldAddon}
                        />
                    ))}
                </div>
            );

        case 'wizard':
            return (
                <WizardNodeView
                    node={node}
                    formValues={formValues}
                    formErrors={formErrors}
                    relationOptions={relationOptions}
                    onChange={onChange}
                    t={t}
                    tLabel={tLabel}
                    prefix={prefix}
                    resourceSlug={resourceSlug}
                    fieldAddon={fieldAddon}
                />
            );

        case 'section':
            return (
                <CollapsibleSectionNodeView
                    node={node}
                    formValues={formValues}
                    formErrors={formErrors}
                    relationOptions={relationOptions}
                    onChange={onChange}
                    t={t}
                    tLabel={tLabel}
                    prefix={prefix}
                    resourceSlug={resourceSlug}
                    fieldAddon={fieldAddon}
                />
            );

        case 'fieldset':
            return (
                <fieldset className="col-span-full rounded-xl border border-slate-200 p-4 dark:border-slate-700">
                    {node.label && (
                        <legend className="px-2 text-xs font-semibold text-slate-600 dark:text-slate-300">
                            <bdi>{tLabel(node.label)}</bdi>
                        </legend>
                    )}
                    <div className={gridColsClass(node.columns ?? 2)}>
                        {(node.children ?? []).map((child, idx) => (
                            <SchemaNodeView
                                key={child.field?.name || child.label || `fs-child-${idx}`}
                                node={child}
                                formValues={formValues}
                                formErrors={formErrors}
                                relationOptions={relationOptions}
                                onChange={onChange}
                                t={t}
                                tLabel={tLabel}
                                prefix={prefix}
                                resourceSlug={resourceSlug}
                                fieldAddon={fieldAddon}
                            />
                        ))}
                    </div>
                </fieldset>
            );

        case 'split':
            return (
                <div className="col-span-full grid grid-cols-1 gap-[var(--asaka-field-gap,16px)] lg:grid-cols-3">
                    {(node.children ?? []).map((child, idx) => (
                        <div key={idx} className={idx === 0 ? 'lg:col-span-2' : 'lg:col-span-1'}>
                            <SchemaNodeView
                                node={child}
                                formValues={formValues}
                                formErrors={formErrors}
                                relationOptions={relationOptions}
                                onChange={onChange}
                                t={t}
                                tLabel={tLabel}
                                prefix={prefix}
                                resourceSlug={resourceSlug}
                                fieldAddon={fieldAddon}
                            />
                        </div>
                    ))}
                </div>
            );

        case 'callout': {
            const toneMap: Record<string, string> = {
                success:
                    'border-emerald-500/30 bg-emerald-50/70 text-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-200',
                warning: 'border-amber-500/30 bg-amber-50/70 text-amber-900 dark:bg-amber-950/30 dark:text-amber-200',
                danger: 'border-rose-500/30 bg-rose-50/70 text-rose-900 dark:bg-rose-950/30 dark:text-rose-200',
                info: 'border-sky-500/30 bg-sky-50/70 text-sky-900 dark:bg-sky-950/30 dark:text-sky-200',
            };
            return (
                <div
                    className={`col-span-full rounded-xl border px-4 py-3 text-xs ${toneMap[node.tone || 'info'] ?? toneMap.info}`}
                >
                    {node.label && (
                        <p className="font-semibold">
                            <bdi>{tLabel(node.label)}</bdi>
                        </p>
                    )}
                    {node.content && (
                        <p className="mt-0.5 opacity-90">
                            <bdi>{node.content}</bdi>
                        </p>
                    )}
                </div>
            );
        }

        case 'placeholder':
            return (
                <div>
                    {node.label && (
                        <p className="mb-1 text-xs font-semibold text-slate-500 dark:text-slate-400">
                            <bdi>{tLabel(node.label)}</bdi>
                        </p>
                    )}
                    <p className="text-sm text-slate-800 dark:text-slate-200">
                        <bdi>{node.content || '—'}</bdi>
                    </p>
                </div>
            );

        case 'grid':
            return (
                <div className={gridColsClass(node.columns ?? 2)}>
                    {(node.children ?? []).map((child, idx) => (
                        <SchemaNodeView
                            key={child.field?.name || child.label || `grid-child-${idx}`}
                            node={child}
                            formValues={formValues}
                            formErrors={formErrors}
                            relationOptions={relationOptions}
                            onChange={onChange}
                            t={t}
                            tLabel={tLabel}
                            prefix={prefix}
                            resourceSlug={resourceSlug}
                            fieldAddon={fieldAddon}
                        />
                    ))}
                </div>
            );

        case 'field': {
            if (!node.field) return null;
            const dynamicRequired =
                node.field.required ||
                Boolean(node.required_when && evaluateCondition(node.required_when, formValues)) ||
                Boolean(node.required_expr && evaluateExpressionBool(node.required_expr, formValues)) ||
                Boolean(node.field.required_expr && evaluateExpressionBool(node.field.required_expr, formValues));
            const dynamicDisabled =
                Boolean(node.field.disabled) ||
                Boolean(node.disabled_when && evaluateCondition(node.disabled_when, formValues)) ||
                Boolean(node.disabled_expr && evaluateExpressionBool(node.disabled_expr, formValues)) ||
                Boolean(node.field.disabled_expr && evaluateExpressionBool(node.field.disabled_expr, formValues));
            const labelExpr = node.label_expr ?? node.field.label_expr;
            const dynamicLabel = labelExpr
                ? evaluateExpressionString(labelExpr, formValues) || node.field.label
                : node.field.label;
            return (
                <FieldNodeView
                    field={{
                        ...node.field,
                        label: dynamicLabel,
                        required: dynamicRequired,
                        disabled: dynamicDisabled,
                    }}
                    formValues={formValues}
                    formErrors={formErrors}
                    relationOptions={relationOptions}
                    onChange={onChange}
                    t={t}
                    tLabel={tLabel}
                    prefix={prefix}
                    resourceSlug={resourceSlug}
                    fieldAddon={fieldAddon}
                />
            );
        }

        default:
            return null;
    }
}

export function SchemaRenderer({
    nodes,
    formValues,
    formData,
    formErrors,
    relationOptions,
    onChange,
    t,
    tLabel,
    prefix = '/admin',
    resourceSlug,
    uploadEndpoint,
}: RendererProps) {
    const resolvedValues = formValues ?? formData ?? {};
    const i18n = useI18n();
    const collabCtx = useContext(CollabContext);
    const resolvedT = t ?? i18n.t;
    const resolvedTLabel = tLabel ?? i18n.tLabel;
    const resolvedPrefix = uploadEndpoint ? uploadEndpoint.replace(/\/upload$/, '') : prefix;
    const fieldAddon = collabCtx
        ? (fieldName: string) => <FieldCollaborationBadges fieldName={fieldName} emptyLabel={resolvedT('emptyValue')} />
        : undefined;

    return (
        <div
            onFocusCapture={
                collabCtx
                    ? (e) => {
                          const f = (e.target as HTMLElement | null)
                              ?.closest?.('[data-asaka-field]')
                              ?.getAttribute('data-asaka-field');
                          if (f) collabCtx.onFieldFocus(f);
                      }
                    : undefined
            }
            onBlurCapture={
                collabCtx
                    ? (e) => {
                          const wrap = (e.target as HTMLElement | null)?.closest?.('[data-asaka-field]');
                          const f = wrap?.getAttribute('data-asaka-field');
                          if (f && !wrap?.contains(e.relatedTarget as Node | null)) {
                              collabCtx.onFieldBlur(f);
                          }
                      }
                    : undefined
            }
            className="flex flex-col gap-[var(--asaka-field-gap,16px)]"
        >
            {nodes.map((node, idx) => (
                <SchemaNodeView
                    key={node.field?.name || node.label || `root-${idx}`}
                    node={node}
                    formValues={resolvedValues}
                    formErrors={formErrors}
                    relationOptions={relationOptions}
                    onChange={onChange}
                    t={resolvedT}
                    tLabel={resolvedTLabel}
                    prefix={resolvedPrefix}
                    resourceSlug={resourceSlug}
                    fieldAddon={fieldAddon}
                />
            ))}
        </div>
    );
}

export default SchemaRenderer;
