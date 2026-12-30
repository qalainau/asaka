import { AtSign, Check, Edit3, Eye, MessageSquare, Pencil, Send, Sparkles, Trash2, Users, X } from 'lucide-react';
import {
    createContext,
    Fragment,
    type KeyboardEvent,
    useCallback,
    useContext,
    useEffect,
    useMemo,
    useRef,
    useState,
} from 'react';

import { COLLAB_DOC_EVENT, COMMENT_EVENT, PRESENCE_EVENT, watchRecord } from '@/components/NotificationCenter';
import { asakaHeaders } from '@/lib/csrf';
import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';
import { valueToString } from '@/lib/string';

export type CollaboratorInfo = {
    id: string;
    name: string;
    avatar?: string;
};

export type PanelCollaborationConfig = {
    presence?: boolean;
    comments?: boolean;
    live_fields?: boolean;
    viewer?: CollaboratorInfo;
};

export type PresenceMember = {
    client: string;
    id: string;
    name: string;
    avatar?: string;
    mode: string;
    field?: string;
    field_label?: string;
};

export type FieldConflictInfo = {
    remoteValue: unknown;
    onUseRemote: () => void;
    onKeepMine: () => void;
};

export type CollabContextValue = {
    fieldPeers: Record<string, PresenceMember[]>;
    liveUpdatedFields: Record<string, boolean>;
    fieldConflicts: Record<string, FieldConflictInfo>;
    liveDocAuthors: Record<string, string>;
    onFieldFocus: (field: string) => void;
    onFieldBlur: (field: string) => void;
};

export const CollabContext = createContext<CollabContextValue | null>(null);

export function useCollabField(fieldName: string) {
    const ctx = useContext(CollabContext);
    if (!ctx) return null;
    return {
        peers: ctx.fieldPeers[fieldName] ?? [],
        liveUpdated: Boolean(ctx.liveUpdatedFields[fieldName]),
        conflict: ctx.fieldConflicts[fieldName],
        liveDocAuthor: ctx.liveDocAuthors[fieldName],
        onFocus: () => ctx.onFieldFocus(fieldName),
        onBlur: () => ctx.onFieldBlur(fieldName),
    };
}

export function newCollabClientId(): string {
    if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) {
        return crypto.randomUUID();
    }
    return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

const AVATAR_TONES = [
    'bg-cyan-700 text-white',
    'bg-indigo-700 text-white',
    'bg-emerald-700 text-white',
    'bg-amber-800 text-white',
    'bg-violet-700 text-white',
    'bg-rose-700 text-white',
];

function avatarToneFor(seed: string): string {
    let hash = 0;
    for (let i = 0; i < seed.length; i++) {
        hash = (hash * 31 + seed.charCodeAt(i)) | 0;
    }
    return AVATAR_TONES[Math.abs(hash) % AVATAR_TONES.length];
}

function initialsOf(name: string): string {
    const trimmed = (name || '?').trim();
    if (!trimmed) return '?';
    const parts = trimmed.split(/\s+/).filter(Boolean);
    if (parts.length >= 2) {
        return (Array.from(parts[0])[0] + Array.from(parts[1])[0]).toUpperCase();
    }
    return Array.from(trimmed).slice(0, 2).join('').toUpperCase();
}

// --- Tag-Aware 3-Way Text / HTML Merge (Pure TS mirror of Go MergeCollabText) -

type TokenEdit = { start: number; end: number; repl: string[] };

export function tokenizeCollabText(s: string, isHTML: boolean): string[] {
    if (!s) return [];
    const tokens: string[] = [];
    let i = 0;
    while (i < s.length) {
        if (isHTML && s[i] === '<') {
            const end = s.indexOf('>', i);
            if (end >= 0) {
                tokens.push(s.slice(i, end + 1));
                i = end + 1;
                continue;
            }
        }
        if (isHTML && s[i] === '&') {
            const end = s.indexOf(';', i);
            if (end > i && end - i <= 12) {
                tokens.push(s.slice(i, end + 1));
                i = end + 1;
                continue;
            }
        }
        const cp = s.codePointAt(i) ?? 0;
        const ch = String.fromCodePoint(cp);
        const width = ch.length;
        if (/\s/.test(ch)) {
            let j = i + width;
            while (j < s.length && /\s/.test(s[j])) j++;
            tokens.push(s.slice(i, j));
            i = j;
            continue;
        }
        if (cp < 128 && /[A-Za-z0-9]/.test(ch)) {
            let j = i + width;
            while (j < s.length && s.charCodeAt(j) < 128 && /[A-Za-z0-9]/.test(s[j])) j++;
            tokens.push(s.slice(i, j));
            i = j;
            continue;
        }
        tokens.push(ch);
        i += width;
    }
    return tokens;
}

function sameTokens(a: string[], b: string[]): boolean {
    if (a.length !== b.length) return false;
    for (let i = 0; i < a.length; i++) {
        if (a[i] !== b[i]) return false;
    }
    return true;
}

