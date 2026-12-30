import { useMemo } from 'react';

import { useI18n } from '@/lib/i18n';

// Intl locale of a page language. English keeps en-US so the output of an
// English page does not change; any other language is passed to Intl as is.
function intlLocale(lang: string): string | undefined {
    const l = (lang || 'en').trim().toLowerCase();
    const locale = l === 'en' ? 'en-US' : l;
    try {
        return Intl.NumberFormat.supportedLocalesOf([locale]).length > 0 ? locale : undefined;
    } catch {
        return undefined;
    }
}

const DATE_ONLY = /^(\d{4})-(\d{2})-(\d{2})$/;
const DATE_TIME_NO_ZONE = /^(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})(?::(\d{2})(?:\.\d+)?)?$/;

// toDate reads a date the way the person who sees it means it. A date without
// a time (2026-12-06) is a calendar day, never a moment in UTC, so it is built
// from its parts; a date and time without a zone is a wall clock time of the
// browser; anything with a zone (RFC 3339) is a moment.
function toDate(value: unknown): { date: Date; dateOnly: boolean; zoned: boolean } | null {
    if (value instanceof Date)
        return Number.isNaN(value.getTime()) ? null : { date: value, dateOnly: false, zoned: true };
    if (typeof value === 'number') {
        const d = new Date(value);
        return Number.isNaN(d.getTime()) ? null : { date: d, dateOnly: false, zoned: true };
    }
    if (typeof value !== 'string') return null;
    const s = value.trim();
    let m = DATE_ONLY.exec(s);
    if (m) {
        const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
        return Number.isNaN(d.getTime()) ? null : { date: d, dateOnly: true, zoned: false };
    }
    m = DATE_TIME_NO_ZONE.exec(s);
    if (m) {
        const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]), Number(m[4]), Number(m[5]), Number(m[6] ?? 0));
        return Number.isNaN(d.getTime()) ? null : { date: d, dateOnly: false, zoned: false };
    }
    if (!/^\d{4}-\d{2}-\d{2}T/.test(s)) return null;
    const d = new Date(s);
    return Number.isNaN(d.getTime()) ? null : { date: d, dateOnly: false, zoned: true };
}

function toNumber(value: unknown): number | null {
    if (typeof value === 'number') return Number.isFinite(value) ? value : null;
    if (typeof value === 'string' && value.trim() !== '') {
        const n = Number(value);
        return Number.isFinite(n) ? n : null;
    }
    return null;
}

// Currencies whose short symbol is the same in every language.
const NARROWED = new Set(['USD', 'JPY', 'GBP', 'EUR']);

const original = (value: unknown): string => (value === null || value === undefined ? '' : String(value as string));

const RELATIVE_UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
    ['year', 365 * 24 * 3600],
    ['month', 30 * 24 * 3600],
    ['week', 7 * 24 * 3600],
    ['day', 24 * 3600],
    ['hour', 3600],
    ['minute', 60],
    ['second', 1],
];

export type Formatter = {
    number: (value: unknown, opts?: Intl.NumberFormatOptions) => string;
    // value is a percentage (12.5 means 12.5%), shown with `digits` decimals.
    percent: (value: unknown, digits?: number) => string;
    // Whole amounts have no decimals; fractional ones have the currency's own.
    money: (value: unknown, currency?: string) => string;
    date: (value: unknown) => string;
    // A moment in the time zone of the browser, with the zone named.
    dateTime: (value: unknown) => string;
    // A date without a time is a date; a date with a time is a date and time.
    dateAuto: (value: unknown) => string;
    relative: (value: unknown) => string;
};

