import { test, expect } from '@playwright/test';
import http from 'node:http';
import crypto from 'node:crypto';
import { login, TINYFIN_URL } from './fixtures';

test.setTimeout(120_000);

// Native plugins page and shell link (docs/21-plugin-manager.md) driven
// against a real unmodified jellyfin-web build and the real TMDB plugin
// subprocess started by e2e/run-server.sh.

async function forwardV1(page: import('@playwright/test').Page, request: import('@playwright/test').APIRequestContext) {
	await page.route('**/v1/**', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		const headers: Record<string, string> = {};
		const authorization = req.headers()['authorization'];
		const contentType = req.headers()['content-type'];
		if (authorization) headers['Authorization'] = authorization;
		if (contentType) headers['Content-Type'] = contentType;
		let data: Buffer | undefined;
		if (req.method() !== 'GET' && req.method() !== 'HEAD') {
			try { data = req.postDataBuffer() ?? undefined; } catch { data = undefined; }
		}
		const response = await request.fetch(TINYFIN_URL + url.pathname + url.search, {
			method: req.method(),
			headers,
			data,
			failOnStatusCode: false,
		});
		await route.fulfill({
			status: response.status(),
			contentType: response.headers()['content-type'],
			body: await response.body(),
		});
	});
}

async function injectShell(page: import('@playwright/test').Page, request: import('@playwright/test').APIRequestContext) {
	const shellResponse = await request.get(`${TINYFIN_URL}/web/tinyfin/shell.js`);
	expect(shellResponse.status()).toBe(200);
	await page.addScriptTag({ type: 'module', content: await shellResponse.text() });
}

