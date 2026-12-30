import { Link, usePage } from '@inertiajs/react';
import { useI18n } from '@/lib/i18n';
export default function SecurityNotice({ banner = false }: { banner?: boolean }) {
    const { t, lang } = useI18n();
    const v = (usePage().props.panel as { security_updates?: unknown } | undefined)?.security_updates as
        | { status: string; affected_count: number; checked_at: string | null; url: string }
        | undefined;
    if (!v || v.status === 'pending' || (v.status === 'affected') !== banner) return null;
    return (
        <Link
            href={v.url}
            title={v.checked_at ? new Date(v.checked_at).toLocaleString(lang) : undefined}
            className={
                banner
                    ? 'mb-4 block rounded-lg bg-amber-50 p-3 text-sm text-amber-800'
                    : `inline-flex items-center gap-1.5 whitespace-nowrap text-xs ${v.status === 'ok' ? 'text-emerald-700' : 'text-slate-500'}`
            }
        >
            {v.status === 'affected' ? (
                <>
                    {t(v.affected_count === 1 ? 'secAffectedOne' : 'secAffected', { count: v.affected_count })} ·{' '}
                    {t('secFix')}
                </>
            ) : (
                <>
                    {v.status === 'ok' && (
                        <span aria-hidden="true" className="h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-500" />
                    )}
                    {t(v.status === 'ok' ? 'secOK' : 'secError')}
                </>
            )}
        </Link>
    );
}
