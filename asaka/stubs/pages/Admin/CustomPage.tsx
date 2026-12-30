import { Head, router } from '@inertiajs/react';
import { Loader2, Save } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import ActionModal, { type ActionDef } from '@/components/ActionModal';
import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import {
    CollabContext,
    CommentsPanel,
    type FieldConflictInfo,
    newCollabClientId,
    PresenceBar,
    useLiveDocCollaboration,
    usePresenceWatcher,
} from '@/components/Collaboration';
import InfolistRenderer, { type InfolistNode } from '@/components/InfolistRenderer';
import { type AsakaNotification, PAGE_SAVED_EVENT, type PageSaved } from '@/components/NotificationCenter';
import SchemaRenderer, { collectFieldsFromSchema, type SchemaNode } from '@/components/SchemaRenderer';
import WidgetRenderer, { type WidgetPayload } from '@/components/WidgetRenderer';
import { scheduleFocusFirstError } from '@/lib/a11y';
import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';
import { valueToString } from '@/lib/string';

type PageDef = {
    slug: string;
    title: string;
    description?: string;
    cluster?: string;
    submit_label: string;
    form_schema?: SchemaNode[];
    infolist_schema?: InfolistNode[];
    header_actions?: ActionDef[];
    has_submit?: boolean;
    disable_presence?: boolean;
    disable_comments?: boolean;
    disable_live_fields?: boolean;
};

function samePageVal(a: unknown, b: unknown): boolean {
    return JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
}

