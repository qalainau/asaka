// Entry of the UI bundle that Asaka serves at /vendor/asaka/asaka.js. The pages
// are the files of asaka/stubs, the same ones that `asaka install` copies.
import * as Inertia from '@inertiajs/react';
import { createInertiaApp } from '@inertiajs/react';
import * as React from 'react';
import * as ReactDOM from 'react-dom';
import * as ReactDOMClient from 'react-dom/client';
import * as JsxRuntime from 'react/jsx-runtime';

import './app.css';

import AdminLayout from '@/components/AdminLayout';
import { registerAsakaField } from '@/components/SchemaRenderer';
import { registerAsakaWidget } from '@/components/WidgetRenderer';

type PageComponent = React.ComponentType<any>;

const pages = import.meta.glob('../../stubs/pages/**/*.tsx', { eager: true }) as Record<string, { default: PageComponent }>;
const extraPages: Record<string, PageComponent> = {};
const pending: Promise<unknown>[] = [];
let begin!: () => void;
let finish!: () => void;
const started = new Promise<void>((resolve) => (finish = resolve));
const go = new Promise<void>((resolve) => (begin = resolve));

// registerAsakaPage adds a page of the application, such as one made by
// `asaka make:page`, to the pages that a component name can resolve to.
function registerAsakaPage(name: string, component: PageComponent): void {
    extraPages[name] = component;
}

// ready holds the first render until task has settled, for an extension that
// registers after an await. It resolves once Asaka has rendered.
function ready(task?: Promise<unknown> | (() => unknown)): Promise<void> {
    if (task) {
        pending.push(Promise.resolve(typeof task === 'function' ? task() : task));
    }
    return started;
}

(window as unknown as { Asaka: unknown }).Asaka = {
    React,
    ReactDOM,
    ReactDOMClient,
    JsxRuntime,
    Inertia,
    AdminLayout,
    registerAsakaField,
    registerAsakaWidget,
    registerAsakaPage,
    ready,
    // The page calls it from a module script placed after the extension
    // scripts, which run in document order, so every registration is done.
    __start: () => {
        begin();
        return started;
    },
};

async function start(): Promise<void> {
    await go;
    // A task may add another while it settles.
    for (let seen = 0; seen < pending.length; seen = pending.length) {
        for (const result of await Promise.allSettled(pending.slice(seen))) {
            if (result.status === 'rejected') {
                console.error('Asaka: an extension failed to load', result.reason);
            }
        }
    }
    const nonce = document.querySelector<HTMLMetaElement>('meta[name="csp-nonce"]')?.content;
    await createInertiaApp({
        resolve: (name: string) => {
            const page = pages[`../../stubs/pages/${name}.tsx`];
            if (page) {
                return page;
            }
            const extra = extraPages[name];
            if (extra) {
                return { default: extra };
            }
            throw new Error(`Asaka page not found: ${name}`);
        },
        progress: { color: '#4f46e5' },
        ...(nonce ? { nonce } : {}),
    });
    finish();
}

void start();
// With extensions the page starts it (see __start); without, there is nothing to wait for.
if (!document.querySelector('meta[name="asaka-extensions"]')) {
    begin();
}
