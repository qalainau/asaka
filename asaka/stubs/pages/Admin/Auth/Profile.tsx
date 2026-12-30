import OtherDevicesSettings from './OtherDevicesSettings';
import TwoFactorSettings from './TwoFactorSettings';
import { Head } from '@inertiajs/react';
import { Loader2, Save } from 'lucide-react';
import { useState } from 'react';
import AdminLayout, { type NavItemDef, type PanelMeta } from '@/components/AdminLayout';
import type { AsakaNotification } from '@/components/NotificationCenter';
import { usePanelI18n } from '@/lib/i18n';
import { accountInputClass, useAccountSubmit } from './AccountForm';

export default function Profile({
    panel,
    nav,
    user,
    flash,
    notifications,
    two_factor_enabled,
    other_devices_enabled,
}: {
    panel: PanelMeta;
    nav: NavItemDef[];
    user: { id: number | string; name: string; email: string };
    other_devices_enabled?: boolean;
    two_factor_enabled?: boolean;
    flash?: string | null;
    notifications?: AsakaNotification[] | null;
}) {
    const { t } = usePanelI18n(panel);
    const [values, setValues] = useState<Record<string, string>>({
        name: user.name,
        email: user.email,
        password: '',
        current_password: '',
    });
    const { errors, loading, formRef, submit } = useAccountSubmit(`${panel.prefix}/profile`, 'PUT');
    const fields = [
        { name: 'name', label: 'name', type: 'text', autoComplete: 'name', required: true },
        { name: 'email', label: 'emailAddress', type: 'email', autoComplete: 'email', required: true },
        { name: 'password', label: 'newPasswordHint', type: 'password', autoComplete: 'new-password', required: false },
        {
            name: 'current_password',
            label: 'currentPasswordHelp',
            type: 'password',
            autoComplete: 'current-password',
            required: false,
        },
    ];
    return (
        <AdminLayout panel={panel} nav={nav} flash={flash} notifications={notifications}>
            <Head title={`${t('profile')} — ${panel.title}`} />
            <div className="mx-auto max-w-xl space-y-6">
                <div>
                    <h1 className="text-2xl font-bold tracking-tight text-slate-900 dark:text-white">{t('profile')}</h1>
                    <p className="mt-1 text-sm text-slate-500 dark:text-slate-400">{t('profileSubtitle')}</p>
                </div>
                <form
                    ref={formRef}
                    onSubmit={(e) => {
                        e.preventDefault();
                        void submit(values, `${panel.prefix}/profile`, t('accountRequestFailed'));
                    }}
                    className="space-y-4 rounded-2xl border border-slate-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900"
                >
                    {errors._form && (
                        <p role="alert" tabIndex={-1} className="text-sm text-rose-600">
                            {errors._form}
                        </p>
                    )}
                    {fields.map((field) => (
                        <div key={field.name}>
                            <label
                                htmlFor={`profile-${field.name}`}
                                className="mb-1 block text-xs font-semibold text-slate-700 dark:text-slate-300"
                            >
                                {t(field.label)}
                            </label>
                            <input
                                id={`profile-${field.name}`}
                                name={field.name}
                                type={field.type}
                                dir={field.type === 'text' ? 'auto' : 'ltr'}
                                autoComplete={field.autoComplete}
                                required={field.required}
                                value={values[field.name]}
                                onChange={(e) => setValues((v) => ({ ...v, [field.name]: e.target.value }))}
                                className={accountInputClass}
                                aria-invalid={!!errors[field.name]}
                                aria-describedby={errors[field.name] ? `profile-error-${field.name}` : undefined}
                            />
                            {errors[field.name] && (
                                <p
                                    id={`profile-error-${field.name}`}
                                    role="alert"
                                    className="mt-1 text-xs text-rose-600"
                                >
                                    {errors[field.name]}
                                </p>
                            )}
                        </div>
                    ))}
                    <div className="flex justify-end pt-2">
                        <button
                            type="submit"
                            disabled={loading}
                            className="inline-flex items-center gap-2 rounded-lg bg-cyan-700 px-4 py-2 text-sm font-semibold text-white hover:bg-cyan-800 disabled:opacity-50"
                        >
                            {loading ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
                            {t('saveProfile')}
                        </button>
                    </div>
                </form>
                <TwoFactorSettings panel={panel} enabled={!!two_factor_enabled} />
                {other_devices_enabled && <OtherDevicesSettings panel={panel} />}
            </div>
        </AdminLayout>
    );
}
