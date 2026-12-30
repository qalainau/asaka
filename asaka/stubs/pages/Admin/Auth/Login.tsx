import { Link } from '@inertiajs/react';
import type { PanelMeta } from '@/components/AdminLayout';
import { usePanelI18n } from '@/lib/i18n';
import AccountForm from './AccountForm';

export default function Login({
    panel,
    enable_registration,
    enable_accounts,
}: {
    panel: PanelMeta;
    enable_registration?: boolean;
    enable_accounts?: boolean;
}) {
    const { t } = usePanelI18n(panel);
    return (
        <AccountForm
            panel={panel}
            title="signIn"
            description="signInToAccount"
            endpoint="/login"
            remember={enable_accounts}
            fields={[
                { name: 'email', label: 'emailAddress', type: 'email', autoComplete: 'email' },
                { name: 'password', label: 'password', type: 'password', autoComplete: 'current-password' },
            ]}
        >
            {enable_accounts && (
                <p className="mt-5 text-center text-xs">
                    <Link
                        href={`${panel.prefix}/forgot-password`}
                        className="font-semibold text-cyan-700 hover:underline dark:text-cyan-400"
                    >
                        {t('forgotPassword')}
                    </Link>
                </p>
            )}
            {enable_registration && (
                <p className="mt-5 text-center text-xs text-slate-500 dark:text-slate-400">
                    {t('noAccountYet')}{' '}
                    <Link
                        href={`${panel.prefix}/register`}
                        className="font-semibold text-cyan-700 hover:underline dark:text-cyan-400"
                    >
                        {t('createOne')}
                    </Link>
                </p>
            )}
        </AccountForm>
    );
}
