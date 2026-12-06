import type { PanelMeta } from '@/components/AdminLayout';
import AccountForm from './AccountForm';
export default function Tenant({ panel }: { panel: PanelMeta }) {
    const canCreate = !!panel.tenancy?.can_create;
    return <AccountForm panel={panel} title={canCreate ? 'createWorkspace' : 'noWorkspace'} description={canCreate ? 'createWorkspaceHelp' : 'waitForInvitation'}
        endpoint="/tenant/create" submitLabel="create" hideSubmit={!canCreate} fields={canCreate ? [{ name: 'name', label: 'workspaceName', autoComplete: 'organization' }] : []} />;
}
