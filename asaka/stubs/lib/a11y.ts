export type PluralMessages = {
    zero?: string;
    one?: string;
    other: string;
};

/**
 * Formats a pluralized message for counts (zero / one / other) supporting both
 * `:key` (Laravel/Filament) and `{key}` placeholders.
 */
export function formatPluralMessage(
    count: number,
    messages: PluralMessages,
    vars: Record<string, string | number> = {},
): string {
    const template =
        count === 0 && messages.zero !== undefined
            ? messages.zero
            : count === 1 && messages.one !== undefined
              ? messages.one
              : messages.other;
    const merged: Record<string, string | number> = { ...vars, count };
    return template
        .replace(/:([a-zA-Z0-9_]+)/g, (m, key: string) => (key in merged ? String(merged[key]) : m))
        .replace(/\{([a-zA-Z0-9_]+)\}/g, (m, key: string) => (key in merged ? String(merged[key]) : m));
}

/**
 * Formats an aria-label template using `:label` / `{label}` and optional extra placeholders.
 */
export function formatAriaLabel(
    template: string,
    label: string,
    extra: Record<string, string | number> = {},
): string {
    const merged: Record<string, string | number> = { ...extra, label: label.trim() };
    return template
        .replace(/:([a-zA-Z0-9_]+)/g, (m, key: string) => (key in merged ? String(merged[key]) : m))
        .replace(/\{([a-zA-Z0-9_]+)\}/g, (m, key: string) => (key in merged ? String(merged[key]) : m));
}

function escapeSelectorAttr(value: string): string {
    if (typeof CSS !== 'undefined' && typeof CSS.escape === 'function') {
        return CSS.escape(value);
    }
    return value.replace(/["\\]/g, '\\$&');
}

const FOCUSABLE_IN_FIELD =
    'input:not([type="hidden"]):not(:disabled), select:not(:disabled), textarea:not(:disabled), [contenteditable="true"], button:not(:disabled), [tabindex]:not([tabindex="-1"])';

/**
 * Focuses the first form control matching the returned validation errors.
 * Supports top-level field names and keyed repeater paths (e.g. "items.k3f9.name").
 */
export function focusFirstErrorField(
    errors: Record<string, string> | undefined | null,
    root?: ParentNode | null,
): boolean {
    if (!errors || typeof document === 'undefined') return false;
    const scope: ParentNode = root ?? document;
    const keys = Object.keys(errors).filter((k) => Boolean(errors[k]));
    if (keys.length === 0) return false;

    const fieldKeys = keys.filter((k) => k !== '_form');
    for (const key of fieldKeys) {
        const escaped = escapeSelectorAttr(key);
        const direct =
            scope.querySelector<HTMLElement>(`[data-asaka-error-key="${escaped}"]`) ??
            scope.querySelector<HTMLElement>(`[name="${escaped}"]`);
        if (direct && typeof direct.focus === 'function') {
            direct.scrollIntoView?.({ block: 'nearest' });
            direct.focus();
            return true;
        }
        const fieldRoot = scope.querySelector<HTMLElement>(`[data-asaka-field="${escaped}"]`);
        if (fieldRoot) {
            const target = fieldRoot.querySelector<HTMLElement>(FOCUSABLE_IN_FIELD);
            if (target && typeof target.focus === 'function') {
                target.scrollIntoView?.({ block: 'nearest' });
                target.focus();
                return true;
            }
        }
    }

    const anyInvalid = scope.querySelector<HTMLElement>('[aria-invalid="true"]');
    if (anyInvalid && typeof anyInvalid.focus === 'function') {
        anyInvalid.scrollIntoView?.({ block: 'nearest' });
        anyInvalid.focus();
        return true;
    }

    const alert = scope.querySelector<HTMLElement>('[role="alert"]');
    if (alert && typeof alert.focus === 'function') {
        if (!alert.hasAttribute('tabindex')) alert.setAttribute('tabindex', '-1');
        alert.scrollIntoView?.({ block: 'nearest' });
        alert.focus();
        return true;
    }
    return false;
}

/**
 * Schedules focusFirstErrorField on the next animation frame so React has
 * committed the error DOM attributes before focus moves.
 */
export function scheduleFocusFirstError(
    errors: Record<string, string> | undefined | null,
    root?: ParentNode | null,
): void {
    if (!errors || Object.keys(errors).length === 0) return;
    if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => {
            focusFirstErrorField(errors, root);
        });
    } else {
        focusFirstErrorField(errors, root);
    }
}
