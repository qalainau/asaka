import { useState } from 'react';

import CodeEditorField from '@/components/CodeEditorField';
import type { SchemaOption } from '@/components/SchemaRenderer';
import { useI18n } from '@/lib/i18n';

type Permissions = Record<string, Record<string, boolean>>;
const abilities = ['view', 'create', 'update', 'delete', '*'] as const;
// Abilities SystemPages checks beyond view; keep in step with systemRoleAbilities in asaka/rbac.go.
const systemAbilities: Record<string, string[]> = {
    'system.workflows': ['cancel', 'retry'],
    'system.jobs': ['retry', 'forget', 'payload'],
    'system.features': ['update'],
    'system.security': [],
};
const allowed = (slug: string, ability: string) =>
    slug === 'system.security'
        ? ['view', '*'].includes(ability)
        : abilities.includes(ability as (typeof abilities)[number]) || (systemAbilities[slug] ?? []).includes(ability);

export default function PermissionMatrixField({
    id,
    labelId,
    value,
    options = [],
    disabled = false,
    onChange,
}: {
    id?: string;
    labelId?: string;
    value: unknown;
    options?: SchemaOption[];
    disabled?: boolean;
    onChange?: (value: string) => void;
}) {
    const { t, tLabel } = useI18n();
    const text = typeof value === 'string' ? value : JSON.stringify(value ?? {}, null, 2);
    let permissions: Permissions = {};
    let error = '';
    try {
        const parsed: unknown = JSON.parse(text || '{}');
        if (
            !parsed ||
            typeof parsed !== 'object' ||
            Array.isArray(parsed) ||
            Object.values(parsed).some(
                (row) =>
                    !row ||
                    typeof row !== 'object' ||
                    Array.isArray(row) ||
                    Object.values(row).some((grant) => typeof grant !== 'boolean'),
            )
        ) {
            error = t('permissionShape');
        } else {
            permissions = parsed as Permissions;
        }
    } catch (cause) {
        error = t('permissionParseError', {
            error: cause instanceof Error ? cause.message : String(cause),
        });
    }
    // Unrecognized ability names must be corrected explicitly in JSON, never silently dropped by a table edit.
    if (
        !error &&
        Object.entries(permissions).some(([slug, row]) => Object.keys(row).some((key) => !allowed(slug, key)))
    ) {
        error = t('permissionUnknownAbility');
    }
    const [jsonMode, setJsonMode] = useState(Boolean(error));
    const known = new Set(['*', ...options.map((option) => option.value)]);
    const unknown = Object.keys(permissions)
        .filter((slug) => !known.has(slug))
        .sort();
    const groups = new Map<string, SchemaOption[]>();
    for (const option of options) {
        // Same fallback as the sidebar, so the table groups match the navigation.
        const group = option.group || 'General';
        groups.set(group, [...(groups.get(group) ?? []), option]);
    }
    function change(slug: string, ability: string, checked: boolean) {
        const next = { ...permissions, [slug]: { ...permissions[slug], [ability]: checked } };
        const serialized: Permissions = Object.create(null);
        for (const key of Object.keys(next).sort()) {
            if (!known.has(key) && key !== slug) {
                serialized[key] = next[key];
                continue;
            }
            const row = Object.fromEntries(
                Object.entries(next[key])
                    .filter(([, grant]) => grant === true)
                    .map(([ability]) => [ability, true]),
            );
            if (Object.keys(row).length) serialized[key] = row;
        }
        onChange?.(JSON.stringify(serialized, null, 2));
    }
    function row(slug: string, label: string) {
        return (
            <tr key={slug} className="border-t border-slate-200 dark:border-slate-700">
                <th scope="row" className="px-3 py-2 text-start font-medium">
                    <bdi>{label}</bdi>
                    {(systemAbilities[slug] ?? []).length > 0 && (
                        <span className="mt-1 flex flex-wrap gap-3 text-xs font-normal text-slate-600 dark:text-slate-300">
                            {systemAbilities[slug].map((extra) => {
                                const inherited = permissions[slug]?.['*'] === true;
                                return (
                                    <label key={extra} className="inline-flex items-center gap-1">
                                        <input
                                            type="checkbox"
                                            checked={inherited || permissions[slug]?.[extra] === true}
                                            disabled={disabled || inherited}
                                            title={inherited ? t('permissionGrantedAll') : undefined}
                                            onChange={(event) => change(slug, extra, event.target.checked)}
                                            className="h-3.5 w-3.5 accent-cyan-600"
                                        />
                                        <span dir="ltr">{extra}</span>
                                    </label>
                                );
                            })}
                        </span>
                    )}
                    {slug === '*' && (
                        <p className="text-xs font-normal text-slate-500 dark:text-slate-400">
                            {t('permissionRolesExcluded')}
                        </p>
                    )}
                </th>
                {abilities.map((ability) => {
                    const global =
                        slug !== '*' &&
                        slug !== 'roles' &&
                        !slug.startsWith('system.') &&
                        (permissions['*']?.['*'] === true || permissions['*']?.[ability] === true);
                    const local = ability !== '*' && permissions[slug]?.['*'] === true;
                    const inherited = global || local;
                    const title = global ? t('permissionGrantedGlobal') : local ? t('permissionGrantedAll') : undefined;
                    return (
                        <td
                            key={ability}
                            className={`px-3 py-2 text-center ${inherited ? 'bg-cyan-50 dark:bg-cyan-950/40' : ''}`}
                            title={title}
                        >
                            <input
                                type="checkbox"
                                aria-label={`${label}: ${ability === '*' ? t('permissionAll') : t(`permission${ability}`)}`}
                                title={title}
                                checked={inherited || permissions[slug]?.[ability] === true}
                                disabled={disabled || inherited || !allowed(slug, ability)}
                                onChange={(event) => change(slug, ability, event.target.checked)}
                                className={`h-4 w-4 rounded border-slate-300 accent-cyan-600 focus-visible:outline-2 focus-visible:outline-cyan-500 dark:border-slate-600 ${inherited ? 'opacity-60' : ''}`}
                            />
                        </td>
                    );
                })}
            </tr>
        );
    }
    const pressed = 'border-cyan-700 bg-cyan-700 text-white';
    const idle = 'border-slate-300 dark:border-slate-600';
    function groupHeading(label: string) {
        return (
            <tr>
                <th scope="rowgroup" colSpan={6} className="bg-slate-100 px-3 py-2 text-start dark:bg-slate-800">
                    {label}
                </th>
            </tr>
        );
    }
    return (
        <div id={id} aria-labelledby={labelId} className="space-y-2">
            {!disabled && (
                <div className="flex gap-2" role="group" aria-label={t('permissionMode')}>
                    <button
                        type="button"
                        aria-pressed={!jsonMode && !error}
                        disabled={Boolean(error)}
                        onClick={() => setJsonMode(false)}
                        className={`rounded border px-3 py-1 text-sm disabled:opacity-50 ${!jsonMode && !error ? pressed : idle}`}
                    >
                        {t('permissionTable')}
                    </button>
                    <button
                        type="button"
                        aria-pressed={jsonMode || Boolean(error)}
                        onClick={() => setJsonMode(true)}
                        className={`rounded border px-3 py-1 text-sm ${jsonMode || error ? pressed : idle}`}
                    >
                        {t('permissionJSON')}
                    </button>
                </div>
            )}
            {error && (
                <p role="alert" className="text-sm text-rose-600 dark:text-rose-400">
                    {error}
                </p>
            )}
            {jsonMode || error ? (
                <CodeEditorField
                    labelId={labelId}
                    field={{
                        name: 'permissions_json',
                        label: t('permissionJSON'),
                        type: 'code_editor',
                        required: false,
                        language: 'json',
                        read_only: disabled,
                    }}
                    value={text}
                    onChange={(text) => onChange?.(text)}
                />
            ) : (
                <div className="overflow-x-auto rounded-lg border border-slate-200 text-sm text-slate-800 dark:border-slate-700 dark:text-slate-200">
                    <table className="w-full">
                        <thead className="bg-slate-50 dark:bg-slate-900">
                            <tr>
                                <th scope="col" className="px-3 py-2 text-start">
                                    {t('permissionResource')}
                                </th>
                                {abilities.map((ability) => (
                                    <th key={ability} scope="col" className="px-3 py-2 text-center">
                                        {ability === '*' ? t('permissionAll') : t(`permission${ability}`)}
                                    </th>
                                ))}
                            </tr>
                        </thead>
                        <tbody>{row('*', t('permissionAllResources'))}</tbody>
                        {[...groups].map(([group, rows]) => (
                            <tbody key={group}>
                                {groupHeading(tLabel(group))}
                                {rows.map((option) => row(option.value, option.label))}
                            </tbody>
                        ))}
                        {unknown.length > 0 && (
                            <tbody>
                                {groupHeading(t('permissionOtherPanel'))}
                                {unknown.map((slug) => row(slug, slug))}
                            </tbody>
                        )}
                    </table>
                </div>
            )}
        </div>
    );
}
