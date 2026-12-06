import { router } from '@inertiajs/react';
import type { PanelMeta } from '@/components/AdminLayout';
import { usePanelI18n } from '@/lib/i18n';
import AccountForm from './AccountForm';
export default function VerifyEmail({ panel }: { panel: PanelMeta }) {
    const { t } = usePanelI18n(panel);
    return <AccountForm panel={panel} title="verifyEmail" description="verifyEmailHelp" submitLabel="resendVerification" endpoint="/email/verification-notification">
        {panel.logout_url && <button type="button" onClick={() => router.post(panel.logout_url!)} className="mt-5 text-sm text-cyan-600">{t('signOut')}</button>}
    </AccountForm>;
}
