import { Head } from '@inertiajs/react';
import { useEffect } from 'react';

import { isRTLLocale, useI18n } from '@/lib/i18n';

// The page of an error response inside a panel that serves Asaka's own UI. The
// server sends `error.status` and `error.message`; the title is translated here.
export default function Error({ error }: { error: { status: number; message?: string } }) {
    const { t, lang } = useI18n();
    const known = [403, 404, 419, 429, 500].includes(error.status);
    const title = t(known ? `errorTitle${error.status}` : error.status >= 500 ? 'errorTitle500' : 'errorTitleOther');

    useEffect(() => {
        let dir: string | null = null;
        try {
            dir = window.localStorage.getItem('asaka_dir');
        } catch {
            // ignore storage errors
        }
        document.documentElement.dir = dir === 'rtl' || dir === 'ltr' ? dir : isRTLLocale(lang) ? 'rtl' : 'ltr';
    }, [lang]);

    return (
        <div className="flex min-h-screen items-center justify-center bg-slate-50 px-4 dark:bg-slate-950">
            <Head title={`${error.status} ${title}`} />
            <div className="w-full max-w-md rounded-2xl border border-slate-200 bg-white p-8 text-center shadow-sm dark:border-slate-800 dark:bg-slate-900">
                <p className="text-5xl font-bold text-cyan-700 dark:text-cyan-400">{error.status}</p>
                <h1 className="mt-3 text-xl font-bold text-slate-900 dark:text-white">{title}</h1>
                {error.message ? (
                    <p className="mt-2 text-sm text-slate-500 dark:text-slate-400">{error.message}</p>
                ) : null}
                <div className="mt-6 flex justify-center gap-2">
                    <button
                        type="button"
                        onClick={() => window.history.back()}
                        className="rounded-md border border-slate-300 px-3 py-1.5 text-sm text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                    >
                        {t('errorBack')}
                    </button>
                    <button
                        type="button"
                        onClick={() => window.location.reload()}
                        className="rounded-md bg-slate-900 px-3 py-1.5 text-sm text-white hover:bg-slate-800 dark:bg-white dark:text-slate-900"
                    >
                        {t('errorReload')}
                    </button>
                </div>
            </div>
        </div>
    );
}
