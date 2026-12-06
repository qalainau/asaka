import { Head, Link, router } from '@inertiajs/react';
import { Loader2, UserPlus } from 'lucide-react';
import { useState } from 'react';

import type { PanelMeta } from '@/components/AdminLayout';
import { asakaHeaders } from '@/lib/csrf';
import { usePanelI18n } from '@/lib/i18n';

export default function Register({ panel }: { panel: PanelMeta }) {
    const { t } = usePanelI18n(panel);
    const [name, setName] = useState('');
    const [email, setEmail] = useState('');
    const [password, setPassword] = useState('');
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [loading, setLoading] = useState(false);

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        setLoading(true);
        setErrors({});
        try {
            const res = await fetch(`${panel.prefix}/register`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ name, email, password }),
            });
            if (res.status === 422) {
                const data = await res.json();
                setErrors(data.errors ?? {});
                setLoading(false);
                return;
            }
            router.visit(panel.prefix);
        } finally {
            setLoading(false);
        }
    };

    return (
        <div className="flex min-h-screen items-center justify-center bg-slate-50 px-4 dark:bg-slate-950">
            <Head title={`${t('register')} — ${panel.title}`} />
            <div className="w-full max-w-md rounded-2xl border border-slate-200 bg-white p-8 shadow-sm dark:border-slate-800 dark:bg-slate-900">
                <div className="mb-6 text-center">
                    <div className="mx-auto mb-3 flex h-11 w-11 items-center justify-center rounded-xl bg-cyan-600 text-white shadow-sm">
                        <UserPlus className="h-5 w-5" />
                    </div>
                    <h1 className="text-xl font-bold text-slate-900 dark:text-white">{t('createAccount')}</h1>
                    <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">{panel.title}</p>
                </div>

                <form onSubmit={handleSubmit} className="space-y-4">
                    <div>
                        <label className="mb-1 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                            {t('name')}
                        </label>
                        <input
                            type="text"
                            required
                            value={name}
                            onChange={(e) => setName(e.target.value)}
                            className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm text-slate-900 outline-none focus:border-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                        />
                        {errors.name && <p className="mt-1 text-xs text-rose-600">{errors.name}</p>}
                    </div>

                    <div>
                        <label className="mb-1 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                            {t('emailAddress')}
                        </label>
                        <input
                            type="email"
                            dir="ltr"
                            required
                            value={email}
                            onChange={(e) => setEmail(e.target.value)}
                            className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm text-slate-900 outline-none focus:border-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                        />
                        {errors.email && <p className="mt-1 text-xs text-rose-600">{errors.email}</p>}
                    </div>

                    <div>
                        <label className="mb-1 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                            {t('passwordMin8')}
                        </label>
                        <input
                            type="password"
                            dir="ltr"
                            required
                            minLength={8}
                            value={password}
                            onChange={(e) => setPassword(e.target.value)}
                            className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm text-slate-900 outline-none focus:border-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                        />
                        {errors.password && <p className="mt-1 text-xs text-rose-600">{errors.password}</p>}
                    </div>

                    <button
                        type="submit"
                        disabled={loading}
                        className="flex w-full items-center justify-center gap-2 rounded-lg bg-cyan-600 px-4 py-2.5 text-sm font-semibold text-white shadow-xs hover:bg-cyan-700 disabled:opacity-50"
                    >
                        {loading && <Loader2 className="h-4 w-4 animate-spin" />}
                        {t('register')}
                    </button>
                </form>

                <p className="mt-5 text-center text-xs text-slate-500 dark:text-slate-400">
                    {t('haveAccount')}{' '}
                    <Link href={`${panel.prefix}/login`} className="font-semibold text-cyan-600 hover:underline">
                        {t('signIn')}
                    </Link>
                </p>
            </div>
        </div>
    );
}
