import { router } from '@inertiajs/react';
import { Loader2, X } from 'lucide-react';
import { useEffect, useId, useState } from 'react';

import SchemaRenderer, { type SchemaField, type SchemaNode, type SchemaOption } from '@/components/SchemaRenderer';
import { useDialogFocus } from '@/lib/useDialogFocus';
import { scheduleFocusFirstError } from '@/lib/a11y';
import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';

export type ActionDef = {
    name: string;
    label: string;
    icon?: string;
    tone?: string;
    group?: string;
    disabled?: boolean;
    confirm_message?: string;
    requires_confirmation?: boolean;
    modal_heading?: string;
    modal_description?: string;
    modal_submit_label?: string;
    slide_over?: boolean;
    form?: SchemaNode[];
    initial_data?: Record<string, unknown>;
    url?: string;
    open_in_new_tab?: boolean;
    on_record_page?: boolean;
};

function collectFormFields(nodes: SchemaNode[] | undefined, out: SchemaField[] = []): SchemaField[] {
    if (!nodes) return out;
    for (const n of nodes) {
        if (n.kind === 'field' && n.field) out.push(n.field);
        if (n.children) collectFormFields(n.children, out);
    }
    return out;
}

const TONE_BTN: Record<string, string> = {
    emerald: 'bg-emerald-700 hover:bg-emerald-800 text-white',
    sky: 'bg-sky-700 hover:bg-sky-800 text-white',
    amber: 'bg-amber-700 hover:bg-amber-800 text-white',
    rose: 'bg-rose-600 hover:bg-rose-700 text-white',
    default: 'bg-cyan-700 hover:bg-cyan-800 text-white',
};