function diffCollabTokens(a: string[], b: string[]): TokenEdit[] {
    let pre = 0;
    while (pre < a.length && pre < b.length && a[pre] === b[pre]) pre++;
    let suf = 0;
    while (suf < a.length - pre && suf < b.length - pre && a[a.length - 1 - suf] === b[b.length - 1 - suf]) suf++;
    const aMid = a.slice(pre, a.length - suf);
    const bMid = b.slice(pre, b.length - suf);
    if (aMid.length === 0 && bMid.length === 0) return [];
    if (aMid.length === 0) return [{ start: pre, end: pre, repl: bMid }];
    if (bMid.length === 0) return [{ start: pre, end: pre + aMid.length, repl: [] }];

    const n = aMid.length;
    const m = bMid.length;
    if (n * m > 500_000) {
        return [{ start: pre, end: pre + n, repl: bMid }];
    }
    const stride = m + 1;
    const dp = new Int32Array((n + 1) * stride);
    for (let i = n - 1; i >= 0; i--) {
        const row = i * stride;
        const nextRow = (i + 1) * stride;
        for (let j = m - 1; j >= 0; j--) {
            if (aMid[i] === bMid[j]) {
                dp[row + j] = dp[nextRow + j + 1] + 1;
            } else {
                const down = dp[nextRow + j];
                const right = dp[row + j + 1];
                dp[row + j] = down >= right ? down : right;
            }
        }
    }

    const edits: TokenEdit[] = [];
    let i = 0;
    let j = 0;
    while (i < n || j < m) {
        if (i < n && j < m && aMid[i] === bMid[j]) {
            i++;
            j++;
            continue;
        }
        const startA = i;
        const startB = j;
        while (i < n || j < m) {
            if (i < n && j < m && aMid[i] === bMid[j]) break;
            if (i < n && (j === m || dp[(i + 1) * stride + j] >= dp[i * stride + j + 1])) {
                i++;
            } else {
                j++;
            }
        }
        edits.push({
            start: pre + startA,
            end: pre + i,
            repl: bMid.slice(startB, j),
        });
    }
    return edits;
}

function applyEditsWindow(base: string[], start: number, end: number, edits: TokenEdit[]): string[] {
    const out: string[] = [];
    let cur = start;
    for (const e of edits) {
        if (cur < e.start) out.push(...base.slice(cur, e.start));
        out.push(...e.repl);
        cur = e.end;
    }
    if (cur < end) out.push(...base.slice(cur, end));
    return out;
}

function mergeOverlappingChunks(a: string[], b: string[]): string[] {
    let pre = 0;
    while (pre < a.length && pre < b.length && a[pre] === b[pre]) pre++;
    let suf = 0;
    while (suf < a.length - pre && suf < b.length - pre && a[a.length - 1 - suf] === b[b.length - 1 - suf]) suf++;
    return [
        ...a.slice(0, pre),
        ...a.slice(pre, a.length - suf),
        ...b.slice(pre, b.length - suf),
        ...a.slice(a.length - suf),
    ];
}

export function merge3CollabText(base: string, current: string, incoming: string, isHTML: boolean): string {
    if (current === incoming) return current;
    if (base === current) return incoming;
    if (base === incoming) return current;

    const bTok = tokenizeCollabText(base, isHTML);
    const cTok = tokenizeCollabText(current, isHTML);
    const iTok = tokenizeCollabText(incoming, isHTML);
    if (bTok.length > 4096 || cTok.length > 4096 || iTok.length > 4096) {
        return incoming;
    }

    const cEdits = diffCollabTokens(bTok, cTok);
    const iEdits = diffCollabTokens(bTok, iTok);
    const out: string[] = [];
    let pos = 0;
    let ci = 0;
    let ii = 0;

    while (ci < cEdits.length || ii < iEdits.length) {
        const nextStart =
            ci < cEdits.length && (ii >= iEdits.length || cEdits[ci].start <= iEdits[ii].start)
                ? cEdits[ci].start
                : iEdits[ii].start;
        if (pos < nextStart) {
            out.push(...bTok.slice(pos, nextStart));
            pos = nextStart;
        }
        if (
            ci < cEdits.length &&
            (ii >= iEdits.length ||
                cEdits[ci].end < iEdits[ii].start ||
                (cEdits[ci].end === iEdits[ii].start && cEdits[ci].start < cEdits[ci].end))
        ) {
            out.push(...cEdits[ci].repl);
            pos = cEdits[ci].end;
            ci++;
            continue;
        }
        if (
            ii < iEdits.length &&
            (ci >= cEdits.length ||
                iEdits[ii].end < cEdits[ci].start ||
                (iEdits[ii].end === cEdits[ci].start && iEdits[ii].start < iEdits[ii].end))
        ) {
            out.push(...iEdits[ii].repl);
            pos = iEdits[ii].end;
            ii++;
            continue;
        }
        if (
            cEdits[ci].start === iEdits[ii].start &&
            cEdits[ci].end === cEdits[ci].start &&
            iEdits[ii].end === iEdits[ii].start
        ) {
            out.push(...cEdits[ci].repl);
            if (!sameTokens(cEdits[ci].repl, iEdits[ii].repl)) {
                out.push(...iEdits[ii].repl);
            }
            ci++;
            ii++;
            continue;
        }

        let winStart = Math.min(cEdits[ci].start, iEdits[ii].start);
        let winEnd = Math.max(cEdits[ci].end, iEdits[ii].end);
        const cStart = ci;
        const iStart = ii;
        ci++;
        ii++;
        while (true) {
            let expanded = false;
            while (ci < cEdits.length && cEdits[ci].start < winEnd) {
                if (cEdits[ci].end > winEnd) winEnd = cEdits[ci].end;
                ci++;
                expanded = true;
            }
            while (ii < iEdits.length && iEdits[ii].start < winEnd) {
                if (iEdits[ii].end > winEnd) winEnd = iEdits[ii].end;
                ii++;
                expanded = true;
            }
            if (!expanded) break;
        }

        const cChunk = applyEditsWindow(bTok, winStart, winEnd, cEdits.slice(cStart, ci));
        const iChunk = applyEditsWindow(bTok, winStart, winEnd, iEdits.slice(iStart, ii));
        if (sameTokens(cChunk, iChunk)) {
            out.push(...cChunk);
        } else if (cChunk.length === 0) {
            out.push(...iChunk);
        } else if (iChunk.length === 0) {
            out.push(...cChunk);
        } else {
            out.push(...mergeOverlappingChunks(cChunk, iChunk));
        }
        pos = winEnd;
    }

    if (pos < bTok.length) {
        out.push(...bTok.slice(pos));
    }
    return out.join('');
}

