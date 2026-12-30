/** String(v), except that a plain object becomes JSON instead of "[object Object]". */
export function valueToString(v: unknown): string {
    if (typeof v === 'object' && v !== null && v.toString === Object.prototype.toString) {
        return JSON.stringify(v);
    }
    return String(v as string);
}