async function openPluginsPage(page: import('@playwright/test').Page, request: import('@playwright/test').APIRequestContext) {
	await login(page);
	await forwardV1(page, request);
	await injectShell(page, request);
	await page.goto('/#/dashboard');
	const drawerGroup = page.locator('[data-tinyfin-drawer]');
	await expect(drawerGroup).toBeVisible({ timeout: 15_000 });
	const pluginsLink = drawerGroup.getByRole('link', { name: 'Plugins' });
	await expect(pluginsLink).toBeVisible();
	await pluginsLink.click();
	await expect(page).toHaveURL(/configurationpage\?name=tinyfin-plugins/);
	await expect(page.getByRole('heading', { name: 'Plugins', exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(pluginsLink).toHaveAttribute('aria-current', 'page');
}

test('native plugins: grid, search, detail, settings, restart, upload and uninstall', async ({ page, request }) => {
	await openPluginsPage(page, request);

	// Compact grid card for the bundled TMDB plugin.
	const card = page.locator('[data-tfp-plugin="tmdb"]');
	await expect(card).toBeVisible({ timeout: 15_000 });
	await expect(card).toHaveAttribute('data-tfp-status', 'ready');
	await expect(card).toContainText('Active');
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

	// Search and status/category filters including the filtered empty state.
	const search = page.getByRole('searchbox', { name: 'Search' });
	await search.fill('no-such-plugin');
	await expect(page.locator('.tfp-state')).toContainText('No matching plugins');
	await page.getByRole('button', { name: 'View all plugins' }).click();
	await expect(card).toBeVisible();
	await page.locator('[data-tfp-status-filter="available"]').click();
	await expect(page.locator('.tfp-state')).toContainText('No matching plugins');
	await page.locator('[data-tfp-status-filter="all"]').click();
	await expect(card).toBeVisible();

	// Card opens the detail view with reference-style metadata table.
	await card.locator('[data-tfp-open="tmdb"]').click();
	await expect(page.getByRole('heading', { name: 'TMDB' })).toBeVisible();
	const detailsTable = page.locator('.tfp-details-table');
	await expect(detailsTable).toContainText('Active');
	await expect(detailsTable).toContainText('Tinyfin');
	await expect(detailsTable).toContainText('Bundled');
	await expect(page.getByRole('button', { name: 'Settings' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Restart plugin' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Uninstall' })).toHaveCount(0);
	await expect(page.locator('details.tfp-tech')).toContainText('subprocess');
	await expect(page.locator('details.tfp-tech')).toContainText('bundled');

	// Write-only TMDB configuration dialog: save a database key, confirm the
	// source changes, then remove the stored key.
	await page.getByRole('button', { name: 'Settings' }).click();
	let dialog = page.locator('dialog[open]');
	await expect(dialog.getByRole('heading', { name: 'TMDB settings' })).toBeVisible();
	await expect(dialog).toContainText('flag or environment');
	await dialog.getByLabel('API key').fill('e2e-db-key');
	await dialog.getByRole('button', { name: 'Save settings' }).click();
	await expect(page.getByRole('status').filter({ hasText: 'Saved TMDB settings.' })).toBeVisible({ timeout: 20_000 });
	await expect(page.locator('dialog[open]')).toHaveCount(0);

	await page.getByRole('button', { name: 'Settings' }).click();
	dialog = page.locator('dialog[open]');
	await expect(dialog).toContainText('database');
	await dialog.getByRole('button', { name: 'Remove stored key' }).click();
	const confirmRemove = page.locator('dialog[open]').last();
	await expect(confirmRemove.getByRole('heading', { name: 'Remove stored key' })).toBeVisible();
	await confirmRemove.getByRole('button', { name: 'Remove stored key' }).click();
	await expect(page.getByRole('status').filter({ hasText: 'Removed stored TMDB configuration.' })).toBeVisible({ timeout: 20_000 });
	await expect(page.locator('dialog[open]')).toHaveCount(0);

	// Restart confirmation, cancel then confirm, and the counter increments.
	await page.getByRole('button', { name: 'Restart plugin' }).click();
	dialog = page.locator('dialog[open]');
	await expect(dialog.getByRole('heading', { name: 'Restart plugin?' })).toBeVisible();
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(page.locator('dialog[open]')).toHaveCount(0);
	await page.getByRole('button', { name: 'Restart plugin' }).click();
	await page.locator('dialog[open]').getByRole('button', { name: 'Restart plugin' }).click();
	await expect(page.getByRole('status').filter({ hasText: 'Restarted TMDB.' })).toBeVisible({ timeout: 20_000 });
	await expect(page.locator('.tfp-tech dt:text-is("Restarts") + dd')).toHaveText('1');

	// Back to the list, then configure the bundled Chapter Segments Provider.
	await page.getByRole('button', { name: 'Back to plugins' }).click();
	await expect(card).toBeVisible();
	const chapterCard = page.locator('[data-tfp-plugin="chapter-segments"]');
	await expect(chapterCard).toBeVisible({ timeout: 15_000 });
	await expect(chapterCard).toHaveAttribute('data-tfp-status', 'ready');
	await chapterCard.locator('[data-tfp-open="chapter-segments"]').click();
	await expect(page.getByRole('heading', { name: 'Chapter Segments Provider' })).toBeVisible();
	await expect(page.locator('.tfp-details-table')).toContainText('Active');
	await expect(page.locator('.tfp-details-table')).toContainText('Tinyfin');
	await expect(page.locator('.tfp-details-table')).toContainText('Bundled');
	await expect(page.getByRole('button', { name: 'Restart plugin' })).toHaveCount(0);
	await page.getByRole('button', { name: 'Settings' }).click();
	dialog = page.locator('dialog[open]');
	await expect(dialog.getByRole('heading', { name: 'Chapter Segments Provider settings' })).toBeVisible();
	await expect(dialog.getByLabel('Intro pattern')).toHaveValue('intro|opening|^OP$');
	await expect(dialog.getByLabel('Outro pattern')).toHaveValue('outro|closing|credits|ending|^ED$');
	await dialog.getByLabel('Intro pattern').fill('Opening');
	await dialog.getByRole('button', { name: 'Save settings' }).click();
	await expect(page.getByRole('status').filter({ hasText: 'Saved Chapter Segments settings.' })).toBeVisible({ timeout: 20_000 });
	await expect(page.locator('dialog[open]')).toHaveCount(0);
	await page.getByRole('button', { name: 'Settings' }).click();
	dialog = page.locator('dialog[open]');
	await expect(dialog.getByLabel('Intro pattern')).toHaveValue('Opening');
	await dialog.getByRole('button', { name: 'Restore defaults' }).click();
	const confirmRestore = page.locator('dialog[open]').last();
	await expect(confirmRestore.getByRole('heading', { name: 'Restore defaults' })).toBeVisible();
	await confirmRestore.getByRole('button', { name: 'Restore defaults' }).click();
	await expect(page.getByRole('status').filter({ hasText: 'Chapter Segments defaults restored.' })).toBeVisible({ timeout: 20_000 });
	await expect(page.locator('dialog[open]')).toHaveCount(0);
	await page.getByRole('button', { name: 'Back to plugins' }).click();
	await expect(card).toBeVisible();
	await page.getByRole('button', { name: 'Upload plugin' }).click();
	dialog = page.locator('dialog[open]');
	await expect(dialog.getByRole('heading', { name: 'Upload plugin' })).toBeVisible();
	await dialog.getByLabel('Plugin id').fill('uploaded-ext');
	await dialog.getByLabel('Display name').fill('Uploaded Extension');
	await dialog.getByLabel('Version').fill('1.0.0');
	await dialog.getByLabel('Developer').fill('E2E');
	await dialog.getByLabel('Description').fill('Uploaded during the e2e test.');
	await dialog.getByLabel('Plugin executable').setInputFiles({
		name: 'uploaded-ext.sh',
		mimeType: 'text/plain',
		buffer: Buffer.from('#!/bin/sh\nexit 1\n'),
	});
	await dialog.getByRole('button', { name: 'Upload and install' }).click();
	await expect(page.getByRole('heading', { name: 'Uploaded Extension' })).toBeVisible({ timeout: 20_000 });
	await expect(page.getByRole('status').filter({ hasText: 'Uploaded Uploaded Extension.' })).toBeVisible();
	await expect(page.locator('.tfp-details-table')).toContainText('Malfunctioned');
	// External plugins can be disabled and enabled from the detail view.
	const enableSwitch = page.getByRole('checkbox', { name: 'Enable plugin' });
	await expect(enableSwitch).toBeChecked();
	await enableSwitch.uncheck();
	await expect(page.getByRole('status').filter({ hasText: 'Updated Uploaded Extension.' })).toBeVisible({ timeout: 20_000 });
	await expect(page.locator('.tfp-details-table')).toContainText('Disabled');
	await page.getByRole('checkbox', { name: 'Enable plugin' }).check();
	await expect(page.locator('.tfp-details-table')).toContainText('Malfunctioned', { timeout: 20_000 });
	await page.getByRole('button', { name: 'Uninstall' }).click();
	await page.locator('dialog[open]').getByRole('button', { name: 'Uninstall' }).click();
	await expect(page.getByRole('status').filter({ hasText: 'Uninstalled Uploaded Extension.' })).toBeVisible({ timeout: 20_000 });
	await expect(page.locator('[data-tfp-plugin="uploaded-ext"]')).toHaveCount(0);

	// Mobile width: no horizontal overflow and content stays usable.
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfp-plugin="tmdb"]')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native plugins: repositories, catalog install, revisions and removal', async ({ page, request }) => {
	const script = Buffer.from('#!/bin/sh\nexit 1\n');
	const checksum = 'sha256:' + crypto.createHash('sha256').update(script).digest('hex');
	let repoURL = '';
	const server = http.createServer((req, res) => {
		if (req.url === '/manifest.json') {
			res.setHeader('Content-Type', 'application/json');
			res.end(JSON.stringify({
				name: 'E2E repository',
				packages: [{
					guid: 'catalog-ext',
					name: 'Catalog Extension',
					owner: 'E2E owner',
					description: 'Installed from the e2e repository.',
					category: 'MoviesAndShows',
					versions: [{
						version: '1.0.0',
						changelog: 'First release from the test repository.',
						timestamp: '2026-12-25T00:00:00Z',
						sourceUrl: repoURL + '/plugin.sh',
						checksum,
					}],
				}],
			}));
			return;
		}
		if (req.url === '/plugin.sh') {
			res.setHeader('Content-Type', 'application/octet-stream');
			res.end(script);
			return;
		}
		res.statusCode = 404;
		res.end('missing');
	});
	await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
	const address = server.address();
	const port = typeof address === 'object' && address ? address.port : 0;
	repoURL = `http://127.0.0.1:${port}`;
	try {
		await openPluginsPage(page, request);

		await page.getByRole('button', { name: 'Manage repositories' }).click();
		let dialog = page.locator('dialog[open]');
		await expect(dialog.getByRole('heading', { name: 'Repositories' })).toBeVisible();
		await dialog.getByLabel('Repository name').fill('E2E repository');
		await dialog.getByLabel('Manifest URL').fill(repoURL + '/manifest.json');
		await dialog.getByRole('button', { name: 'Add repository' }).click();
		await expect(dialog).toContainText(repoURL + '/manifest.json');
		await dialog.getByRole('button', { name: 'Save repositories' }).click();
		await expect(page.getByRole('status').filter({ hasText: 'Saved repositories.' })).toBeVisible({ timeout: 20_000 });

		// Available filter shows the catalog package; detail shows revision history.
		await page.locator('[data-tfp-status-filter="available"]').click();
		const catalogCard = page.locator('[data-tfp-plugin="catalog-ext"]');
		await expect(catalogCard).toBeVisible();
		await expect(catalogCard).toContainText('Available');
		await catalogCard.locator('[data-tfp-open="catalog-ext"]').click();
		await expect(page.getByRole('heading', { name: 'Catalog Extension' })).toBeVisible();
		await page.locator('.tfp-rev summary').click();
		await expect(page.getByText('First release from the test repository.')).toBeVisible();
		await page.locator('[data-tfp-action="install"]').click();
		dialog = page.locator('dialog[open]');
		await expect(dialog.getByRole('heading', { name: 'Install plugin?' })).toBeVisible();
		await expect(dialog).toContainText(repoURL + '/plugin.sh');
		await dialog.getByRole('button', { name: 'Install' }).click();
		await expect(page.getByRole('status').filter({ hasText: 'Installed Catalog Extension.' })).toBeVisible({ timeout: 20_000 });
		await expect(page.locator('.tfp-details-table')).toContainText('Malfunctioned');

		// Uninstall returns to the list where the catalog package is available again.
		await page.getByRole('button', { name: 'Uninstall' }).click();
		await page.locator('dialog[open]').getByRole('button', { name: 'Uninstall' }).click();
		await expect(page.getByRole('status').filter({ hasText: 'Uninstalled Catalog Extension.' })).toBeVisible({ timeout: 20_000 });
		await expect(page.locator('[data-tfp-plugin="catalog-ext"]')).toHaveAttribute('data-tfp-status', 'available');

		// Removing the repository removes the package from the list.
		await page.getByRole('button', { name: 'Manage repositories' }).click();
		dialog = page.locator('dialog[open]');
		await dialog.getByRole('button', { name: 'Remove' }).click();
		await expect(dialog).toContainText('No repositories configured.');
		await dialog.getByRole('button', { name: 'Save repositories' }).click();
		await expect(page.getByRole('status').filter({ hasText: 'Saved repositories.' })).toBeVisible({ timeout: 20_000 });
		await expect(page.locator('[data-tfp-plugin="catalog-ext"]')).toHaveCount(0);
	} finally {
		server.close();
	}
});

test('native plugins: failed, disabled, empty and error states', async ({ page, request }) => {
	await login(page);
	await forwardV1(page, request);
	await injectShell(page, request);

	let mode: 'failed' | 'disabled' | 'empty' | 'error' = 'failed';
	const readyItem = {
		id: 'tmdb', kind: 'metadata', name: 'tmdb', display_name: 'TMDB',
		description: 'Fetch movie, series and episode metadata and artwork from TMDB.',
		developer: 'Tinyfin', category: 'MoviesAndShows', repository: 'Bundled', image_url: '', changelog: '',
		mode: 'subprocess', source: 'bundled', status: 'ready', enabled: true,
		executable: '/opt/tinyfin/plugins/tinyfin-plugin-tmdb', version: '1', protocol: 1,
		restartable: true, toggleable: false, can_uninstall: false, configurable: true,
		restarts: 0, started_at: '2026-12-24T12:00:00Z', installed_at: null, last_error: '',
	};
	await page.route('**/v1/plugins/catalog', (route) => route.fulfill({
		status: 200, contentType: 'application/json', body: JSON.stringify({ items: [], errors: [] }),
	}));
	await page.route('**/v1/plugins', async (route) => {
		if (mode === 'error') {
			await route.fulfill({
				status: 500,
				contentType: 'application/problem+json',
				body: JSON.stringify({ type: 'about:blank', title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'registry unavailable' }),
			});
			return;
		}
		let items: unknown[] = [];
		if (mode === 'failed') {
			items = [{ ...readyItem, status: 'failed', enabled: true, restartable: true, restarts: 2, last_error: 'plugin process exited: missing metadata key' }];
		} else if (mode === 'disabled') {
			items = [{ ...readyItem, mode: 'disabled', source: 'built-in', status: 'disabled', enabled: false, executable: '', version: '', protocol: 0, restartable: false, restarts: 0, last_error: '' }];
		}
		await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items }) });
	});

	await page.goto('/#/configurationpage?name=tinyfin-plugins');
	await expect(page.getByRole('heading', { name: 'Plugins', exact: true })).toBeVisible({ timeout: 15_000 });

	// Failed state: card status uses the reference label, detail shows the error and restart action.
	let card = page.locator('[data-tfp-plugin="tmdb"]');
	await expect(card).toContainText('Malfunctioned');
	await card.locator('[data-tfp-open="tmdb"]').click();
	await expect(page.locator('.tfp-error-box')).toContainText('missing metadata key');
	await expect(page.getByRole('button', { name: 'Restart plugin' })).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
	await page.getByRole('button', { name: 'Back to plugins' }).click();

	// Disabled state: guidance in detail and no restart action.
	mode = 'disabled';
	await page.getByRole('button', { name: 'Refresh' }).click();
	card = page.locator('[data-tfp-plugin="tmdb"]');
	await expect(card).toContainText('Disabled');
	await card.locator('[data-tfp-open="tmdb"]').click();
	await expect(page.locator('.tfp-banner.warning')).toContainText('This plugin is disabled.');
	await expect(page.getByRole('button', { name: 'Restart plugin' })).toHaveCount(0);
	await page.getByRole('button', { name: 'Back to plugins' }).click();

	// Empty state.
	mode = 'empty';
	await page.getByRole('button', { name: 'Refresh' }).click();
	await expect(page.locator('.tfp-state')).toContainText('No plugins available');
	await expect(page.locator('[data-tfp-plugin]')).toHaveCount(0);

	// Error state: a single alert and no duplicated empty card.
	mode = 'error';
	await page.getByRole('button', { name: 'Refresh' }).click();
	await expect(page.getByRole('alert')).toContainText('registry unavailable');
	await expect(page.locator('.tfp-state')).toHaveCount(0);
	await expect(page.getByRole('button', { name: 'Refresh' })).toBeEnabled();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});
