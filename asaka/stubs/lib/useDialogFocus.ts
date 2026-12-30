import { useLayoutEffect, useRef } from 'react';

const focusable = 'a[href], button, input, select, textarea, [tabindex], [contenteditable="true"]';
const dialogs: HTMLElement[] = [];
const layers: HTMLElement[] = [];

function removeLayer(stack: HTMLElement[], container: HTMLElement) {
    const index = stack.indexOf(container);
    if (index >= 0) stack.splice(index, 1);
}

function candidates(container: HTMLElement) {
    return Array.from(container.querySelectorAll<HTMLElement>(focusable)).filter(
        (el) =>
            el.tabIndex >= 0 &&
            !el.matches(':disabled, [aria-disabled="true"]') &&
            !el.closest('[hidden], [inert]') &&
            el.getClientRects().length > 0,
    );
}

/** Modal focus ownership. Only the topmost dialog handles keys, including portalled dialogs. */
export function useDialogFocus<T extends HTMLElement = HTMLDivElement>(open: boolean, onClose: () => void) {
    const ref = useRef<T>(null);
    const close = useRef(onClose);
    close.current = onClose;
    useLayoutEffect(() => {
        if (!open || !ref.current) return;
        const container = ref.current;
        const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
        dialogs.push(container);
        layers.push(container);
        const items = candidates(container);
        // Prefer an input to a header's close button.
        (
            items.find((el) => el.matches('input:not([type="hidden"]), select, textarea, [contenteditable="true"]')) ??
            items[0] ??
            container
        ).focus();
        const isTop = () => dialogs[dialogs.length - 1] === container;
        const onKey = (event: KeyboardEvent) => {
            if (!isTop() || event.defaultPrevented) return;
            if (event.key === 'Escape' && layers[layers.length - 1] === container) {
                event.preventDefault();
                event.stopPropagation();
                close.current();
            } else if (event.key === 'Tab') {
                const elements = candidates(container);
                const index = elements.indexOf(document.activeElement as HTMLElement);
                if (!elements.length || index < 0 || (event.shiftKey ? index === 0 : index === elements.length - 1)) {
                    event.preventDefault();
                    (event.shiftKey
                        ? (elements[elements.length - 1] ?? container)
                        : (elements[0] ?? container)
                    ).focus();
                }
            }
        };
        const onFocus = (event: FocusEvent) => {
            if (isTop() && !container.contains(event.target as Node)) (candidates(container)[0] ?? container).focus();
        };
        document.addEventListener('keydown', onKey);
        document.addEventListener('focusin', onFocus);
        return () => {
            document.removeEventListener('keydown', onKey);
            document.removeEventListener('focusin', onFocus);
            removeLayer(dialogs, container);
            removeLayer(layers, container);
            if (previous?.isConnected) previous.focus();
        };
    }, [open]);
    return ref;
}

/** Non-modal popovers keep normal Tab order; Escape returns to their opener. */
export function usePopoverFocus<T extends HTMLElement = HTMLDivElement>(
    open: boolean | string | null,
    onClose: () => void,
) {
    const ref = useRef<T>(null);
    const close = useRef(onClose);
    close.current = onClose;
    useLayoutEffect(() => {
        if (!open || !ref.current) return;
        const container = ref.current;
        const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
        layers.push(container);
        candidates(container)[0]?.focus();
        const onKey = (event: KeyboardEvent) => {
            if (event.key !== 'Escape' || event.defaultPrevented || layers[layers.length - 1] !== container) return;
            if (
                !container.contains(event.target as Node) &&
                event.target !== previous &&
                event.target !== document.body
            )
                return;
            event.preventDefault();
            event.stopPropagation();
            close.current();
            if (previous?.isConnected) previous.focus();
        };
        document.addEventListener('keydown', onKey);
        return () => {
            document.removeEventListener('keydown', onKey);
            removeLayer(layers, container);
            if (
                (container.contains(document.activeElement) || document.activeElement === document.body) &&
                previous?.isConnected
            )
                previous.focus();
        };
    }, [open]);
    return ref;
}
