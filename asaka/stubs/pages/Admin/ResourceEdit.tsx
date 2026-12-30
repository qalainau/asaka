import { useLiveValidation } from '@/lib/liveValidation';
import { Head, Link, router } from '@inertiajs/react';
import { ArrowLeft, Eye, Loader2, Save, Trash2 } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import ActionModal, { type ActionDef } from '@/components/ActionModal';
import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import {
    CollabContext,
    CommentsPanel,
    type FieldConflictInfo,
    PresenceBar,
    useLiveDocCollaboration,
    usePresenceWatcher,
} from '@/components/Collaboration';
import {
    type AsakaNotification,
    RECORD_SAVED_EVENT,
    type RecordSaved,
    watchRecord,
} from '@/components/NotificationCenter';
import RelationManagerPanel, { type RelationTabDef } from '@/components/RelationManagerPanel';
import SchemaRenderer, {
    collectFieldsFromSchema,
    ScreenContext,
    SectionSaveContext,
    withoutReadOnly,
    type SchemaField,
    type SchemaNode,
    type SchemaOption,
} from '@/components/SchemaRenderer';
import WidgetRenderer, { type WidgetPayload } from '@/components/WidgetRenderer';
import { scheduleFocusFirstError } from '@/lib/a11y';
import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';
import { applyNodePatches } from '@/lib/schemaPatch';
import { LOST_CHANGES_KEY, useUnsavedChanges } from '@/lib/unsaved';
import { valueToString } from '@/lib/string';

type RecordActionMeta = Record<string, { visible?: boolean; disabled?: boolean; url?: string }>;

type StaleChange = { field: string; label: string; current: unknown };

// section is the section whose save was refused, so that "Save mine anyway" saves that section again.
type StaleState = { version: string; changed: StaleChange[]; section?: SchemaNode };

