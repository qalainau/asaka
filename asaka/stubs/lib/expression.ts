export type ExprCase = {
    match: Expression;
    then: Expression;
};

export type Expression =
    | { op: 'state'; path: string }
    | { op: 'value'; value: unknown }
    | { op: 'eq'; left: Expression; right: Expression }
    | { op: 'in'; value: Expression; values: Expression[] }
    | { op: 'gt'; left: Expression; right: Expression }
    | { op: 'lt'; left: Expression; right: Expression }
    | { op: 'filled'; value: Expression }
    | { op: 'not'; value: Expression }
    | { op: 'all'; conditions: Expression[] }
    | { op: 'any'; conditions: Expression[] }
    | { op: 'if'; condition: Expression; then: Expression; otherwise?: Expression }
    | { op: 'switch'; value: Expression; cases: ExprCase[]; otherwise?: Expression };

function lookupStatePath(state: Record<string, unknown> | undefined, path: string): unknown {
    if (!state || !path) return null;
    if (Object.prototype.hasOwnProperty.call(state, path)) {
        const direct = state[path];
        return direct === undefined ? null : direct;
    }
    const parts = path.split('.');
    let cur: unknown = state;
    for (const part of parts) {
        if (cur === null || cur === undefined || typeof cur !== 'object' || Array.isArray(cur)) {
            return null;
        }
        const record = cur as Record<string, unknown>;
        if (!Object.prototype.hasOwnProperty.call(record, part)) {
            return null;
        }
        cur = record[part];
    }
    return cur === undefined ? null : cur;
}

export function exprToNumber(v: unknown): number | null {
    if (v === null || v === undefined || typeof v === 'boolean') return null;
    if (typeof v === 'number') {
        return Number.isFinite(v) ? v : null;
    }
    if (typeof v === 'string') {
        const trimmed = v.trim();
        if (trimmed === '') return null;
        const n = Number(trimmed);
        return Number.isFinite(n) ? n : null;
    }
    return null;
}

export function exprFilled(v: unknown): boolean {
    if (v === null || v === undefined) return false;
    if (typeof v === 'string') return v.trim() !== '';
    if (typeof v === 'boolean') return true;
    if (typeof v === 'number') return true;
    if (Array.isArray(v)) return v.length > 0;
    if (typeof v === 'object') return Object.keys(v as Record<string, unknown>).length > 0;
    return true;
}

export function exprTruthy(v: unknown): boolean {
    if (v === null || v === undefined) return false;
    if (typeof v === 'boolean') return v;
    if (typeof v === 'string') {
        const s = v.trim();
        return s !== '' && s !== 'false' && s !== '0';
    }
    if (typeof v === 'number') return Number.isFinite(v) && v !== 0;
    if (Array.isArray(v)) return v.length > 0;
    if (typeof v === 'object') return Object.keys(v as Record<string, unknown>).length > 0;
    return true;
}

export function exprEqual(a: unknown, b: unknown): boolean {
    const aNull = a === null || a === undefined;
    const bNull = b === null || b === undefined;
    if (aNull && bNull) return true;
    if (aNull || bNull) return false;
    if (typeof a === 'boolean' || typeof b === 'boolean') {
        return typeof a === 'boolean' && typeof b === 'boolean' && a === b;
    }
    if (typeof a === 'number' || typeof b === 'number') {
        const na = exprToNumber(a);
        const nb = exprToNumber(b);
        if (na !== null && nb !== null) {
            return na === nb;
        }
    }
    if (typeof a === 'string' && typeof b === 'string') {
        return a === b;
    }
    if (Array.isArray(a) && Array.isArray(b)) {
        if (a.length !== b.length) return false;
        for (let i = 0; i < a.length; i++) {
            if (!exprEqual(a[i], b[i])) return false;
        }
        return true;
    }
    if (typeof a === 'object' && typeof b === 'object' && !Array.isArray(a) && !Array.isArray(b)) {
        const ma = a as Record<string, unknown>;
        const mb = b as Record<string, unknown>;
        const ka = Object.keys(ma);
        const kb = Object.keys(mb);
        if (ka.length !== kb.length) return false;
        for (const k of ka) {
            if (!Object.prototype.hasOwnProperty.call(mb, k) || !exprEqual(ma[k], mb[k])) {
                return false;
            }
        }
        return true;
    }
    return false;
}

export function evaluateExpression(expr: Expression | undefined | null, state: Record<string, unknown>): unknown {
    if (!expr) return null;
    switch (expr.op) {
        case 'state':
            return lookupStatePath(state, expr.path);
        case 'value':
            return expr.value === undefined ? null : expr.value;
        case 'eq':
            return exprEqual(evaluateExpression(expr.left, state), evaluateExpression(expr.right, state));
        case 'in': {
            const needle = evaluateExpression(expr.value, state);
            const candidates = expr.values ?? [];
            for (const cand of candidates) {
                const v = evaluateExpression(cand, state);
                if (exprEqual(needle, v)) return true;
                if (candidates.length === 1 && Array.isArray(v)) {
                    for (const item of v) {
                        if (exprEqual(needle, item)) return true;
                    }
                }
            }
            return false;
        }
        case 'gt': {
            const a = exprToNumber(evaluateExpression(expr.left, state));
            const b = exprToNumber(evaluateExpression(expr.right, state));
            return a !== null && b !== null && a > b;
        }
        case 'lt': {
            const a = exprToNumber(evaluateExpression(expr.left, state));
            const b = exprToNumber(evaluateExpression(expr.right, state));
            return a !== null && b !== null && a < b;
        }
        case 'filled':
            return exprFilled(evaluateExpression(expr.value, state));
        case 'not':
            return !exprTruthy(evaluateExpression(expr.value, state));
        case 'all':
            for (const c of expr.conditions ?? []) {
                if (!exprTruthy(evaluateExpression(c, state))) return false;
            }
            return true;
        case 'any':
            for (const c of expr.conditions ?? []) {
                if (exprTruthy(evaluateExpression(c, state))) return true;
            }
            return false;
        case 'if':
            return exprTruthy(evaluateExpression(expr.condition, state))
                ? evaluateExpression(expr.then, state)
                : evaluateExpression(expr.otherwise, state);
        case 'switch': {
            const subject = evaluateExpression(expr.value, state);
            for (const c of expr.cases ?? []) {
                if (exprEqual(subject, evaluateExpression(c.match, state))) {
                    return evaluateExpression(c.then, state);
                }
            }
            return evaluateExpression(expr.otherwise, state);
        }
        default:
            return null;
    }
}

export function evaluateExpressionBool(expr: Expression | undefined | null, state: Record<string, unknown>): boolean {
    return exprTruthy(evaluateExpression(expr, state));
}

export function evaluateExpressionString(expr: Expression | undefined | null, state: Record<string, unknown>): string {
    const v = evaluateExpression(expr, state);
    if (v === null || v === undefined) return '';
    return String(v as string);
}
