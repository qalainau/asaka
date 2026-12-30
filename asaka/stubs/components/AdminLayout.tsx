import SecurityNotice from '@/components/SecurityNotice';
import AssistantChat from '@/components/AssistantChat';
import { Link, router } from '@inertiajs/react';
import {
    Activity,
    BookOpen,
    Building2,
    Check,
    ChevronDown,
    ChevronRight,
    Compass,
    Copy,
    FileText,
    FolderKanban,
    LayoutDashboard,
    LogOut,
    Menu,
    Moon,
    Package,
    Palette,
    PanelLeftClose,
    PanelLeftOpen,
    Plus,
    RotateCcw,
    Search,
    Settings,
    ShoppingCart,
    Sliders,
    Sparkles,
    Sun,
    User,
    Users,
    X,
} from 'lucide-react';
import { Fragment, type ReactNode, useEffect, useMemo, useRef, useState } from 'react';

import { useAccountSubmit } from '@/pages/Admin/Auth/AccountForm';

import GlobalSearchModal from '@/components/GlobalSearchModal';
import { type AsakaNotification, NotificationBell, ToastStack } from '@/components/NotificationCenter';
import ProductTour, { type PanelTourMeta } from '@/components/ProductTour';
import { isRTLLocale, registerPanelI18n, useI18n } from '@/lib/i18n';
import { useDialogFocus, usePopoverFocus } from '@/lib/useDialogFocus';
import { asakaHeaders } from '@/lib/csrf';

export type NavItemDef = {
    slug: string;
    label: string;
    icon?: string;
    group?: string;
    count?: number;
    badge?: string;
    badge_color?: string;
    cluster?: string;
    kind?: 'resource' | 'page' | string;
};

export type PanelThemeMeta = {
    field_gap_px?: number;
    field_padding_x_px?: number;
    field_padding_y_px?: number;
    field_font_size_px?: number;
    label_font_size_px?: number;
    field_radius_px?: number;
    table_cell_padding_x_px?: number;
    table_cell_padding_y_px?: number;
    table_font_size_px?: number;
    table_header_font_size_px?: number;
    table_radius_px?: number;
    grid_gap_x_px?: number;
    grid_gap_y_px?: number;
};

type FormThemeTokens = {
    fieldGap: number;
    fieldPaddingX: number;
    fieldPaddingY: number;
    fieldFontSize: number;
    labelFontSize: number;
    fieldRadius: number;
};

type TableThemeTokens = {
    tableCellPaddingX: number;
    tableCellPaddingY: number;
    tableFontSize: number;
    tableHeaderFontSize: number;
    tableRadius: number;
};

type GridThemeTokens = {
    gridGapX: number;
    gridGapY: number;
};

type ThemeTokens = FormThemeTokens &
    TableThemeTokens &
    GridThemeTokens & {
        tableLinked: boolean;
        gridLinked: boolean;
    };

const DEFAULT_FORM_TOKENS: FormThemeTokens = {
    fieldGap: 16,
    fieldPaddingX: 12,
    fieldPaddingY: 8,
    fieldFontSize: 14,
    labelFontSize: 12,
    fieldRadius: 8,
};

function tableFromForm(f: FormThemeTokens): TableThemeTokens {
    return {
        tableCellPaddingX: f.fieldPaddingX,
        tableCellPaddingY: f.fieldPaddingY,
        tableFontSize: f.fieldFontSize,
        tableHeaderFontSize: f.labelFontSize,
        tableRadius: f.fieldRadius,
    };
}

function gridFromForm(f: FormThemeTokens): GridThemeTokens {
    return {
        gridGapX: f.fieldGap,
        gridGapY: f.fieldGap,
    };
}

const THEME_PRESETS: Record<'compact' | 'default' | 'comfortable', FormThemeTokens> = {
    compact: {
        fieldGap: 10,
        fieldPaddingX: 10,
        fieldPaddingY: 5,
        fieldFontSize: 13,
        labelFontSize: 11,
        fieldRadius: 6,
    },
    default: DEFAULT_FORM_TOKENS,
    comfortable: {
        fieldGap: 22,
        fieldPaddingX: 16,
        fieldPaddingY: 11,
        fieldFontSize: 15,
        labelFontSize: 13,
        fieldRadius: 12,
    },
};

const FORM_THEME_SLIDERS: { key: keyof FormThemeTokens; labelKey: string; min: number; max: number }[] = [
    { key: 'fieldGap', labelKey: 'themeFieldGap', min: 4, max: 48 },
    { key: 'fieldPaddingX', labelKey: 'themeFieldPaddingX', min: 4, max: 24 },
    { key: 'fieldPaddingY', labelKey: 'themeFieldPaddingY', min: 2, max: 18 },
    { key: 'fieldFontSize', labelKey: 'themeFieldFontSize', min: 11, max: 20 },
    { key: 'labelFontSize', labelKey: 'themeLabelFontSize', min: 10, max: 16 },
    { key: 'fieldRadius', labelKey: 'themeFieldRadius', min: 0, max: 20 },
];

const TABLE_THEME_SLIDERS: { key: keyof TableThemeTokens; labelKey: string; min: number; max: number }[] = [
    { key: 'tableCellPaddingX', labelKey: 'themeFieldPaddingX', min: 4, max: 24 },
    { key: 'tableCellPaddingY', labelKey: 'themeFieldPaddingY', min: 2, max: 18 },
    { key: 'tableFontSize', labelKey: 'themeFieldFontSize', min: 11, max: 20 },
    { key: 'tableHeaderFontSize', labelKey: 'themeTableHeaderSize', min: 10, max: 16 },
    { key: 'tableRadius', labelKey: 'themeFieldRadius', min: 0, max: 20 },
];

const GRID_THEME_SLIDERS: { key: keyof GridThemeTokens; labelKey: string; min: number; max: number }[] = [
    { key: 'gridGapX', labelKey: 'themeGridGapX', min: 4, max: 48 },
    { key: 'gridGapY', labelKey: 'themeGridGapY', min: 4, max: 48 },
];

function clampNum(v: unknown, min: number, max: number, fallback: number): number {
    if (typeof v !== 'number' || !Number.isFinite(v)) return fallback;
    return Math.min(max, Math.max(min, Math.round(v)));
}

function resolvePanelThemeTokens(meta?: PanelThemeMeta): ThemeTokens {
    const form: FormThemeTokens = {
        fieldGap: clampNum(meta?.field_gap_px, 4, 48, DEFAULT_FORM_TOKENS.fieldGap),
        fieldPaddingX: clampNum(meta?.field_padding_x_px, 4, 24, DEFAULT_FORM_TOKENS.fieldPaddingX),
        fieldPaddingY: clampNum(meta?.field_padding_y_px, 2, 18, DEFAULT_FORM_TOKENS.fieldPaddingY),
        fieldFontSize: clampNum(meta?.field_font_size_px, 11, 20, DEFAULT_FORM_TOKENS.fieldFontSize),
        labelFontSize: clampNum(meta?.label_font_size_px, 10, 16, DEFAULT_FORM_TOKENS.labelFontSize),
        fieldRadius: clampNum(meta?.field_radius_px, 0, 20, DEFAULT_FORM_TOKENS.fieldRadius),
    };
    const inherited = tableFromForm(form);
    const hasTableOverride =
        meta?.table_cell_padding_x_px !== undefined ||
        meta?.table_cell_padding_y_px !== undefined ||
        meta?.table_font_size_px !== undefined ||
        meta?.table_header_font_size_px !== undefined ||
        meta?.table_radius_px !== undefined;
    const inheritedGrid = gridFromForm(form);
    const hasGridOverride = meta?.grid_gap_x_px !== undefined || meta?.grid_gap_y_px !== undefined;
    return {
        ...form,
        tableLinked: !hasTableOverride,
        tableCellPaddingX: clampNum(meta?.table_cell_padding_x_px, 4, 24, inherited.tableCellPaddingX),
        tableCellPaddingY: clampNum(meta?.table_cell_padding_y_px, 2, 18, inherited.tableCellPaddingY),
        tableFontSize: clampNum(meta?.table_font_size_px, 11, 20, inherited.tableFontSize),
        tableHeaderFontSize: clampNum(meta?.table_header_font_size_px, 10, 16, inherited.tableHeaderFontSize),
        tableRadius: clampNum(meta?.table_radius_px, 0, 20, inherited.tableRadius),
        gridLinked: !hasGridOverride,
        gridGapX: clampNum(meta?.grid_gap_x_px, 4, 48, inheritedGrid.gridGapX),
        gridGapY: clampNum(meta?.grid_gap_y_px, 4, 48, inheritedGrid.gridGapY),
    };
}

function formTokensEqual(a: FormThemeTokens, b: FormThemeTokens): boolean {
    return (
        a.fieldGap === b.fieldGap &&
        a.fieldPaddingX === b.fieldPaddingX &&
        a.fieldPaddingY === b.fieldPaddingY &&
        a.fieldFontSize === b.fieldFontSize &&
        a.labelFontSize === b.labelFontSize &&
        a.fieldRadius === b.fieldRadius
    );
}