// A tab's own id, sent with a save so that the tab ignores the "someone saved" event of its own save.
function newClientId(): string {
    return typeof crypto !== 'undefined' && 'randomUUID' in crypto
        ? crypto.randomUUID()
        : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

function sameValue(a: unknown, b: unknown): boolean {
    return JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
}

// adoptSaved puts what the server stored into the form, but only in a field that still holds
// what was sent: a character typed while the save was in flight is not overwritten.
function adoptSaved(
    data: Record<string, unknown>,
    saved: Record<string, unknown>,
    sent: Record<string, unknown>,
): Record<string, unknown> {
    const next = { ...data };
    for (const [name, value] of Object.entries(saved)) {
        if (!(name in sent) || sameValue(data[name], sent[name])) next[name] = value;
    }
    return next;
}

function showValue(value: unknown, empty: string): string {
    if (value === null || value === undefined || value === '') return empty;
    return typeof value === 'object' ? JSON.stringify(value) : valueToString(value);
}

type ResourceSchemaProp = {
    live_validation?: boolean;
    slug: string;
    label: string;
    singular_label: string;
    cluster?: string;
    has_view_page?: boolean;
    fields: SchemaField[];
    form_schema?: SchemaNode[];
    header_actions?: ActionDef[];
    row_actions?: ActionDef[];
    relations?: RelationTabDef[];
    disable_presence?: boolean;
    disable_comments?: boolean;
    disable_live_fields?: boolean;
};

export default function ResourceEdit({
    panel,
    nav,
    resource,
    record,
    record_version: recordVersion,
    record_history: recordHistory,
    record_meta,
    relation_options = {},
    header_widgets,
    footer_widgets,
    flash,
    notifications,
}: {
    panel: PanelMeta;
    nav: NavItemDef[];
    resource: ResourceSchemaProp;
    record: Record<string, unknown>;
    record_version?: string;
    record_history?: boolean;
    record_meta?: { can_delete?: boolean; actions?: RecordActionMeta };
    relation_options?: Record<string, SchemaOption[]>;
    header_widgets?: WidgetPayload[];
    footer_widgets?: WidgetPayload[];
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
}) {
    const { t, tLabel } = useI18n();
    const id = record.id as string | number;
    const [formData, setFormData] = useState<Record<string, unknown>>({ ...record });
    // The form's values when it opened, and the version that went with them: the
    // baseline of the unsaved warning, and what a 409 compares to name the fields
    // that someone else changed. They move only when the form adopts new data (see
    // below); the recordVersion prop may be newer than the values in the inputs.
    const [original, setOriginal] = useState<Record<string, unknown>>({ ...record });
    const [version, setVersion] = useState<string | undefined>(recordVersion);
    const dirty = useMemo(() => JSON.stringify(formData) !== JSON.stringify(original), [formData, original]);
    const leave = useUnsavedChanges(dirty, t('unsavedConfirm'));
    const form = useRef({ formData, original });
    form.current = { formData, original };
    const clientId = useRef(newClientId()).current;
    const [stale, setStale] = useState<StaleState | null>(null);
    const [remoteSaved, setRemoteSaved] = useState(false);

    // Inertia keeps this component's state when the page reloads its props (a record
    // action does, and so does a tenant switch). A newer recordVersion with the
    // inputs untouched is adopted with its record; with the inputs edited it must
    // not be sent as if the form had seen it: the banner offers to reload instead,
    // and a save is refused until then.
    const latest = useRef({ dirty, record });
    latest.current = { dirty, record };
    useEffect(() => {
        if (!recordVersion || recordVersion === version) return;
        if (latest.current.dirty) {
            setRemoteSaved(true);
            return;
        }
        setFormData({ ...latest.current.record });
        setOriginal({ ...latest.current.record });
        setVersion(recordVersion);
        setStale(null);
        setRemoteSaved(false);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [recordVersion]);
    const [liveResponses, setLiveResponses] = useState(0);
    const [liveError, setLiveError] = useState(false);
    const [dynamicOptions, setDynamicOptions] = useState<Record<string, SchemaOption[]>>(relation_options);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [saving, setSaving] = useState(false);
    const [savedWithoutReload, setSavedWithoutReload] = useState<string | null>(null);
    // The key of the section that is being saved on its own, and the toast that tells it was.
    const [savingSection, setSavingSection] = useState<string | null>(null);
    const [sectionToast, setSectionToast] = useState<string | null>(null);
    const [activeAction, setActiveAction] = useState<ActionDef | null>(null);
    const [activeRelIdx, setActiveRelIdx] = useState(0);

    const relations = resource.relations ?? [];
    const [nodes, setNodes] = useState<SchemaNode[]>(() =>
        resource.form_schema && resource.form_schema.length > 0
            ? resource.form_schema
            : (resource.fields ?? []).map((f) => ({ kind: 'field', field: f })),
    );

    const targetKey = `${resource.slug}/${id}`;
    const presenceEnabled = Boolean(panel.collaboration?.presence && !resource.disable_presence);
    const commentsEnabled = Boolean(panel.collaboration?.comments && !resource.disable_comments);
    const liveFieldsEnabled = Boolean(
        panel.collaboration?.live_fields && !resource.disable_live_fields && recordVersion,
    );
    const collabWatchActive = presenceEnabled || commentsEnabled || liveFieldsEnabled;

    const { peers, fieldPeers, onFieldFocus, onFieldBlur } = usePresenceWatcher({
        prefix: panel.prefix,
        target: targetKey,
        clientId,
        mode: 'edit',
        presenceEnabled,
        watchEnabled: collabWatchActive,
    });

    const docFieldTypes = useMemo(() => {
        const map: Record<string, 'rich_editor' | 'markdown_editor'> = {};
        for (const f of collectFieldsFromSchema(nodes)) {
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
    }, [nodes]);

    const getDocFieldValue = useCallback((field: string) => valueToString(form.current.formData[field] ?? ''), []);
    const applyMergedDocValue = useCallback((field: string, merged: string) => {
        setFormData((prev) => ({ ...prev, [field]: merged }));
    }, []);

    const { liveDocAuthors, pushDocEdit, resetDocBaselines } = useLiveDocCollaboration({
        enabled: liveFieldsEnabled,
        prefix: panel.prefix,
        target: targetKey,
        clientId,
        docFieldTypes,
        getCurrentValue: getDocFieldValue,
        applyMergedValue: applyMergedDocValue,
    });

    const [liveUpdatedFields, setLiveUpdatedFields] = useState<Record<string, boolean>>({});
    const [rawConflicts, setRawConflicts] = useState<Record<string, unknown>>({});
    const pendingRemoteVersionRef = useRef<string | undefined>(undefined);
    const liveTimersRef = useRef<Record<string, number>>({});

    const markFieldLiveUpdated = useCallback((field: string) => {
        setLiveUpdatedFields((prev) => ({ ...prev, [field]: true }));
        if (liveTimersRef.current[field]) window.clearTimeout(liveTimersRef.current[field]);
        liveTimersRef.current[field] = window.setTimeout(() => {
            setLiveUpdatedFields((prev) => {
                const next = { ...prev };
                delete next[field];
                return next;
            });
        }, 4200);
    }, []);

    useEffect(() => {
        return () => {
            Object.values(liveTimersRef.current).forEach((id) => window.clearTimeout(id));
        };
    }, []);

    const fieldConflicts = useMemo(() => {
        const out: Record<string, FieldConflictInfo> = {};
        for (const [field, remoteValue] of Object.entries(rawConflicts)) {
            out[field] = {
                remoteValue,
                onUseRemote: () => {
                    setFormData((prev) => ({ ...prev, [field]: remoteValue }));
                    setOriginal((prev) => ({ ...prev, [field]: remoteValue }));
                    setRawConflicts((prev) => {
                        const next = { ...prev };
                        delete next[field];
                        if (Object.keys(next).length === 0 && pendingRemoteVersionRef.current) {
                            setVersion(pendingRemoteVersionRef.current);
                            pendingRemoteVersionRef.current = undefined;
                        }
                        return next;
                    });
                },
                onKeepMine: () => {
                    setOriginal((prev) => ({ ...prev, [field]: remoteValue }));
                    setRawConflicts((prev) => {
                        const next = { ...prev };
                        delete next[field];
                        if (Object.keys(next).length === 0 && pendingRemoteVersionRef.current) {
                            setVersion(pendingRemoteVersionRef.current);
                            pendingRemoteVersionRef.current = undefined;
                        }
                        return next;
                    });
                },
            };
        }
        return out;
    }, [rawConflicts]);

    const validation = useLiveValidation(
        `${panel.prefix}/${resource.slug}/${id}`,
        'PUT',
        resource.live_validation !== false && !saving && !savingSection,
        formData,
        setErrors,
        nodes,
    );

    const handleFieldChange = async (name: string, value: unknown) => {
        const prevState = formData;
        const nextState = { ...formData, [name]: value };
        form.current = { formData: nextState, original: form.current.original };
        setFormData(nextState);
        pushDocEdit(name);
        const fieldDef = (resource.fields ?? []).find((f) => f.name === name);
        if (fieldDef && (fieldDef as unknown as { live?: boolean }).live) {
            try {
                const res = await fetch(`${panel.prefix}/${resource.slug}/live`, {
                    method: 'POST',
                    headers: asakaHeaders(true),
                    body: JSON.stringify({ changed_field: name, state: nextState, previous_state: prevState }),
                });
                if (!res.ok) throw new Error('Live update failed');
                if (res.ok) {
                    const data = await res.json();
                    setLiveResponses((n) => n + 1);
                    setLiveError(false);
                    if (data.updates && Object.keys(data.updates).length > 0) {
                        setFormData((prev) => ({ ...prev, ...data.updates }));
                    }
                    if (data.options && Object.keys(data.options).length > 0) {
                        setDynamicOptions((prev) => ({ ...prev, ...data.options }));
                    }
                    if (data.nodes && Object.keys(data.nodes).length > 0) {
                        setNodes((prev) => applyNodePatches(prev, data.nodes));
                    }
                }
            } catch {
                setLiveError(true);
            }
        }
    };

    // Another page saved this record while this one is open (the server tells the
    // notifications stream, which the layout holds, and it tells this page).
    useEffect(() => {
        if (!recordVersion) return;
        const adoptRemoteState = async () => {
            try {
                const res = await fetch(`${panel.prefix}/_collab/state?target=${encodeURIComponent(targetKey)}`, {
                    headers: { Accept: 'application/json' },
                });
                if (!res.ok) {
                    setRemoteSaved(true);
                    return;
                }
                const data = (await res.json()) as { version?: string; record?: Record<string, unknown> };
                if (!data.record) {
                    setRemoteSaved(true);
                    return;
                }
                const now = form.current;
                const nextOriginal = { ...now.original };
                const nextData = { ...now.formData };
                const conflicts: Record<string, unknown> = {};
                let anyClash = false;

                for (const [k, remoteVal] of Object.entries(data.record)) {
                    const remoteMoved = !sameValue(remoteVal, now.original[k]);
                    const localEdited = !sameValue(now.formData[k], now.original[k]);
                    if (!localEdited) {
                        nextOriginal[k] = remoteVal;
                        nextData[k] = remoteVal;
                        if (remoteMoved) {
                            markFieldLiveUpdated(k);
                        }
                    } else if (remoteMoved && !sameValue(now.formData[k], remoteVal)) {
                        anyClash = true;
                        conflicts[k] = remoteVal;
                    } else if (remoteMoved && sameValue(now.formData[k], remoteVal)) {
                        nextOriginal[k] = remoteVal;
                    }
                }

                setOriginal(nextOriginal);
                setFormData(nextData);
                resetDocBaselines(data.record);

                if (anyClash) {
                    pendingRemoteVersionRef.current = data.version;
                    setRawConflicts((prev) => ({ ...prev, ...conflicts }));
                } else if (data.version) {
                    setVersion(data.version);
                    setStale(null);
                    setRemoteSaved(false);
                }
            } catch {
                setRemoteSaved(true);
            }
        };

        const onSaved = (event: Event) => {
            const saved = (event as CustomEvent<RecordSaved>).detail;
            if (saved.resource === resource.slug && String(saved.key) === String(id) && saved.client !== clientId) {
                if (liveFieldsEnabled) {
                    void adoptRemoteState();
                } else {
                    setRemoteSaved(true);
                }
            }
        };
        window.addEventListener(RECORD_SAVED_EVENT, onSaved);
        const unwatch = collabWatchActive ? () => {} : watchRecord(resource.slug, id);
        return () => {
            window.removeEventListener(RECORD_SAVED_EVENT, onSaved);
            unwatch();
        };
    }, [
        resource.slug,
        id,
        recordVersion,
        clientId,
        liveFieldsEnabled,
        collabWatchActive,
        panel.prefix,
        targetKey,
        markFieldLiveUpdated,
        resetDocBaselines,
    ]);

    const save = async (version: string | undefined) => {
        if (saving || savedWithoutReload) return;
        validation.cancel();
        setSaving(true);
        setErrors({});
        try {
            const payload: Record<string, unknown> = { ...withoutReadOnly(formData, nodes), _client: clientId };
            if (version) {
                payload._version = version;
                payload._original = original;
            }
            // A save that worked answers with a redirect to the list. Following it would repeat the PUT
            // on the list's URL, so it is not followed: the redirect itself is the success.
            const res = await fetch(`${panel.prefix}/${resource.slug}/${id}`, {
                method: 'PUT',
                headers: asakaHeaders(true),
                body: JSON.stringify(payload),
                redirect: 'manual',
            });
            if (res.status === 409) {
                const body = await res.json().catch(() => null);
                if (body?.code === 'stale') {
                    setStale({ version: body.version, changed: body.changed ?? [] });
                    setRemoteSaved(false);
                    return;
                }
            }
            if (res.status === 422) {
                const body = await res.json();
                const errs = body.errors ?? {};
                setErrors(errs);
                scheduleFocusFirstError(errs);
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
                    setSavedWithoutReload(
                        body.message ||
                            'Changes were saved, but reloading the latest state failed. Refresh the page before submitting again.',
                    );
                    leave();
                    return;
                }
            }
            leave();
            router.visit(`${panel.prefix}/${resource.slug}`);
        } finally {
            setSaving(false);
        }
    };

    // Save one section: only its fields go to the server (with the version of the whole
    // record). Everything the user typed in the other sections stays as it is, unsaved.
    const saveSection = async (node: SchemaNode, withVersion: string | undefined = version) => {
        if (!node.key || savedWithoutReload) return;
        const editable = withoutReadOnly(formData, node.children);
        const names = collectFieldsFromSchema(node.children).map((f) => f.name);
        const values = Object.fromEntries(Object.entries(editable).filter(([name]) => names.includes(name)));
        validation.cancel();
        setSavingSection(node.key);
        setSectionToast(null);
        setStale(null);
        setErrors({});
        try {
            const payload: Record<string, unknown> = { ...values, _section: node.key, _client: clientId };
            if (withVersion) {
                payload._version = withVersion;
                payload._original = original;
            }
            const res = await fetch(`${panel.prefix}/${resource.slug}/${id}`, {
                method: 'PUT',
                headers: asakaHeaders(true),
                body: JSON.stringify(payload),
            });
            if (res.status === 409) {
                const body = await res.json().catch(() => null);
                if (body?.code === 'stale') {
                    setStale({ version: body.version, changed: body.changed ?? [], section: node });
                    setRemoteSaved(false);
                    return;
                }
            }
            if (res.status === 422) {
                const body = await res.json();
                const errs = body.errors ?? {};
                setErrors(errs);
                scheduleFocusFirstError(errs);
                return;
            }
            if (!res.ok) {
                setErrors({ _form: t('bulkRequestFailed') });
                return;
            }
            const body = (await res.json()) as {
                version?: string;
                values?: Record<string, unknown>;
                record?: Record<string, unknown> | null;
                out_of_scope?: boolean;
                saved_without_reload?: boolean;
                message?: string;
            };
            if (body.saved_without_reload) {
                setSavedWithoutReload(
                    body.message ||
                        'Changes were saved, but reloading the latest state failed. Refresh the page before submitting again.',
                );
                leave();
                return;
            }
            const saved = body.values ?? {};
            // What the inputs hold now, not when the save started: the user may have typed meanwhile.
            const now = form.current;
            if (body.out_of_scope) {
                // The row was saved and left the user's list: nothing else on this page can be saved
                // now. The server flashed the message for the list; what was typed in other sections
                // is lost, and the list says so until it is dismissed.
                const othersEdited = Object.keys(now.formData).some(
                    (name) => !names.includes(name) && !sameValue(now.formData[name], now.original[name]),
                );
                if (othersEdited) {
                    try {
                        window.sessionStorage.setItem(LOST_CHANGES_KEY, t('sectionSavedOutOfScopeLost'));
                    } catch {
                        // no storage: the list shows only the server's message
                    }
                }
                leave();
                router.visit(`${panel.prefix}/${resource.slug}`);
                return;
            }
            const current = body.record ?? {};
            const mine = new Set(names);
            // A field outside the section is replaced by what is stored now unless the user edited it.
            // If the user edited one whose stored value changed too, the old version stays, so that the
            // next full save is refused (409) and shows both, instead of writing old values back.
            let clash = false;
            const nextOriginal: Record<string, unknown> = { ...now.original, ...saved };
            // A field of the section that the user typed in while the save was out keeps what they typed.
            const nextData: Record<string, unknown> = adoptSaved(now.formData, saved, values);
            for (const [name, value] of Object.entries(current)) {
                if (mine.has(name)) continue;
                const edited = !sameValue(now.formData[name], now.original[name]);
                const moved = !sameValue(value, now.original[name]);
                if (!edited) {
                    nextOriginal[name] = value;
                    nextData[name] = value;
                } else if (moved) {
                    clash = true;
                }
            }
            if (body.version && !clash) setVersion(body.version);
            setOriginal(nextOriginal);
            setFormData(nextData);
            setSectionToast(t('sectionSaved', { label: tLabel(node.label ?? node.key) }));
        } finally {
            setSavingSection(null);
        }
    };

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        setStale(null);
        await save(version);
    };

    // Throw the changes away and open the record again, as it is now.
    const reload = () => {
        leave();
        router.visit(window.location.href, { preserveState: false, replace: true });
    };

    const saveMine = async () => {
        const version = stale?.version;
        const section = stale?.section;
        setStale(null);
        if (section) {
            await saveSection(section, version);
            return;
        }
        await save(version);
    };

    const handleDelete = () => {
        if (!window.confirm(t('confirmDelete', { label: tLabel(resource.singular_label), id }))) return;
        router.delete(`${panel.prefix}/${resource.slug}/${id}`);
    };

    return (
        <AdminLayout
            panel={panel}
            nav={nav}
            activeSlug={resource.slug}
            activeCluster={resource.cluster}
            flash={sectionToast ?? flash}
            notifications={sectionToast ? undefined : notifications}
        >
            <Head title={`${t('editRecord', { label: tLabel(resource.singular_label), id })} — ${panel.title}`} />

            <ActionModal
                action={activeAction}
                endpoint={activeAction ? `${panel.prefix}/${resource.slug}/actions/${activeAction.name}` : ''}
                ids={[id]}
                prefix={panel.prefix}
                relationOptions={dynamicOptions}
                onClose={() => setActiveAction(null)}
            />

            <div className="space-y-6">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                        <Link
                            href={`${panel.prefix}/${resource.slug}`}
                            className="inline-flex items-center gap-1 text-xs font-medium text-slate-500 hover:text-cyan-800 dark:text-slate-400 dark:hover:text-cyan-300"
                        >
                            <ArrowLeft className="h-3.5 w-3.5 rtl:rotate-180" />
                            {t('backTo', { label: tLabel(resource.label) })}
                        </Link>
                        <h1 className="mt-1 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
                            {t('editRecord', { label: tLabel(resource.singular_label), id })}
                        </h1>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                        <PresenceBar peers={peers} />
                        {(resource.header_actions ?? []).map((act) => (
                            <button
                                key={act.name}
                                type="button"
                                data-asaka-action={act.name}
                                disabled={act.disabled}
                                onClick={() => setActiveAction(act)}
                                className="rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                            >
                                {tLabel(act.label)}
                            </button>
                        ))}
                        {(resource.row_actions ?? [])
                            .filter((act) => act.on_record_page && record_meta?.actions?.[act.name]?.visible === true)
                            .map((act) => {
                                const rm = record_meta?.actions?.[act.name];
                                const url = rm?.url ?? act.url;
                                const cls =
                                    'rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200';
                                if (url) {
                                    return act.open_in_new_tab ? (
                                        <a
                                            key={act.name}
                                            href={url}
                                            target="_blank"
                                            rel="noopener noreferrer"
                                            className={cls}
                                        >
                                            {tLabel(act.label)}
                                        </a>
                                    ) : (
                                        <Link key={act.name} href={url} className={cls}>
                                            {tLabel(act.label)}
                                        </Link>
                                    );
                                }
                                return (
                                    <button
                                        key={act.name}
                                        type="button"
                                        disabled={rm?.disabled === true}
                                        data-asaka-action={act.name}
                                        onClick={() => setActiveAction(act)}
                                        className={cls}
                                    >
                                        {tLabel(act.label)}
                                    </button>
                                );
                            })}
                        {resource.has_view_page && (
                            <Link
                                href={`${panel.prefix}/${resource.slug}/${id}`}
                                className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                            >
                                <Eye className="h-3.5 w-3.5" />
                                {t('view')}
                            </Link>
                        )}
                        {record_meta?.can_delete !== false && (
                            <button
                                type="button"
                                onClick={handleDelete}
                                className="inline-flex items-center gap-1.5 rounded-lg border border-rose-300 bg-white px-3.5 py-2 text-xs font-semibold text-rose-600 hover:bg-rose-50 dark:border-rose-800 dark:bg-slate-900 dark:text-rose-400"
                            >
                                <Trash2 className="h-3.5 w-3.5" />
                                {t('delete')}
                            </button>
                        )}
                    </div>
                </div>

                <WidgetRenderer widgets={header_widgets} />

                {stale && (
                    <div
                        role="alert"
                        className="rounded-xl border border-amber-300 bg-amber-50 p-4 text-sm text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-200"
                    >
                        <p className="font-semibold">{t('staleTitle')}</p>
                        {stale.changed.length > 0 && (
                            <div className="mt-2">
                                <p className="text-xs font-semibold">{t('staleChangedHeading')}</p>
                                <ul className="mt-1 list-disc space-y-0.5 ps-5">
                                    {stale.changed.map((c) => (
                                        <li key={c.field}>
                                            <span className="font-medium">{tLabel(c.label)}:</span>{' '}
                                            <bdi>{showValue(c.current, t('emptyValue'))}</bdi>
                                        </li>
                                    ))}
                                </ul>
                            </div>
                        )}
                        <div className="mt-3 flex flex-wrap gap-2">
                            <button
                                type="button"
                                onClick={reload}
                                className="rounded-lg border border-amber-400 bg-white px-3 py-1.5 text-xs font-semibold text-amber-900 hover:bg-amber-100 dark:border-amber-700 dark:bg-slate-900 dark:text-amber-200"
                            >
                                {t('staleReload')}
                            </button>
                            <button
                                type="button"
                                disabled={saving}
                                onClick={saveMine}
                                className="rounded-lg bg-amber-800 px-3 py-1.5 text-xs font-semibold text-white hover:bg-amber-900 disabled:opacity-50"
                            >
                                {t('staleSaveMine')}
                            </button>
                        </div>
                    </div>
                )}

                {remoteSaved && !stale && (
                    <div
                        role="status"
                        className="rounded-xl border border-sky-300 bg-sky-50 p-4 text-sm text-sky-900 dark:border-sky-800 dark:bg-sky-950/40 dark:text-sky-200"
                    >
                        <p className="font-semibold">{t('remoteSavedTitle')}</p>
                        <div className="mt-3 flex flex-wrap gap-2">
                            <button
                                type="button"
                                onClick={reload}
                                className="rounded-lg bg-sky-700 px-3 py-1.5 text-xs font-semibold text-white hover:bg-sky-800"
                            >
                                {t('remoteReload')}
                            </button>
                            <button
                                type="button"
                                onClick={() => setRemoteSaved(false)}
                                className="rounded-lg border border-sky-400 bg-white px-3 py-1.5 text-xs font-semibold text-sky-900 hover:bg-sky-100 dark:border-sky-700 dark:bg-slate-900 dark:text-sky-200"
                            >
                                {t('remoteKeepEditing')}
                            </button>
                        </div>
                    </div>
                )}

                <form
                    onFocus={validation.onFocus}
                    onBlur={validation.onBlur}
                    data-asaka-form="record"
                    data-asaka-live={liveResponses}
                    data-asaka-live-error={liveError ? 'true' : undefined}
                    onSubmit={handleSubmit}
                    className="space-y-5"
                >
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
                                    onClick={reload}
                                    className="rounded-lg bg-amber-700 px-3 py-1.5 text-xs font-semibold text-white hover:bg-amber-800"
                                >
                                    Reload
                                </button>
                            </div>
                        )}
                        {errors._form && (
                            <div
                                role="alert"
                                className="mb-4 rounded-lg border border-rose-500/30 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:bg-rose-950/40 dark:text-rose-300"
                            >
                                {errors._form}
                            </div>
                        )}
                        <ScreenContext.Provider value="edit">
                            <SectionSaveContext.Provider
                                value={{ saving: savingSection, save: (node) => void saveSection(node) }}
                            >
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
                                        nodes={nodes}
                                        formData={formData}
                                        formErrors={errors}
                                        relationOptions={dynamicOptions}
                                        resourceSlug={resource.slug}
                                        uploadEndpoint={`${panel.prefix}/upload`}
                                        onChange={handleFieldChange}
                                    />
                                </CollabContext.Provider>
                            </SectionSaveContext.Provider>
                        </ScreenContext.Provider>
                    </div>

                    <div className="flex items-center justify-end gap-3">
                        <Link
                            href={`${panel.prefix}/${resource.slug}`}
                            onClick={leave}
                            className="rounded-lg border border-slate-300 bg-white px-4 py-2 text-sm font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                        >
                            {t('cancel')}
                        </Link>
                        <button
                            type="submit"
                            disabled={saving || Boolean(savedWithoutReload)}
                            className="inline-flex items-center gap-2 rounded-lg bg-cyan-700 px-5 py-2 text-sm font-semibold text-white shadow-xs hover:bg-cyan-800 disabled:opacity-50"
                        >
                            {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
                            {t('saveRecord')}
                        </button>
                    </div>
                </form>

                {relations.length > 0 && (
                    <div className="space-y-3">
                        {relations.length > 1 && (
                            <div className="flex gap-2 border-b border-slate-200 dark:border-slate-800">
                                {relations.map((rel, idx) => (
                                    <button
                                        key={rel.slug}
                                        type="button"
                                        aria-pressed={idx === activeRelIdx}
                                        onClick={() => setActiveRelIdx(idx)}
                                        className={`focus-visible:ring-2 focus-visible:ring-cyan-500 border-b-2 px-3 py-2 text-xs font-semibold ${
                                            idx === activeRelIdx
                                                ? 'border-cyan-500 text-cyan-700 dark:text-cyan-400'
                                                : 'border-transparent text-slate-500 dark:text-slate-400 hover:text-slate-800'
                                        }`}
                                    >
                                        {tLabel(rel.label)}
                                    </button>
                                ))}
                            </div>
                        )}
                        <RelationManagerPanel
                            prefix={panel.prefix}
                            resourceSlug={resource.slug}
                            recordId={id}
                            relation={relations[activeRelIdx] ?? relations[0]}
                        />
                    </div>
                )}

                {recordHistory && (
                    <Link
                        className="text-sm font-semibold text-cyan-700 underline focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-cyan-400"
                        href={`${panel.prefix}/${resource.slug}/${encodeURIComponent(id)}#history`}
                    >
                        {t('history')}
                    </Link>
                )}

                {commentsEnabled && (
                    <CommentsPanel prefix={panel.prefix} target={targetKey} viewer={panel.collaboration?.viewer} />
                )}

                <WidgetRenderer widgets={footer_widgets} />
            </div>
        </AdminLayout>
    );
}
