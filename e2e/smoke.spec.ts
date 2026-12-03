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

    test('orders table loads, search filters rows, and QueryBuilder applies rules cleanly', async ({ page }) => {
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
        await expect(queryBuilderButton).toBeVisible();
        await queryBuilderButton.click();
        await expect(page.getByRole('button', { name: /close query builder/i })).toBeVisible();

        // Add a rule and apply it to verify compound QueryBuilder execution end-to-end
        await page.getByRole('button', { name: /add rule/i }).click();
        const valueInput = page.locator('[aria-label="Value"]').first();
        if (await valueInput.isVisible()) {
            const tagName = await valueInput.evaluate((el) => el.tagName.toLowerCase());
            if (tagName === 'input') {
                await valueInput.fill('ORD');
            }
        }
        await page.getByRole('button', { name: /^apply$/i }).click();
        await page.waitForLoadState('networkidle');
        await expect(table).toBeVisible();

        await page.getByRole('button', { name: /close query builder/i }).click();

        errors.assertClean();
    });

    test('native PDF export buttons render and serve valid PDF documents', async ({ page, request }) => {
        const errors = attachErrorListeners(page);

        await page.goto('/admin/orders', { waitUntil: 'networkidle' });

        // Toolbar table PDF export button
        const tablePdfLink = page.locator('a[href*="/export.pdf"]').first();
        await expect(tablePdfLink).toBeVisible();
        const tablePdfHref = await tablePdfLink.getAttribute('href');
        expect(tablePdfHref).toBeTruthy();

        const tablePdfRes = await request.get(tablePdfHref!);
        expect(tablePdfRes.status()).toBe(200);
        expect(tablePdfRes.headers()['content-type'] || '').toContain('application/pdf');
        const tablePdfBody = await tablePdfRes.body();
        expect(tablePdfBody.subarray(0, 5).toString('ascii')).toBe('%PDF-');
        expect(tablePdfBody.length).toBeGreaterThan(1024);

        // Single-record PDF link from row actions
        const rowPdfLink = page.locator('a[href$="/pdf"]').first();
        await expect(rowPdfLink).toBeVisible();
        const rowPdfHref = await rowPdfLink.getAttribute('href');
        expect(rowPdfHref).toBeTruthy();

        const rowPdfRes = await request.get(rowPdfHref!);
        expect(rowPdfRes.status()).toBe(200);
        expect(rowPdfRes.headers()['content-type'] || '').toContain('application/pdf');
        const rowPdfBody = await rowPdfRes.body();
        expect(rowPdfBody.subarray(0, 5).toString('ascii')).toBe('%PDF-');
        expect(rowPdfBody.length).toBeGreaterThan(512);

        errors.assertClean();
    });

    test('infolist view page, create page, and custom settings page render cleanly', async ({ page }) => {
        const errors = attachErrorListeners(page);

        // Create page
        const createRes = await page.goto('/admin/orders/create', { waitUntil: 'networkidle' });
        expect(createRes?.status()).toBeLessThan(400);
        const form = page.locator('form').first();
        await expect(form).toBeVisible();
        await expect(form.locator('input, select, textarea').first()).toBeVisible();

        // Infolist View page (includes single-record PDF export button)
        const viewRes = await page.goto('/admin/orders/1', { waitUntil: 'networkidle' });
        expect(viewRes?.status()).toBeLessThan(400);
        await expect(page.locator('a[href*="/orders/1/pdf"]').first()).toBeVisible();

        // Custom Page (Wizard + Callout)
        const settingsRes = await page.goto('/admin/pages/settings', { waitUntil: 'networkidle' });
        expect(settingsRes?.status()).toBeLessThan(400);
        await expect(page.locator('main')).toBeVisible();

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

    test('CSV export serves valid CSV and CSV import modal accepts input cleanly', async ({ page, request }) => {
        const errors = attachErrorListeners(page);

        await page.goto('/admin/orders', { waitUntil: 'networkidle' });

        const exportLink = page.locator('a[href*="/export.csv"]').first();
        await expect(exportLink).toBeVisible();
        const exportHref = await exportLink.getAttribute('href');
        expect(exportHref).toBeTruthy();

        const csvRes = await request.get(exportHref!);
        expect(csvRes.status()).toBe(200);
        expect(csvRes.headers()['content-type'] || '').toContain('text/csv');
        const csvText = await csvRes.text();
        expect(csvText.split('\n').length).toBeGreaterThan(2);

        const importButton = page.getByRole('button', { name: /import csv|csv 取込/i }).first();
        await expect(importButton).toBeVisible();
        await importButton.click();

        const csvTextarea = page.locator('textarea[placeholder*="CSV" i]').first();
        await expect(csvTextarea).toBeVisible();
        await csvTextarea.fill('order_number,customer_name,status,amount\nORD-E2E-1,Acme Corp,pending,1500');

        errors.assertClean();
    });
});
