import { useLiveValidation } from '@/lib/liveValidation';
import { Head, Link, router } from '@inertiajs/react';
import { ArrowLeft, Loader2, Save } from 'lucide-react';
import { useMemo, useState } from 'react';

import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import type { AsakaNotification } from '@/components/NotificationCenter';
import SchemaRenderer, {
    ScreenContext,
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
import { useUnsavedChanges } from '@/lib/unsaved';

type ResourceSchemaProp = {
    live_validation?: boolean;
    slug: string;
    label: string;
    singular_label: string;
    cluster?: string;
    fields: SchemaField[];
    form_schema?: SchemaNode[];
};

export default function ResourceCreate({
    panel,
    nav,
    resource,
    relation_options = {},
    initial_values,
    replicate_of,
    header_widgets,
    footer_widgets,
    flash,
    notifications,
}: {
    panel: PanelMeta;
    nav: NavItemDef[];
    resource: ResourceSchemaProp;
    relation_options?: Record<string, SchemaOption[]>;
    // The values of the row that this form copies, and which row it is (Resource.Replicate).
    initial_values?: Record<string, unknown>;
    replicate_of?: { key: string | number; label?: string };
    header_widgets?: WidgetPayload[];
    footer_widgets?: WidgetPayload[];
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
}) {
    const [formData, setFormData] = useState<Record<string, unknown>>(() => {
        const init: Record<string, unknown> = {};
        for (const f of resource.fields ?? []) {
            if (f.default !== undefined) init[f.name] = f.default;
        }
        return { ...init, ...(initial_values ?? {}) };
    });
    const { t, tLabel } = useI18n();
    // The baseline of the unsaved warning: the form as it opened. A copy starts
    // from the row's values, so it is not "changed" until the user changes it.
    const [initial] = useState(() => JSON.stringify(formData));
    const dirty = useMemo(() => JSON.stringify(formData) !== initial, [formData, initial]);
    const leave = useUnsavedChanges(dirty, t('unsavedConfirm'));
    const [liveResponses, setLiveResponses] = useState(0);
    const [liveError, setLiveError] = useState(false);
    const [dynamicOptions, setDynamicOptions] = useState<Record<string, SchemaOption[]>>(relation_options);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [saving, setSaving] = useState(false);

    const [nodes, setNodes] = useState<SchemaNode[]>(() =>
        resource.form_schema && resource.form_schema.length > 0
            ? resource.form_schema
            : (resource.fields ?? []).map((f) => ({ kind: 'field', field: f })),
    );

    const validation = useLiveValidation(
        `${panel.prefix}/${resource.slug}`,
        'POST',
        resource.live_validation !== false && !saving,
        formData,
        setErrors,
        nodes,
    );

    const handleFieldChange = async (name: string, value: unknown) => {
        const prevState = formData;
        const nextState = { ...formData, [name]: value };
        setFormData(nextState);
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

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        validation.cancel();
        setSaving(true);
        setErrors({});
        try {
            const res = await fetch(`${panel.prefix}/${resource.slug}`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({
                    ...withoutReadOnly(formData, nodes),
                    ...(replicate_of ? { _replicate_of: replicate_of.key } : {}),
                }),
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
            leave();
            router.visit(`${panel.prefix}/${resource.slug}`);
        } finally {
            setSaving(false);
        }
    };

    return (
        <AdminLayout
            panel={panel}
            nav={nav}
            activeSlug={resource.slug}
            activeCluster={resource.cluster}
            flash={flash}
            notifications={notifications}
        >
            <Head title={`${t('createRecord', { label: tLabel(resource.singular_label) })} — ${panel.title}`} />

            <div className="space-y-6">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                        <Link
                            href={`${panel.prefix}/${resource.slug}`}
                            className="inline-flex items-center gap-1 text-xs font-medium text-slate-500 hover:text-cyan-600 dark:text-slate-400"
                        >
                            <ArrowLeft className="h-3.5 w-3.5 rtl:rotate-180" />
                            {t('backTo', { label: tLabel(resource.label) })}
                        </Link>
                        <h1 className="mt-1 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
                            {t('createRecord', { label: tLabel(resource.singular_label) })}
                        </h1>
                    </div>
                </div>

                <WidgetRenderer widgets={header_widgets} />

                {replicate_of && (
                    <div
                        role="status"
                        className="rounded-xl border border-sky-300 bg-sky-50 px-4 py-3 text-sm text-sky-900 dark:border-sky-800 dark:bg-sky-950/40 dark:text-sky-200"
                    >
                        {t('replicateBanner', {
                            singular: tLabel(resource.singular_label),
                            key: replicate_of.key,
                        })}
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
                        {errors._form && (
                            <div
                                role="alert"
                                className="mb-4 rounded-lg border border-rose-500/30 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:bg-rose-950/40 dark:text-rose-300"
                            >
                                {errors._form}
                            </div>
                        )}
                        <ScreenContext.Provider value="create">
                            <SchemaRenderer
                                nodes={nodes}
                                formData={formData}
                                formErrors={errors}
                                relationOptions={dynamicOptions}
                                resourceSlug={resource.slug}
                                uploadEndpoint={`${panel.prefix}/upload`}
                                onChange={handleFieldChange}
                            />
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
                            disabled={saving}
                            className="inline-flex items-center gap-2 rounded-lg bg-cyan-700 px-5 py-2 text-sm font-semibold text-white shadow-xs hover:bg-cyan-800 disabled:opacity-50"
                        >
                            {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
                            {t('createRecord', { label: tLabel(resource.singular_label) })}
                        </button>
                    </div>
                </form>

                <WidgetRenderer widgets={footer_widgets} />
            </div>
        </AdminLayout>
    );
}
