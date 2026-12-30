import { Head, Link, router } from '@inertiajs/react';
import { ArrowLeft, FileText, Pencil, Trash2 } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

import ActionModal, { type ActionDef } from '@/components/ActionModal';
import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import ApprovalPanel from '@/components/ApprovalPanel';
import { CommentsPanel, newCollabClientId, PresenceBar, usePresenceWatcher } from '@/components/Collaboration';
import InfolistRenderer, { type InfolistNode } from '@/components/InfolistRenderer';
import { type AsakaNotification, RECORD_SAVED_EVENT, type RecordSaved } from '@/components/NotificationCenter';
import RecordHistory from '@/components/RecordHistory';
import RelationManagerPanel, { type RelationTabDef } from '@/components/RelationManagerPanel';
import WidgetRenderer, { type WidgetPayload } from '@/components/WidgetRenderer';
import { useI18n } from '@/lib/i18n';

type RecordActionMeta = Record<string, { visible?: boolean; disabled?: boolean; url?: string }>;

type ResourceSchemaProp = {
    slug: string;
    label: string;
    singular_label: string;
    cluster?: string;
    infolist_schema?: InfolistNode[];
    header_actions?: ActionDef[];
    row_actions?: ActionDef[];
    relations?: RelationTabDef[];
    disable_presence?: boolean;
    disable_comments?: boolean;
    disable_live_fields?: boolean;
    has_approval?: boolean;
};

export default function ResourceView({
    panel,
    nav,
    resource,
    record,
    record_meta,
    record_history,
    record_version,
    header_widgets,
    footer_widgets,
    flash,
    notifications,
}: {
    panel: PanelMeta;
    nav: NavItemDef[];
    resource: ResourceSchemaProp;
    record: Record<string, unknown>;
    record_history?: boolean;
    record_version?: string;
    record_meta?: { can_update?: boolean; can_delete?: boolean; actions?: RecordActionMeta };
    header_widgets?: WidgetPayload[];
    footer_widgets?: WidgetPayload[];
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
}) {
    const { t, tLabel } = useI18n();
    const id = record.id as string | number;
    const [activeAction, setActiveAction] = useState<ActionDef | null>(null);
    const [activeRelIdx, setActiveRelIdx] = useState(0);
    const relations = resource.relations ?? [];
    const clientId = useRef(newCollabClientId()).current;
    const targetKey = `${resource.slug}/${id}`;
    const presenceEnabled = Boolean(panel.collaboration?.presence && !resource.disable_presence);
    const commentsEnabled = Boolean(panel.collaboration?.comments && !resource.disable_comments);
    const liveFieldsEnabled = Boolean(panel.collaboration?.live_fields && !resource.disable_live_fields);

    const { peers } = usePresenceWatcher({
        prefix: panel.prefix,
        target: targetKey,
        clientId,
        mode: 'view',
        presenceEnabled,
        watchEnabled: presenceEnabled || commentsEnabled || liveFieldsEnabled,
    });

    useEffect(() => {
        if (!liveFieldsEnabled) return;
        const onSaved = (ev: Event) => {
            const detail = (ev as CustomEvent<RecordSaved>).detail;
            if (detail?.resource === resource.slug && String(detail.key) === String(id)) {
                router.reload({ only: ['record', 'record_version', 'record_meta'] });
            }
        };
        window.addEventListener(RECORD_SAVED_EVENT, onSaved);
        return () => window.removeEventListener(RECORD_SAVED_EVENT, onSaved);
    }, [liveFieldsEnabled, resource.slug, id]);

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
            flash={flash}
            notifications={notifications}
        >
            <Head title={`${tLabel(resource.singular_label)} #${id} — ${panel.title}`} />

            <ActionModal
                action={activeAction}
                endpoint={activeAction ? `${panel.prefix}/${resource.slug}/actions/${activeAction.name}` : ''}
                ids={[id]}
                prefix={panel.prefix}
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
                            {t('backTo', { label: tLabel(resource.label) })}
                        </Link>
                        <h1 className="mt-1 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
                            {tLabel(resource.singular_label)} #{id}
                        </h1>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                        <PresenceBar peers={peers} />
                        {(resource.header_actions ?? []).map((act) => (
                            <button
                                key={act.name}
                                type="button"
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
                                        onClick={() => setActiveAction(act)}
                                        className={cls}
                                    >
                                        {tLabel(act.label)}
                                    </button>
                                );
                            })}
                        <a
                            href={`${panel.prefix}/${resource.slug}/${id}/pdf`}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                        >
                            <FileText className="h-3.5 w-3.5" />
                            {t('recordPdf')}
                        </a>
                        {record_meta?.can_update !== false && (
                            <Link
                                href={`${panel.prefix}/${resource.slug}/${id}/edit`}
                                className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-700 px-3.5 py-2 text-xs font-semibold text-white hover:bg-cyan-800"
                            >
                                <Pencil className="h-3.5 w-3.5" />
                                {t('edit')}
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

                <InfolistRenderer nodes={resource.infolist_schema ?? []} record={record} />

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
                                                : 'border-transparent text-slate-500 hover:text-slate-800'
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

                {resource.has_approval && (
                    <ApprovalPanel endpoint={`${panel.prefix}/${resource.slug}/${encodeURIComponent(id)}/approval`} />
                )}

                {record_history && record_version && (
                    <RecordHistory
                        key={`${resource.slug}/${id}`}
                        endpoint={`${panel.prefix}/${resource.slug}/${encodeURIComponent(id)}/history`}
                        version={record_version}
                    />
                )}

                {commentsEnabled && (
                    <CommentsPanel prefix={panel.prefix} target={targetKey} viewer={panel.collaboration?.viewer} />
                )}

                <WidgetRenderer widgets={footer_widgets} />
            </div>
        </AdminLayout>
    );
}
