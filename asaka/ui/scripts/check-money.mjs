// Prints how makeFormatter(lang).money writes an amount in several languages and
// currencies, and exits non-zero when a currency loses its own symbol. Run it with
// `node scripts/check-money.mjs` (Node 22.18+ reads the TypeScript source directly).
import { mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

const src = readFileSync(path.resolve(import.meta.dirname, '../../stubs/lib/format.ts'), 'utf8')
    .replace(/^import .*$/gm, '');
const dir = mkdtempSync(path.join(tmpdir(), 'asaka-money-'));
const file = path.join(dir, 'format.ts');
writeFileSync(file, src + '\nconst useMemo = (f: () => unknown) => f();\nconst useI18n = () => ({});\n');
const { makeFormatter } = await import(file);

const langs = ['en', 'ja', 'ar'];
const currencies = ['USD', 'JPY', 'EUR', 'GBP', 'CAD', 'AUD', 'CNY', 'SAR', 'AED', 'EGP'];
const rows = [];
for (const c of currencies) rows.push([c, ...langs.map((l) => makeFormatter(l).money(1234.5, c))]);
console.log(['cur', ...langs].join('\t'));
for (const r of rows) console.log(r.join('\t'));

// Each currency keeps the symbol its own locale gives it, except USD/JPY/GBP/EUR, which are short.
const expect = {
    en: { USD: '$1,234.50', JPY: '¥1,235', EUR: '€1,234.50', GBP: '£1,234.50', CAD: 'CA$1,234.50', AUD: 'A$1,234.50', CNY: 'CN¥1,234.50' },
    ja: { USD: '$1,234.50', EUR: '€1,234.50', GBP: '£1,234.50', CAD: 'CA$1,234.50', AUD: 'A$1,234.50', CNY: '元\u00a01,234.50' },
};
let bad = 0;
for (const [l, table] of Object.entries(expect)) {
    for (const [c, want] of Object.entries(table)) {
        const got = makeFormatter(l).money(1234.5, c);
        if (got !== want) {
            console.error(`FAIL ${l} ${c}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
            bad++;
        }
    }
}
// Two currencies never share a symbol: in Chinese "¥" is the yuan, so the yen stays "JP¥".
if (makeFormatter('zh').money(5, 'JPY') === makeFormatter('zh').money(5, 'CNY')) {
    console.error(`FAIL zh: JPY and CNY look the same (${makeFormatter('zh').money(5, 'JPY')})`);
    bad++;
}
// Whole amounts of a currency with decimals have none; a Latin code never replaces a non-Latin symbol.
for (const c of ['SAR', 'AED', 'EGP']) {
    const got = makeFormatter('ar').money(100, c);
    if (/[A-Za-z]/.test(got)) {
        console.error(`FAIL ar ${c}: ${JSON.stringify(got)} has Latin letters`);
        bad++;
    }
}
if (makeFormatter('ar').money(100, 'USD') !== '‏100 $') {
    console.error(`FAIL ar USD whole: ${JSON.stringify(makeFormatter('ar').money(100, 'USD'))}`);
    bad++;
}
process.exit(bad ? 1 : 0);
