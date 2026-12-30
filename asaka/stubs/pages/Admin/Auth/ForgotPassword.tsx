import type { PanelMeta } from '@/components/AdminLayout';
import AccountForm, { AccountLoginLink } from './AccountForm';
export default function ForgotPassword({ panel }: { panel: PanelMeta }) {
    return (
        <AccountForm
            panel={panel}
            title="forgotPassword"
            description="forgotPasswordHelp"
            submitLabel="sendResetLink"
            endpoint="/forgot-password"
            fields={[{ name: 'email', label: 'emailAddress', type: 'email', autoComplete: 'email' }]}
        >
            <AccountLoginLink panel={panel} />
        </AccountForm>
    );
}
