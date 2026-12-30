import { Link2, Loader2, Pencil, Plus, Search, Trash2, Unlink, X } from 'lucide-react';
import { useCallback, useEffect, useId, useState } from 'react';

import SchemaRenderer, { type SchemaField, type SchemaNode, type SchemaOption } from '@/components/SchemaRenderer';
import { useDialogFocus } from '@/lib/useDialogFocus';
import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';
import { valueToString } from '@/lib/string';

export type RelationTabDef = {
    slug: string;
    label: string;
    type?: string;
    columns: { name: string; label: string; type?: string }[];
    fields?: SchemaField[];
    form_schema?: SchemaNode[];
    pivot_fields?: SchemaField[];
    can_create?: boolean;
    can_update?: boolean;
    can_delete?: boolean;
    can_attach?: boolean;
    can_detach?: boolean;
};

export default function RelationManagerPanel({
    prefix,
    resourceSlug,
    recordId,
    relation,
}: {
    prefix: string;
    resourceSlug: string;
    recordId: string | number;
    relation: RelationTabDef;
}) {
    const { t, tLabel } = useI18n();
    const [records, setRecords] = useState<Record<string, unknown>[]>([]);
    const [total, setTotal] = useState(0);
    const [search, setSearch] = useState('');
    const [loading, setLoading] = useState(false);

    const [modalMode, setModalMode] = useState<'create' | 'edit' | 'attach' | null>(null);
    const dialogTitleId = useId();
    const dialogRef = useDialogFocus<HTMLFormElement>(Boolean(modalMode), () => setModalMode(null));
    const [editingId, setEditingId] = useState<number | null>(null);
    const [formData, setFormData] = useState<Record<string, unknown>>({});
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [saving, setSaving] = useState(false);
    const [attachable, setAttachable] = useState<SchemaOption[]>([]);
    const [selectedAttachId, setSelectedAttachId] = useState('');
    const [actionError, setActionError] = useState('');

    const base = `${prefix}/${resourceSlug}/${recordId}/related/${relation.slug}`;

    const fetchRecords = useCallback(async () => {
        setLoading(true);
        try {
            const url = search ? `${base}?search=${encodeURIComponent(search)}` : base;
            const res = await fetch(url, { headers: { Accept: 'application/json' } });
            if (res.ok) {
                const data = await res.json();
                setRecords(data.records ?? []);
                setTotal(data.total ?? 0);
            }
        } finally {
            setLoading(false);
        }
    }, [base, search]);

    useEffect(() => {
        const timer = window.setTimeout(fetchRecords, 120);
        return () => window.clearTimeout(timer);
    }, [fetchRecords]);

    const openCreate = () => {
        setEditingId(null);
        setFormData({});
        setErrors({});
        setModalMode('create');
    };

    const openEdit = (rec: Record<string, unknown>) => {
        setEditingId(Number(rec.id));
        setFormData({ ...rec });
        setErrors({});
        setModalMode('edit');
    };

    const openAttach = async () => {
        setActionError('');
        setSelectedAttachId('');
        setFormData({});
        setErrors({});
        setModalMode('attach');
        const res = await fetch(`${base}/attachable`, { headers: { Accept: 'application/json' } });
        if (res.ok) {
            const data = await res.json();
            setAttachable(data.options ?? []);
        }
    };

    const handleSave = async (e: React.FormEvent) => {
        e.preventDefault();
        setSaving(true);
        setErrors({});
        try {
            let res: Response;
            if (modalMode === 'attach') {
                res = await fetch(`${base}/attach`, {
                    method: 'POST',
                    headers: asakaHeaders(true),
                    body: JSON.stringify({ related_id: Number(selectedAttachId), pivot: formData }),
                });
            } else if (modalMode === 'edit' && editingId) {
                res = await fetch(`${base}/${editingId}`, {
                    method: 'PUT',
                    headers: asakaHeaders(true),
                    body: JSON.stringify(formData),
                });
            } else {
                res = await fetch(base, {
                    method: 'POST',
                    headers: asakaHeaders(true),
                    body: JSON.stringify(formData),
                });
            }
            if (res.status === 422) {
                const body = await res.json();
                setErrors(body.errors ?? {});
                return;
            }
            setModalMode(null);
            setActionError('');
            void fetchRecords();
        } finally {
            setSaving(false);
        }
    };

    // A refused delete or detach (a 422 or 403 from the server) must say why,
    // or the row silently stays put.
    const removeRow = async (url: string) => {
        setActionError('');
        try {
            const res = await fetch(url, { method: 'DELETE', headers: asakaHeaders(false) });
            if (!res.ok) {
                const body = await res.json().catch(() => ({}));
                const message =
                    typeof body.error === 'string' ? body.error : Object.values(body.errors ?? {}).join(' ');
                setActionError(message || t('relRequestFailed'));
            }
        } catch {
            setActionError(t('relRequestFailed'));
        }
        void fetchRecords();
    };

    const handleDelete = async (childId: number) => {
        if (!window.confirm(t('relConfirmDelete'))) return;
        await removeRow(`${base}/${childId}`);
    };

    const handleDetach = async (childId: number) => {
        if (!window.confirm(t('relConfirmDetach'))) return;
        await removeRow(`${base}/detach/${childId}`);
    };

    const formNodes: SchemaNode[] =
        relation.form_schema && relation.form_schema.length > 0
            ? relation.form_schema
            : (relation.fields ?? []).map((f) => ({ kind: 'field', field: f }));

    const pivotNodes: SchemaNode[] = (relation.pivot_fields ?? []).map((f) => ({ kind: 'field', field: f }));

    return (
        <div className="rounded-[var(--asaka-table-radius,8px)] border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 px-4 py-3 dark:border-slate-800">
                <div className="flex items-center gap-2">
                    <h4 className="text-sm font-semibold text-slate-900 dark:text-white">{tLabel(relation.label)}</h4>
                    <span className="rounded-full bg-slate-100 px-2 py-0.5 text-xs font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                        {total}
                    </span>
                </div>
                <div className="flex items-center gap-2">
                    <div className="relative">
                        <Search className="pointer-events-none absolute start-2.5 top-2 h-3.5 w-3.5 text-slate-500 dark:text-slate-400" />
                        <input
                            type="text"
                            value={search}
                            onChange={(e) => setSearch(e.target.value)}
                            placeholder={t('searchEllipsis')}
                            className="w-44 rounded-lg border border-slate-200 bg-slate-50 py-1.5 ps-8 pe-2.5 text-xs text-slate-900 outline-none focus:border-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-white placeholder:text-slate-500 dark:placeholder:text-slate-400"
                        />
                    </div>
                    {relation.can_attach && relation.type === 'belongs_to_many' && (
                        <button
                            type="button"
                            onClick={openAttach}
                            className="inline-flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                        >
                            <Link2 className="h-3.5 w-3.5" />
                            {t('attach')}
                        </button>
                    )}
                    {relation.can_create && formNodes.length > 0 && (
                        <button
                            type="button"
                            onClick={openCreate}
                            className="inline-flex items-center gap-1 rounded-lg bg-cyan-700 px-2.5 py-1.5 text-xs font-semibold text-white hover:bg-cyan-800"
                        >
                            <Plus className="h-3.5 w-3.5" />
                            {t('newButton')}
                        </button>
                    )}
                </div>
            </div>

            {actionError && (
                <p
                    role="alert"
                    className="border-b border-slate-200 px-4 py-2 text-sm text-rose-700 dark:border-slate-800 dark:text-rose-400"
                >
                    {actionError}
                </p>
            )}

            <div className="overflow-x-auto">
                <table className="w-full text-start text-[length:var(--asaka-table-font-size,14px)] [&_th]:px-[var(--asaka-table-px,12px)] [&_th]:py-[var(--asaka-table-py,8px)] [&_td]:px-[var(--asaka-table-px,12px)] [&_td]:py-[var(--asaka-table-py,8px)]">
                    <thead className="border-b border-slate-100 bg-slate-50/70 text-[length:var(--asaka-table-header-font-size,12px)] uppercase tracking-wider text-slate-500 dark:border-slate-800 dark:bg-slate-800/40 dark:text-slate-400">
                        <tr>
                            {relation.columns.map((c) => (
                                <th key={c.name} className="px-4 py-2.5 font-semibold">
                                    {tLabel(c.label)}
                                </th>
                            ))}
                            {(relation.can_update || relation.can_delete || relation.can_detach) && (
                                <th className="px-4 py-2.5 text-end font-semibold">{t('actions')}</th>
                            )}
                        </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                        {loading && records.length === 0 ? (
                            <tr>
                                <td
                                    colSpan={relation.columns.length + 1}
                                    className="px-4 !py-6 text-center text-slate-500 dark:text-slate-400"
                                >
                                    {t('loadingEllipsis')}
                                </td>
                            </tr>
                        ) : records.length === 0 ? (
                            <tr>
                                <td
                                    colSpan={relation.columns.length + 1}
                                    className="px-4 !py-6 text-center text-slate-500 dark:text-slate-400"
                                >
                                    {t('relNone')}
                                </td>
                            </tr>
                        ) : (
                            records.map((rec) => {
                                const cid = Number(rec.id);
                                return (
                                    <tr key={cid} className="hover:bg-slate-50/70 dark:hover:bg-slate-800/40">
                                        {relation.columns.map((c) => (
                                            <td key={c.name} className="px-4 py-2.5 text-slate-700 dark:text-slate-200">
                                                {valueToString(rec[c.name] ?? '—')}
                                            </td>
                                        ))}
                                        {(relation.can_update || relation.can_delete || relation.can_detach) && (
                                            <td className="px-4 py-2.5 text-end">
                                                <div className="inline-flex items-center gap-1.5">
                                                    {relation.can_update && formNodes.length > 0 && (
                                                        <button
                                                            type="button"
                                                            onClick={() => openEdit(rec)}
                                                            className="rounded p-1 text-slate-500 hover:bg-slate-100 hover:text-cyan-600 dark:hover:bg-slate-800 dark:text-slate-400"
                                                            title={t('edit')}
                                                        >
                                                            <Pencil className="h-3.5 w-3.5" />
                                                        </button>
                                                    )}
                                                    {relation.can_detach && relation.type === 'belongs_to_many' && (
                                                        <button
                                                            type="button"
                                                            onClick={() => handleDetach(cid)}
                                                            className="rounded p-1 text-slate-500 hover:bg-amber-50 hover:text-amber-600 dark:hover:bg-slate-800 dark:text-slate-400"
                                                            title={t('detach')}
                                                        >
                                                            <Unlink className="h-3.5 w-3.5" />
                                                        </button>
                                                    )}
                                                    {relation.can_delete && (
                                                        <button
                                                            type="button"
                                                            onClick={() => handleDelete(cid)}
                                                            className="rounded p-1 text-slate-500 hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-slate-800 dark:text-slate-400"
                                                            title={t('delete')}
                                                        >
                                                            <Trash2 className="h-3.5 w-3.5" />
                                                        </button>
                                                    )}
                                                </div>
                                            </td>
                                        )}
                                    </tr>
                                );
                            })
                        )}
                    </tbody>
                </table>
            </div>

            {modalMode && (
                <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-4 backdrop-blur-xs">
                    <form
                        ref={dialogRef}
                        role="dialog"
                        aria-modal="true"
                        aria-labelledby={dialogTitleId}
                        tabIndex={-1}
                        onSubmit={handleSave}
                        className="w-full max-w-lg overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl dark:border-slate-800 dark:bg-slate-900"
                    >
                        <div className="flex items-center justify-between border-b border-slate-200 px-5 py-3.5 dark:border-slate-800">
                            <h3 id={dialogTitleId} className="text-sm font-semibold text-slate-900 dark:text-white">
                                {modalMode === 'attach'
                                    ? t('relAttachTitle', { label: tLabel(relation.label) })
                                    : modalMode === 'edit'
                                      ? t('relEditTitle', { label: tLabel(relation.label) })
                                      : t('relAddTitle', { label: tLabel(relation.label) })}
                            </h3>
                            <button
                                aria-label={t('close')}
                                type="button"
                                onClick={() => setModalMode(null)}
                                className="rounded p-1 text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-800 dark:text-slate-400"
                            >
                                <X className="h-4 w-4" />
                            </button>
                        </div>
                        <div className="max-h-[70vh] space-y-4 overflow-y-auto p-5">
                            {modalMode === 'attach' ? (
                                <>
                                    <div>
                                        <label className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                                            {t('relRecordToAttach')}
                                        </label>
                                        <select
                                            required
                                            value={selectedAttachId}
                                            onChange={(e) => setSelectedAttachId(e.target.value)}
                                            className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                                        >
                                            <option value="">{t('selectEllipsis')}</option>
                                            {attachable.map((opt) => (
                                                <option key={opt.value} value={opt.value}>
                                                    {opt.label}
                                                </option>
                                            ))}
                                        </select>
                                    </div>
                                    {pivotNodes.length > 0 && (
                                        <SchemaRenderer
                                            nodes={pivotNodes}
                                            formData={formData}
                                            formErrors={errors}
                                            relationOptions={{}}
                                            uploadEndpoint={`${prefix}/upload`}
                                            onChange={(k, v) => setFormData((p) => ({ ...p, [k]: v }))}
                                        />
                                    )}
                                </>
                            ) : (
                                <SchemaRenderer
                                    nodes={formNodes}
                                    formData={formData}
                                    formErrors={errors}
                                    relationOptions={{}}
                                    uploadEndpoint={`${prefix}/upload`}
                                    onChange={(k, v) => setFormData((p) => ({ ...p, [k]: v }))}
                                />
                            )}
                        </div>
                        <div className="flex justify-end gap-2 border-t border-slate-200 px-5 py-3 dark:border-slate-800">
                            <button
                                type="button"
                                onClick={() => setModalMode(null)}
                                className="rounded-lg border border-slate-300 px-3.5 py-1.5 text-xs font-semibold text-slate-700 dark:border-slate-700 dark:text-slate-200"
                            >
                                {t('cancel')}
                            </button>
                            <button
                                type="submit"
                                disabled={saving}
                                className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-700 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-cyan-800 disabled:opacity-50"
                            >
                                {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                                {t('save')}
                            </button>
                        </div>
                    </form>
                </div>
            )}
        </div>
    );
}
