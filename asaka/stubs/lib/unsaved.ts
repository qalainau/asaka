import { router } from '@inertiajs/react';
import { useCallback, useEffect, useRef } from 'react';

// useUnsavedChanges asks before the page is left while a form holds changes: on
// a link, a visit or a form that Inertia makes, and on a reload or closing the
// tab. The Back button of a page that Inertia opened is not covered, because
// Inertia renders the earlier page before any listener could stop it.
//
// Call the returned `leave` just before a navigation that is meant: a save that
// went through, Cancel, or a reload that throws the changes away.
export function useUnsavedChanges(dirty: boolean, message: string): () => void {
    const dirtyRef = useRef(dirty);
    const leaving = useRef(false);
    const messageRef = useRef(message);

    useEffect(() => {
        dirtyRef.current = dirty;
        messageRef.current = message;
    }, [dirty, message]);

    useEffect(() => {
        const onBeforeUnload = (event: BeforeUnloadEvent) => {
            if (!dirtyRef.current || leaving.current) return;
            event.preventDefault();
            event.returnValue = '';
        };
        window.addEventListener('beforeunload', onBeforeUnload);
        const stopBefore = router.on('before', (event) => {
            if (!dirtyRef.current || leaving.current) return;
            // Only a real navigation asks. A prefetch, a partial reload and a reload of
            // this very page that keeps its state (what a record action does) leave the form where it is.
            const visit = event.detail.visit;
            if (visit.prefetch || (visit.only?.length ?? 0) > 0 || (visit.except?.length ?? 0) > 0) return;
            const here = window.location.pathname + window.location.search;
            if (visit.preserveState && visit.method === 'get' && visit.url.pathname + visit.url.search === here) return;
            if (!window.confirm(messageRef.current)) {
                event.preventDefault();
            }
        });
        // A navigation that did not leave this page (a link opened elsewhere, a failed visit) puts the guard back.
        const stopFinish = router.on('finish', () => {
            leaving.current = false;
        });
        return () => {
            window.removeEventListener('beforeunload', onBeforeUnload);
            stopBefore();
            stopFinish();
        };
    }, []);

    return useCallback(() => {
        leaving.current = true;
    }, []);
}

// Where a page that was left leaves a notice for the next one (sessionStorage, read once).
export const LOST_CHANGES_KEY = 'asaka:lost-changes';