// makeFormatter builds the formatters of one language. Every one of them
// returns the original text when the value is not what it expects.
export function makeFormatter(lang: string): Formatter {
    const locale = intlLocale(lang);

    const number: Formatter['number'] = (value, opts) => {
        const n = toNumber(value);
        if (n === null) return original(value);
        try {
            return new Intl.NumberFormat(locale, opts ?? { maximumFractionDigits: 2 }).format(n);
        } catch {
            return String(n);
        }
    };

    const percent: Formatter['percent'] = (value, digits = 1) => {
        const n = toNumber(value);
        if (n === null) return original(value);
        try {
            return new Intl.NumberFormat(locale, {
                style: 'percent',
                minimumFractionDigits: digits,
                maximumFractionDigits: digits,
            }).format(n / 100);
        } catch {
            return `${n.toFixed(digits)}%`;
        }
    };

    // The locale's own symbol of the currency: "CA$" for the Canadian dollar in English, "ر.س.‏" for
    // the riyal in Arabic. Only the four currencies below, written as "US$", "$US", "JP¥" or even
    // "JPY" in some languages, are shortened to "$", "¥", "£" or "€", which is what a reader of any
    // language knows (and which does not turn around a number in a right-to-left line).
    // A short symbol that the language already uses for another currency ("¥" is the yuan in
    // Chinese) would make two currencies look the same, so it is not used there.
    const symbolOfAnother = (loc: string | undefined, currency: string, short: string): boolean =>
        ['USD', 'JPY', 'CNY', 'GBP', 'EUR', 'CAD', 'AUD', 'HKD', 'EGP'].some((other) => {
            if (other === currency.toUpperCase()) return false;
            try {
                const sym = new Intl.NumberFormat(loc, { style: 'currency', currency: other })
                    .formatToParts(0)
                    .find((part) => part.type === 'currency')?.value;
                return sym === short;
            } catch {
                return false;
            }
        });

    const money: Formatter['money'] = (value, currency = 'USD') => {
        const n = toNumber(value);
        if (n === null) return original(value);
        try {
            const standard = new Intl.NumberFormat(locale, { style: 'currency', currency });
            const symbol = standard.formatToParts(0).find((part) => part.type === 'currency')?.value ?? '';
            const narrow = NARROWED.has(currency.toUpperCase()) && /[A-Za-z]/.test(symbol);
            const digits = standard.resolvedOptions().maximumFractionDigits ?? 2;
            const nf = new Intl.NumberFormat(locale, {
                style: 'currency',
                currency,
                minimumFractionDigits: Number.isInteger(n) ? 0 : digits,
                maximumFractionDigits: digits,
            });
            if (!narrow) return nf.format(n);
            // The short symbol is taken from English: some languages' own narrow symbol is still "US$".
            const short = new Intl.NumberFormat('en-US', {
                style: 'currency',
                currency,
                currencyDisplay: 'narrowSymbol',
            })
                .formatToParts(0)
                .find((part) => part.type === 'currency')?.value;
            if (!short || symbolOfAnother(locale, currency, short)) return nf.format(n);
            return nf
                .formatToParts(n)
                .map((part) => (part.type === 'currency' ? short : part.value))
                .join('');
        } catch {
            return `${currency} ${number(n)}`;
        }
    };

    const date: Formatter['date'] = (value) => {
        const parsed = toDate(value);
        if (!parsed) return original(value);
        try {
            return new Intl.DateTimeFormat(locale, { dateStyle: 'medium' }).format(parsed.date);
        } catch {
            return original(value);
        }
    };

    const dateTime: Formatter['dateTime'] = (value) => {
        const parsed = toDate(value);
        if (!parsed) return original(value);
        if (parsed.dateOnly) return date(value);
        try {
            return new Intl.DateTimeFormat(locale, {
                year: 'numeric',
                month: 'short',
                day: 'numeric',
                hour: 'numeric',
                minute: '2-digit',
                // A time the server sent without a zone is shown as it is, without naming one.
                ...(parsed.zoned ? { timeZoneName: 'short' as const } : {}),
            }).format(parsed.date);
        } catch {
            return original(value);
        }
    };

    const dateAuto: Formatter['dateAuto'] = (value) => {
        const parsed = toDate(value);
        return parsed && !parsed.dateOnly ? dateTime(value) : date(value);
    };

    const relative: Formatter['relative'] = (value) => {
        const parsed = toDate(value);
        if (!parsed) return original(value);
        const seconds = Math.round((parsed.date.getTime() - Date.now()) / 1000);
        const abs = Math.abs(seconds);
        const [unit, size] = RELATIVE_UNITS.find(([, s]) => abs >= s) ?? RELATIVE_UNITS[RELATIVE_UNITS.length - 1];
        try {
            return new Intl.RelativeTimeFormat(locale, { numeric: 'auto' }).format(Math.round(seconds / size), unit);
        } catch {
            return original(value);
        }
    };

    return { number, percent, money, date, dateTime, dateAuto, relative };
}

// useFormat writes numbers, money, dates and times in the language of the page.
export function useFormat(): Formatter {
    const { lang } = useI18n();
    return useMemo(() => makeFormatter(lang), [lang]);
}
