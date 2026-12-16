import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import path from 'node:path';
import { defineConfig } from 'vite';

const here = import.meta.dirname;

// Builds the pages of asaka/stubs, the same files `asaka install` copies, into
// asaka/ui/dist. The Go package embeds dist and serves it at /vendor/asaka/.
export default defineConfig({
    root: here,
    base: '/vendor/asaka/',
    publicDir: false,
    resolve: {
        alias: [
            { find: /^@\//, replacement: path.resolve(here, '../stubs') + '/' },
            // The stubs sit outside this folder, so name where their packages are installed.
            { find: /^(qrcode-generator|react|react-dom|lucide-react|@inertiajs\/react)(\/|$)/, replacement: path.resolve(here, 'node_modules') + '/$1$2' },
        ],
    },
    plugins: [react(), tailwindcss()],
    define: { 'process.env.NODE_ENV': '"production"' },
    build: {
        outDir: 'dist',
        emptyOutDir: true,
        cssCodeSplit: false,
        // One file by design (docs: Building assets with Vite).
        chunkSizeWarningLimit: 1000,
        rolldownOptions: {
            input: path.resolve(here, 'src/entry.tsx'),
            output: {
                entryFileNames: 'asaka.js',
                assetFileNames: 'asaka[extname]',
                codeSplitting: false,
            },
        },
    },
});
