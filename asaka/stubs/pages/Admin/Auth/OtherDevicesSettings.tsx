import { useState } from 'react';
import type { PanelMeta } from '@/components/AdminLayout';
import { usePanelI18n } from '@/lib/i18n';
import { accountInputClass, useAccountSubmit } from './AccountForm';

export default function OtherDevicesSettings({ panel }: { panel: PanelMeta }) {
    const { t } = usePanelI18n(panel);
    const [password, setPassword] = useState('');
    const { errors, status, loading, formRef, submit } = useAccountSubmit(panel.prefix + '/profile/other-devices');
    return (
        <section className="space-y-4 rounded-2xl border border-slate-200 p-6 dark:border-slate-800">
            <h2 className="text-lg font-semibold">{t('otherDevicesTitle')}</h2>
            <form
                ref={formRef}
                className="space-y-4"
                onSubmit={(e) => {
                    e.preventDefault();
                    void submit(
                        { current_password: password },
                        panel.prefix + '/profile',
                        t('accountRequestFailed'),
                    ).then(() => setPassword(''));
                }}
            >
                {errors._form && (
                    <p role="alert" tabIndex={-1}>
                        {errors._form}
                    </p>
                )}
                <label htmlFor="other-devices-password">{t('currentPasswordHelp')}</label>
                <input
                    id="other-devices-password"
                    name="current_password"
                    type="password"
                    autoComplete="current-password"
                    required
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    className={accountInputClass}
                    aria-invalid={!!errors.current_password}
                    aria-describedby={errors.current_password ? 'other-devices-error' : undefined}
                />
                {errors.current_password && (
                    <p id="other-devices-error" role="alert">
                        {errors.current_password}
                    </p>
                )}
                {status && <p role="status">{status}</p>}
                <button disabled={loading} className="rounded-lg bg-cyan-700 px-4 py-2 text-white disabled:opacity-50">
                    {t('otherDevicesTitle')}
                </button>
            </form>
        </section>
    );
}