function tableTokensEqual(a: TableThemeTokens, b: TableThemeTokens): boolean {
    return (
        a.tableCellPaddingX === b.tableCellPaddingX &&
        a.tableCellPaddingY === b.tableCellPaddingY &&
        a.tableFontSize === b.tableFontSize &&
        a.tableHeaderFontSize === b.tableHeaderFontSize &&
        a.tableRadius === b.tableRadius
    );
}

function gridTokensEqual(a: GridThemeTokens, b: GridThemeTokens): boolean {
    return a.gridGapX === b.gridGapX && a.gridGapY === b.gridGapY;
}

function effectiveTableTokens(tokens: ThemeTokens): TableThemeTokens {
    if (tokens.tableLinked) {
        return tableFromForm(tokens);
    }
    return {
        tableCellPaddingX: tokens.tableCellPaddingX,
        tableCellPaddingY: tokens.tableCellPaddingY,
        tableFontSize: tokens.tableFontSize,
        tableHeaderFontSize: tokens.tableHeaderFontSize,
        tableRadius: tokens.tableRadius,
    };
}

function effectiveGridTokens(tokens: ThemeTokens): GridThemeTokens {
    if (tokens.gridLinked) {
        return gridFromForm(tokens);
    }
    return {
        gridGapX: tokens.gridGapX,
        gridGapY: tokens.gridGapY,
    };
}

function applyThemeTokensToRoot(tokens: ThemeTokens): void {
    const root = document.documentElement.style;
    root.setProperty('--asaka-field-gap', `${tokens.fieldGap}px`);
    root.setProperty('--asaka-field-px', `${tokens.fieldPaddingX}px`);
    root.setProperty('--asaka-field-py', `${tokens.fieldPaddingY}px`);
    root.setProperty('--asaka-field-font-size', `${tokens.fieldFontSize}px`);
    root.setProperty('--asaka-label-font-size', `${tokens.labelFontSize}px`);
    root.setProperty('--asaka-field-radius', `${tokens.fieldRadius}px`);
    const tbl = effectiveTableTokens(tokens);
    root.setProperty('--asaka-table-px', `${tbl.tableCellPaddingX}px`);
    root.setProperty('--asaka-table-py', `${tbl.tableCellPaddingY}px`);
    root.setProperty('--asaka-table-font-size', `${tbl.tableFontSize}px`);
    root.setProperty('--asaka-table-header-font-size', `${tbl.tableHeaderFontSize}px`);
    root.setProperty('--asaka-table-radius', `${tbl.tableRadius}px`);
    const grd = effectiveGridTokens(tokens);
    root.setProperty('--asaka-grid-gap-x', `${grd.gridGapX}px`);
    root.setProperty('--asaka-grid-gap-y', `${grd.gridGapY}px`);
}

export type PanelMeta = {
    id?: string;
    title: string;
    prefix: string;
    /** Text before the server time badge; servers on other runtimes send their own (default "Go + PG"). */
    server_label?: string;
    primary_color?: string;
    theme?: PanelThemeMeta;
    dir?: 'ltr' | 'rtl' | string;
    locale?: string;
    available_locales?: string[];
    content_locales?: string[];
    user_dashboards?: boolean;
    translations?: Record<string, Record<string, string>>;
    label_translations?: Record<string, Record<string, string>>;
    brand_logo?: string;
    top_navigation?: boolean;
    collapsible_nav_groups?: boolean;
    auth_enabled?: boolean;
    logout_url?: string;
    profile_enabled?: boolean;
    clusters?: { slug: string; label: string; icon?: string; description?: string; group?: string }[];
    sibling_panels?: { id: string; title: string; prefix: string; color?: string }[];
    user?: { id: number | string; name: string; email: string; role?: string } | null;
    tenancy?: {
        label: string;
        current_id: string;
        tenants: { id: string; name: string; slug?: string }[];
        can_create?: boolean;
    } | null;
    collaboration?: {
        presence?: boolean;
        comments?: boolean;
        live_fields?: boolean;
        viewer?: { id: string; name: string; avatar?: string };
    } | null;
    tour?: PanelTourMeta | null;
};

const PRIMARY_ACCENT: Record<string, { bg: string; active: string; badge: string }> = {
    cyan: {
        bg: 'bg-cyan-700',
        active: 'bg-cyan-500/12 text-cyan-700 dark:text-cyan-300',
        badge: 'bg-cyan-500/15 text-cyan-800 dark:text-cyan-300',
    },
    indigo: {
        bg: 'bg-indigo-600',
        active: 'bg-indigo-500/12 text-indigo-700 dark:text-indigo-300',
        badge: 'bg-indigo-500/15 text-indigo-700 dark:text-indigo-300',
    },
    emerald: {
        bg: 'bg-emerald-700',
        active: 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300',
        badge: 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300',
    },
    amber: {
        bg: 'bg-amber-700',
        active: 'bg-amber-500/12 text-amber-800 dark:text-amber-300',
        badge: 'bg-amber-500/15 text-amber-800 dark:text-amber-300',
    },
    rose: {
        bg: 'bg-rose-600',
        active: 'bg-rose-500/12 text-rose-700 dark:text-rose-300',
        badge: 'bg-rose-500/15 text-rose-700 dark:text-rose-300',
    },
    violet: {
        bg: 'bg-violet-600',
        active: 'bg-violet-500/12 text-violet-700 dark:text-violet-300',
        badge: 'bg-violet-500/15 text-violet-700 dark:text-violet-300',
    },
    slate: {
        bg: 'bg-slate-800',
        active: 'bg-slate-500/15 text-slate-900 dark:text-slate-100',
        badge: 'bg-slate-500/15 text-slate-700 dark:text-slate-300',
    },
};

function NavIcon({ name }: { name?: string }) {
    switch (name) {
        case 'shopping-cart':
            return <ShoppingCart className="h-4 w-4 shrink-0" />;
        case 'building':
        case 'building-2':
            return <Building2 className="h-4 w-4 shrink-0" />;
        case 'users':
            return <Users className="h-4 w-4 shrink-0" />;
        case 'package':
            return <Package className="h-4 w-4 shrink-0" />;
        case 'activity':
            return <Activity className="h-4 w-4 shrink-0" />;
        case 'settings':
            return <Settings className="h-4 w-4 shrink-0" />;
        case 'sliders':
        case 'sliders-horizontal':
            return <Sliders className="h-4 w-4 shrink-0" />;
        case 'book-open':
            return <BookOpen className="h-4 w-4 shrink-0" />;
        case 'sparkles':
            return <Sparkles className="h-4 w-4 shrink-0" />;
        case 'folder':
            return <FolderKanban className="h-4 w-4 shrink-0" />;
        case 'file-text':
        default:
            return <FileText className="h-4 w-4 shrink-0" />;
    }
}

const THEME_COLOR_SWATCHES: { key: string; label: string; dot: string }[] = [
    { key: 'cyan', label: 'colorCyan', dot: 'bg-cyan-500' },
    { key: 'indigo', label: 'colorIndigo', dot: 'bg-indigo-500' },
    { key: 'emerald', label: 'colorEmerald', dot: 'bg-emerald-500' },
    { key: 'amber', label: 'colorAmber', dot: 'bg-amber-500' },
    { key: 'rose', label: 'colorRose', dot: 'bg-rose-500' },
    { key: 'violet', label: 'colorViolet', dot: 'bg-violet-500' },
    { key: 'slate', label: 'colorSlate', dot: 'bg-slate-700' },
];

export type AdminLayoutProps = {
    panel: PanelMeta;
    nav: NavItemDef[];
    activeSlug?: string;
    activeCluster?: string;
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
    headerLeft?: ReactNode;
    headerRight?: ReactNode;
    sidebarExtra?: ReactNode;
    sidebarFooterExtra?: ReactNode;
    children: ReactNode;
};

