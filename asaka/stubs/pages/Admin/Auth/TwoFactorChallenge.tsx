import { useState } from 'react';
import type { PanelMeta } from '@/components/AdminLayout';
import { usePanelI18n } from '@/lib/i18n';
import AccountForm from './AccountForm';

export default function TwoFactorChallenge({ panel }: { panel: PanelMeta }) {
    const { t } = usePanelI18n(panel);
    const [recovery, setRecovery] = useState(false);
    return (
        <AccountForm
            key={String(recovery)}
            panel={panel}
            title="twoFactorTitle"
            endpoint="/two-factor-challenge"
            initial={{ recovery }}
            submitLabel="twoFactorConfirm"
            fields={[
                {
                    name: 'code',
                    label: recovery ? 'twoFactorRecovery' : 'twoFactorCode',
                    autoComplete: 'one-time-code',
                    inputMode: recovery ? 'text' : 'numeric',
                },
            ]}
        >
            <button type="button" className="mt-4 text-cyan-700 underline" onClick={() => setRecovery(!recovery)}>
                {t(recovery ? 'twoFactorUseCode' : 'twoFactorUseRecovery')}
            </button>
        </AccountForm>
    );
}
