import { Head, router } from '@inertiajs/react';
import { Loader2, Save } from 'lucide-react';
import { useState } from 'react';

import ActionModal, { type ActionDef } from '@/components/ActionModal';
import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import InfolistRenderer, { type InfolistNode } from '@/components/InfolistRenderer';
import type { AsakaNotification } from '@/components/NotificationCenter';
import SchemaRenderer, { type SchemaNode } from '@/components/SchemaRenderer';
import WidgetRenderer, { type WidgetPayload } from '@/components/WidgetRenderer';
import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';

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
};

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
    const { tLabel } = useI18n();
    const [formData, setFormData] = useState<Record<string, unknown>>({ ...state });
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [saving, setSaving] = useState(false);
    const [activeAction, setActiveAction] = useState<ActionDef | null>(null);

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        setSaving(true);
        setErrors({});
        try {
            const res = await fetch(`${panel.prefix}/pages/${page.slug}`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify(formData),
            });
            if (res.status === 422) {
                const body = await res.json();
                setErrors(body.errors ?? {});
                setSaving(false);
                return;
            }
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

                <WidgetRenderer widgets={widgets} />

                {page.infolist_schema && page.infolist_schema.length > 0 && (
                    <InfolistRenderer nodes={page.infolist_schema} record={state} />
                )}

                {page.form_schema && page.form_schema.length > 0 && (
                    <form data-asaka-form="page" onSubmit={handleSubmit} className="space-y-5">
                        <div className="rounded-2xl border border-slate-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900">
                            <SchemaRenderer
                                nodes={page.form_schema}
                                formData={formData}
                                formErrors={errors}
                                relationOptions={{}}
                                uploadEndpoint={`${panel.prefix}/upload`}
                                onChange={(k, v) => setFormData((prev) => ({ ...prev, [k]: v }))}
                            />
                        </div>
                        {page.has_submit && (
                            <div className="flex justify-end">
                                <button
                                    type="submit"
                                    disabled={saving}
                                    className="inline-flex items-center gap-2 rounded-lg bg-cyan-700 px-5 py-2 text-sm font-semibold text-white shadow-xs hover:bg-cyan-800 disabled:opacity-50"
                                >
                                    {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
                                    {tLabel(page.submit_label)}
                                </button>
                            </div>
                        )}
                    </form>
                )}
            </div>
        </AdminLayout>
    );
}