export default function ActionModal({
    action,
    endpoint,
    ids,
    selection,
    onSubmitted,
    prefix,
    relationOptions = {},
    onClose,
}: {
    action: ActionDef | null;
    endpoint: string;
    ids: (string | number)[];
    /** A bulk selection ({ selection: { mode, ... } }) sent instead of ids, e.g. "all matching" with the rows left out. */
    selection?: Record<string, unknown>;
    /** Called with the request that the server accepted, so the list can send it again without the refused rows. */
    onSubmitted?: (endpoint: string, body: Record<string, unknown>) => void;
    prefix: string;
    relationOptions?: Record<string, SchemaOption[]>;
    onClose: () => void;
}) {
    const { t, tLabel } = useI18n();
    const titleId = useId();
    const dialogRef = useDialogFocus(Boolean(action), onClose);
    const [formData, setFormData] = useState<Record<string, unknown>>({});
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [submitting, setSubmitting] = useState(false);
    const [dryRunning, setDryRunning] = useState(false);
    const [dryRunReport, setDryRunReport] = useState<{
        target_count: number;
        will_create: number;
        will_update: number;
        will_delete: number;
        refused_count: number;
        error_count: number;
        message?: string;
        errors?: { id?: string; status: string; message: string }[];
    } | null>(null);
    const [savedWithoutReload, setSavedWithoutReload] = useState<string | null>(null);

    useEffect(() => {
        if (!action) return;
        const init: Record<string, unknown> = {};
        for (const f of collectFormFields(action.form)) {
            if (f.default !== undefined) init[f.name] = f.default;
        }
        if (action.initial_data) {
            Object.assign(init, action.initial_data);
        }
        setFormData(init);
        setErrors({});
        setDryRunReport(null);
        setSavedWithoutReload(null);
    }, [action]);

    if (!action) return null;

    const hasForm = Boolean(action.form && action.form.length > 0);
    const heading = tLabel(action.modal_heading || action.label);
    const rawDescription = action.modal_description || action.confirm_message;
    const description = rawDescription ? tLabel(rawDescription) : rawDescription;
    const submitLabel = tLabel(action.modal_submit_label || action.label);
    const btnCls = TONE_BTN[action.tone || 'default'] ?? TONE_BTN.default;

    const handleDryRun = async () => {
        if (dryRunning || submitting) return;
        setDryRunning(true);
        setErrors({});
        setDryRunReport(null);
        try {
            const payload: Record<string, unknown> = selection
                ? { ...selection, data: formData, dry_run: true }
                : { ids, data: formData, dry_run: true };
            const res = await fetch(endpoint, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify(payload),
            });
            const body = await res.json().catch(() => ({}));
            if (res.status === 422 || res.status === 409) {
                const errs: Record<string, string> = body.errors ?? {};
                setErrors(errs);
                scheduleFocusFirstError(errs, dialogRef.current);
                return;
            }
            if (!res.ok) {
                setErrors({ _form: t('bulkRequestFailedStatus', { status: res.status }) });
                return;
            }
            setDryRunReport(body);
        } catch {
            setErrors({ _form: t('bulkRequestFailed') });
        } finally {
            setDryRunning(false);
        }
    };

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        if (submitting || savedWithoutReload) return;
        setSubmitting(true);
        setErrors({});
        try {
            const payload: Record<string, unknown> = selection
                ? { ...selection, data: formData }
                : { ids, data: formData };
            // The server answers with a redirect; it is not followed, so the flash that carries the result is still there for the reload.
            const res = await fetch(endpoint, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify(payload),
                redirect: 'manual',
            });
            if (res.status === 422 || res.status === 409) {
                const body = await res.json().catch(() => ({}));
                const errs: Record<string, string> = body.errors ?? {};
                if (body.code === 'bulk_limit') errs._form = t('bulkLimitExceeded', { limit: body.limit ?? 0 });
                if (body.code === 'list_changed') errs._form = t('bulkListChanged');
                setErrors(errs);
                scheduleFocusFirstError(errs, dialogRef.current);
                return;
            }
            if (res.status === 419 || res.headers.get('x-csrf-error') === 'token-mismatch') {
                setErrors({ _form: t('bulkExpired') });
                return;
            }
            if (res.type !== 'opaqueredirect' && !res.ok) {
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
                            'Action succeeded, but reloading the latest state failed. Refresh the page before retrying.',
                    );
                    return;
                }
            }
            // Closed only when the server took the request, so a refusal keeps what was typed.
            onSubmitted?.(endpoint, payload);
            onClose();
            router.reload();
        } catch {
            setErrors({ _form: t('bulkRequestFailed') });
        } finally {
            setSubmitting(false);
        }
    };

    const panelBody = (
        <form data-asaka-form={`action:${action.name}`} onSubmit={handleSubmit} className="flex h-full flex-col">
            <div className="flex items-start justify-between border-b border-slate-200 px-6 py-4 dark:border-slate-800">
                <div>
                    <h3 id={titleId} className="text-base font-semibold text-slate-900 dark:text-white">
                        {heading}
                    </h3>
                    {description && <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">{description}</p>}
                </div>
                <button
                    type="button"
                    aria-label={t('close')}
                    data-asaka-action-cancel
                    onClick={onClose}
                    className="rounded-lg p-1.5 text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                >
                    <X className="h-4 w-4" />
                </button>
            </div>

            <div className="flex-1 overflow-y-auto px-6 py-5">
                {savedWithoutReload && (
                    <div
                        role="status"
                        data-asaka-saved-without-reload="true"
                        className="mb-4 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700/60 dark:bg-amber-950/40 dark:text-amber-200"
                    >
                        <span>{savedWithoutReload}</span>
                        <button
                            type="button"
                            onClick={() => window.location.reload()}
                            className="rounded-md bg-amber-700 px-2.5 py-1 text-xs font-semibold text-white hover:bg-amber-800"
                        >
                            Reload
                        </button>
                    </div>
                )}
                {dryRunReport && (
                    <div
                        role="status"
                        data-asaka-dry-run-report
                        className="mb-4 space-y-1 rounded-lg border border-sky-300 bg-sky-50 px-3 py-2.5 text-xs text-sky-900 dark:border-sky-800 dark:bg-sky-950/40 dark:text-sky-200"
                    >
                        <div className="font-semibold">Dry-run Preview (rolled back, zero side effects)</div>
                        <div>
                            Targets: {dryRunReport.target_count} · Update: {dryRunReport.will_update} · Refused:{' '}
                            {dryRunReport.refused_count} · Errors: {dryRunReport.error_count}
                        </div>
                        {dryRunReport.message && <div>{dryRunReport.message}</div>}
                        {dryRunReport.errors && dryRunReport.errors.length > 0 && (
                            <ul className="list-disc ps-4 text-rose-700 dark:text-rose-300">
                                {dryRunReport.errors.slice(0, 5).map((e, i) => (
                                    <li key={i}>
                                        {e.id ? `#${e.id}: ` : ''}
                                        {e.message}
                                    </li>
                                ))}
                            </ul>
                        )}
                    </div>
                )}
                {errors._form && (
                    <div className="mb-4 rounded-lg border border-rose-500/30 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:bg-rose-950/40 dark:text-rose-300">
                        {errors._form}
                    </div>
                )}
                {hasForm ? (
                    <SchemaRenderer
                        nodes={action.form!}
                        formData={formData}
                        formErrors={errors}
                        relationOptions={relationOptions}
                        uploadEndpoint={`${prefix}/upload`}
                        onChange={(name, value) => setFormData((prev) => ({ ...prev, [name]: value }))}
                    />
                ) : (
                    <p className="text-sm text-slate-600 dark:text-slate-300">
                        {description || t('actionConfirmDefault', { label: tLabel(action.label) })}
                    </p>
                )}
            </div>

            <div className="flex items-center justify-end gap-2.5 border-t border-slate-200 bg-slate-50/70 px-6 py-3.5 dark:border-slate-800 dark:bg-slate-900/70">
                <button
                    type="button"
                    data-asaka-action-cancel
                    onClick={onClose}
                    className="rounded-lg border border-slate-300 bg-white px-4 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                >
                    {t('cancel')}
                </button>
                <button
                    type="button"
                    data-asaka-action-dry-run
                    disabled={dryRunning || submitting || Boolean(savedWithoutReload)}
                    onClick={() => void handleDryRun()}
                    className="inline-flex items-center gap-1.5 rounded-lg border border-sky-400 bg-white px-3.5 py-2 text-xs font-semibold text-sky-800 hover:bg-sky-50 disabled:opacity-50 dark:border-sky-700 dark:bg-slate-800 dark:text-sky-300"
                >
                    {dryRunning && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                    Preview (Dry-run)
                </button>
                <button
                    data-asaka-action-submit
                    type="submit"
                    disabled={submitting || Boolean(savedWithoutReload)}
                    className={`inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold shadow-xs transition disabled:opacity-50 ${btnCls}`}
                >
                    {submitting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                    {submitLabel}
                </button>
            </div>
        </form>
    );

    if (action.slide_over) {
        return (
            <div className="fixed inset-0 z-50 flex justify-end bg-slate-950/50 backdrop-blur-xs">
                <div
                    data-asaka-action-dialog={action.name}
                    ref={dialogRef}
                    role="dialog"
                    aria-modal="true"
                    aria-labelledby={titleId}
                    tabIndex={-1}
                    className="h-full w-full max-w-xl bg-white shadow-2xl dark:bg-slate-900"
                >
                    {panelBody}
                </div>
            </div>
        );
    }

    return (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-4 backdrop-blur-xs">
            <div
                data-asaka-action-dialog={action.name}
                ref={dialogRef}
                role="dialog"
                aria-modal="true"
                aria-labelledby={titleId}
                tabIndex={-1}
                className="max-h-[90vh] w-full max-w-xl overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl dark:border-slate-800 dark:bg-slate-900"
            >
                {panelBody}
            </div>
        </div>
    );
}
