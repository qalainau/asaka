import { CheckCircle2, Clock, Loader2, RotateCcw, Send, XCircle } from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';

import { asakaHeaders } from '@/lib/csrf';
import { useFormat } from '@/lib/format';

type ApprovalStep = {
    key: string;
    label: string;
    require_reason_on_reject?: boolean;
};

type ApprovalEvent = {
    id: number;
    step_key?: string;
    action: string;
    actor_id: string;
    actor_name: string;
    on_behalf_of?: string;
    delegated: boolean;
    reason?: string;
    channel: string;
    created_at: string;
};

type ApprovalState = {
    id?: number;
    resource: string;
    record_id: string;
    status: string;
    current_step_index: number;
    current_step?: ApprovalStep;
    steps: ApprovalStep[];
    requester_id?: string;
    requester_name?: string;
    events: ApprovalEvent[];
    can_submit: boolean;
    can_approve: boolean;
    can_reject: boolean;
    can_send_back: boolean;
    can_cancel: boolean;
    delegated_for?: string;
    require_reason_on_reject: boolean;
};

const STATUS_BADGE: Record<string, string> = {
    draft: 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300',
    pending: 'bg-amber-100 text-amber-800 dark:bg-amber-950/60 dark:text-amber-300',
    approved: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300',
    rejected: 'bg-rose-100 text-rose-800 dark:bg-rose-950/60 dark:text-rose-300',
    sent_back: 'bg-sky-100 text-sky-800 dark:bg-sky-950/60 dark:text-sky-300',
    cancelled: 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-400',
};