// --- Page-level Collaboration Hook (Presence + Live Fields + Rich-Text Sync) --

type CollabDocEventDetail = {
    target: string;
    field: string;
    rev: number;
    content: string;
    client?: string;
    author_id?: string;
    author_name?: string;
};

type PresenceEventDetail = {
    target: string;
    members: PresenceMember[];
};

export function usePresenceWatcher({
    prefix,
    target,
    clientId,
    mode,
    presenceEnabled,
    watchEnabled,
}: {
    prefix: string;
    target: string;
    clientId: string;
    mode: 'view' | 'edit';
    presenceEnabled: boolean;
    watchEnabled: boolean;
}) {
    const [members, setMembers] = useState<PresenceMember[]>([]);
    const focusedFieldRef = useRef<string>('');
    const focusTimerRef = useRef<number | null>(null);

    const sendPresence = useCallback(
        async (field: string) => {
            if (!presenceEnabled || !target) return;
            try {
                const res = await fetch(`${prefix}/_collab/presence`, {
                    method: 'POST',
                    headers: asakaHeaders(true),
                    body: JSON.stringify({ target, client: clientId, mode, field }),
                });
                if (res.ok) {
                    const data = (await res.json()) as { members?: PresenceMember[] };
                    if (Array.isArray(data.members)) {
                        setMembers(data.members);
                    }
                }
            } catch {
                // ignore transient network errors
            }
        },
        [prefix, target, clientId, mode, presenceEnabled],
    );

    useEffect(() => {
        if (!watchEnabled || !target) return;
        const unwatch = watchRecord(target, undefined, clientId);
        return () => {
            unwatch();
        };
    }, [watchEnabled, target, clientId]);

    useEffect(() => {
        if (!presenceEnabled || !target) {
            setMembers([]);
            return;
        }
        const onPresence = (ev: Event) => {
            const detail = (ev as CustomEvent<PresenceEventDetail>).detail;
            if (detail?.target === target && Array.isArray(detail.members)) {
                setMembers(detail.members);
            }
        };
        window.addEventListener(PRESENCE_EVENT, onPresence);
        void sendPresence(focusedFieldRef.current);

        const heartbeat = window.setInterval(() => {
            void sendPresence(focusedFieldRef.current);
        }, 30_000);

        const sendLeave = () => {
            const url = `${prefix}/_collab/presence/leave`;
            const body = JSON.stringify({ target, client: clientId });
            try {
                void fetch(url, {
                    method: 'POST',
                    headers: asakaHeaders(true),
                    body,
                    keepalive: true,
                });
            } catch {
                // ignore unload errors
            }
        };
        window.addEventListener('pagehide', sendLeave);

        return () => {
            window.removeEventListener(PRESENCE_EVENT, onPresence);
            window.removeEventListener('pagehide', sendLeave);
            window.clearInterval(heartbeat);
            if (focusTimerRef.current) window.clearTimeout(focusTimerRef.current);
            sendLeave();
        };
    }, [presenceEnabled, prefix, target, clientId, sendPresence]);

    const onFieldFocus = useCallback(
        (field: string) => {
            if (!presenceEnabled || mode !== 'edit') return;
            if (focusedFieldRef.current === field) return;
            focusedFieldRef.current = field;
            if (focusTimerRef.current) window.clearTimeout(focusTimerRef.current);
            focusTimerRef.current = window.setTimeout(() => {
                void sendPresence(field);
            }, 60);
        },
        [presenceEnabled, mode, sendPresence],
    );

    const onFieldBlur = useCallback(
        (field: string) => {
            if (!presenceEnabled || mode !== 'edit') return;
            if (focusedFieldRef.current !== field) return;
            focusedFieldRef.current = '';
            if (focusTimerRef.current) window.clearTimeout(focusTimerRef.current);
            focusTimerRef.current = window.setTimeout(() => {
                if (focusedFieldRef.current === '') {
                    void sendPresence('');
                }
            }, 120);
        },
        [presenceEnabled, mode, sendPresence],
    );

    const peers = useMemo(() => members.filter((m) => m.client !== clientId), [members, clientId]);

    const fieldPeers = useMemo(() => {
        const map: Record<string, PresenceMember[]> = {};
        for (const peer of peers) {
            if (peer.field) {
                if (!map[peer.field]) map[peer.field] = [];
                map[peer.field].push(peer);
            }
        }
        return map;
    }, [peers]);

    return { peers, fieldPeers, onFieldFocus, onFieldBlur };
}

