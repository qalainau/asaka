import { useRef, useState } from 'react';
import qrcode from 'qrcode-generator';
import type { PanelMeta } from '@/components/AdminLayout';
import { asakaHeaders } from '@/lib/csrf';
import { usePanelI18n } from '@/lib/i18n';
import { accountInputClass } from './AccountForm';

export default function TwoFactorSettings({ panel, enabled }: { panel: PanelMeta; enabled: boolean }) {
    const { t } = usePanelI18n(panel);
    const [confirmed, setConfirmed] = useState(enabled);
    const [secret, setSecret] = useState('');
    const [qr, setQr] = useState('');
    const [codes, setCodes] = useState<string[]>([]);
    const [code, setCode] = useState('');
    const [password, setPassword] = useState('');
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [busy, setBusy] = useState(false);
    const form = useRef<HTMLFormElement>(null);
    const act = async (action: string) => {
        setBusy(true);
        setErrors({});
        try {
            const res = await fetch(panel.prefix + '/profile/two-factor', {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ action, code, current_password: password }),
            });
            const data = await res.json();
            if (!res.ok) {
                setErrors(data.errors ?? { _form: t('accountRequestFailed') });
                requestAnimationFrame(() =>
                    form.current?.querySelector<HTMLElement>('[aria-invalid="true"],[role="alert"]')?.focus(),
                );
                return;
            }
            if (data.secret) {
                setSecret(data.secret);
                const qr = qrcode(0, 'M');
                qr.addData(data.otpauth_uri);
                qr.make();
                setQr(qr.createDataURL(5));
            }
            if (data.recovery_codes) {
                setCodes(data.recovery_codes);
                setConfirmed(true);
                setSecret('');
                setQr('');
            }
            if (data.disabled) {
                setConfirmed(false);
                setCodes([]);
                setSecret('');
                setQr('');
            }
            setCode('');
            setPassword('');
        } catch {
            setErrors({ _form: t('accountRequestFailed') });
        } finally {
            setBusy(false);
        }
    };
    return (
        <section id="security" className="space-y-4 rounded-2xl border border-slate-200 p-6 dark:border-slate-800">
            <h2 className="text-lg font-semibold">{t('twoFactorTitle')}</h2>
            <p>{t(confirmed ? 'twoFactorEnabled' : 'twoFactorHelp')}</p>
            {qr && <img src={qr} alt={t('twoFactorQR')} className="max-w-full" />}
            {secret && (
                <p dir="ltr" className="break-all font-mono">
                    {secret}
                </p>
            )}
            {codes.length > 0 && (
                <div role="status">
                    <p>{t('twoFactorSaveRecovery')}</p>
                    <pre dir="ltr">{codes.join('\n')}</pre>
                    <button type="button" onClick={() => void navigator.clipboard.writeText(codes.join('\n'))}>
                        {t('twoFactorCopy')}
                    </button>{' '}
                    <a
                        download="recovery-codes.txt"
                        href={'data:text/plain;charset=utf-8,' + encodeURIComponent(codes.join('\n'))}
                    >
                        {t('twoFactorDownload')}
                    </a>
                </div>
            )}
            <form
                ref={form}
                className="space-y-4"
                onSubmit={(e) => {
                    e.preventDefault();
                    void act(confirmed ? 'regenerate' : secret ? 'confirm' : 'enable');
                }}
            >
                {errors._form && (
                    <p role="alert" tabIndex={-1}>
                        {errors._form}
                    </p>
                )}
                {(confirmed || secret) && (
                    <div>
                        <label htmlFor="two-factor-code">{t('twoFactorCode')}</label>
                        <input
                            id="two-factor-code"
                            name="code"
                            autoComplete="one-time-code"
                            inputMode="numeric"
                            value={code}
                            onChange={(e) => setCode(e.target.value)}
                            className={accountInputClass}
                            aria-invalid={!!errors.code}
                            aria-describedby={errors.code ? 'two-factor-code-error' : undefined}
                        />
                        {errors.code && (
                            <p id="two-factor-code-error" role="alert">
                                {errors.code}
                            </p>
                        )}
                    </div>
                )}
                {confirmed && (
                    <div>
                        <label htmlFor="two-factor-password">{t('currentPasswordHelp')}</label>
                        <input
                            id="two-factor-password"
                            name="current_password"
                            type="password"
                            autoComplete="current-password"
                            value={password}
                            onChange={(e) => setPassword(e.target.value)}
                            className={accountInputClass}
                            aria-invalid={!!errors.current_password}
                            aria-describedby={errors.current_password ? 'two-factor-password-error' : undefined}
                        />
                        {errors.current_password && (
                            <p id="two-factor-password-error" role="alert">
                                {errors.current_password}
                            </p>
                        )}
                    </div>
                )}
                <button disabled={busy} className="rounded-lg bg-cyan-700 px-4 py-2 text-white">
                    {t(confirmed ? 'twoFactorRegenerate' : secret ? 'twoFactorConfirm' : 'twoFactorEnable')}
                </button>
                {confirmed && (
                    <button
                        type="button"
                        disabled={busy}
                        className="ms-4 underline"
                        onClick={() => void act('disable')}
                    >
                        {t('twoFactorDisable')}
                    </button>
                )}
            </form>
        </section>
    );
}