export default function AdminLayout({
    panel,
    nav,
    activeSlug,
    activeCluster,
    flash,
    notifications,
    headerLeft,
    headerRight,
    sidebarExtra,
    sidebarFooterExtra,
    children,
}: AdminLayoutProps) {
    const { lang, availableLocales, toggleLang, t, tLabel } = useI18n();
    const [dark, setDark] = useState(false);
    const [dir, setDir] = useState<'ltr' | 'rtl'>(panel.dir === 'rtl' ? 'rtl' : 'ltr');
    const [primaryColor, setPrimaryColor] = useState<string>(panel.primary_color || 'cyan');
    const [topNav, setTopNav] = useState<boolean>(Boolean(panel.top_navigation));
    const [themeTokens, setThemeTokens] = useState<ThemeTokens>(() => resolvePanelThemeTokens(panel.theme));
    const [themeTab, setThemeTab] = useState<'form' | 'table' | 'grid'>('form');
    const [snippetCopied, setSnippetCopied] = useState(false);
    const [themeMenuOpen, setThemeMenuOpen] = useState(false);
    const themeMenuRef = useRef<HTMLDivElement>(null);
    const [searchOpen, setSearchOpen] = useState(false);
    const [shortcutsOpen, setShortcutsOpen] = useState(false);
    const [tourReplaySignal, setTourReplaySignal] = useState(0);
    const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
    const [sidebarOpen, setSidebarOpen] = useState(true);
    const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>({});
    const [newTenantOpen, setNewTenantOpen] = useState(false);
    const [newTenantName, setNewTenantName] = useState('');
    const shortcutsRef = useDialogFocus(shortcutsOpen, () => setShortcutsOpen(false));
    const mobileRef = useDialogFocus(mobileMenuOpen, () => setMobileMenuOpen(false));
    const tenantDialogRef = useDialogFocus<HTMLFormElement>(newTenantOpen, () => setNewTenantOpen(false));
    const themeFocusRef = usePopoverFocus(themeMenuOpen, () => setThemeMenuOpen(false));
    const tenantCreate = useAccountSubmit(`${panel.prefix}/tenant/create`);
    const [tenantError, setTenantError] = useState('');

    const accent = PRIMARY_ACCENT[primaryColor] ?? PRIMARY_ACCENT.cyan;

    useEffect(() => {
        registerPanelI18n({
            prefix: panel.prefix,
            locale: panel.locale,
            available_locales: panel.available_locales,
            translations: panel.translations,
            label_translations: panel.label_translations,
        });
    }, [panel.prefix, panel.locale, panel.available_locales, panel.translations, panel.label_translations]);

    useEffect(() => {
        const stored = window.localStorage.getItem('asaka_theme');
        if (stored === 'dark' || (!stored && document.documentElement.classList.contains('dark'))) {
            document.documentElement.classList.add('dark');
            setDark(true);
        }
        const storedSidebar = window.localStorage.getItem('asaka_sidebar');
        if (storedSidebar === 'closed') {
            setSidebarOpen(false);
        }
        const storedColor = window.localStorage.getItem('asaka_primary_color');
        if (storedColor && PRIMARY_ACCENT[storedColor]) {
            setPrimaryColor(storedColor);
        } else {
            setPrimaryColor(panel.primary_color || 'cyan');
        }
        const storedTopNav = window.localStorage.getItem('asaka_top_nav');
        if (storedTopNav === 'true' || storedTopNav === 'false') {
            setTopNav(storedTopNav === 'true');
        } else {
            setTopNav(Boolean(panel.top_navigation));
        }
        const baseTokens = resolvePanelThemeTokens(panel.theme);
        let resolvedTokens = baseTokens;
        const storedTokens = window.localStorage.getItem('asaka_theme_tokens');
        if (storedTokens) {
            try {
                const parsed = JSON.parse(storedTokens) as Partial<ThemeTokens>;
                const form: FormThemeTokens = {
                    fieldGap: clampNum(parsed.fieldGap, 4, 48, baseTokens.fieldGap),
                    fieldPaddingX: clampNum(parsed.fieldPaddingX, 4, 24, baseTokens.fieldPaddingX),
                    fieldPaddingY: clampNum(parsed.fieldPaddingY, 2, 18, baseTokens.fieldPaddingY),
                    fieldFontSize: clampNum(parsed.fieldFontSize, 11, 20, baseTokens.fieldFontSize),
                    labelFontSize: clampNum(parsed.labelFontSize, 10, 16, baseTokens.labelFontSize),
                    fieldRadius: clampNum(parsed.fieldRadius, 0, 20, baseTokens.fieldRadius),
                };
                const inherited = tableFromForm(form);
                const linked = typeof parsed.tableLinked === 'boolean' ? parsed.tableLinked : baseTokens.tableLinked;
                const inheritedGrid = gridFromForm(form);
                const gridLinked = typeof parsed.gridLinked === 'boolean' ? parsed.gridLinked : baseTokens.gridLinked;
                resolvedTokens = {
                    ...form,
                    tableLinked: linked,
                    tableCellPaddingX: clampNum(
                        parsed.tableCellPaddingX,
                        4,
                        24,
                        linked ? inherited.tableCellPaddingX : baseTokens.tableCellPaddingX,
                    ),
                    tableCellPaddingY: clampNum(
                        parsed.tableCellPaddingY,
                        2,
                        18,
                        linked ? inherited.tableCellPaddingY : baseTokens.tableCellPaddingY,
                    ),
                    tableFontSize: clampNum(
                        parsed.tableFontSize,
                        11,
                        20,
                        linked ? inherited.tableFontSize : baseTokens.tableFontSize,
                    ),
                    tableHeaderFontSize: clampNum(
                        parsed.tableHeaderFontSize,
                        10,
                        16,
                        linked ? inherited.tableHeaderFontSize : baseTokens.tableHeaderFontSize,
                    ),
                    tableRadius: clampNum(
                        parsed.tableRadius,
                        0,
                        20,
                        linked ? inherited.tableRadius : baseTokens.tableRadius,
                    ),
                    gridLinked,
                    gridGapX: clampNum(
                        parsed.gridGapX,
                        4,
                        48,
                        gridLinked ? inheritedGrid.gridGapX : baseTokens.gridGapX,
                    ),
                    gridGapY: clampNum(
                        parsed.gridGapY,
                        4,
                        48,
                        gridLinked ? inheritedGrid.gridGapY : baseTokens.gridGapY,
                    ),
                };
            } catch {
                // Ignore malformed saved tokens
            }
        }
        setThemeTokens(resolvedTokens);
        applyThemeTokensToRoot(resolvedTokens);
    }, [panel.primary_color, panel.top_navigation, panel.theme]);

    useEffect(() => {
        const params = new URLSearchParams(window.location.search);
        const queryDir = params.get('dir');
        const storedDir = window.localStorage.getItem('asaka_dir');
        const resolvedDir: 'ltr' | 'rtl' =
            queryDir === 'rtl' || queryDir === 'ltr'
                ? queryDir
                : storedDir === 'rtl' || storedDir === 'ltr'
                  ? storedDir
                  : isRTLLocale(lang)
                    ? 'rtl'
                    : panel.dir === 'rtl'
                      ? 'rtl'
                      : 'ltr';
        if (queryDir === 'rtl' || queryDir === 'ltr') {
            window.localStorage.setItem('asaka_dir', queryDir);
        }
        setDir(resolvedDir);
        document.documentElement.dir = resolvedDir;
    }, [lang, panel.dir]);

    useEffect(() => {
        if (!themeMenuOpen) return;
        const onClickOutside = (e: MouseEvent) => {
            if (themeMenuRef.current && !themeMenuRef.current.contains(e.target as Node)) {
                setThemeMenuOpen(false);
            }
        };
        document.addEventListener('mousedown', onClickOutside);
        return () => {
            document.removeEventListener('mousedown', onClickOutside);
        };
    }, [themeMenuOpen]);

    useEffect(() => {
        const onKey = (e: KeyboardEvent) => {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
                e.preventDefault();
                setSearchOpen(true);
                return;
            }
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
                const forms = Array.from(document.querySelectorAll('form')).filter((f) => f.offsetParent !== null);
                const targetForm = forms[forms.length - 1];
                if (targetForm) {
                    e.preventDefault();
                    targetForm.requestSubmit();
                }
                return;
            }
            if (e.key === '?' && !e.metaKey && !e.ctrlKey && !e.altKey) {
                const el = document.activeElement as HTMLElement | null;
                const tag = el?.tagName?.toUpperCase();
                if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el?.isContentEditable) {
                    return;
                }
                e.preventDefault();
                setShortcutsOpen((prev) => !prev);
            }
        };
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [shortcutsOpen]);

    const toggleDark = () => {
        const next = !dark;
        setDark(next);
        document.documentElement.classList.toggle('dark', next);
        window.localStorage.setItem('asaka_theme', next ? 'dark' : 'light');
    };

    const toggleDir = () => {
        const next: 'ltr' | 'rtl' = dir === 'rtl' ? 'ltr' : 'rtl';
        setDir(next);
        document.documentElement.dir = next;
        window.localStorage.setItem('asaka_dir', next);
    };

    const handleToggleLang = () => {
        window.localStorage.removeItem('asaka_dir');
        toggleLang();
    };

    const selectPrimaryColor = (color: string) => {
        setPrimaryColor(color);
        window.localStorage.setItem('asaka_primary_color', color);
    };

    const setTopNavMode = (enabled: boolean) => {
        setTopNav(enabled);
        window.localStorage.setItem('asaka_top_nav', enabled ? 'true' : 'false');
    };

    const updateFormToken = (key: keyof FormThemeTokens, value: number) => {
        setThemeTokens((prev) => {
            const nextForm: FormThemeTokens = {
                fieldGap: prev.fieldGap,
                fieldPaddingX: prev.fieldPaddingX,
                fieldPaddingY: prev.fieldPaddingY,
                fieldFontSize: prev.fieldFontSize,
                labelFontSize: prev.labelFontSize,
                fieldRadius: prev.fieldRadius,
                [key]: value,
            };
            const next: ThemeTokens = {
                ...prev,
                ...nextForm,
                ...(prev.tableLinked ? tableFromForm(nextForm) : {}),
                ...(prev.gridLinked ? gridFromForm(nextForm) : {}),
            };
            applyThemeTokensToRoot(next);
            window.localStorage.setItem('asaka_theme_tokens', JSON.stringify(next));
            return next;
        });
    };

    const updateTableToken = (key: keyof TableThemeTokens, value: number) => {
        setThemeTokens((prev) => {
            const baseTable = prev.tableLinked ? tableFromForm(prev) : effectiveTableTokens(prev);
            const next: ThemeTokens = {
                ...prev,
                ...baseTable,
                [key]: value,
                tableLinked: false,
            };
            applyThemeTokensToRoot(next);
            window.localStorage.setItem('asaka_theme_tokens', JSON.stringify(next));
            return next;
        });
    };

    const setTableLinked = (linked: boolean) => {
        setThemeTokens((prev) => {
            const synced = tableFromForm(prev);
            const next: ThemeTokens = {
                ...prev,
                ...synced,
                tableLinked: linked,
            };
            applyThemeTokensToRoot(next);
            window.localStorage.setItem('asaka_theme_tokens', JSON.stringify(next));
            return next;
        });
    };

    const updateGridToken = (key: keyof GridThemeTokens, value: number) => {
        setThemeTokens((prev) => {
            const baseGrid = prev.gridLinked ? gridFromForm(prev) : effectiveGridTokens(prev);
            const next: ThemeTokens = {
                ...prev,
                ...baseGrid,
                [key]: value,
                gridLinked: false,
            };
            applyThemeTokensToRoot(next);
            window.localStorage.setItem('asaka_theme_tokens', JSON.stringify(next));
            return next;
        });
    };

    const setGridLinked = (linked: boolean) => {
        setThemeTokens((prev) => {
            const synced = gridFromForm(prev);
            const next: ThemeTokens = {
                ...prev,
                ...synced,
                gridLinked: linked,
            };
            applyThemeTokensToRoot(next);
            window.localStorage.setItem('asaka_theme_tokens', JSON.stringify(next));
            return next;
        });
    };

    const applyThemePreset = (preset: 'compact' | 'default' | 'comfortable') => {
        const p = THEME_PRESETS[preset];
        setThemeTokens((prev) => {
            let next: ThemeTokens;
            if (themeTab === 'table' && !prev.tableLinked) {
                next = { ...prev, ...tableFromForm(p), tableLinked: false };
            } else if (themeTab === 'grid' && !prev.gridLinked) {
                next = { ...prev, ...gridFromForm(p), gridLinked: false };
            } else {
                next = {
                    ...prev,
                    ...p,
                    ...(prev.tableLinked ? tableFromForm(p) : {}),
                    ...(prev.gridLinked ? gridFromForm(p) : {}),
                };
            }
            applyThemeTokensToRoot(next);
            window.localStorage.setItem('asaka_theme_tokens', JSON.stringify(next));
            return next;
        });
    };

    const resetThemePrefs = () => {
        window.localStorage.removeItem('asaka_primary_color');
        window.localStorage.removeItem('asaka_top_nav');
        window.localStorage.removeItem('asaka_dir');
        window.localStorage.removeItem('asaka_theme_tokens');
        setPrimaryColor(panel.primary_color || 'cyan');
        setTopNav(Boolean(panel.top_navigation));
        const defaultDir: 'ltr' | 'rtl' = isRTLLocale(lang) ? 'rtl' : panel.dir === 'rtl' ? 'rtl' : 'ltr';
        setDir(defaultDir);
        document.documentElement.dir = defaultDir;
        const baseTokens = resolvePanelThemeTokens(panel.theme);
        setThemeTokens(baseTokens);
        applyThemeTokensToRoot(baseTokens);
    };

    const themeGoSnippet = useMemo(() => {
        let s = `panel.WithPrimaryColor("${primaryColor}")`;
        if (topNav) s += '.WithTopNavigation(true)';
        if (dir === 'rtl') s += '.WithRTL(true)';
        const effTable = effectiveTableTokens(themeTokens);
        const inheritedTable = tableFromForm(themeTokens);
        const tableDiffers = !themeTokens.tableLinked && !tableTokensEqual(effTable, inheritedTable);
        const effGrid = effectiveGridTokens(themeTokens);
        const inheritedGrid = gridFromForm(themeTokens);
        const gridDiffers = !themeTokens.gridLinked && !gridTokensEqual(effGrid, inheritedGrid);
        if (!tableDiffers && !gridDiffers && formTokensEqual(themeTokens, THEME_PRESETS.compact)) {
            s += '.WithTheme(asaka.ThemeCompact())';
        } else if (!tableDiffers && !gridDiffers && formTokensEqual(themeTokens, THEME_PRESETS.comfortable)) {
            s += '.WithTheme(asaka.ThemeComfortable())';
        } else if (tableDiffers || gridDiffers || !formTokensEqual(themeTokens, DEFAULT_FORM_TOKENS)) {
            const fields: string[] = [];
            if (themeTokens.fieldGap !== DEFAULT_FORM_TOKENS.fieldGap)
                fields.push(`FieldGapPx: ${themeTokens.fieldGap}`);
            if (themeTokens.fieldPaddingX !== DEFAULT_FORM_TOKENS.fieldPaddingX)
                fields.push(`FieldPaddingXPx: ${themeTokens.fieldPaddingX}`);
            if (themeTokens.fieldPaddingY !== DEFAULT_FORM_TOKENS.fieldPaddingY)
                fields.push(`FieldPaddingYPx: ${themeTokens.fieldPaddingY}`);
            if (themeTokens.fieldFontSize !== DEFAULT_FORM_TOKENS.fieldFontSize)
                fields.push(`FieldFontSizePx: ${themeTokens.fieldFontSize}`);
            if (themeTokens.labelFontSize !== DEFAULT_FORM_TOKENS.labelFontSize)
                fields.push(`LabelFontSizePx: ${themeTokens.labelFontSize}`);
            if (themeTokens.fieldRadius === 0) {
                fields.push('FieldRadiusNone: true');
            } else if (themeTokens.fieldRadius !== DEFAULT_FORM_TOKENS.fieldRadius) {
                fields.push(`FieldRadiusPx: ${themeTokens.fieldRadius}`);
            }
            if (tableDiffers) {
                if (effTable.tableCellPaddingX !== inheritedTable.tableCellPaddingX)
                    fields.push(`TableCellPaddingXPx: ${effTable.tableCellPaddingX}`);
                if (effTable.tableCellPaddingY !== inheritedTable.tableCellPaddingY)
                    fields.push(`TableCellPaddingYPx: ${effTable.tableCellPaddingY}`);
                if (effTable.tableFontSize !== inheritedTable.tableFontSize)
                    fields.push(`TableFontSizePx: ${effTable.tableFontSize}`);
                if (effTable.tableHeaderFontSize !== inheritedTable.tableHeaderFontSize)
                    fields.push(`TableHeaderFontSizePx: ${effTable.tableHeaderFontSize}`);
                if (effTable.tableRadius === 0 && inheritedTable.tableRadius !== 0) {
                    fields.push('TableRadiusNone: true');
                } else if (effTable.tableRadius !== inheritedTable.tableRadius) {
                    fields.push(`TableRadiusPx: ${effTable.tableRadius}`);
                }
            }
            if (gridDiffers) {
                if (effGrid.gridGapX !== inheritedGrid.gridGapX) fields.push(`GridGapXPx: ${effGrid.gridGapX}`);
                if (effGrid.gridGapY !== inheritedGrid.gridGapY) fields.push(`GridGapYPx: ${effGrid.gridGapY}`);
            }
            if (fields.length > 0) {
                s += `.WithTheme(asaka.ThemeConfig{${fields.join(', ')}})`;
            }
        }
        return s;
    }, [primaryColor, topNav, dir, themeTokens]);

    const copyThemeSnippet = () => {
        if (!navigator.clipboard) return;
        navigator.clipboard.writeText(themeGoSnippet).then(() => {
            setSnippetCopied(true);
            window.setTimeout(() => setSnippetCopied(false), 1600);
        });
    };

    const toggleSidebar = () => {
        setSidebarOpen((prev) => {
            const next = !prev;
            window.localStorage.setItem('asaka_sidebar', next ? 'open' : 'closed');
            return next;
        });
    };

    const groupedNav = useMemo(() => {
        const groups = new Map<string, NavItemDef[]>();
        for (const item of nav) {
            const g = item.group || 'General';
            if (!groups.has(g)) groups.set(g, []);
            groups.get(g)!.push(item);
        }
        return Array.from(groups.entries());
    }, [nav]);

    const clusterItems = useMemo(() => {
        if (!activeCluster) return [];
        return nav.filter((n) => n.cluster === activeCluster);
    }, [nav, activeCluster]);

    const itemHref = (item: NavItemDef) =>
        item.kind === 'page' ? `${panel.prefix}/pages/${item.slug}` : `${panel.prefix}/${item.slug}`;

    const logout = async () => {
        if (!panel.logout_url) return;
        if (!panel.auth_enabled) {
            router.post(panel.logout_url);
            return;
        }
        try {
            const res = await fetch(panel.logout_url, { method: 'POST', headers: asakaHeaders(true) });
            if (!res.ok) {
                setTenantError(t('accountRequestFailed'));
                return;
            }
            const data = await res.json();
            window.location.assign(data.redirect ?? `${panel.prefix}/login`);
        } catch {
            setTenantError(t('accountRequestFailed'));
        }
    };

    const switchTenant = async (tenantId: string) => {
        setTenantError('');
        try {
            const res = await fetch(`${panel.prefix}/tenant/switch`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ tenant_id: tenantId }),
            });
            if (!res.ok) {
                setTenantError(t('accountRequestFailed'));
                return;
            }
            const data = await res.json();
            router.visit(data.redirect ?? panel.prefix);
        } catch {
            setTenantError(t('accountRequestFailed'));
        }
    };

    const createTenant = async (e: React.FormEvent) => {
        e.preventDefault();
        await tenantCreate.submit({ name: newTenantName.trim() }, panel.prefix, t('accountRequestFailed'));
    };

    const renderNavList = () => (
        <nav data-asaka-tour="sidebar" className="flex-1 space-y-4 overflow-y-auto px-3 py-4">
            <Link
                href={panel.prefix}
                className={`flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm font-medium transition ${
                    !activeSlug
                        ? accent.active
                        : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800/70'
                }`}
            >
                <LayoutDashboard className="h-4 w-4 shrink-0" />
                <span>{t('dashboard')}</span>
            </Link>

            {panel.user_dashboards && (
                <Link
                    href={`${panel.prefix}/dashboards`}
                    className={`flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm font-medium transition ${
                        activeSlug === '__dashboards'
                            ? accent.active
                            : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800/70'
                    }`}
                >
                    <FolderKanban className="h-4 w-4 shrink-0" />
                    <span>Dashboards</span>
                </Link>
            )}

            {sidebarExtra}

            {groupedNav.map(([group, items]) => {
                const isCollapsed = Boolean(collapsedGroups[group]);
                return (
                    <div key={group}>
                        <button
                            type="button"
                            aria-expanded={panel.collapsible_nav_groups !== false ? !isCollapsed : undefined}
                            onClick={() =>
                                panel.collapsible_nav_groups !== false &&
                                setCollapsedGroups((prev) => ({ ...prev, [group]: !prev[group] }))
                            }
                            className="mb-1 flex w-full items-center justify-between px-3 text-[11px] font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400 hover:text-slate-600 dark:hover:text-slate-200"
                        >
                            <span dir="auto" className="truncate">
                                {tLabel(group)}
                            </span>
                            {panel.collapsible_nav_groups !== false &&
                                (isCollapsed ? (
                                    <ChevronRight className="h-3 w-3 rtl:rotate-180" />
                                ) : (
                                    <ChevronDown className="h-3 w-3" />
                                ))}
                        </button>
                        {!isCollapsed && (
                            <div className="space-y-0.5">
                                {items.map((item) => {
                                    const active = activeSlug === item.slug;
                                    const badgeText =
                                        item.badge ||
                                        ((!item.kind || item.kind === 'resource') && item.count !== undefined
                                            ? String(item.count)
                                            : '');
                                    return (
                                        <Link
                                            key={`${item.kind || 'res'}-${item.slug}`}
                                            href={itemHref(item)}
                                            data-asaka-tour={`nav:${item.slug}`}
                                            className={`flex items-center justify-between gap-2 rounded-lg px-3 py-2 text-sm font-medium transition ${
                                                active
                                                    ? accent.active
                                                    : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800/70'
                                            }`}
                                        >
                                            <span className="flex min-w-0 items-center gap-2.5">
                                                <NavIcon name={item.icon} />
                                                <span dir="auto" className="truncate">
                                                    {tLabel(item.label)}
                                                </span>
                                            </span>
                                            {badgeText && (
                                                <span
                                                    className={`shrink-0 rounded-full px-2 py-0.5 text-[11px] font-semibold ${accent.badge}`}
                                                >
                                                    {badgeText}
                                                </span>
                                            )}
                                        </Link>
                                    );
                                })}
                            </div>
                        )}
                    </div>
                );
            })}
        </nav>
    );

    const renderTenancySwitcher = () =>
        panel.tenancy && panel.tenancy.tenants ? (
            <div
                data-asaka-tour="tenant-switcher"
                className="border-b border-slate-200 px-3 py-2.5 dark:border-slate-800"
            >
                <label
                    htmlFor="asaka-tenant-select"
                    className="mb-1 block text-[10px] font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400"
                >
                    {tLabel(panel.tenancy.label)}
                </label>
                <div className="flex items-center gap-1.5">
                    <select
                        id="asaka-tenant-select"
                        value={panel.tenancy.current_id}
                        aria-label={tLabel(panel.tenancy.label)}
                        onChange={(e) => switchTenant(e.target.value)}
                        className="min-w-0 flex-1 rounded-lg border border-slate-200 bg-slate-50 px-2 py-1.5 text-xs font-medium text-slate-800 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                    >
                        {panel.tenancy.tenants.map((tenant) => (
                            <option key={tenant.id} value={tenant.id}>
                                {tenant.name}
                            </option>
                        ))}
                    </select>
                    {panel.tenancy.can_create && (
                        <button
                            type="button"
                            onClick={() => setNewTenantOpen(true)}
                            className="rounded-lg border border-slate-200 p-1.5 text-slate-500 dark:text-slate-400 hover:bg-slate-100 dark:border-slate-700 dark:hover:bg-slate-800"
                            title={t('newRecord', { label: tLabel(panel.tenancy.label) })}
                        >
                            <Plus className="h-3.5 w-3.5" />
                        </button>
                    )}
                </div>
            </div>
        ) : null;

    const renderSidebarFooter = () => (
        <div className="space-y-2 border-t border-slate-200 p-3 dark:border-slate-800">
            {sidebarFooterExtra}
            {panel.sibling_panels && panel.sibling_panels.length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                    {panel.sibling_panels.map((sp) => (
                        <a
                            key={sp.id}
                            href={sp.prefix}
                            className="rounded-md border border-slate-200 px-2 py-1 text-[11px] font-medium text-slate-600 hover:bg-slate-100 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                        >
                            {tLabel(sp.title)}
                        </a>
                    ))}
                </div>
            )}
            {panel.user ? (
                <div className="flex items-center justify-between gap-2 rounded-lg bg-slate-50 px-2.5 py-2 dark:bg-slate-800/60">
                    <Link
                        href={panel.profile_enabled ? `${panel.prefix}/profile` : panel.prefix}
                        className="flex min-w-0 items-center gap-2"
                    >
                        <div
                            className={`flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-xs font-bold text-white ${accent.bg}`}
                        >
                            {panel.user.name.slice(0, 1).toUpperCase()}
                        </div>
                        <div className="min-w-0">
                            <p dir="auto" className="truncate text-xs font-semibold text-slate-900 dark:text-white">
                                {panel.user.name}
                            </p>
                            <p dir="ltr" className="truncate text-[10px] text-slate-500 dark:text-slate-400">
                                {panel.user.email}
                            </p>
                        </div>
                    </Link>
                    {panel.logout_url && (
                        <button
                            type="button"
                            onClick={() => {
                                void logout();
                            }}
                            className="rounded p-1.5 text-slate-500 dark:text-slate-400 hover:bg-slate-200 hover:text-rose-600 dark:hover:bg-slate-700"
                            title={t('signOut')}
                        >
                            <LogOut className="h-3.5 w-3.5" />
                        </button>
                    )}
                </div>
            ) : (
                !sidebarFooterExtra && (
                    <div className="px-1 text-xs text-slate-500 dark:text-slate-400">
                        <div className="font-semibold text-slate-700 dark:text-slate-300">{t('asakaAdminPanel')}</div>
                        <div className="mt-0.5 flex items-center justify-between gap-2">
                            <span>{t('builtInAsaka')}</span>
                            <button
                                type="button"
                                onClick={() => setShortcutsOpen(true)}
                                title={t('shortcutsTitle')}
                                className="rounded border border-slate-200 bg-slate-50 px-1.5 py-0.5 font-mono text-[10px] text-slate-500 transition hover:border-slate-300 hover:text-slate-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                            >
                                ?
                            </button>
                        </div>
                    </div>
                )
            )}
            {!panel.user && panel.logout_url && (
                <button
                    type="button"
                    onClick={() => {
                        void logout();
                    }}
                    className="mt-2 flex items-center gap-2 text-xs text-slate-500 dark:text-slate-400 hover:text-rose-600"
                >
                    <LogOut className="h-3.5 w-3.5" />
                    {t('signOut')}
                </button>
            )}
        </div>
    );

    return (
        <div className="min-h-screen bg-slate-50 text-slate-900 dark:bg-slate-950 dark:text-slate-100">
            <ToastStack notifications={notifications} flash={flash} />
            <GlobalSearchModal
                open={searchOpen}
                onOpen={() => setSearchOpen(true)}
                onClose={() => setSearchOpen(false)}
                prefix={panel.prefix}
                t={t}
                tLabel={tLabel}
            />
            {shortcutsOpen && (
                <div
                    className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-4 backdrop-blur-xs"
                    onClick={() => setShortcutsOpen(false)}
                >
                    <div
                        ref={shortcutsRef}
                        role="dialog"
                        aria-modal="true"
                        aria-labelledby="asaka-shortcuts-title"
                        tabIndex={-1}
                        className="w-full max-w-sm rounded-2xl border border-slate-200 bg-white p-5 shadow-2xl dark:border-slate-700 dark:bg-slate-900"
                        onClick={(e) => e.stopPropagation()}
                    >
                        <div className="mb-3 flex items-center justify-between">
                            <h3
                                id="asaka-shortcuts-title"
                                className="text-sm font-bold text-slate-900 dark:text-slate-100"
                            >
                                {t('shortcutsHeading')}
                            </h3>
                            <button
                                type="button"
                                onClick={() => setShortcutsOpen(false)}
                                className="rounded-lg p-1 text-slate-500 dark:text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                                aria-label={t('shortcutsClose')}
                            >
                                <X className="h-4 w-4" />
                            </button>
                        </div>
                        <div className="space-y-2 text-xs">
                            {[
                                { keys: '⌘K / Ctrl+K', desc: t('shortcutSearch') },
                                { keys: '⌘S / Ctrl+S', desc: t('shortcutSave') },
                                { keys: '?', desc: t('shortcutHelp') },
                                { keys: 'Esc', desc: t('shortcutClose') },
                            ].map((row) => (
                                <div
                                    key={row.keys}
                                    className="flex items-center justify-between rounded-lg bg-slate-50 px-3 py-2 dark:bg-slate-800/70"
                                >
                                    <span className="text-slate-600 dark:text-slate-300">{row.desc}</span>
                                    <kbd className="rounded border border-slate-200 bg-white px-2 py-0.5 font-mono text-[11px] font-semibold text-slate-700 shadow-2xs dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200">
                                        {row.keys}
                                    </kbd>
                                </div>
                            ))}
                        </div>
                    </div>
                </div>
            )}

            <div className="flex min-h-screen">
                {!topNav && (
                    <aside
                        className={`hidden w-64 shrink-0 flex-col border-e border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900 ${
                            sidebarOpen ? 'lg:flex' : 'lg:hidden'
                        }`}
                    >
                        <div className="flex h-14 items-center gap-2.5 border-b border-slate-200 px-4 dark:border-slate-800">
                            {panel.brand_logo ? (
                                <img src={panel.brand_logo} alt={panel.title} className="h-7 w-auto" />
                            ) : (
                                <span
                                    className={`flex h-7 w-7 shrink-0 items-center justify-center rounded-lg text-xs font-bold text-white ${accent.bg}`}
                                >
                                    {panel.title.slice(0, 1).toUpperCase()}
                                </span>
                            )}
                            <Link href={panel.prefix} dir="auto" className="truncate text-sm font-bold tracking-tight">
                                {panel.title}
                            </Link>
                        </div>

                        {renderTenancySwitcher()}
                        {renderNavList()}
                        {renderSidebarFooter()}
                    </aside>
                )}

                {mobileMenuOpen && (
                    <div className="fixed inset-0 z-40 flex lg:hidden">
                        <div className="fixed inset-0 bg-slate-950/50" onClick={() => setMobileMenuOpen(false)} />
                        <div
                            ref={mobileRef}
                            role="dialog"
                            aria-modal="true"
                            aria-labelledby="asaka-mobile-title"
                            tabIndex={-1}
                            className="relative flex w-64 flex-col bg-white shadow-xl dark:bg-slate-900"
                        >
                            <div className="flex h-14 items-center justify-between border-b border-slate-200 px-4 dark:border-slate-800">
                                <span id="asaka-mobile-title" className="truncate text-sm font-bold">
                                    {panel.title}
                                </span>
                                <button type="button" aria-label={t('close')} onClick={() => setMobileMenuOpen(false)}>
                                    <X className="h-4 w-4" />
                                </button>
                            </div>
                            {renderTenancySwitcher()}
                            {renderNavList()}
                            {renderSidebarFooter()}
                        </div>
                    </div>
                )}

                <div className="flex min-w-0 flex-1 flex-col">
                    <header className="sticky top-0 z-30 flex min-h-14 flex-wrap items-center justify-between gap-2 border-b border-slate-200 bg-white/90 px-4 py-2 backdrop-blur sm:px-6 dark:border-slate-800 dark:bg-slate-900/90">
                        <div className="flex min-w-0 items-center gap-2.5">
                            {!topNav && (
                                <>
                                    <button
                                        type="button"
                                        onClick={() => setMobileMenuOpen(true)}
                                        className="rounded-lg p-1.5 text-slate-500 dark:text-slate-400 hover:bg-slate-100 lg:hidden dark:hover:bg-slate-800"
                                        title={t('openNavigation')}
                                        aria-label={t('openNavigation')}
                                    >
                                        <Menu className="h-5 w-5" />
                                    </button>
                                    <button
                                        type="button"
                                        onClick={toggleSidebar}
                                        className="hidden rounded-lg p-1.5 text-slate-500 transition hover:bg-slate-100 hover:text-slate-800 lg:inline-flex dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-100"
                                        title={sidebarOpen ? t('collapseSidebar') : t('expandSidebar')}
                                        aria-label={sidebarOpen ? t('collapseSidebar') : t('expandSidebar')}
                                    >
                                        {sidebarOpen ? (
                                            <PanelLeftClose className="h-4 w-4 rtl:rotate-180" />
                                        ) : (
                                            <PanelLeftOpen className="h-4 w-4 rtl:rotate-180" />
                                        )}
                                    </button>
                                </>
                            )}
                            {topNav && (
                                <div className="flex items-center gap-4">
                                    <Link href={panel.prefix} className="text-sm font-bold tracking-tight">
                                        {panel.title}
                                    </Link>
                                    <div data-asaka-tour="sidebar" className="hidden items-center gap-1 md:flex">
                                        {nav.map((item) => (
                                            <Link
                                                key={item.slug}
                                                href={itemHref(item)}
                                                data-asaka-tour={`nav:${item.slug}`}
                                                className={`rounded-lg px-2.5 py-1.5 text-xs font-medium ${
                                                    activeSlug === item.slug
                                                        ? accent.active
                                                        : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800'
                                                }`}
                                            >
                                                {tLabel(item.label)}
                                            </Link>
                                        ))}
                                    </div>
                                </div>
                            )}
                            {headerLeft}
                            <SecurityNotice />
                        </div>

                        <div className="flex flex-wrap items-center gap-2">
                            <button
                                type="button"
                                data-asaka-tour="global-search"
                                onClick={() => setSearchOpen(true)}
                                className="inline-flex h-8 items-center gap-2 rounded-lg border border-slate-200 bg-slate-50 px-2.5 text-xs font-medium text-slate-500 transition hover:border-slate-300 hover:bg-white hover:text-slate-800 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700 dark:hover:text-slate-200"
                            >
                                <Search className="h-3.5 w-3.5" />
                                <span className="hidden sm:inline">{t('searchTrigger')}</span>
                                <kbd className="rounded bg-white px-1.5 py-0.5 font-mono text-[10px] font-semibold text-slate-500 dark:text-slate-400 shadow-2xs dark:bg-slate-900">
                                    ⌘K
                                </kbd>
                            </button>
                            <button
                                type="button"
                                onClick={handleToggleLang}
                                title={t('switchLanguage', {
                                    locales: availableLocales.map((l) => l.toUpperCase()).join(' / '),
                                })}
                                className="inline-flex h-8 items-center gap-1 rounded-lg border border-slate-200 bg-white px-2 font-mono text-xs font-semibold text-slate-600 transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                            >
                                {availableLocales.map((loc, idx) => (
                                    <Fragment key={loc}>
                                        {idx > 0 && <span className="opacity-30">/</span>}
                                        <span
                                            className={
                                                lang === loc
                                                    ? 'text-cyan-700 dark:text-cyan-400'
                                                    : 'text-slate-500 dark:text-slate-400'
                                            }
                                        >
                                            {loc.toUpperCase()}
                                        </span>
                                    </Fragment>
                                ))}
                            </button>
                            <button
                                type="button"
                                onClick={toggleDir}
                                title={t('switchDirection')}
                                aria-label={t('switchDirection')}
                                className="inline-flex h-8 items-center gap-1 rounded-lg border border-slate-200 bg-white px-2 font-mono text-xs font-semibold text-slate-600 transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                            >
                                <span
                                    className={
                                        dir === 'ltr'
                                            ? 'text-cyan-700 dark:text-cyan-400'
                                            : 'text-slate-500 dark:text-slate-400'
                                    }
                                >
                                    LTR
                                </span>
                                <span className="opacity-30">/</span>
                                <span
                                    className={
                                        dir === 'rtl'
                                            ? 'text-cyan-700 dark:text-cyan-400'
                                            : 'text-slate-500 dark:text-slate-400'
                                    }
                                >
                                    RTL
                                </span>
                            </button>
                            <div data-asaka-tour="notifications" className="inline-flex">
                                <NotificationBell prefix={panel.prefix} />
                            </div>
                            {panel.tour?.enabled && panel.tour.show_replay !== false && (
                                <button
                                    type="button"
                                    data-asaka-tour="tour-replay"
                                    onClick={() => setTourReplaySignal((n) => n + 1)}
                                    title={t('tourReplay')}
                                    aria-label={t('tourReplay')}
                                    className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-slate-200 text-slate-600 transition hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                                >
                                    <Compass className="h-4 w-4" />
                                </button>
                            )}
                            <div ref={themeMenuRef} className="relative">
                                <button
                                    type="button"
                                    data-asaka-tour="theme"
                                    onClick={() => setThemeMenuOpen((o) => !o)}
                                    title={t('customizeThemeTitle')}
                                    aria-label={t('customizeTheme')}
                                    className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-slate-200 text-slate-600 transition hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                                >
                                    <Palette className="h-4 w-4" />
                                </button>
                                {themeMenuOpen && (
                                    <div
                                        ref={themeFocusRef}
                                        className="absolute end-0 top-10 z-50 max-h-[82vh] w-80 overflow-y-auto rounded-xl border border-slate-200 bg-white p-3.5 shadow-xl dark:border-slate-700 dark:bg-slate-900"
                                    >
                                        <div className="mb-3 flex items-center justify-between">
                                            <span className="text-xs font-bold text-slate-900 dark:text-slate-100">
                                                {t('themeCustomizer')}
                                            </span>
                                            <button
                                                type="button"
                                                onClick={resetThemePrefs}
                                                className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium text-slate-500 transition hover:bg-slate-100 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                                            >
                                                <RotateCcw className="h-3 w-3" /> {t('reset')}
                                            </button>
                                        </div>

                                        <div className="space-y-3">
                                            <div>
                                                <div className="mb-1.5 text-[11px] font-semibold text-slate-500 dark:text-slate-400">
                                                    {t('primaryColor')}
                                                </div>
                                                <div className="flex items-center gap-2">
                                                    {THEME_COLOR_SWATCHES.map((sw) => (
                                                        <button
                                                            key={sw.key}
                                                            type="button"
                                                            title={t(sw.label)}
                                                            aria-label={t('primaryColorNamed', { color: t(sw.label) })}
                                                            onClick={() => selectPrimaryColor(sw.key)}
                                                            className={`h-6 w-6 rounded-full ${sw.dot} transition hover:scale-110 ${
                                                                primaryColor === sw.key
                                                                    ? 'ring-2 ring-slate-900 ring-offset-2 dark:ring-white dark:ring-offset-slate-900'
                                                                    : 'opacity-80 hover:opacity-100'
                                                            }`}
                                                        />
                                                    ))}
                                                </div>
                                            </div>

                                            <div>
                                                <div className="mb-1.5 text-[11px] font-semibold text-slate-500 dark:text-slate-400">
                                                    {t('navigationLayout')}
                                                </div>
                                                <div className="grid grid-cols-2 gap-1.5">
                                                    <button
                                                        type="button"
                                                        onClick={() => setTopNavMode(false)}
                                                        className={`rounded-lg border px-2.5 py-1.5 text-xs font-semibold transition ${
                                                            !topNav
                                                                ? 'border-cyan-500 bg-cyan-50 text-cyan-700 dark:border-cyan-500/60 dark:bg-cyan-500/15 dark:text-cyan-300'
                                                                : 'border-slate-200 text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800'
                                                        }`}
                                                    >
                                                        {t('layoutSidebar')}
                                                    </button>
                                                    <button
                                                        type="button"
                                                        onClick={() => setTopNavMode(true)}
                                                        className={`rounded-lg border px-2.5 py-1.5 text-xs font-semibold transition ${
                                                            topNav
                                                                ? 'border-cyan-500 bg-cyan-50 text-cyan-700 dark:border-cyan-500/60 dark:bg-cyan-500/15 dark:text-cyan-300'
                                                                : 'border-slate-200 text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800'
                                                        }`}
                                                    >
                                                        {t('layoutTopNav')}
                                                    </button>
                                                </div>
                                            </div>

                                            <div className="grid grid-cols-2 gap-1.5">
                                                <button
                                                    type="button"
                                                    onClick={toggleDark}
                                                    className="inline-flex items-center justify-center gap-1.5 rounded-lg border border-slate-200 px-2.5 py-1.5 text-xs font-semibold text-slate-700 transition hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
                                                >
                                                    {dark ? (
                                                        <Sun className="h-3.5 w-3.5" />
                                                    ) : (
                                                        <Moon className="h-3.5 w-3.5" />
                                                    )}
                                                    {dark ? t('themeLight') : t('themeDark')}
                                                </button>
                                                <button
                                                    type="button"
                                                    onClick={toggleDir}
                                                    className="inline-flex items-center justify-center rounded-lg border border-slate-200 px-2.5 py-1.5 font-mono text-xs font-semibold text-slate-700 transition hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
                                                >
                                                    {t('dirLabel', { dir: dir.toUpperCase() })}
                                                </button>
                                            </div>

                                            <div className="border-t border-slate-200 pt-3 dark:border-slate-800">
                                                <div className="mb-2 flex items-center justify-between gap-2">
                                                    <span className="text-[11px] font-semibold text-slate-500 dark:text-slate-400">
                                                        {t('themeDensitySection')}
                                                    </span>
                                                    <div className="inline-flex rounded-lg border border-slate-200 bg-slate-100/80 p-0.5 dark:border-slate-700 dark:bg-slate-800/80">
                                                        <button
                                                            type="button"
                                                            onClick={() => setThemeTab('form')}
                                                            className={`rounded-md px-2 py-0.5 text-[11px] font-semibold transition ${
                                                                themeTab === 'form'
                                                                    ? 'bg-white text-slate-900 shadow-2xs dark:bg-slate-700 dark:text-white'
                                                                    : 'text-slate-500 hover:text-slate-700 dark:text-slate-400 dark:hover:text-slate-200'
                                                            }`}
                                                        >
                                                            {t('themeTabForm')}
                                                        </button>
                                                        <button
                                                            type="button"
                                                            onClick={() => setThemeTab('table')}
                                                            className={`inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[11px] font-semibold transition ${
                                                                themeTab === 'table'
                                                                    ? 'bg-white text-slate-900 shadow-2xs dark:bg-slate-700 dark:text-white'
                                                                    : 'text-slate-500 hover:text-slate-700 dark:text-slate-400 dark:hover:text-slate-200'
                                                            }`}
                                                        >
                                                            {t('themeTabTable')}
                                                            {!themeTokens.tableLinked && (
                                                                <span className="h-1.5 w-1.5 rounded-full bg-cyan-500" />
                                                            )}
                                                        </button>
                                                        <button
                                                            type="button"
                                                            onClick={() => setThemeTab('grid')}
                                                            className={`inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[11px] font-semibold transition ${
                                                                themeTab === 'grid'
                                                                    ? 'bg-white text-slate-900 shadow-2xs dark:bg-slate-700 dark:text-white'
                                                                    : 'text-slate-500 hover:text-slate-700 dark:text-slate-400 dark:hover:text-slate-200'
                                                            }`}
                                                        >
                                                            {t('themeTabGrid')}
                                                            {!themeTokens.gridLinked && (
                                                                <span className="h-1.5 w-1.5 rounded-full bg-cyan-500" />
                                                            )}
                                                        </button>
                                                    </div>
                                                </div>

                                                {themeTab === 'table' && (
                                                    <label className="mb-2.5 flex cursor-pointer items-center justify-between rounded-lg border border-slate-200 bg-slate-50/80 px-2.5 py-1.5 dark:border-slate-700 dark:bg-slate-800/60">
                                                        <span className="text-[11px] font-medium text-slate-700 dark:text-slate-200">
                                                            {t('themeTableSyncWithForm')}
                                                        </span>
                                                        <input
                                                            type="checkbox"
                                                            checked={themeTokens.tableLinked}
                                                            onChange={(e) => setTableLinked(e.target.checked)}
                                                            className="h-3.5 w-3.5 cursor-pointer rounded border-slate-300 text-cyan-600 accent-cyan-600 focus:ring-cyan-500 dark:border-slate-600"
                                                        />
                                                    </label>
                                                )}

                                                {themeTab === 'grid' && (
                                                    <label className="mb-2.5 flex cursor-pointer items-center justify-between rounded-lg border border-slate-200 bg-slate-50/80 px-2.5 py-1.5 dark:border-slate-700 dark:bg-slate-800/60">
                                                        <span className="text-[11px] font-medium text-slate-700 dark:text-slate-200">
                                                            {t('themeTableSyncWithForm')}
                                                        </span>
                                                        <input
                                                            type="checkbox"
                                                            checked={themeTokens.gridLinked}
                                                            onChange={(e) => setGridLinked(e.target.checked)}
                                                            className="h-3.5 w-3.5 cursor-pointer rounded border-slate-300 text-cyan-600 accent-cyan-600 focus:ring-cyan-500 dark:border-slate-600"
                                                        />
                                                    </label>
                                                )}

                                                <div className="mb-2.5 grid grid-cols-3 gap-1">
                                                    {(['compact', 'default', 'comfortable'] as const).map((preset) => {
                                                        const active =
                                                            themeTab === 'table' && !themeTokens.tableLinked
                                                                ? tableTokensEqual(
                                                                      effectiveTableTokens(themeTokens),
                                                                      tableFromForm(THEME_PRESETS[preset]),
                                                                  )
                                                                : themeTab === 'grid' && !themeTokens.gridLinked
                                                                  ? gridTokensEqual(
                                                                        effectiveGridTokens(themeTokens),
                                                                        gridFromForm(THEME_PRESETS[preset]),
                                                                    )
                                                                  : formTokensEqual(themeTokens, THEME_PRESETS[preset]);
                                                        const labelKey =
                                                            preset === 'compact'
                                                                ? 'themePresetCompact'
                                                                : preset === 'comfortable'
                                                                  ? 'themePresetComfortable'
                                                                  : 'themePresetDefault';
                                                        return (
                                                            <button
                                                                key={preset}
                                                                type="button"
                                                                onClick={() => applyThemePreset(preset)}
                                                                className={`rounded-lg border px-2 py-1 text-[11px] font-semibold transition ${
                                                                    active
                                                                        ? 'border-cyan-500 bg-cyan-50 text-cyan-700 dark:border-cyan-500/60 dark:bg-cyan-500/15 dark:text-cyan-300'
                                                                        : 'border-slate-200 text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800'
                                                                }`}
                                                            >
                                                                {t(labelKey)}
                                                            </button>
                                                        );
                                                    })}
                                                </div>

                                                {themeTab === 'form' ? (
                                                    <div className="space-y-2">
                                                        {FORM_THEME_SLIDERS.map((s) => (
                                                            <label key={s.key} className="block">
                                                                <div className="mb-0.5 flex items-center justify-between text-[11px]">
                                                                    <span className="font-medium text-slate-600 dark:text-slate-300">
                                                                        {t(s.labelKey)}
                                                                    </span>
                                                                    <span className="font-mono text-[10px] font-semibold text-slate-500 tabular-nums dark:text-slate-400">
                                                                        {themeTokens[s.key]}px
                                                                    </span>
                                                                </div>
                                                                <input
                                                                    type="range"
                                                                    min={s.min}
                                                                    max={s.max}
                                                                    step={1}
                                                                    value={themeTokens[s.key]}
                                                                    onChange={(e) =>
                                                                        updateFormToken(s.key, Number(e.target.value))
                                                                    }
                                                                    className="h-1.5 w-full cursor-pointer appearance-none rounded-lg bg-slate-200 accent-cyan-600 dark:bg-slate-700"
                                                                />
                                                            </label>
                                                        ))}
                                                    </div>
                                                ) : themeTab === 'table' ? (
                                                    <div className="space-y-2">
                                                        {(() => {
                                                            const tbl = effectiveTableTokens(themeTokens);
                                                            return TABLE_THEME_SLIDERS.map((s) => (
                                                                <label key={s.key} className="block">
                                                                    <div className="mb-0.5 flex items-center justify-between text-[11px]">
                                                                        <span className="font-medium text-slate-600 dark:text-slate-300">
                                                                            {t(s.labelKey)}
                                                                        </span>
                                                                        <span className="font-mono text-[10px] font-semibold text-slate-500 tabular-nums dark:text-slate-400">
                                                                            {tbl[s.key]}px
                                                                        </span>
                                                                    </div>
                                                                    <input
                                                                        type="range"
                                                                        min={s.min}
                                                                        max={s.max}
                                                                        step={1}
                                                                        value={tbl[s.key]}
                                                                        onChange={(e) =>
                                                                            updateTableToken(
                                                                                s.key,
                                                                                Number(e.target.value),
                                                                            )
                                                                        }
                                                                        className="h-1.5 w-full cursor-pointer appearance-none rounded-lg bg-slate-200 accent-cyan-600 dark:bg-slate-700"
                                                                    />
                                                                </label>
                                                            ));
                                                        })()}
                                                    </div>
                                                ) : (
                                                    <div className="space-y-2">
                                                        {(() => {
                                                            const grd = effectiveGridTokens(themeTokens);
                                                            return GRID_THEME_SLIDERS.map((s) => (
                                                                <label key={s.key} className="block">
                                                                    <div className="mb-0.5 flex items-center justify-between text-[11px]">
                                                                        <span className="font-medium text-slate-600 dark:text-slate-300">
                                                                            {t(s.labelKey)}
                                                                        </span>
                                                                        <span className="font-mono text-[10px] font-semibold text-slate-500 tabular-nums dark:text-slate-400">
                                                                            {grd[s.key]}px
                                                                        </span>
                                                                    </div>
                                                                    <input
                                                                        type="range"
                                                                        min={s.min}
                                                                        max={s.max}
                                                                        step={1}
                                                                        value={grd[s.key]}
                                                                        onChange={(e) =>
                                                                            updateGridToken(
                                                                                s.key,
                                                                                Number(e.target.value),
                                                                            )
                                                                        }
                                                                        className="h-1.5 w-full cursor-pointer appearance-none rounded-lg bg-slate-200 accent-cyan-600 dark:bg-slate-700"
                                                                    />
                                                                </label>
                                                            ));
                                                        })()}
                                                    </div>
                                                )}
                                            </div>

                                            <div className="relative rounded-lg bg-slate-950 px-2.5 py-2 pe-8 font-mono text-[10px] leading-relaxed break-all text-emerald-300">
                                                {themeGoSnippet}
                                                <button
                                                    type="button"
                                                    onClick={copyThemeSnippet}
                                                    title={snippetCopied ? t('copiedSnippet') : t('copyGoSnippet')}
                                                    aria-label={snippetCopied ? t('copiedSnippet') : t('copyGoSnippet')}
                                                    className="absolute end-1.5 top-1.5 rounded p-1 text-slate-400 transition hover:bg-slate-800 hover:text-white"
                                                >
                                                    {snippetCopied ? (
                                                        <Check className="h-3 w-3 text-emerald-400" />
                                                    ) : (
                                                        <Copy className="h-3 w-3" />
                                                    )}
                                                </button>
                                            </div>
                                        </div>
                                    </div>
                                )}
                            </div>
                            <button
                                type="button"
                                onClick={toggleDark}
                                className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-slate-200 text-slate-600 transition hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                                title={dark ? t('switchLight') : t('switchDark')}
                            >
                                {dark ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
                            </button>
                            {panel.user && panel.profile_enabled && (
                                <Link
                                    href={`${panel.prefix}/profile`}
                                    className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-slate-200 text-slate-600 transition hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                                    title={t('profile')}
                                >
                                    <User className="h-4 w-4" />
                                </Link>
                            )}
                            {headerRight && (
                                <div className="flex flex-wrap items-center gap-2 max-[1399px]:w-full max-[1399px]:justify-end">
                                    {headerRight}
                                </div>
                            )}
                        </div>
                    </header>

                    {clusterItems.length > 0 && (
                        <div className="border-b border-slate-200 bg-white px-6 dark:border-slate-800 dark:bg-slate-900">
                            <div className="mx-auto flex max-w-7xl items-center gap-1 overflow-x-auto py-2">
                                {clusterItems.map((ci) => (
                                    <Link
                                        key={ci.slug}
                                        href={itemHref(ci)}
                                        className={`rounded-lg px-3 py-1.5 text-xs font-semibold transition ${
                                            activeSlug === ci.slug
                                                ? accent.active
                                                : 'text-slate-500 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800'
                                        }`}
                                    >
                                        {tLabel(ci.label)}
                                    </Link>
                                ))}
                            </div>
                        </div>
                    )}

                    <main className="mx-auto w-full max-w-7xl flex-1 p-5 sm:p-6">
                        {tenantError && <p role="alert">{tenantError}</p>}
                        <SecurityNotice banner />
                        {children}
                    </main>
                </div>
            </div>

            {newTenantOpen && (
                <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-4 backdrop-blur-xs">
                    <form
                        ref={(node) => {
                            tenantCreate.formRef.current = node;
                            tenantDialogRef.current = node;
                        }}
                        tabIndex={-1}
                        role="dialog"
                        aria-modal="true"
                        aria-labelledby="tenant-create-title"
                        onSubmit={createTenant}
                        className="w-full max-w-sm rounded-2xl border border-slate-200 bg-white p-5 shadow-2xl dark:border-slate-800 dark:bg-slate-900"
                    >
                        <h3 id="tenant-create-title" className="text-sm font-semibold text-slate-900 dark:text-white">
                            {t('newRecord', { label: tLabel(panel.tenancy?.label || 'Workspace') })}
                        </h3>
                        <label htmlFor="tenant-name" className="mt-3 block text-sm text-slate-600 dark:text-slate-300">
                            {t('workspaceName')}
                        </label>
                        <input
                            id="tenant-name"
                            name="name"
                            autoComplete="organization"
                            type="text"
                            required
                            aria-invalid={!!tenantCreate.errors.name}
                            aria-describedby={tenantCreate.errors.name ? 'tenant-name-error' : undefined}
                            value={newTenantName}
                            onChange={(e) => setNewTenantName(e.target.value)}
                            placeholder={t('workspaceName')}
                            className="mt-3 w-full rounded-lg border border-slate-300 px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                        />
                        {Object.entries(tenantCreate.errors).map(([key, text]) => (
                            <p
                                key={key}
                                id={key === 'name' ? 'tenant-name-error' : undefined}
                                role="alert"
                                tabIndex={-1}
                                className="focus-visible:ring-2 focus-visible:ring-cyan-500 mt-1 text-xs text-rose-600"
                            >
                                {text}
                            </p>
                        ))}
                        <div className="mt-4 flex justify-end gap-2">
                            <button
                                type="button"
                                onClick={() => setNewTenantOpen(false)}
                                className="rounded-lg border border-slate-300 px-3 py-1.5 text-xs font-semibold text-slate-700 dark:border-slate-700 dark:text-slate-300"
                            >
                                {t('cancel')}
                            </button>
                            <button
                                type="submit"
                                disabled={tenantCreate.loading}
                                className="rounded-lg bg-cyan-700 px-3 py-1.5 text-xs font-semibold text-white hover:bg-cyan-800"
                            >
                                {t('create')}
                            </button>
                        </div>
                    </form>
                </div>
            )}
            <AssistantChat launcher />
            {panel.tour?.enabled && (
                <ProductTour
                    panelKey={panel.id || panel.prefix}
                    panelTitle={panel.title}
                    tour={panel.tour}
                    replaySignal={tourReplaySignal}
                    t={t}
                />
            )}
        </div>
    );
}