export function useLiveDocCollaboration({
    enabled,
    prefix,
    target,
    clientId,
    docFieldTypes,
    getCurrentValue,
    applyMergedValue,
}: {
    enabled: boolean;
    prefix: string;
    target: string;
    clientId: string;
    docFieldTypes: Record<string, 'rich_editor' | 'markdown_editor'>;
    getCurrentValue: (field: string) => string;
    applyMergedValue: (field: string, merged: string) => void;
}) {
    const syncStateRef = useRef<Record<string, { rev: number; base: string; inFlight: boolean; pending: boolean }>>({});
    const debounceTimersRef = useRef<Record<string, number>>({});
    const authorTimersRef = useRef<Record<string, number>>({});
    const [liveDocAuthors, setLiveDocAuthors] = useState<Record<string, string>>({});

    const ensureFieldSeed = useCallback(
        async (field: string) => {
            if (!enabled || !docFieldTypes[field]) return;
            if (syncStateRef.current[field]) return;
            syncStateRef.current[field] = { rev: 0, base: getCurrentValue(field), inFlight: false, pending: false };
            try {
                const res = await fetch(
                    `${prefix}/_collab/doc?target=${encodeURIComponent(target)}&field=${encodeURIComponent(field)}`,
                    { headers: { Accept: 'application/json' } },
                );
                if (res.ok) {
                    const data = (await res.json()) as { rev?: number; content?: string };
                    const st = syncStateRef.current[field];
                    if (st && typeof data.rev === 'number' && typeof data.content === 'string') {
                        const localNow = getCurrentValue(field);
                        const isHTML = docFieldTypes[field] === 'rich_editor';
                        const merged = merge3CollabText(st.base, data.content, localNow, isHTML);
                        st.rev = data.rev;
                        st.base = data.content;
                        if (merged !== localNow) {
                            applyMergedValue(field, merged);
                        }
                    }
                }
            } catch {
                // ignore seed failure; falls back to base_content on POST
            }
        },
        [enabled, prefix, target, docFieldTypes, getCurrentValue, applyMergedValue],
    );

    const flushDocEdit = useCallback(
        async (field: string) => {
            if (!enabled || !docFieldTypes[field]) return;
            let st = syncStateRef.current[field];
            if (!st) {
                st = { rev: 0, base: getCurrentValue(field), inFlight: false, pending: false };
                syncStateRef.current[field] = st;
            }
            if (st.inFlight) {
                st.pending = true;
                return;
            }
            const sentContent = getCurrentValue(field);
            if (st.rev > 0 && sentContent === st.base) return;
            st.inFlight = true;
            st.pending = false;
            const sentBase = st.base;
            const sentRev = st.rev;
            try {
                const res = await fetch(`${prefix}/_collab/doc`, {
                    method: 'POST',
                    headers: asakaHeaders(true),
                    body: JSON.stringify({
                        target,
                        client: clientId,
                        field,
                        base_rev: sentRev,
                        base_content: sentBase,
                        content: sentContent,
                    }),
                });
                if (res.ok) {
                    const data = (await res.json()) as { rev: number; content: string };
                    const localNow = getCurrentValue(field);
                    const isHTML = docFieldTypes[field] === 'rich_editor';
                    const nextLocal =
                        localNow === sentContent
                            ? data.content
                            : merge3CollabText(sentContent, data.content, localNow, isHTML);
                    st.rev = data.rev;
                    st.base = data.content;
                    if (nextLocal !== localNow) {
                        applyMergedValue(field, nextLocal);
                    }
                    if (nextLocal !== data.content) {
                        st.pending = true;
                    }
                }
            } catch {
                // keep local text intact
            } finally {
                st.inFlight = false;
                if (st.pending) {
                    st.pending = false;
                    void flushDocEdit(field);
                }
            }
        },
        [enabled, prefix, target, clientId, docFieldTypes, getCurrentValue, applyMergedValue],
    );

    const pushDocEdit = useCallback(
        (field: string) => {
            if (!enabled || !docFieldTypes[field]) return;
            if (!syncStateRef.current[field]) {
                syncStateRef.current[field] = {
                    rev: 0,
                    base: getCurrentValue(field),
                    inFlight: false,
                    pending: false,
                };
            }
            if (debounceTimersRef.current[field]) {
                window.clearTimeout(debounceTimersRef.current[field]);
            }
            debounceTimersRef.current[field] = window.setTimeout(() => {
                void flushDocEdit(field);
            }, 130);
        },
        [enabled, docFieldTypes, getCurrentValue, flushDocEdit],
    );

    // Seed collaborative doc fields when enabled so a tab hears and merges cleanly from rev 1.
    const fieldKeys = Object.keys(docFieldTypes).sort().join(',');
    useEffect(() => {
        if (!enabled || !fieldKeys) return;
        syncStateRef.current = {};
        for (const field of Object.keys(docFieldTypes)) {
            void ensureFieldSeed(field);
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [enabled, target, fieldKeys]);

    useEffect(() => {
        if (!enabled) return;
        const onDoc = (ev: Event) => {
            const detail = (ev as CustomEvent<CollabDocEventDetail>).detail;
            if (!detail || detail.target !== target || detail.client === clientId) return;
            const kind = docFieldTypes[detail.field];
            if (!kind) return;
            const isHTML = kind === 'rich_editor';
            let st = syncStateRef.current[detail.field];
            if (!st) {
                st = { rev: 0, base: getCurrentValue(detail.field), inFlight: false, pending: false };
                syncStateRef.current[detail.field] = st;
            }
            if (detail.rev <= st.rev) return;
            const localNow = getCurrentValue(detail.field);
            const merged = merge3CollabText(st.base, detail.content, localNow, isHTML);
            st.rev = detail.rev;
            st.base = detail.content;
            if (merged !== localNow) {
                applyMergedValue(detail.field, merged);
            }
            if (detail.author_name) {
                setLiveDocAuthors((prev) => ({ ...prev, [detail.field]: detail.author_name! }));
                if (authorTimersRef.current[detail.field]) {
                    window.clearTimeout(authorTimersRef.current[detail.field]);
                }
                authorTimersRef.current[detail.field] = window.setTimeout(() => {
                    setLiveDocAuthors((prev) => {
                        const copy = { ...prev };
                        delete copy[detail.field];
                        return copy;
                    });
                }, 3200);
            }
        };
        window.addEventListener(COLLAB_DOC_EVENT, onDoc);
        return () => {
            window.removeEventListener(COLLAB_DOC_EVENT, onDoc);
            Object.values(debounceTimersRef.current).forEach((id) => window.clearTimeout(id));
            Object.values(authorTimersRef.current).forEach((id) => window.clearTimeout(id));
        };
    }, [enabled, target, clientId, docFieldTypes, getCurrentValue, applyMergedValue]);

    const resetDocBaselines = useCallback((nextRecord: Record<string, unknown>) => {
        for (const [field, st] of Object.entries(syncStateRef.current)) {
            if (field in nextRecord) {
                st.base = valueToString(nextRecord[field] ?? '');
            }
        }
    }, []);

    return { liveDocAuthors, pushDocEdit, resetDocBaselines };
}

// --- PresenceBar Component ---------------------------------------------------

export function PresenceBar({ peers }: { peers: PresenceMember[] }) {
    const { t, tLabel } = useI18n();
    if (peers.length === 0) return null;

    return (
        <div
            data-asaka-presence
            aria-label={t('presenceActiveLabel')}
            className="inline-flex flex-wrap items-center gap-1.5 rounded-xl border border-slate-200 bg-white px-2.5 py-1.5 shadow-2xs dark:border-slate-700 dark:bg-slate-800/90"
        >
            <Users className="h-3.5 w-3.5 text-cyan-700 dark:text-cyan-400" />
            <div className="flex flex-wrap items-center gap-1.5">
                {peers.map((peer) => {
                    const statusText = peer.field_label
                        ? t('presenceEditingField', { field: tLabel(peer.field_label) })
                        : peer.mode === 'edit'
                          ? t('presenceEditing')
                          : t('presenceViewing');
                    return (
                        <span
                            key={peer.client}
                            data-asaka-presence-peer={peer.id}
                            title={`${peer.name} — ${statusText}`}
                            className="inline-flex items-center gap-1.5 rounded-full border border-slate-200 bg-slate-50 py-0.5 ps-1 pe-2 text-xs font-medium text-slate-800 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                        >
                            <span
                                className={`inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[10px] font-bold ${avatarToneFor(peer.id)}`}
                            >
                                {initialsOf(peer.name)}
                            </span>
                            <bdi className="max-w-[120px] truncate font-semibold">{peer.name}</bdi>
                            <span className="inline-flex items-center gap-0.5 text-[11px] text-slate-600 dark:text-slate-300">
                                {peer.mode === 'edit' ? (
                                    <Edit3 className="h-2.5 w-2.5 text-cyan-700 dark:text-cyan-400" />
                                ) : (
                                    <Eye className="h-2.5 w-2.5 text-slate-500 dark:text-slate-400" />
                                )}
                                <bdi>{statusText}</bdi>
                            </span>
                        </span>
                    );
                })}
            </div>
        </div>
    );
}

// --- CommentsPanel Component -------------------------------------------------

export type CommentItem = {
    id: number;
    target: string;
    author_id: string;
    author_name: string;
    author_avatar?: string;
    body: string;
    created_at: string;
    updated_at: string;
    edited: boolean;
    mine: boolean;
    can_edit: boolean;
    can_delete: boolean;
};

type CommentSSEEvent = {
    target: string;
    action: 'created' | 'updated' | 'deleted';
    comment?: CommentItem;
    id?: number;
};

function renderCommentWithMentions(body: string, mentions: CollaboratorInfo[]) {
    if (!body.includes('@') || mentions.length === 0) {
        return body;
    }
    const names = mentions
        .map((m) => m.name.trim())
        .filter(Boolean)
        .sort((a, b) => b.length - a.length);
    if (names.length === 0) return body;

    const escaped = names.map((n) => n.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
    const re = new RegExp(`(@(?:${escaped.join('|')}))(?![\\p{L}\\p{N}_-])`, 'giu');
    const parts = body.split(re);
    return parts.map((part, idx) => {
        if (part.startsWith('@') && names.some((n) => `@${n.toLowerCase()}` === part.toLowerCase())) {
            return (
                <span
                    key={idx}
                    className="rounded bg-cyan-100 px-1 py-0.5 font-semibold text-cyan-900 dark:bg-cyan-950 dark:text-cyan-200"
                >
                    <bdi>{part}</bdi>
                </span>
            );
        }
        return <Fragment key={idx}>{part}</Fragment>;
    });
}

export function CommentsPanel({
    prefix,
    target,
    viewer,
}: {
    prefix: string;
    target: string;
    viewer?: CollaboratorInfo;
}) {
    const { t } = useI18n();
    const fmt = useFormat();
    const [comments, setComments] = useState<CommentItem[]>([]);
    const [mentions, setMentions] = useState<CollaboratorInfo[]>([]);
    const [canComment, setCanComment] = useState(true);
    const [resolvedViewer, setResolvedViewer] = useState<CollaboratorInfo | undefined>(viewer);
    const [draft, setDraft] = useState('');
    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [editingId, setEditingId] = useState<number | null>(null);
    const [editingBody, setEditingBody] = useState('');
    const [savingEdit, setSavingEdit] = useState(false);

    const textareaRef = useRef<HTMLTextAreaElement | null>(null);
    const [mentionQuery, setMentionQuery] = useState<string | null>(null);
    const [mentionStart, setMentionStart] = useState<number>(-1);
    const [mentionIndex, setMentionIndex] = useState(0);

    const viewerIdRef = useRef(viewer?.id ?? '');
    viewerIdRef.current = resolvedViewer?.id ?? viewer?.id ?? '';

    const decorateIncoming = useCallback((item: CommentItem): CommentItem => {
        const myId = viewerIdRef.current;
        const mine = Boolean(myId) && item.author_id === myId;
        return {
            ...item,
            mine,
            can_edit: mine || item.can_edit,
            can_delete: mine || item.can_delete,
        };
    }, []);

    const loadComments = useCallback(async () => {
        if (!target) return;
        try {
            const res = await fetch(`${prefix}/_collab/comments?target=${encodeURIComponent(target)}`, {
                headers: { Accept: 'application/json' },
            });
            if (!res.ok) return;
            const data = (await res.json()) as {
                viewer?: CollaboratorInfo;
                can_comment?: boolean;
                comments?: CommentItem[];
                mentions?: CollaboratorInfo[];
            };
            if (data.viewer) setResolvedViewer(data.viewer);
            if (typeof data.can_comment === 'boolean') setCanComment(data.can_comment);
            setComments(data.comments ?? []);
            setMentions(data.mentions ?? []);
        } catch {
            // ignore load hiccups
        }
    }, [prefix, target]);

    useEffect(() => {
        void loadComments();
    }, [loadComments]);

    useEffect(() => {
        const onComment = (ev: Event) => {
            const detail = (ev as CustomEvent<CommentSSEEvent>).detail;
            if (!detail || detail.target !== target) return;
            if (detail.action === 'created' && detail.comment) {
                const incoming = decorateIncoming(detail.comment);
                setComments((prev) => (prev.some((c) => c.id === incoming.id) ? prev : [...prev, incoming]));
                setMentions((prev) =>
                    prev.some((m) => m.id === incoming.author_id)
                        ? prev
                        : [...prev, { id: incoming.author_id, name: incoming.author_name }],
                );
            } else if (detail.action === 'updated' && detail.comment) {
                const incoming = decorateIncoming(detail.comment);
                setComments((prev) => prev.map((c) => (c.id === incoming.id ? incoming : c)));
            } else if (detail.action === 'deleted' && typeof detail.id === 'number') {
                setComments((prev) => prev.filter((c) => c.id !== detail.id));
            }
        };
        window.addEventListener(COMMENT_EVENT, onComment);
        return () => window.removeEventListener(COMMENT_EVENT, onComment);
    }, [target, decorateIncoming]);

    const filteredMentions = useMemo(() => {
        if (mentionQuery === null) return [];
        const q = mentionQuery.toLowerCase();
        return mentions.filter((m) => m.name.toLowerCase().includes(q) || m.id.toLowerCase().includes(q)).slice(0, 8);
    }, [mentions, mentionQuery]);

    const updateMentionDetection = (value: string, caret: number) => {
        const upto = value.slice(0, caret);
        const atPos = upto.lastIndexOf('@');
        if (atPos < 0) {
            setMentionQuery(null);
            return;
        }
        if (atPos > 0 && /[\p{L}\p{N}]/u.test(upto[atPos - 1])) {
            setMentionQuery(null);
            return;
        }
        const fragment = upto.slice(atPos + 1);
        if (fragment.includes('\n') || fragment.length > 32) {
            setMentionQuery(null);
            return;
        }
        setMentionStart(atPos);
        setMentionQuery(fragment);
        setMentionIndex(0);
    };

    const insertMention = (person: CollaboratorInfo) => {
        const el = textareaRef.current;
        const caret = el ? el.selectionStart : draft.length;
        const start = mentionStart >= 0 ? mentionStart : caret;
        const before = draft.slice(0, start);
        const after = draft.slice(caret);
        const inserted = `@${person.name} `;
        const next = before + inserted + after;
        setDraft(next);
        setMentionQuery(null);
        setMentionStart(-1);
        window.setTimeout(() => {
            if (el) {
                const pos = before.length + inserted.length;
                el.focus();
                el.setSelectionRange(pos, pos);
            }
        }, 0);
    };

    const handleComposerKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
        if (filteredMentions.length > 0 && mentionQuery !== null) {
            if (e.key === 'ArrowDown') {
                e.preventDefault();
                setMentionIndex((i) => (i + 1) % filteredMentions.length);
                return;
            }
            if (e.key === 'ArrowUp') {
                e.preventDefault();
                setMentionIndex((i) => (i - 1 + filteredMentions.length) % filteredMentions.length);
                return;
            }
            if (e.key === 'Enter' || e.key === 'Tab') {
                e.preventDefault();
                insertMention(filteredMentions[mentionIndex] ?? filteredMentions[0]);
                return;
            }
            if (e.key === 'Escape') {
                e.preventDefault();
                setMentionQuery(null);
                return;
            }
        }
        if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
            e.preventDefault();
            void submitComment();
        }
    };

    const submitComment = async () => {
        const body = draft.trim();
        if (!body || submitting) return;
        setSubmitting(true);
        setError(null);
        try {
            const res = await fetch(`${prefix}/_collab/comments`, {
                method: 'POST',
                headers: asakaHeaders(true),
                body: JSON.stringify({ target, body }),
            });
            if (res.status === 422) {
                const data = (await res.json().catch(() => null)) as { errors?: { body?: string } } | null;
                setError(data?.errors?.body ?? t('commentsFailed'));
                return;
            }
            if (!res.ok) {
                setError(t('commentsFailed'));
                return;
            }
            const data = (await res.json()) as { comment: CommentItem };
            setComments((prev) => (prev.some((c) => c.id === data.comment.id) ? prev : [...prev, data.comment]));
            setDraft('');
            setMentionQuery(null);
        } catch {
            setError(t('commentsFailed'));
        } finally {
            setSubmitting(false);
        }
    };

    const saveEditedComment = async (id: number) => {
        const body = editingBody.trim();
        if (!body || savingEdit) return;
        setSavingEdit(true);
        setError(null);
        try {
            const res = await fetch(`${prefix}/_collab/comments/${id}`, {
                method: 'PUT',
                headers: asakaHeaders(true),
                body: JSON.stringify({ target, body }),
            });
            if (!res.ok) {
                setError(t('commentsFailed'));
                return;
            }
            const data = (await res.json()) as { comment: CommentItem };
            setComments((prev) => prev.map((c) => (c.id === id ? data.comment : c)));
            setEditingId(null);
            setEditingBody('');
        } catch {
            setError(t('commentsFailed'));
        } finally {
            setSavingEdit(false);
        }
    };

    const deleteComment = async (id: number) => {
        if (!window.confirm(t('commentsDeleteConfirm'))) return;
        try {
            const res = await fetch(`${prefix}/_collab/comments/${id}?target=${encodeURIComponent(target)}`, {
                method: 'DELETE',
                headers: asakaHeaders(false),
            });
            if (res.ok) {
                setComments((prev) => prev.filter((c) => c.id !== id));
            }
        } catch {
            // ignore
        }
    };

    return (
        <section
            data-asaka-comments
            aria-label={t('commentsTitle')}
            className="rounded-2xl border border-slate-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900"
        >
            <div className="flex items-center justify-between gap-2 border-b border-slate-200 pb-3 dark:border-slate-800">
                <div className="flex items-center gap-2">
                    <MessageSquare className="h-4 w-4 text-cyan-700 dark:text-cyan-400" />
                    <h2 className="text-sm font-bold text-slate-900 dark:text-white">{t('commentsTitle')}</h2>
                    <span className="rounded-full bg-slate-100 px-2 py-0.5 text-xs font-semibold text-slate-700 dark:bg-slate-800 dark:text-slate-300">
                        {comments.length === 1 ? t('commentsOne') : t('commentsCount', { count: comments.length })}
                    </span>
                </div>
            </div>

            <div className="mt-4 space-y-3">
                {comments.length === 0 ? (
                    <p className="py-2 text-xs text-slate-500 dark:text-slate-400">{t('commentsEmpty')}</p>
                ) : (
                    comments.map((c) => (
                        <article
                            key={c.id}
                            data-asaka-comment={c.id}
                            className="rounded-xl border border-slate-200 bg-slate-50/70 p-3.5 dark:border-slate-800 dark:bg-slate-950/50"
                        >
                            <div className="flex items-start justify-between gap-2">
                                <div className="flex items-center gap-2">
                                    <span
                                        className={`inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-[11px] font-bold ${avatarToneFor(c.author_id)}`}
                                    >
                                        {initialsOf(c.author_name)}
                                    </span>
                                    <span className="text-xs font-semibold text-slate-900 dark:text-white">
                                        <bdi>{c.author_name}</bdi>
                                    </span>
                                    <span className="text-xs text-slate-500 dark:text-slate-400">
                                        {c.created_at ? fmt.dateTime(c.created_at) : ''}
                                    </span>
                                    {c.edited && (
                                        <span className="text-[11px] text-slate-500 dark:text-slate-400">
                                            ({t('commentsEdited')})
                                        </span>
                                    )}
                                </div>
                                {(c.can_edit || c.can_delete) && editingId !== c.id && (
                                    <div className="flex items-center gap-1">
                                        {c.can_edit && (
                                            <button
                                                type="button"
                                                aria-label={t('commentsEdit')}
                                                title={t('commentsEdit')}
                                                onClick={() => {
                                                    setEditingId(c.id);
                                                    setEditingBody(c.body);
                                                }}
                                                className="rounded-md p-1 text-slate-500 hover:bg-slate-200/70 hover:text-slate-800 focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                                            >
                                                <Pencil className="h-3.5 w-3.5" />
                                            </button>
                                        )}
                                        {c.can_delete && (
                                            <button
                                                type="button"
                                                aria-label={t('commentsDelete')}
                                                title={t('commentsDelete')}
                                                onClick={() => void deleteComment(c.id)}
                                                className="rounded-md p-1 text-slate-500 hover:bg-rose-100 hover:text-rose-700 focus-visible:ring-2 focus-visible:ring-cyan-500 dark:text-slate-400 dark:hover:bg-rose-950 dark:hover:text-rose-300"
                                            >
                                                <Trash2 className="h-3.5 w-3.5" />
                                            </button>
                                        )}
                                    </div>
                                )}
                            </div>

                            {editingId === c.id ? (
                                <div className="mt-2 space-y-2">
                                    <textarea
                                        value={editingBody}
                                        onChange={(e) => setEditingBody(e.target.value)}
                                        rows={3}
                                        aria-label={t('commentsEdit')}
                                        className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 placeholder:text-slate-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100 dark:placeholder:text-slate-400"
                                    />
                                    <div className="flex justify-end gap-2">
                                        <button
                                            type="button"
                                            onClick={() => {
                                                setEditingId(null);
                                                setEditingBody('');
                                            }}
                                            className="inline-flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                                        >
                                            <X className="h-3.5 w-3.5" />
                                            {t('cancel')}
                                        </button>
                                        <button
                                            type="button"
                                            disabled={savingEdit || !editingBody.trim()}
                                            onClick={() => void saveEditedComment(c.id)}
                                            className="inline-flex items-center gap-1 rounded-lg bg-cyan-700 px-3 py-1.5 text-xs font-semibold text-white hover:bg-cyan-800 disabled:opacity-50"
                                        >
                                            <Check className="h-3.5 w-3.5" />
                                            {t('commentsSave')}
                                        </button>
                                    </div>
                                </div>
                            ) : (
                                <p
                                    dir="auto"
                                    className="mt-2 whitespace-pre-wrap break-words text-sm text-slate-800 dark:text-slate-200"
                                >
                                    {renderCommentWithMentions(c.body, mentions)}
                                </p>
                            )}
                        </article>
                    ))
                )}
            </div>

            {canComment && (
                <div className="relative mt-4">
                    {error && (
                        <p role="alert" className="mb-2 text-xs font-medium text-rose-700 dark:text-rose-300">
                            {error}
                        </p>
                    )}

                    {mentionQuery !== null && filteredMentions.length > 0 && (
                        <div
                            role="listbox"
                            aria-label={t('commentsMentionHint')}
                            className="mb-2 max-h-44 overflow-y-auto rounded-xl border border-slate-200 bg-white p-1 shadow-lg dark:border-slate-700 dark:bg-slate-800"
                        >
                            {filteredMentions.map((person, idx) => (
                                <button
                                    key={person.id}
                                    type="button"
                                    role="option"
                                    aria-selected={idx === mentionIndex}
                                    onMouseDown={(e) => {
                                        e.preventDefault();
                                        insertMention(person);
                                    }}
                                    className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-start text-xs font-medium ${
                                        idx === mentionIndex
                                            ? 'bg-cyan-50 text-cyan-900 dark:bg-cyan-950 dark:text-cyan-200'
                                            : 'text-slate-700 hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-700/60'
                                    }`}
                                >
                                    <span
                                        className={`inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[10px] font-bold ${avatarToneFor(person.id)}`}
                                    >
                                        {initialsOf(person.name)}
                                    </span>
                                    <bdi className="font-semibold">{person.name}</bdi>
                                </button>
                            ))}
                        </div>
                    )}

                    <textarea
                        ref={textareaRef}
                        value={draft}
                        rows={2}
                        aria-label={t('commentsTitle')}
                        placeholder={t('commentsPlaceholder')}
                        onChange={(e) => {
                            setDraft(e.target.value);
                            updateMentionDetection(e.target.value, e.target.selectionStart ?? e.target.value.length);
                        }}
                        onKeyDown={handleComposerKeyDown}
                        className="w-full rounded-xl border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 placeholder:text-slate-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-100 dark:placeholder:text-slate-400"
                    />
                    <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
                        <div>
                            {mentions.length > 0 && (
                                <button
                                    type="button"
                                    onClick={() => {
                                        const el = textareaRef.current;
                                        const pos = el ? el.selectionStart : draft.length;
                                        const needSpace = pos > 0 && !/\s/.test(draft[pos - 1]);
                                        const ins = needSpace ? ' @' : '@';
                                        const next = draft.slice(0, pos) + ins + draft.slice(pos);
                                        setDraft(next);
                                        const caret = pos + ins.length;
                                        updateMentionDetection(next, caret);
                                        window.setTimeout(() => {
                                            if (el) {
                                                el.focus();
                                                el.setSelectionRange(caret, caret);
                                            }
                                        }, 0);
                                    }}
                                    className="inline-flex items-center gap-1 rounded-lg border border-slate-200 bg-slate-50 px-2.5 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700"
                                >
                                    <AtSign className="h-3.5 w-3.5" />
                                    {t('commentsMentionHint')}
                                </button>
                            )}
                        </div>
                        <button
                            type="button"
                            data-asaka-comment-submit
                            disabled={submitting || !draft.trim()}
                            onClick={() => void submitComment()}
                            className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-700 px-4 py-2 text-xs font-semibold text-white hover:bg-cyan-800 disabled:opacity-50"
                        >
                            <Send className="h-3.5 w-3.5" />
                            {submitting ? t('commentsPosting') : t('commentsPost')}
                        </button>
                    </div>
                </div>
            )}
        </section>
    );
}

// --- Field-level Indicators rendered inside SchemaRenderer -------------------

export function FieldCollaborationBadges({ fieldName, emptyLabel }: { fieldName: string; emptyLabel: string }) {
    const { t } = useI18n();
    const info = useCollabField(fieldName);
    if (!info) return null;

    const { peers, liveUpdated, conflict, liveDocAuthor } = info;
    if (peers.length === 0 && !liveUpdated && !conflict && !liveDocAuthor) return null;

    const showRemoteVal = (v: unknown) => {
        if (v === null || v === undefined || v === '') return emptyLabel;
        return typeof v === 'object' ? JSON.stringify(v) : String(v as string);
    };

    return (
        <div className="mt-1 flex flex-col gap-1">
            {(peers.length > 0 || liveUpdated || liveDocAuthor) && (
                <div className="flex flex-wrap items-center gap-1.5">
                    {peers.map((peer) => (
                        <span
                            key={peer.client}
                            data-asaka-field-peer={peer.id}
                            className="inline-flex items-center gap-1 rounded-full border border-cyan-300 bg-cyan-50 px-2 py-0.5 text-[11px] font-semibold text-cyan-900 dark:border-cyan-700 dark:bg-cyan-950 dark:text-cyan-200"
                        >
                            <Edit3 className="h-2.5 w-2.5" />
                            <bdi>{peer.name}</bdi>
                        </span>
                    ))}
                    {liveDocAuthor && (
                        <span
                            data-asaka-live-doc
                            className="inline-flex items-center gap-1 rounded-full border border-indigo-300 bg-indigo-50 px-2 py-0.5 text-[11px] font-semibold text-indigo-900 dark:border-indigo-700 dark:bg-indigo-950 dark:text-indigo-200"
                        >
                            <Sparkles className="h-2.5 w-2.5" />
                            <bdi>{t('liveDocTyping', { name: liveDocAuthor })}</bdi>
                        </span>
                    )}
                    {liveUpdated && (
                        <span
                            data-asaka-live-updated={fieldName}
                            className="inline-flex items-center gap-1 rounded-full border border-emerald-300 bg-emerald-50 px-2 py-0.5 text-[11px] font-semibold text-emerald-900 dark:border-emerald-700 dark:bg-emerald-950 dark:text-emerald-200"
                        >
                            <Check className="h-2.5 w-2.5" />
                            {t('liveFieldUpdated')}
                        </span>
                    )}
                </div>
            )}
            {conflict && (
                <div
                    role="status"
                    data-asaka-field-conflict={fieldName}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-300 bg-amber-50 px-2.5 py-1.5 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/60 dark:text-amber-200"
                >
                    <span>
                        <bdi>{t('liveFieldConflict', { value: showRemoteVal(conflict.remoteValue) })}</bdi>
                    </span>
                    <div className="flex items-center gap-1.5">
                        <button
                            type="button"
                            onClick={conflict.onUseRemote}
                            className="rounded-md bg-amber-800 px-2 py-0.5 text-[11px] font-semibold text-white hover:bg-amber-900"
                        >
                            {t('liveFieldUseRemote')}
                        </button>
                        <button
                            type="button"
                            onClick={conflict.onKeepMine}
                            className="rounded-md border border-amber-400 bg-white px-2 py-0.5 text-[11px] font-semibold text-amber-900 hover:bg-amber-100 dark:border-amber-700 dark:bg-slate-900 dark:text-amber-200"
                        >
                            {t('liveFieldKeepMine')}
                        </button>
                    </div>
                </div>
            )}
        </div>
    );
}
