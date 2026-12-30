import { useEffect, useRef, type Dispatch, type SetStateAction, type FocusEvent } from 'react';
import { asakaHeaders } from './csrf';
import { withoutReadOnly, type SchemaNode, type SchemaField } from '../components/SchemaRenderer';

export function useLiveValidation(
    url: string,
    method: string,
    enabled: boolean,
    payload: Record<string, unknown>,
    setErrors: Dispatch<SetStateAction<Record<string, string>>>,
    nodes: SchemaNode[],
) {
    const current = useRef(payload);
    current.current = payload;
    const schema = useRef(nodes);
    schema.current = nodes;
    const epoch = useRef(0);
    const versions = useRef<Record<string, number>>({});
    const checked = useRef<Record<string, string | undefined>>({});
    const timers = useRef<Record<string, ReturnType<typeof setTimeout>>>({});
    const cancel = () => {
        epoch.current++;
        Object.values(timers.current).forEach(clearTimeout);
        timers.current = {};
    };
    useEffect(() => cancel, []);
    const fieldName = (target: EventTarget) =>
        (target as HTMLElement).closest('[data-asaka-field]')?.getAttribute('data-asaka-field') ?? null;
    // Remember the value a field had when it was entered, so tabbing through an
    // untouched field does not report it (a required field would show its error at once).
    const onFocus = (e: FocusEvent<HTMLFormElement>) => {
        const name = fieldName(e.target);
        if (name && !Object.prototype.hasOwnProperty.call(checked.current, name))
            checked.current[name] = JSON.stringify(current.current[name]);
    };
    const onBlur = (e: FocusEvent<HTMLFormElement>) => {
        if (!enabled || (e.target as unknown as HTMLInputElement).type === 'file') return;
        const name = fieldName(e.target);
        if (!name) return;
        const value = JSON.stringify(current.current[name]);
        if (Object.prototype.hasOwnProperty.call(checked.current, name) && checked.current[name] === value) return;
        checked.current[name] = value;
        const version = (versions.current[name] = (versions.current[name] ?? 0) + 1);
        const started = epoch.current;
        clearTimeout(timers.current[name]);
        timers.current[name] = setTimeout(async () => {
            try {
                const omitFiles = (values: Record<string, unknown>, fields: SchemaField[]): Record<string, unknown> => {
                    const clean = { ...values };
                    for (const field of fields) {
                        if (field.type === 'file_upload') delete clean[field.name];
                        else if (field.sub_fields && Array.isArray(clean[field.name]))
                            clean[field.name] = (clean[field.name] as Record<string, unknown>[]).map((row) =>
                                omitFiles(row, field.sub_fields!),
                            );
                    }
                    return clean;
                };
                const fields: SchemaField[] = [];
                const collect = (items: SchemaNode[]) => {
                    for (const node of items) {
                        if (node.field) fields.push(node.field);
                        if (node.children) collect(node.children);
                    }
                };
                collect(schema.current);
                if (fields.some((field) => field.name === name && field.type === 'file_upload')) return;
                const body = JSON.stringify(
                    omitFiles(withoutReadOnly(current.current, schema.current), fields),
                    (_key, item) => (item instanceof File || item instanceof Blob ? undefined : item),
                );
                const response = await fetch(url, {
                    method,
                    headers: {
                        ...asakaHeaders(true),
                        Accept: 'application/json',
                        Precognition: 'true',
                        'Precognition-Validate-Only': Array.isArray(current.current[name])
                            ? `${name},${name}.*.*,${name}.*`
                            : name,
                    },
                    body,
                });
                const errors = response.status === 422 ? ((await response.json()).errors ?? {}) : {};
                if (
                    started !== epoch.current ||
                    version !== versions.current[name] ||
                    JSON.stringify(current.current[name]) !== value
                )
                    return;
                if (response.status !== 204 && response.status !== 422) {
                    delete checked.current[name];
                    return;
                }
                setErrors((previous) => {
                    const next = { ...previous };
                    for (const key of Object.keys(next))
                        if (key === name || key.startsWith(name + '.')) delete next[key];
                    for (const [key, message] of Object.entries(errors))
                        if (key === name || key.startsWith(name + '.')) next[key] = String(message);
                    return next;
                });
            } catch {
                delete checked.current[name];
            }
        }, 300);
    };
    return { onFocus, onBlur, cancel };
}
