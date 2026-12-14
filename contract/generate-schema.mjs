#!/usr/bin/env node
/**
 * Generates `contract/contract.schema.json` (JSON Schema Draft 2020-12)
 * directly from `contract/types.ts` using the TypeScript compiler API.
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const inputPath = path.join(__dirname, 'types.ts');
const outputPath = path.join(__dirname, 'contract.schema.json');

const sourceText = fs.readFileSync(inputPath, 'utf8');
const sourceFile = ts.createSourceFile(inputPath, sourceText, ts.ScriptTarget.Latest, true);

const namedTypes = new Set();
for (const stmt of sourceFile.statements) {
    if (ts.isTypeAliasDeclaration(stmt) && stmt.modifiers?.some((m) => m.kind === ts.SyntaxKind.ExportKeyword)) {
        namedTypes.add(stmt.name.text);
    }
}

function convertTypeNode(node) {
    if (!node) return {};

    switch (node.kind) {
        case ts.SyntaxKind.StringKeyword:
            return { type: 'string' };
        case ts.SyntaxKind.NumberKeyword:
            return { type: 'number' };
        case ts.SyntaxKind.BooleanKeyword:
            return { type: 'boolean' };
        case ts.SyntaxKind.NullKeyword:
            return { type: 'null' };
        case ts.SyntaxKind.UnknownKeyword:
        case ts.SyntaxKind.AnyKeyword:
            return {};
        case ts.SyntaxKind.ParenthesizedType:
            return convertTypeNode(node.type);
        case ts.SyntaxKind.LiteralType: {
            const lit = node.literal;
            if (ts.isStringLiteral(lit)) return { const: lit.text };
            if (ts.isNumericLiteral(lit)) return { const: Number(lit.text) };
            if (lit.kind === ts.SyntaxKind.TrueKeyword) return { const: true };
            if (lit.kind === ts.SyntaxKind.FalseKeyword) return { const: false };
            if (lit.kind === ts.SyntaxKind.NullKeyword) return { type: 'null' };
            return {};
        }
        case ts.SyntaxKind.ArrayType:
            return { type: 'array', items: convertTypeNode(node.elementType) };
        case ts.SyntaxKind.UnionType: {
            const members = node.types.map(convertTypeNode);
            if (members.every((m) => Object.keys(m).length === 1 && 'const' in m && typeof m.const === 'string')) {
                return { type: 'string', enum: members.map((m) => m.const) };
            }
            return { anyOf: members };
        }
        case ts.SyntaxKind.TypeLiteral: {
            const properties = {};
            const required = [];
            for (const member of node.members) {
                if (!ts.isPropertySignature(member) || !member.name) continue;
                const propName = ts.isIdentifier(member.name) || ts.isStringLiteral(member.name)
                    ? member.name.text
                    : member.name.getText(sourceFile);
                properties[propName] = convertTypeNode(member.type);
                if (!member.questionToken) {
                    required.push(propName);
                }
            }
            const schema = {
                type: 'object',
                properties,
                additionalProperties: false,
            };
            if (required.length > 0) {
                schema.required = required;
            }
            return schema;
        }
        case ts.SyntaxKind.TypeReference: {
            const name = node.typeName.getText(sourceFile);
            if (name === 'Record' && node.typeArguments?.length === 2) {
                const valueSchema = convertTypeNode(node.typeArguments[1]);
                return {
                    type: 'object',
                    additionalProperties: Object.keys(valueSchema).length === 0 ? true : valueSchema,
                };
            }
            if (namedTypes.has(name)) {
                return { $ref: `#/$defs/${name}` };
            }
            return {};
        }
        default:
            return {};
    }
}

const defs = {};
for (const stmt of sourceFile.statements) {
    if (ts.isTypeAliasDeclaration(stmt) && stmt.modifiers?.some((m) => m.kind === ts.SyntaxKind.ExportKeyword)) {
        defs[stmt.name.text] = convertTypeNode(stmt.type);
    }
}

const rootSchema = {
    $schema: 'https://json-schema.org/draft/2020-12/schema',
    $id: 'https://asaka.dev/schemas/contract.schema.json',
    title: 'Asaka Frontend/Backend JSON Contract',
    description: 'Generated from contract/types.ts. Shared between Go (asaka) and Rust (asaka-rs) conformance suites.',
    $ref: '#/$defs/ContractRoot',
    $defs: defs,
};

const json = `${JSON.stringify(rootSchema, null, 2)}\n`;
if (process.argv.includes('--check')) {
    const existing = fs.existsSync(outputPath) ? fs.readFileSync(outputPath, 'utf8') : '';
    if (existing !== json) {
        console.error('contract/contract.schema.json is out of date. Run `npm run contract:schema`.');
        process.exit(1);
    }
    process.exit(0);
}

fs.writeFileSync(outputPath, json, 'utf8');
console.log(`Generated ${path.relative(process.cwd(), outputPath)} (${Object.keys(defs).length} definitions).`);
