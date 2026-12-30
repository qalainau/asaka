import { Check, Copy } from 'lucide-react';
import { useRef, useState } from 'react';
import type { SchemaField } from '@/components/SchemaRenderer';
import { useI18n } from '@/lib/i18n';
import { valueToString } from '@/lib/string';

export default function CodeEditorField({
    id,
    labelId,
    field,
    value,
    onChange,
}: {
    id?: string;
    labelId?: string;
    field: SchemaField;
    value: unknown;
    onChange: (val: string) => void;
}) {
    const { t } = useI18n();
    const strValue =
        typeof value === 'string'
            ? value
            : value && typeof value === 'object'
              ? JSON.stringify(value, null, 2)
              : valueToString(value ?? '');
    const [copied, setCopied] = useState(false);
    const escapeTab = useRef(false);
    const lines = Math.max(4, strValue.split('\n').length);

    function handleCopy() {
        if (navigator.clipboard) {
            void navigator.clipboard.writeText(strValue);
            setCopied(true);
            window.setTimeout(() => setCopied(false), 1500);
        }
    }

    return (
        <div className="overflow-hidden rounded-[var(--asaka-field-radius,8px)] border border-slate-300 bg-slate-950 text-slate-100 dark:border-slate-700">
            <div className="flex items-center justify-between border-b border-slate-800 bg-slate-900 px-3 py-1.5">
                <span className="rounded bg-slate-800 px-2 py-0.5 font-mono text-[10px] font-semibold tracking-wider text-cyan-400 uppercase">
                    {field.language || 'json'}
                </span>
                <button
                    type="button"
                    onClick={handleCopy}
                    className="inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[11px] font-medium text-slate-400 transition hover:bg-slate-800 hover:text-slate-100"
                >
                    {copied ? <Check className="h-3 w-3 text-emerald-400" /> : <Copy className="h-3 w-3" />}
                    <span>{copied ? t('copied') : t('copy')}</span>
                </button>
            </div>
            <div className="flex font-mono text-xs" dir="ltr">
                <div
                    aria-hidden="true"
                    className="select-none border-e border-slate-800 bg-slate-900/60 px-2.5 py-2.5 text-end leading-5 text-slate-500 dark:text-slate-400"
                >
                    {Array.from({ length: lines }, (_, i) => (
                        <div key={i}>{i + 1}</div>
                    ))}
                </div>
                <textarea
                    data-asaka-editor
                    id={id}
                    aria-labelledby={labelId}
                    readOnly={field.read_only || field.disabled || field.not_editable}
                    rows={Math.min(14, Math.max(5, lines))}
                    spellCheck={false}
                    onBlur={() => {
                        escapeTab.current = false;
                    }}
                    value={strValue}
                    onChange={(e) => {
                        escapeTab.current = false;
                        onChange(e.target.value);
                    }}
                    onKeyDown={(e) => {
                        if (field.read_only || field.disabled || field.not_editable) return;
                        if (e.key === 'Escape') {
                            if (escapeTab.current) return;
                            escapeTab.current = true;
                            e.preventDefault();
                            e.stopPropagation();
                        } else if (e.key === 'Tab' && (e.shiftKey || escapeTab.current)) {
                            escapeTab.current = false;
                        } else if (e.key === 'Tab') {
                            e.preventDefault();
                            const el = e.currentTarget;
                            const start = el.selectionStart;
                            const end = el.selectionEnd;
                            const next = strValue.slice(0, start) + '  ' + strValue.slice(end);
                            onChange(next);
                            window.setTimeout(() => {
                                el.selectionStart = el.selectionEnd = start + 2;
                            }, 0);
                        } else {
                            escapeTab.current = false;
                        }
                    }}
                    className="w-full resize-y bg-transparent px-3 py-2.5 leading-5 text-emerald-300 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500"
                />
            </div>
        </div>
    );
}
