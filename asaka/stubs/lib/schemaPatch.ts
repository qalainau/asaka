export type HiddenSchemaComponent = {
    type: string;
    key: string;
    hidden: true;
    props: Record<string, never>;
};

export function isHiddenSchemaComponent(node: unknown): node is HiddenSchemaComponent {
    return (
        typeof node === 'object' &&
        node !== null &&
        (node as { hidden?: unknown }).hidden === true &&
        typeof (node as { key?: unknown }).key === 'string'
    );
}

function slugifySectionLabel(label: string): string {
    return label
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-+|-+$/g, '');
}

export function resolveSchemaNodeKey(
    node: { kind?: string; type?: string; key?: string; label?: string; field?: { name?: string } },
    path: string,
): string {
    if (node.key) return node.key;
    if (node.kind === 'field' && node.field?.name) return node.field.name;
    if (node.kind === 'section' && node.label) {
        const slug = slugifySectionLabel(node.label);
        if (slug) return `section:${slug}`;
    }
    return `${node.kind || node.type || 'component'}:${path}`;
}

/**
 * Applies a server-returned `nodes` patch map (`key -> updated SchemaNode | HiddenSchemaComponent`)
 * to a schema tree, preserving reference equality for every untouched node so React
 * only re-renders the patched subtrees.
 */
export function applyNodePatches<T extends { kind?: string; type?: string; key?: string; label?: string; field?: { name?: string }; children?: T[] }>(
    nodes: T[],
    patches: Record<string, unknown> | undefined | null,
): T[] {
    if (!patches || Object.keys(patches).length === 0) return nodes;

    const walk = (list: T[], prefix: string): T[] => {
        let changed = false;
        const nextList = list.map((node, i) => {
            const path = prefix ? `${prefix}.${i}` : `${i}`;
            const key = resolveSchemaNodeKey(node, path);
            if (Object.prototype.hasOwnProperty.call(patches, key)) {
                changed = true;
                return patches[key] as T;
            }
            if (Array.isArray(node.children) && node.children.length > 0) {
                const nextChildren = walk(node.children, path);
                if (nextChildren !== node.children) {
                    changed = true;
                    return { ...node, children: nextChildren };
                }
            }
            return node;
        });
        return changed ? nextList : list;
    };

    return walk(nodes, '');
}
