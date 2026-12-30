import type { PanelMeta } from '@/components/AdminLayout';
import { usePanelI18n } from '@/lib/i18n';
import AccountForm, { useAccountSubmit } from './AccountForm';
export default function VerifyEmail({ panel, flash }: { panel: PanelMeta; flash?: string | null }) {
    const { t } = usePanelI18n(panel);
    const { errors, loading, submit } = useAccountSubmit(panel.logout_url ?? `${panel.prefix}/logout`);
    return (
        <AccountForm
            panel={panel}
            flash={flash}
            title="verifyEmail"
            description="verifyEmailHelp"
            submitLabel="resendVerification"
            endpoint="/email/verification-notification"
        >
            {panel.logout_url && (
                <button
                    type="button"
                    disabled={loading}
                    onClick={() => {
                        void submit({}, `${panel.prefix}/login`, t('accountRequestFailed'));
                    }}
                    className="mt-5 text-sm text-cyan-700 dark:text-cyan-400"
                >
                    {t('signOut')}
                </button>
            )}
            {errors._form && (
                <p role="alert" className="mt-2 text-sm text-rose-600">
                    {errors._form}
                </p>
            )}
        </AccountForm>
    );
}
