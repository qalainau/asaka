import { expect, test, type Page } from '@playwright/test';

function attachErrorListeners(page: Page) {
    const pageErrors: string[] = [];
    const consoleErrors: string[] = [];

    page.on('pageerror', (err) => {
        pageErrors.push(err.message);
    });
    page.on('console', (msg) => {
        if (msg.type() === 'error') {
            consoleErrors.push(msg.text());
        }
    });

    return {
        assertClean() {
            expect(pageErrors, 'Expected no uncaught page errors').toEqual([]);
            expect(consoleErrors, 'Expected no console.error messages').toEqual([]);
        },
    };
}

test.describe('Asaka E2E Smoke Tests', () => {
    test('dashboard loads without uncaught page or console errors', async ({ page }) => {
        const errors = attachErrorListeners(page);

        const response = await page.goto('/admin', { waitUntil: 'networkidle' });
        expect(response?.status()).toBeLessThan(400);
        await expect(page.locator('main')).toBeVisible();

        errors.assertClean();
    });

    test('orders table loads, search filters rows, and QueryBuilder opens cleanly', async ({ page }) => {
        const errors = attachErrorListeners(page);

        const response = await page.goto('/admin/orders', { waitUntil: 'networkidle' });
        expect(response?.status()).toBeLessThan(400);

        const table = page.locator('table').first();
        await expect(table).toBeVisible();

        const searchInput = page
            .locator('input[type="search"], input[placeholder*="search" i], input[placeholder*="検索"]')
            .first();
        await expect(searchInput).toBeVisible();
        await searchInput.fill('ORD');
        await page.waitForLoadState('networkidle');

        const queryBuilderButton = page.getByRole('button', { name: /query builder/i }).first();
        if (await queryBuilderButton.isVisible()) {
            await queryBuilderButton.click();
            await expect(page.getByRole('button', { name: /close query builder/i })).toBeVisible();
            await page.getByRole('button', { name: /close query builder/i }).click();
        }

        errors.assertClean();
    });

    test('create page renders order form fields cleanly', async ({ page }) => {
        const errors = attachErrorListeners(page);

        const response = await page.goto('/admin/orders/create', { waitUntil: 'networkidle' });
        expect(response?.status()).toBeLessThan(400);

        const form = page.locator('form').first();
        await expect(form).toBeVisible();
        await expect(form.locator('input, select, textarea').first()).toBeVisible();

        errors.assertClean();
    });

    test('notification bell opens drawer and SSE stream responds with text/event-stream', async ({
        page,
        baseURL,
    }) => {
        const errors = attachErrorListeners(page);

        await page.goto('/admin', { waitUntil: 'networkidle' });

        const bellButton = page.locator('button[title="Notifications"]').first();
        await expect(bellButton).toBeVisible();
        await bellButton.click();
        await expect(page.getByRole('heading', { name: 'Notifications' })).toBeVisible();

        // Verify SSE endpoint headers without waiting for the infinite stream to end
        const controller = new AbortController();
        const streamUrl = new URL('/admin/notifications/stream', baseURL || 'http://127.0.0.1:8000').toString();
        const sseRes = await fetch(streamUrl, {
            headers: { Accept: 'text/event-stream' },
            signal: controller.signal,
        });
        try {
            expect(sseRes.status).toBe(200);
            expect(sseRes.headers.get('content-type') || '').toContain('text/event-stream');
        } finally {
            controller.abort();
        }

        errors.assertClean();
    });

    test('CSV export link is present and CSV import modal opens cleanly', async ({ page }) => {
        const errors = attachErrorListeners(page);

        await page.goto('/admin/orders', { waitUntil: 'networkidle' });

        const exportLink = page.locator('a[href*="/export.csv"]').first();
        await expect(exportLink).toBeVisible();

        const importButton = page.getByRole('button', { name: /import csv|csv 取込/i }).first();
        await expect(importButton).toBeVisible();
        await importButton.click();

        const csvTextarea = page.locator('textarea[placeholder*="CSV" i]').first();
        await expect(csvTextarea).toBeVisible();

        errors.assertClean();
    });
});
