import { Head, router } from '@inertiajs/react';
import { Loader2, Save } from 'lucide-react';
import { useState } from 'react';

import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import type { AsakaNotification } from '@/components/NotificationCenter';
import { asakaHeaders } from '@/lib/csrf';
import { useI18n } from '@/lib/i18n';

export default function Profile({
    panel,
    nav,
    user,
    flash,
    notifications,
}: {
    panel: PanelMeta;
    nav: NavItemDef[];
    user: { id: number; name: string; email: string };
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
}) {
    const { t } = useI18n();
    const [name, setName] = useState(user.name);
    const [email, setEmail] = useState(user.email);
    const [password, setPassword] = useState('');
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [saving, setSaving] = useState(false);

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        setSaving(true);
        setErrors({});
        try {
            const res = await fetch(`${panel.prefix}/profile`, {
                method: 'PUT',
                headers: asakaHeaders(true),
                body: JSON.stringify({ name, email, password }),
            });
            if (res.status === 422) {
                const data = await res.json();
                setErrors(data.errors ?? {});
                setSaving(false);
                return;
            }
            setPassword('');
            router.reload();
        } finally {
            setSaving(false);
        }
    };

    return (
        <AdminLayout panel={panel} nav={nav} flash={flash} notifications={notifications}>
            <Head title={`${t('profile')} — ${panel.title}`} />
            <div className="mx-auto max-w-xl space-y-6">
                <div>
                    <h1 className="text-2xl font-bold tracking-tight text-slate-900 dark:text-white">{t('profile')}</h1>
                    <p className="mt-1 text-sm text-slate-500 dark:text-slate-400">
                        {t('profileSubtitle')}
                    </p>
                </div>

                <form
                    onSubmit={handleSubmit}
                    className="space-y-4 rounded-2xl border border-slate-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900"
                >
                    <div>
                        <label className="mb-1 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                            {t('name')}
                        </label>
                        <input
                            type="text"
                            required
                            value={name}
                            onChange={(e) => setName(e.target.value)}
                            className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                        />
                        {errors.name && <p className="mt-1 text-xs text-rose-600">{errors.name}</p>}
                    </div>

                    <div>
                        <label className="mb-1 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                            {t('email')}
                        </label>
                        <input
                            type="email"
                            dir="ltr"
                            required
                            value={email}
                            onChange={(e) => setEmail(e.target.value)}
                            className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                        />
                        {errors.email && <p className="mt-1 text-xs text-rose-600">{errors.email}</p>}
                    </div>

                    <div>
                        <label className="mb-1 block text-xs font-semibold text-slate-700 dark:text-slate-300">
                            {t('newPasswordHint')}
                        </label>
                        <input
                            type="password"
                            dir="ltr"
                            value={password}
                            onChange={(e) => setPassword(e.target.value)}
                            className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-800 dark:text-white"
                        />
                        {errors.password && <p className="mt-1 text-xs text-rose-600">{errors.password}</p>}
                    </div>

                    <div className="flex justify-end pt-2">
                        <button
                            type="submit"
                            disabled={saving}
                            className="inline-flex items-center gap-2 rounded-lg bg-cyan-600 px-4 py-2 text-sm font-semibold text-white hover:bg-cyan-700 disabled:opacity-50"
                        >
                            {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
                            {t('saveProfile')}
                        </button>
                    </div>
                </form>
            </div>
        </AdminLayout>
    );
}