export default function ApprovalPanel({ endpoint }: { endpoint: string }) {
    const fmt = useFormat();
    const [state, setState] = useState<ApprovalState | null>(null);
    const [loading, setLoading] = useState(true);
    const [busy, setBusy] = useState(false);
    const [reason, setReason] = useState('');
    const [error, setError] = useState('');

    const load = useCallback(async () => {
        setLoading(true);
        setError('');
        try {
            const res = await fetch(endpoint, { headers: asakaHeaders() });
            if (!res.ok) throw new Error('Failed to load approval status');
            setState((await res.json()) as ApprovalState);
        } catch {
            setError('Failed to load approval status.');
        } finally {
            setLoading(false);
        }
    }, [endpoint]);

    useEffect(() => {
        void load();
    }, [load]);

    const runOp = async (op: 'submit' | 'approve' | 'reject' | 'send_back' | 'cancel') => {
        if (busy) return;
        setBusy(true);
        setError('');
        try {
            const res = await fetch(`${endpoint}/${op}`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({
                    reason,
                    ...(state?.delegated_for ? { on_behalf_of: state.delegated_for } : {}),
                }),
            });
            const body = await res.json().catch(() => ({}));
            if (!res.ok) {
                const msg = body.errors
                    ? Object.values(body.errors as Record<string, string>).join(' ')
                    : `Action failed (${res.status})`;
                setError(msg);
                return;
            }
            setReason('');
            setState(body as ApprovalState);
        } catch {
            setError('Approval request failed.');
        } finally {
            setBusy(false);
        }
    };

    if (loading) {
        return (
            <div className="flex items-center gap-2 rounded-xl border border-slate-200 bg-white p-5 text-sm text-slate-500 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-400">
                <Loader2 className="h-4 w-4 animate-spin" />
                Loading approval status...
            </div>
        );
    }
    if (!state) return null;

    return (
        <section
            data-asaka-approval-panel
            className="space-y-4 rounded-xl border border-slate-200 bg-white p-5 text-slate-900 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-100"
        >
            <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-base font-semibold">Approval Flow</h2>
                <span
                    className={`rounded-full px-2.5 py-0.5 text-xs font-semibold ${STATUS_BADGE[state.status] ?? STATUS_BADGE.draft}`}
                >
                    {state.status}
                </span>
            </div>

            {state.steps.length > 0 && (
                <ol className="flex flex-wrap items-center gap-2 text-xs">
                    {state.steps.map((step, idx) => {
                        const done =
                            state.status === 'approved' ||
                            (state.status === 'pending' && idx < state.current_step_index);
                        const active = state.status === 'pending' && idx === state.current_step_index;
                        return (
                            <li
                                key={step.key}
                                className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 ${
                                    done
                                        ? 'border-emerald-300 bg-emerald-50 text-emerald-800 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-300'
                                        : active
                                          ? 'border-amber-300 bg-amber-50 font-semibold text-amber-800 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-300'
                                          : 'border-slate-200 text-slate-500 dark:border-slate-700 dark:text-slate-400'
                                }`}
                            >
                                {done ? <CheckCircle2 className="h-3.5 w-3.5" /> : <Clock className="h-3.5 w-3.5" />}
                                <span>{step.label}</span>
                            </li>
                        );
                    })}
                </ol>
            )}

            {state.delegated_for && (
                <p className="rounded-lg border border-sky-200 bg-sky-50 px-3 py-2 text-xs text-sky-800 dark:border-sky-800 dark:bg-sky-950/40 dark:text-sky-200">
                    Acting as delegate on behalf of <strong>{state.delegated_for}</strong>.
                </p>
            )}

            {error && (
                <p role="alert" className="text-xs font-medium text-rose-600 dark:text-rose-400">
                    {error}
                </p>
            )}

            {(state.can_reject || state.can_send_back) && (
                <div>
                    <label className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                        Reason {state.require_reason_on_reject ? '(required for reject / send back)' : '(optional)'}
                        <input
                            type="text"
                            value={reason}
                            onChange={(e) => setReason(e.target.value)}
                            placeholder="Enter comment or reason..."
                            className="mt-1 block w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-100"
                        />
                    </label>
                </div>
            )}

            <div className="flex flex-wrap gap-2">
                {state.can_submit && (
                    <button
                        type="button"
                        disabled={busy}
                        onClick={() => void runOp('submit')}
                        className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-700 px-3.5 py-2 text-xs font-semibold text-white hover:bg-cyan-800 disabled:opacity-50"
                    >
                        <Send className="h-3.5 w-3.5" /> Submit for Approval
                    </button>
                )}
                {state.can_approve && (
                    <button
                        type="button"
                        disabled={busy}
                        onClick={() => void runOp('approve')}
                        className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-700 px-3.5 py-2 text-xs font-semibold text-white hover:bg-emerald-800 disabled:opacity-50"
                    >
                        <CheckCircle2 className="h-3.5 w-3.5" />{' '}
                        {state.delegated_for ? 'Approve (Delegate)' : 'Approve'}
                    </button>
                )}
                {state.can_send_back && (
                    <button
                        type="button"
                        disabled={busy}
                        onClick={() => void runOp('send_back')}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-sky-400 bg-white px-3.5 py-2 text-xs font-semibold text-sky-800 hover:bg-sky-50 disabled:opacity-50 dark:border-sky-700 dark:bg-slate-900 dark:text-sky-300"
                    >
                        <RotateCcw className="h-3.5 w-3.5" /> Send Back
                    </button>
                )}
                {state.can_reject && (
                    <button
                        type="button"
                        disabled={busy}
                        onClick={() => void runOp('reject')}
                        className="inline-flex items-center gap-1.5 rounded-lg bg-rose-600 px-3.5 py-2 text-xs font-semibold text-white hover:bg-rose-700 disabled:opacity-50"
                    >
                        <XCircle className="h-3.5 w-3.5" /> Reject
                    </button>
                )}
                {state.can_cancel && (
                    <button
                        type="button"
                        disabled={busy}
                        onClick={() => void runOp('cancel')}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                    >
                        Cancel Request
                    </button>
                )}
            </div>

            {state.events.length > 0 && (
                <ul className="space-y-1.5 border-t border-slate-200 pt-3 text-xs dark:border-slate-800">
                    {state.events.map((ev) => (
                        <li
                            key={ev.id}
                            className="flex flex-wrap items-center gap-2 text-slate-600 dark:text-slate-300"
                        >
                            <time dateTime={ev.created_at} className="text-slate-400">
                                {fmt.dateTime(ev.created_at)}
                            </time>
                            <span className="font-semibold">{ev.action}</span>
                            {ev.step_key && (
                                <span className="rounded bg-slate-100 px-1.5 py-0.5 dark:bg-slate-800">
                                    {ev.step_key}
                                </span>
                            )}
                            <span>by {ev.actor_name}</span>
                            {ev.delegated && ev.on_behalf_of && (
                                <span className="rounded bg-sky-100 px-1.5 py-0.5 text-sky-800 dark:bg-sky-950/60 dark:text-sky-300">
                                    delegated for {ev.on_behalf_of}
                                </span>
                            )}
                            {ev.reason && <span className="italic">"{ev.reason}"</span>}
                        </li>
                    ))}
                </ul>
            )}
        </section>
    );
}
