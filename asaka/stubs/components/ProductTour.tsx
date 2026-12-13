import { router } from '@inertiajs/react';
import { ArrowLeft, ArrowRight, Check, Sparkles, X } from 'lucide-react';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';

import { useDialogFocus } from '@/lib/useDialogFocus';

export type TourStepDef = {
    id: string;
    target?: string;
    route?: string;
    title?: string;
    body?: string;
    title_key?: string;
    body_key?: string;
    placement?: 'auto' | 'top' | 'bottom' | 'left' | 'right' | 'center' | string;
    order?: number;
    optional?: boolean;
};

export type PanelTourMeta = {
    enabled: boolean;
    version: string;
    auto_start?: boolean;
    show_replay?: boolean;
    title_font_size_px?: number;
    body_font_size_px?: number;
    max_width_px?: number;
    steps: TourStepDef[];
};

type Props = {
    panelKey: string;
    panelTitle: string;
    tour: PanelTourMeta;
    replaySignal: number;
    t: (key: string, params?: Record<string, string | number>) => string;
};

type Rect = {
    top: number;
    left: number;
    width: number;
    height: number;
};

function escapeAttrValue(value: string): string {
    if (typeof CSS !== 'undefined' && typeof CSS.escape === 'function') {
        return CSS.escape(value);
    }
    return value.replace(/["\\]/g, '\\$&');
}

function findVisibleTarget(target?: string): HTMLElement | null {
    if (!target || typeof document === 'undefined') return null;
    const selector =
        target.startsWith('.') || target.startsWith('#') || target.startsWith('[')
            ? target
            : `[data-asaka-tour="${escapeAttrValue(target)}"]`;
    let nodes: NodeListOf<Element>;
    try {
        nodes = document.querySelectorAll(selector);
    } catch {
        return null;
    }
    for (let i = 0; i < nodes.length; i++) {
        const el = nodes[i] as HTMLElement;
        const r = el.getBoundingClientRect();
        if (r.width > 0 && r.height > 0) {
            return el;
        }
    }
    return null;
}

function normalizePath(p: string): string {
    if (!p) return '';
    const q = p.indexOf('?');
    const base = q >= 0 ? p.slice(0, q) : p;
    return base.length > 1 && base.endsWith('/') ? base.slice(0, -1) : base;
}

function computePopoverStyle(
    rect: Rect | null,
    placement: string | undefined,
    popWidth: number,
    popHeight: number,
): { top: number; left: number } {
    const vw = typeof window !== 'undefined' ? window.innerWidth : 1024;
    const vh = typeof window !== 'undefined' ? window.innerHeight : 768;
    const margin = 12;
    const gap = 14;

    if (!rect || placement === 'center') {
        return {
            top: Math.max(margin, Math.round((vh - popHeight) / 2)),
            left: Math.max(margin, Math.round((vw - popWidth) / 2)),
        };
    }

    const spaceBottom = vh - (rect.top + rect.height);
    const spaceTop = rect.top;
    const spaceRight = vw - (rect.left + rect.width);
    const spaceLeft = rect.left;

    let side = placement && placement !== 'auto' ? placement : 'bottom';
    if (side === 'bottom' && spaceBottom < popHeight + gap && spaceTop > spaceBottom) {
        side = 'top';
    } else if (side === 'top' && spaceTop < popHeight + gap && spaceBottom > spaceTop) {
        side = 'bottom';
    } else if (side === 'right' && spaceRight < popWidth + gap) {
        side = spaceLeft >= popWidth + gap ? 'left' : spaceBottom >= popHeight + gap ? 'bottom' : 'top';
    } else if (side === 'left' && spaceLeft < popWidth + gap) {
        side = spaceRight >= popWidth + gap ? 'right' : spaceBottom >= popHeight + gap ? 'bottom' : 'top';
    }

    let top = rect.top + rect.height + gap;
    let left = rect.left + rect.width / 2 - popWidth / 2;

    if (side === 'top') {
        top = rect.top - popHeight - gap;
        left = rect.left + rect.width / 2 - popWidth / 2;
    } else if (side === 'right') {
        top = rect.top + rect.height / 2 - popHeight / 2;
        left = rect.left + rect.width + gap;
    } else if (side === 'left') {
        top = rect.top + rect.height / 2 - popHeight / 2;
        left = rect.left - popWidth - gap;
    }

    top = Math.min(Math.max(margin, Math.round(top)), Math.max(margin, vh - popHeight - margin));
    left = Math.min(Math.max(margin, Math.round(left)), Math.max(margin, vw - popWidth - margin));
    return { top, left };
}

function clampTourNum(v: unknown, min: number, max: number, fallback: number): number {
    if (typeof v !== 'number' || !Number.isFinite(v)) return fallback;
    return Math.min(max, Math.max(min, Math.round(v)));
}

export default function ProductTour({ panelKey, panelTitle, tour, replaySignal, t }: Props) {
    const steps = useMemo(() => tour.steps ?? [], [tour.steps]);
    const storageKey = `asaka_tour:${panelKey}:${tour.version || 'v1'}`;
    const resumeKey = `asaka_tour_resume:${panelKey}:${tour.version || 'v1'}`;
    const titleFontSize = clampTourNum(tour.title_font_size_px, 13, 28, 17);
    const bodyFontSize = clampTourNum(tour.body_font_size_px, 12, 24, 14);
    const configuredMaxWidth = clampTourNum(tour.max_width_px, 280, 560, 380);

    const [open, setOpen] = useState(false);
    const [stepIndex, setStepIndex] = useState(0);
    const [targetRect, setTargetRect] = useState<Rect | null>(null);
    const [popSize, setPopSize] = useState({ width: configuredMaxWidth, height: 210 });
    const lastReplayRef = useRef(replaySignal);

    const markDone = useCallback(() => {
        try {
            window.localStorage.setItem(storageKey, 'done');
            window.sessionStorage.removeItem(resumeKey);
        } catch {
            // ignore storage errors
        }
    }, [storageKey, resumeKey]);

    const handleClose = useCallback(() => {
        markDone();
        setOpen(false);
    }, [markDone]);

    const dialogRef = useDialogFocus<HTMLDivElement>(open, handleClose);

    const findReachableIndex = useCallback(
        (startIdx: number, direction: 1 | -1): number => {
            const currentPath =
                typeof window !== 'undefined' ? normalizePath(window.location.pathname) : '';
            for (let i = startIdx; i >= 0 && i < steps.length; i += direction) {
                const s = steps[i];
                if (!s.target || !s.optional) {
                    return i;
                }
                if (s.route && normalizePath(s.route) !== currentPath) {
                    return i;
                }
                if (findVisibleTarget(s.target)) {
                    return i;
                }
            }
            return -1;
        },
        [steps],
    );

    // Resume after a cross-page route jump, or auto-start on first visit.
    useEffect(() => {
        if (!tour.enabled || steps.length === 0) return;

        let resumed: number | null = null;
        try {
            const raw = window.sessionStorage.getItem(resumeKey);
            if (raw !== null) {
                window.sessionStorage.removeItem(resumeKey);
                const parsed = Number.parseInt(raw, 10);
                if (Number.isFinite(parsed) && parsed >= 0 && parsed < steps.length) {
                    resumed = parsed;
                }
            }
        } catch {
            // ignore storage errors
        }

        if (resumed !== null) {
            const idx = findReachableIndex(resumed, 1);
            if (idx >= 0) {
                setStepIndex(idx);
                setOpen(true);
            }
            return;
        }

        const forceTour =
            typeof window !== 'undefined' &&
            new URLSearchParams(window.location.search).get('tour') === '1';

        if (!forceTour && tour.auto_start === false) return;

        let alreadyDone = false;
        if (!forceTour) {
            try {
                alreadyDone = window.localStorage.getItem(storageKey) === 'done';
            } catch {
                alreadyDone = false;
            }
        }
        if (alreadyDone) return;

        const timer = window.setTimeout(() => {
            const idx = findReachableIndex(0, 1);
            if (idx >= 0) {
                setStepIndex(idx);
                setOpen(true);
            }
        }, 250);
        return () => window.clearTimeout(timer);
    }, [tour.enabled, tour.auto_start, steps.length, storageKey, resumeKey, findReachableIndex]);

    // Manual replay trigger from header button.
    useEffect(() => {
        if (replaySignal === lastReplayRef.current) return;
        lastReplayRef.current = replaySignal;
        if (!tour.enabled || steps.length === 0) return;
        const idx = findReachableIndex(0, 1);
        if (idx >= 0) {
            setStepIndex(idx);
            setOpen(true);
        }
    }, [replaySignal, tour.enabled, steps.length, findReachableIndex]);

    const currentStep = open ? steps[stepIndex] : undefined;

    // Cross-page navigation when a step declares a different route.
    useEffect(() => {
        if (!open || !currentStep?.route) return;
        const want = normalizePath(currentStep.route);
        const now = normalizePath(window.location.pathname);
        if (want && want !== now) {
            try {
                window.sessionStorage.setItem(resumeKey, String(stepIndex));
            } catch {
                // ignore storage errors
            }
            setOpen(false);
            router.visit(currentStep.route);
        }
    }, [open, currentStep, stepIndex, resumeKey]);

    // Measure and track the highlighted element.
    useLayoutEffect(() => {
        if (!open || !currentStep) {
            setTargetRect(null);
            return;
        }

        if (!currentStep.target) {
            setTargetRect(null);
            return;
        }

        let raf = 0;
        const update = () => {
            const el = findVisibleTarget(currentStep.target);
            if (!el) {
                setTargetRect(null);
                return;
            }
            const r = el.getBoundingClientRect();
            const pad = 6;
            setTargetRect({
                top: Math.max(0, r.top - pad),
                left: Math.max(0, r.left - pad),
                width: r.width + pad * 2,
                height: r.height + pad * 2,
            });
        };

        const el = findVisibleTarget(currentStep.target);
        if (el) {
            el.scrollIntoView({ behavior: 'smooth', block: 'center', inline: 'nearest' });
        }
        update();

        const schedule = () => {
            window.cancelAnimationFrame(raf);
            raf = window.requestAnimationFrame(update);
        };

        window.addEventListener('resize', schedule);
        window.addEventListener('scroll', schedule, true);
        const settleTimer = window.setTimeout(update, 320);

        return () => {
            window.cancelAnimationFrame(raf);
            window.clearTimeout(settleTimer);
            window.removeEventListener('resize', schedule);
            window.removeEventListener('scroll', schedule, true);
        };
    }, [open, currentStep]);

    useLayoutEffect(() => {
        if (!open || !dialogRef.current) return;
        const r = dialogRef.current.getBoundingClientRect();
        if (r.width > 0 && r.height > 0) {
            setPopSize((prev) =>
                Math.abs(prev.width - r.width) > 2 || Math.abs(prev.height - r.height) > 2
                    ? { width: r.width, height: r.height }
                    : prev,
            );
        }
    }, [open, stepIndex, targetRect]);

    const visibleIndices = useMemo(() => {
        if (!open) return [];
        const currentPath =
            typeof window !== 'undefined' ? normalizePath(window.location.pathname) : '';
        const list: number[] = [];
        for (let i = 0; i < steps.length; i++) {
            const s = steps[i];
            if (
                !s.target ||
                !s.optional ||
                (s.route && normalizePath(s.route) !== currentPath) ||
                findVisibleTarget(s.target)
            ) {
                list.push(i);
            }
        }
        return list;
    }, [open, steps]);

    if (!open || !currentStep) return null;

    const posInVisible = Math.max(0, visibleIndices.indexOf(stepIndex));
    const totalVisible = Math.max(1, visibleIndices.length);
    const hasPrev = posInVisible > 0;
    const hasNext = posInVisible < totalVisible - 1;

    const goPrev = () => {
        const prev = findReachableIndex(stepIndex - 1, -1);
        if (prev >= 0) setStepIndex(prev);
    };

    const goNext = () => {
        const next = findReachableIndex(stepIndex + 1, 1);
        if (next >= 0) {
            setStepIndex(next);
        } else {
            handleClose();
        }
    };

    const titleText =
        currentStep.title ||
        (currentStep.title_key ? t(currentStep.title_key, { title: panelTitle }) : '');
    const bodyText =
        currentStep.body ||
        (currentStep.body_key ? t(currentStep.body_key, { title: panelTitle }) : '');

    const maxPopWidth =
        typeof window !== 'undefined'
            ? Math.min(configuredMaxWidth, Math.max(260, window.innerWidth - 24))
            : configuredMaxWidth;
    const pos = computePopoverStyle(
        targetRect,
        currentStep.placement,
        Math.min(popSize.width, maxPopWidth),
        popSize.height,
    );

    return (
        <div className="fixed inset-0 z-50" aria-live="polite">
            {/* Click-catching backdrop */}
            <div
                className={`fixed inset-0 ${targetRect ? 'bg-transparent' : 'bg-slate-950/55 backdrop-blur-[1px]'}`}
                onClick={handleClose}
            />

            {/* Spotlight cutout ring */}
            {targetRect && (
                <div
                    aria-hidden="true"
                    className="pointer-events-none fixed rounded-xl ring-2 ring-cyan-400 transition-all duration-200"
                    style={{
                        top: targetRect.top,
                        left: targetRect.left,
                        width: targetRect.width,
                        height: targetRect.height,
                        boxShadow: '0 0 0 9999px rgba(15, 23, 42, 0.58)',
                    }}
                />
            )}

            {/* Tour step popover */}
            <div
                ref={dialogRef}
                role="dialog"
                aria-modal="true"
                aria-labelledby="asaka-tour-title"
                aria-describedby="asaka-tour-body"
                tabIndex={-1}
                style={{
                    top: pos.top,
                    left: pos.left,
                    width: maxPopWidth,
                }}
                onClick={(e) => e.stopPropagation()}
                className="fixed z-10 rounded-2xl border border-slate-200 bg-white p-5 shadow-2xl transition-all duration-200 focus:outline-none dark:border-slate-700 dark:bg-slate-900"
            >
                <div className="flex items-start justify-between gap-2.5">
                    <div className="flex items-center gap-2.5">
                        <span className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-cyan-500/15 text-cyan-700 dark:text-cyan-300">
                            <Sparkles className="h-4 w-4" />
                        </span>
                        <h3
                            id="asaka-tour-title"
                            style={{ fontSize: `${titleFontSize}px` }}
                            className="font-bold leading-snug text-slate-900 dark:text-slate-100"
                        >
                            {titleText}
                        </h3>
                    </div>
                    <button
                        type="button"
                        onClick={handleClose}
                        aria-label={t('tourSkip')}
                        title={t('tourSkip')}
                        className="rounded-lg p-1.5 text-slate-500 transition hover:bg-slate-100 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                    >
                        <X className="h-4 w-4" />
                    </button>
                </div>

                <p
                    id="asaka-tour-body"
                    style={{ fontSize: `${bodyFontSize}px` }}
                    className="mt-2.5 leading-relaxed text-slate-600 dark:text-slate-300"
                >
                    {bodyText}
                </p>

                <div className="mt-5 flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                        <span className="font-mono text-xs font-semibold text-slate-500 tabular-nums dark:text-slate-400">
                            {posInVisible + 1} / {totalVisible}
                        </span>
                        <div className="flex items-center gap-1" aria-hidden="true">
                            {visibleIndices.map((idx, i) => (
                                <span
                                    key={idx}
                                    className={`h-1.5 rounded-full transition-all ${
                                        i === posInVisible
                                            ? 'w-4 bg-cyan-600 dark:bg-cyan-400'
                                            : 'w-1.5 bg-slate-200 dark:bg-slate-700'
                                    }`}
                                />
                            ))}
                        </div>
                    </div>

                    <div className="flex items-center gap-2">
                        {hasPrev ? (
                            <button
                                type="button"
                                onClick={goPrev}
                                className="inline-flex items-center gap-1 rounded-lg border border-slate-200 px-3 py-1.5 text-[13px] font-semibold text-slate-700 transition hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
                            >
                                <ArrowLeft className="h-3.5 w-3.5 rtl:rotate-180" />
                                {t('tourPrev')}
                            </button>
                        ) : (
                            <button
                                type="button"
                                onClick={handleClose}
                                className="rounded-lg px-2.5 py-1.5 text-[13px] font-medium text-slate-500 transition hover:bg-slate-100 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                            >
                                {t('tourSkip')}
                            </button>
                        )}
                        <button
                            type="button"
                            onClick={goNext}
                            className="inline-flex items-center gap-1 rounded-lg bg-cyan-700 px-3.5 py-1.5 text-[13px] font-semibold text-white transition hover:bg-cyan-800"
                        >
                            {hasNext ? (
                                <>
                                    {t('tourNext')}
                                    <ArrowRight className="h-3.5 w-3.5 rtl:rotate-180" />
                                </>
                            ) : (
                                <>
                                    <Check className="h-3.5 w-3.5" />
                                    {t('tourDone')}
                                </>
                            )}
                        </button>
                    </div>
                </div>
            </div>
        </div>
    );
}