export default function CustomPage({
    panel,
    nav,
    page,
    state = {},
    widgets,
    flash,
    notifications,
}: {
    panel: PanelMeta;
    nav: NavItemDef[];
    page: PageDef;
    state?: Record<string, unknown>;
    widgets?: WidgetPayload[];
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
}) {
    const { t, tLabel } = useI18n();
    const [formData, setFormData] = useState<Record<string, unknown>>({ ...state });
    const [baseline, setBaseline] = useState<Record<string, unknown>>({ ...state });
    const formRef = useRef({ formData, baseline });
    formRef.current = { formData, baseline };
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [saving, setSaving] = useState(false);
    const [savedWithoutReload, setSavedWithoutReload] = useState<string | null>(null);
    const [activeAction, setActiveAction] = useState<ActionDef | null>(null);

    const clientId = useRef(newCollabClientId()).current;
    const targetKey = `page:${page.slug}`;
    const presenceEnabled = Boolean(panel.collaboration?.presence && !page.disable_presence);
    const commentsEnabled = Boolean(panel.collaboration?.comments && !page.disable_comments);
    const liveFieldsEnabled = Boolean(panel.collaboration?.live_fields && !page.disable_live_fields && page.has_submit);

    const { peers, fieldPeers, onFieldFocus, onFieldBlur } = usePresenceWatcher({
        prefix: panel.prefix,
        target: targetKey,
        clientId,
        mode: page.has_submit ? 'edit' : 'view',
        presenceEnabled,
        watchEnabled: presenceEnabled || commentsEnabled || liveFieldsEnabled,
    });

    const docFieldTypes = useMemo(() => {
        const map: Record<string, 'rich_editor' | 'markdown_editor'> = {};
        for (const f of collectFieldsFromSchema(page.form_schema ?? [])) {
            if (
                (f.type === 'rich_editor' || f.type === 'markdown_editor') &&
                !f.not_editable &&
                !f.disabled &&
                !f.read_only
            ) {
                map[f.name] = f.type;
            }
        }
        return map;
    }, [page.form_schema]);

    const getDocValue = useCallback((field: string) => valueToString(formRef.current.formData[field] ?? ''), []);
    const applyDocValue = useCallback((field: string, merged: string) => {
        setFormData((prev) => ({ ...prev, [field]: merged }));
    }, []);

    const { liveDocAuthors, pushDocEdit, resetDocBaselines } = useLiveDocCollaboration({
        enabled: liveFieldsEnabled,
        prefix: panel.prefix,
        target: targetKey,
        clientId,
        docFieldTypes,
        getCurrentValue: getDocValue,
        applyMergedValue: applyDocValue,
    });

    const [liveUpdatedFields, setLiveUpdatedFields] = useState<Record<string, boolean>>({});
    const [rawConflicts, setRawConflicts] = useState<Record<string, unknown>>({});

    const fieldConflicts = useMemo(() => {
        const out: Record<string, FieldConflictInfo> = {};
        for (const [field, remoteValue] of Object.entries(rawConflicts)) {
            out[field] = {
                remoteValue,
                onUseRemote: () => {
                    setFormData((prev) => ({ ...prev, [field]: remoteValue }));
                    setBaseline((prev) => ({ ...prev, [field]: remoteValue }));
                    setRawConflicts((prev) => {
                        const next = { ...prev };
                        delete next[field];
                        return next;
                    });
                },
                onKeepMine: () => {
                    setBaseline((prev) => ({ ...prev, [field]: remoteValue }));
                    setRawConflicts((prev) => {
                        const next = { ...prev };
                        delete next[field];
                        return next;
                    });
                },
            };
        }
        return out;
    }, [rawConflicts]);

    useEffect(() => {
        if (!liveFieldsEnabled) return;
        const onPageSaved = async (ev: Event) => {
            const detail = (ev as CustomEvent<PageSaved>).detail;
            if (!detail || detail.target !== targetKey || detail.client === clientId) return;
            try {
                const res = await fetch(`${panel.prefix}/_collab/state?target=${encodeURIComponent(targetKey)}`, {
                    headers: { Accept: 'application/json' },
                });
                if (!res.ok) return;
                const data = (await res.json()) as { state?: Record<string, unknown> };
                if (!data.state) return;
                const now = formRef.current;
                const nextBase = { ...now.baseline };
                const nextData = { ...now.formData };
                const conflicts: Record<string, unknown> = {};
                const updated: Record<string, boolean> = {};
                for (const [k, remoteVal] of Object.entries(data.state)) {
                    const moved = !samePageVal(remoteVal, now.baseline[k]);
                    const edited = !samePageVal(now.formData[k], now.baseline[k]);
                    if (!edited) {
                        nextBase[k] = remoteVal;
                        nextData[k] = remoteVal;
                        if (moved) updated[k] = true;
                    } else if (moved && !samePageVal(now.formData[k], remoteVal)) {
                        conflicts[k] = remoteVal;
                    }
                }
                setBaseline(nextBase);
                setFormData(nextData);
                resetDocBaselines(data.state);
                if (Object.keys(updated).length > 0) {
                    setLiveUpdatedFields((prev) => ({ ...prev, ...updated }));
                    window.setTimeout(() => setLiveUpdatedFields({}), 4200);
                }
                if (Object.keys(conflicts).length > 0) {
                    setRawConflicts((prev) => ({ ...prev, ...conflicts }));
                }
            } catch {
                // ignore
            }
        };
        window.addEventListener(PAGE_SAVED_EVENT, onPageSaved);
        return () => window.removeEventListener(PAGE_SAVED_EVENT, onPageSaved);
    }, [liveFieldsEnabled, panel.prefix, targetKey, clientId, resetDocBaselines]);

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        if (saving || savedWithoutReload) return;
        setSaving(true);
        setErrors({});
        try {
            const res = await fetch(`${panel.prefix}/pages/${page.slug}`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ ...formData, _client: clientId }),
                redirect: 'manual',
            });
            if (res.status === 422) {
                const body = await res.json();
                const errs = body.errors ?? {};
                setErrors(errs);
                scheduleFocusFirstError(errs);
                setSaving(false);
                return;
            }
            if (!res.ok && res.type !== 'opaqueredirect') {
                setErrors({ _form: t('bulkRequestFailedStatus', { status: res.status }) });
                return;
            }
            if (res.ok && res.headers.get('content-type')?.includes('application/json')) {
                const body = (await res.json().catch(() => null)) as {
                    saved_without_reload?: boolean;
                    message?: string;
                } | null;
                if (body?.saved_without_reload) {
                    setBaseline({ ...formData });
                    setSavedWithoutReload(
                        body.message ||
                            'Changes were saved, but reloading the latest state failed. Refresh the page before submitting again.',
                    );
                    return;
                }
            }
            setBaseline({ ...formData });
            router.reload();
        } finally {
            setSaving(false);
        }
    };

    return (
        <AdminLayout
            panel={panel}
            nav={nav}
            activeSlug={page.slug}
            activeCluster={page.cluster}
            flash={flash}
            notifications={notifications}
        >
            <Head title={`${tLabel(page.title)} — ${panel.title}`} />

            <ActionModal
                action={activeAction}
                endpoint={activeAction ? `${panel.prefix}/pages/${page.slug}/actions/${activeAction.name}` : ''}
                ids={[]}
                prefix={panel.prefix}
                onClose={() => setActiveAction(null)}
            />

            <div className="space-y-6">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                        <h1 className="text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
                            <bdi>{tLabel(page.title)}</bdi>
                        </h1>
                        {page.description && (
                            <p className="mt-1 text-sm text-slate-500 dark:text-slate-400">
                                <bdi>{tLabel(page.description)}</bdi>
                            </p>
                        )}
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                        <PresenceBar peers={peers} />
                        {page.header_actions && page.header_actions.length > 0 && (
                            <div className="flex flex-wrap gap-2">
                                {page.header_actions.map((act) => (
                                    <button
                                        key={act.name}
                                        type="button"
                                        data-asaka-action={act.name}
                                        disabled={act.disabled}
                                        onClick={() => setActiveAction(act)}
                                        className="rounded-lg bg-cyan-700 px-3.5 py-2 text-xs font-semibold text-white hover:bg-cyan-800 disabled:opacity-50"
                                    >
                                        {tLabel(act.label)}
                                    </button>
                                ))}
                            </div>
                        )}
                    </div>
                </div>

                <WidgetRenderer widgets={widgets} />

                {page.infolist_schema && page.infolist_schema.length > 0 && (
                    <InfolistRenderer nodes={page.infolist_schema} record={state} />
                )}

                {page.form_schema && page.form_schema.length > 0 && (
                    <form data-asaka-form="page" onSubmit={handleSubmit} className="space-y-5">
                        <div className="rounded-2xl border border-slate-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900">
                            {savedWithoutReload && (
                                <div
                                    role="status"
                                    data-asaka-saved-without-reload="true"
                                    className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-700/60 dark:bg-amber-950/40 dark:text-amber-200"
                                >
                                    <span>{savedWithoutReload}</span>
                                    <button
                                        type="button"
                                        onClick={() => window.location.reload()}
                                        className="rounded-lg bg-amber-700 px-3 py-1.5 text-xs font-semibold text-white hover:bg-amber-800"
                                    >
                                        Reload
                                    </button>
                                </div>
                            )}
                            {errors._form && (
                                <p role="alert" className="mb-4 text-sm text-rose-600 dark:text-rose-400">
                                    {errors._form}
                                </p>
                            )}
                            <CollabContext.Provider
                                value={{
                                    fieldPeers,
                                    liveUpdatedFields,
                                    fieldConflicts,
                                    liveDocAuthors,
                                    onFieldFocus,
                                    onFieldBlur,
                                }}
                            >
                                <SchemaRenderer
                                    nodes={page.form_schema}
                                    formData={formData}
                                    formErrors={errors}
                                    relationOptions={{}}
                                    uploadEndpoint={`${panel.prefix}/upload`}
                                    onChange={(k, v) => {
                                        const next = { ...formRef.current.formData, [k]: v };
                                        formRef.current = { formData: next, baseline: formRef.current.baseline };
                                        setFormData(next);
                                        pushDocEdit(k);
                                    }}
                                />
                            </CollabContext.Provider>
                        </div>
                        {page.has_submit && (
                            <div className="flex justify-end">
                                <button
                                    type="submit"
                                    disabled={saving || Boolean(savedWithoutReload)}
                                    className="inline-flex items-center gap-2 rounded-lg bg-cyan-700 px-5 py-2 text-sm font-semibold text-white shadow-xs hover:bg-cyan-800 disabled:opacity-50"
                                >
                                    {saving ? (
                                        <Loader2 className="h-4 w-4 animate-spin" />
                                    ) : (
                                        <Save className="h-4 w-4" />
                                    )}
                                    {tLabel(page.submit_label)}
                                </button>
                            </div>
                        )}
                    </form>
                )}

                {commentsEnabled && (
                    <CommentsPanel prefix={panel.prefix} target={targetKey} viewer={panel.collaboration?.viewer} />
                )}
            </div>
        </AdminLayout>
    );
}
