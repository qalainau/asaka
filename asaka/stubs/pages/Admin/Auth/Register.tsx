import type { PanelMeta } from '@/components/AdminLayout';
import AccountForm, { AccountLoginLink } from './AccountForm';
export default function Register({ panel }: { panel: PanelMeta }) {
    return (
        <AccountForm
            panel={panel}
            title="createAccount"
            submitLabel="register"
            endpoint="/register"
            fields={[
                { name: 'name', label: 'name', autoComplete: 'name' },
                { name: 'email', label: 'emailAddress', type: 'email', autoComplete: 'email' },
                { name: 'password', label: 'passwordMin8', type: 'password', autoComplete: 'new-password' },
            ]}
        >
            <AccountLoginLink panel={panel} />
        </AccountForm>
    );
}
