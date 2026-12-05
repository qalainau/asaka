import { Head, Link, router } from '@inertiajs/react';
import { ArrowLeft, Eye, Loader2, Save, Trash2 } from 'lucide-react';
import { useState } from 'react';

import ActionModal, { type ActionDef } from '@/components/ActionModal';
import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import type { AsakaNotification } from '@/components/NotificationCenter';
import RelationManagerPanel, { type RelationTabDef } from '@/components/RelationManagerPanel';
import SchemaRenderer, { type SchemaField, type SchemaNode, type SchemaOption } from '@/components/SchemaRenderer';
import WidgetRenderer, { type WidgetPayload } from '@/components/WidgetRenderer';
import { asakaHeaders } from '@/lib/csrf';

type RecordActionMeta = Record<string, { visible?: boolean; disabled?: boolean; url?: string }>;

type ResourceSchemaProp = {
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
};

export default function ResourceEdit({
    panel,
    nav,
    resource,
    record,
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
    record_meta?: { can_delete?: boolean; actions?: RecordActionMeta };
    relation_options?: Record<string, SchemaOption[]>;
    header_widgets?: WidgetPayload[];
    footer_widgets?: WidgetPayload[];
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
}) {
    const id = record.id as string | number;
    const [formData, setFormData] = useState<Record<string, unknown>>({ ...record });
    const [dynamicOptions, setDynamicOptions] = useState<Record<string, SchemaOption[]>>(relation_options);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [saving, setSaving] = useState(false);
    const [activeAction, setActiveAction] = useState<ActionDef | null>(null);
    const [activeRelIdx, setActiveRelIdx] = useState(0);

    const relations = resource.relations ?? [];
    const nodes: SchemaNode[] =
        resource.form_schema && resource.form_schema.length > 0
            ? resource.form_schema
            : (resource.fields ?? []).map((f) => ({ kind: 'field', field: f }));

    const handleFieldChange = async (name: string, value: unknown) => {
        const nextState = { ...formData, [name]: value };
        setFormData(nextState);
        const fieldDef = (resource.fields ?? []).find((f) => f.name === name);
        if (fieldDef && (fieldDef as unknown as { live?: boolean }).live) {
            try {
                const res = await fetch(`${panel.prefix}/${resource.slug}/live`, {
                    method: 'POST',
                    headers: asakaHeaders(true),
                    body: JSON.stringify({ changed_field: name, state: nextState }),
                });
                if (res.ok) {
                    const data = await res.json();
                    if (data.updates && Object.keys(data.updates).length > 0) {
                        setFormData((prev) => ({ ...prev, ...data.updates }));
                    }
                    if (data.options && Object.keys(data.options).length > 0) {
                        setDynamicOptions((prev) => ({ ...prev, ...data.options }));
                    }
                }
            } catch {
                // ignore
            }
        }
    };

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        setSaving(true);
        setErrors({});
        try {
            const res = await fetch(`${panel.prefix}/${resource.slug}/${id}`, {
                method: 'PUT',
                headers: asakaHeaders(true),
                body: JSON.stringify(formData),
            });
            if (res.status === 422) {
                const body = await res.json();
                setErrors(body.errors ?? {});
                setSaving(false);
                return;
            }
            router.visit(`${panel.prefix}/${resource.slug}`);
        } finally {
            setSaving(false);
        }
    };

    const handleDelete = () => {
        if (!window.confirm(`Delete ${resource.singular_label} #${id}?`)) return;
        router.delete(`${panel.prefix}/${resource.slug}/${id}`);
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
            <Head title={`Edit ${resource.singular_label} #${id} — ${panel.title}`} />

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
                            className="inline-flex items-center gap-1 text-xs font-medium text-slate-500 hover:text-cyan-600 dark:text-slate-400"
                        >
                            <ArrowLeft className="h-3.5 w-3.5 rtl:rotate-180" />
                            Back to {resource.label}
                        </Link>
                        <h1 className="mt-1 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
                            Edit {resource.singular_label} #{id}
                        </h1>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                        {(resource.header_actions ?? []).map((act) => (
                            <button
                                key={act.name}
                                type="button"
                                onClick={() => setActiveAction(act)}
                                className="rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                            >
                                {act.label}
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
                                        <a key={act.name} href={url} target="_blank" rel="noopener noreferrer" className={cls}>
                                            {act.label}
                                        </a>
                                    ) : (
                                        <Link key={act.name} href={url} className={cls}>
                                            {act.label}
                                        </Link>
                                    );
                                }
                                return (
                                    <button
                                        key={act.name}
                                        type="button"
                                        disabled={rm?.disabled === true}
                                        onClick={() => setActiveAction(act)}
                                        className={cls}
                                    >
                                        {act.label}
                                    </button>
                                );
                            })}
                        {resource.has_view_page && (
                            <Link
                                href={`${panel.prefix}/${resource.slug}/${id}`}
                                className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                            >
                                <Eye className="h-3.5 w-3.5" />
                                View
                            </Link>
                        )}
                        {record_meta?.can_delete !== false && (
                            <button
                                type="button"
                                onClick={handleDelete}
                                className="inline-flex items-center gap-1.5 rounded-lg border border-rose-300 bg-white px-3.5 py-2 text-xs font-semibold text-rose-600 hover:bg-rose-50 dark:border-rose-800 dark:bg-slate-900 dark:text-rose-400"
                            >
                                <Trash2 className="h-3.5 w-3.5" />
                                Delete
                            </button>
                        )}
                    </div>
                </div>

                <WidgetRenderer widgets={header_widgets} />

                <form onSubmit={handleSubmit} className="space-y-5">
                    <div className="rounded-2xl border border-slate-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900">
                        {errors._form && (
                            <div
                                role="alert"
                                className="mb-4 rounded-lg border border-rose-500/30 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:bg-rose-950/40 dark:text-rose-300"
                            >
                                {errors._form}
                            </div>
                        )}
                        <SchemaRenderer
                            nodes={nodes}
                            formData={formData}
                            formErrors={errors}
                            relationOptions={dynamicOptions}
                            resourceSlug={resource.slug}
                            uploadEndpoint={`${panel.prefix}/upload`}
                            onChange={handleFieldChange}
                        />
                    </div>

                    <div className="flex items-center justify-end gap-3">
                        <Link
                            href={`${panel.prefix}/${resource.slug}`}
                            className="rounded-lg border border-slate-300 bg-white px-4 py-2 text-sm font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                        >
                            Cancel
                        </Link>
                        <button
                            type="submit"
                            disabled={saving}
                            className="inline-flex items-center gap-2 rounded-lg bg-cyan-600 px-5 py-2 text-sm font-semibold text-white shadow-xs hover:bg-cyan-700 disabled:opacity-50"
                        >
                            {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
                            Save changes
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
                                        onClick={() => setActiveRelIdx(idx)}
                                        className={`border-b-2 px-3 py-2 text-xs font-semibold ${
                                            idx === activeRelIdx
                                                ? 'border-cyan-500 text-cyan-600 dark:text-cyan-400'
                                                : 'border-transparent text-slate-500 hover:text-slate-800'
                                        }`}
                                    >
                                        {rel.label}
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

                <WidgetRenderer widgets={footer_widgets} />
            </div>
        </AdminLayout>
    );
}
