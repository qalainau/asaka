import { Head, Link, router } from '@inertiajs/react';
import { Loader2, Lock } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import type { PanelMeta } from '@/components/AdminLayout';
import { asakaHeaders } from '@/lib/csrf';
import { usePanelI18n } from '@/lib/i18n';
import { valueToString } from '@/lib/string';

type Field = {
    name: string;
    label: string;
    type?: string;
    autoComplete?: string;
    required?: boolean;
    inputMode?: 'numeric' | 'text';
    value?: string;
    readOnly?: boolean;
};
export const accountInputClass =
    'w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm text-slate-900 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 focus:border-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-white placeholder:text-slate-500 dark:placeholder:text-slate-400';

export function useAccountSubmit(url: string, method = 'POST') {
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [status, setStatus] = useState('');
    const [loading, setLoading] = useState(false);
    const formRef = useRef<HTMLFormElement>(null);
    useEffect(() => {
        if (Object.keys(errors).length) {
            const field = Array.from(formRef.current?.elements ?? []).find(
                (element) => element instanceof HTMLInputElement && errors[element.name],
            );
            if (field instanceof HTMLElement) field.focus();
            else formRef.current?.querySelector<HTMLElement>('[role="alert"]')?.focus();
        }
    }, [errors]);
    const submit = async (payload: Record<string, unknown>, fallback: string, failureText: string) => {
        setLoading(true);
        setErrors({});
        setStatus('');
        try {
            const res = await fetch(url, { method, headers: asakaHeaders(true), body: JSON.stringify(payload) });
            if (!res.ok) {
                const data = await res.json().catch(() => ({}));
                setErrors(data.errors ?? { _form: failureText });
                return;
            }
            const data = await res.json().catch(() => ({}));
            if (data.redirect) {
                if (
                    url.endsWith('/login') ||
                    url.endsWith('/register') ||
                    url.endsWith('/logout') ||
                    url.endsWith('/two-factor-challenge')
                )
                    window.location.assign(data.redirect);
                else router.visit(data.redirect);
                return;
            }
            if (data.status) setStatus(data.status);
            else router.visit(fallback);
        } catch {
            setErrors({ _form: failureText });
        } finally {
            setLoading(false);
        }
    };
    return { errors, status, loading, formRef, submit };
}

export default function AccountForm({
    panel,
    title,
    description,
    endpoint,
    fields = [],
    initial = {},
    remember = false,
    children,
    flash,
    submitLabel,
    hideSubmit = false,
}: {
    panel: PanelMeta;
    title: string;
    description?: string;
    endpoint: string;
    fields?: Field[];
    initial?: Record<string, unknown>;
    flash?: string | null;
    remember?: boolean;
    children?: React.ReactNode;
    submitLabel?: string;
    hideSubmit?: boolean;
}) {
    const { t } = usePanelI18n(panel);
    const { errors, status, loading, formRef, submit } = useAccountSubmit(`${panel.prefix}${endpoint}`);
    const [values, setValues] = useState<Record<string, unknown>>(() => ({
        ...Object.fromEntries(fields.map((f) => [f.name, f.value ?? ''])),
        ...initial,
    }));
    return (
        <div className="flex min-h-screen items-center justify-center bg-slate-50 px-4 dark:bg-slate-950">
            <Head title={`${t(title)} — ${panel.title}`} />
            <div className="w-full max-w-md rounded-2xl border border-slate-200 bg-white p-8 shadow-sm dark:border-slate-800 dark:bg-slate-900">
                <div className="mb-6 text-center">
                    <div className="mx-auto mb-3 flex h-11 w-11 items-center justify-center rounded-xl bg-cyan-700 text-white shadow-sm">
                        <Lock className="h-5 w-5" />
                    </div>
                    <h1 className="text-xl font-bold text-slate-900 dark:text-white">{t(title)}</h1>
                    <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
                        {description ? t(description) : panel.title}
                    </p>
                </div>
                {flash && (
                    <p role="status" className="mb-4 text-sm text-slate-600 dark:text-slate-300">
                        {flash}
                    </p>
                )}
                <form
                    ref={formRef}
                    className="space-y-4"
                    onSubmit={(e) => {
                        e.preventDefault();
                        void submit(values, panel.prefix, t('accountRequestFailed'));
                    }}
                >
                    {errors._form && (
                        <p role="alert" tabIndex={-1} className="text-sm text-rose-600">
                            {errors._form}
                        </p>
                    )}
                    {fields.map((field) => (
                        <div key={field.name}>
                            <label
                                htmlFor={`account-${field.name}`}
                                className="mb-1 block text-xs font-semibold text-slate-700 dark:text-slate-300"
                            >
                                {t(field.label)}
                            </label>
                            <input
                                id={`account-${field.name}`}
                                name={field.name}
                                type={field.type ?? 'text'}
                                dir={field.type === 'email' || field.type === 'password' ? 'ltr' : 'auto'}
                                inputMode={field.inputMode}
                                autoComplete={field.autoComplete}
                                required={field.required ?? true}
                                readOnly={field.readOnly}
                                value={valueToString(values[field.name] ?? '')}
                                onChange={(e) => setValues((v) => ({ ...v, [field.name]: e.target.value }))}
                                className={accountInputClass}
                                aria-invalid={!!errors[field.name]}
                                aria-describedby={errors[field.name] ? `error-${field.name}` : undefined}
                            />
                            {errors[field.name] && (
                                <p id={`error-${field.name}`} role="alert" className="mt-1 text-xs text-rose-600">
                                    {errors[field.name]}
                                </p>
                            )}
                        </div>
                    ))}
                    {Object.entries(errors)
                        .filter(([key]) => key !== '_form' && !fields.some((f) => f.name === key))
                        .map(([key, text]) => (
                            <p key={key} role="alert" tabIndex={-1} className="text-sm text-rose-600">
                                {text}
                            </p>
                        ))}
                    {remember && (
                        <label className="flex items-center gap-2 text-sm text-slate-600 dark:text-slate-300">
                            <input
                                type="checkbox"
                                name="remember"
                                checked={!!values.remember}
                                onChange={(e) => setValues((v) => ({ ...v, remember: e.target.checked }))}
                            />
                            {t('rememberMe')}
                        </label>
                    )}
                    {status && (
                        <p role="status" className="text-sm text-slate-600 dark:text-slate-300">
                            {status}
                        </p>
                    )}
                    {!hideSubmit && (
                        <button
                            type="submit"
                            disabled={loading}
                            className="flex w-full items-center justify-center gap-2 rounded-lg bg-cyan-700 px-4 py-2.5 text-sm font-semibold text-white shadow-xs hover:bg-cyan-800 disabled:opacity-50"
                        >
                            {loading && <Loader2 className="h-4 w-4 animate-spin" />}
                            {t(submitLabel ?? title)}
                        </button>
                    )}
                </form>
                {children}
            </div>
        </div>
    );
}

export function AccountLoginLink({ panel }: { panel: PanelMeta }) {
    const { t } = usePanelI18n(panel);
    return (
        <p className="mt-5 text-center text-xs text-slate-500 dark:text-slate-400">
            <Link
                href={`${panel.prefix}/login`}
                className="font-semibold text-cyan-700 hover:underline dark:text-cyan-400"
            >
                {t('signIn')}
            </Link>
        </p>
    );
}
