import type { PanelMeta } from '@/components/AdminLayout';
import AccountForm, { AccountLoginLink } from './AccountForm';
export default function ResetPassword({ panel, token, email }: { panel: PanelMeta; token: string; email: string }) {
    return (
        <AccountForm
            panel={panel}
            title="resetPassword"
            endpoint="/reset-password"
            initial={{ token }}
            fields={[
                {
                    name: 'email',
                    label: 'emailAddress',
                    type: 'email',
                    autoComplete: 'email',
                    value: email,
                    readOnly: true,
                },
                { name: 'password', label: 'passwordMin8', type: 'password', autoComplete: 'new-password' },
                {
                    name: 'password_confirmation',
                    label: 'confirmPassword',
                    type: 'password',
                    autoComplete: 'new-password',
                },
            ]}
        >
            <AccountLoginLink panel={panel} />
        </AccountForm>
    );
}
