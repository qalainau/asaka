export function getXsrfToken(): string {
    if (typeof document === 'undefined') return '';
    const m = document.cookie.match(/(?:^|;\s*)XSRF-TOKEN=([^;]+)/);
    return m ? decodeURIComponent(m[1]) : '';
}

export function asakaHeaders(withJSON = true): Record<string, string> {
    const h: Record<string, string> = {
        Accept: 'application/json',
        'X-Requested-With': 'XMLHttpRequest',
    };
    const token = getXsrfToken();
    if (token) {
        h['X-XSRF-TOKEN'] = token;
    }
    if (withJSON) {
        h['Content-Type'] = 'application/json';
    }
    return h;
}
