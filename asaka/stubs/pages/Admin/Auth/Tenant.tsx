import type { PanelMeta } from '@/components/AdminLayout';
import { router } from '@inertiajs/react';
import { asakaHeaders } from '@/lib/csrf';
import { usePanelI18n } from '@/lib/i18n';
import { useState } from 'react';
import AccountForm from './AccountForm';
export default function Tenant({ panel }: { panel: PanelMeta }) {
    const { t } = usePanelI18n(panel);
    const [error, setError] = useState('');
    const logout = async () => {
        if (!panel.logout_url) return;
        if (!panel.auth_enabled) {
            router.post(panel.logout_url);
            return;
        }
        try {
            const res = await fetch(panel.logout_url, { method: 'POST', headers: asakaHeaders(true) });
            if (!res.ok) {
                setError(t('accountRequestFailed'));
                return;
            }
            const data = await res.json();
            window.location.assign(data.redirect ?? `${panel.prefix}/login`);
        } catch {
            setError(t('accountRequestFailed'));
        }
    };
    const canCreate = !!panel.tenancy?.can_create;
    return (
        <AccountForm
            panel={panel}
            title={canCreate ? 'createWorkspace' : 'noWorkspace'}
            description={canCreate ? 'createWorkspaceHelp' : 'waitForInvitation'}
            endpoint="/tenant/create"
            submitLabel="create"
            hideSubmit={!canCreate}
            fields={canCreate ? [{ name: 'name', label: 'workspaceName', autoComplete: 'organization' }] : []}
        >
            {panel.logout_url && (
                <button
                    type="button"
                    onClick={() => {
                        void logout();
                    }}
                    className="mt-5 w-full text-center text-sm text-cyan-700 hover:underline dark:text-cyan-400"
                >
                    {t('signOut')}
                </button>
            )}
            {error && (
                <p role="alert" className="mt-2 text-sm text-rose-600">
                    {error}
                </p>
            )}
        </AccountForm>
    );
}
