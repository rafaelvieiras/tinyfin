import { test, expect } from '@playwright/test';
import { login, TINYFIN_URL } from './fixtures';

test.setTimeout(120_000);

// Native metadata plugins page and shell link (docs/19-plugins-registry.md)
// driven against a real unmodified jellyfin-web build and the real TMDB
// plugin subprocess started by e2e/run-server.sh.

async function forwardV1(page: import('@playwright/test').Page, request: import('@playwright/test').APIRequestContext) {
	await page.route('**/v1/**', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		const headers: Record<string, string> = {};
		const authorization = req.headers()['authorization'];
		const contentType = req.headers()['content-type'];
		if (authorization) headers['Authorization'] = authorization;
		if (contentType) headers['Content-Type'] = contentType;
		const response = await request.fetch(TINYFIN_URL + url.pathname + url.search, {
			method: req.method(),
			headers,
			data: req.postData() ?? undefined,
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

test('native plugins: drawer link, running TMDB plugin and confirmed restart', async ({ page, request }) => {
	await login(page);
	await forwardV1(page, request);
	await injectShell(page, request);

	await page.goto('/#/dashboard');
	const drawerGroup = page.locator('[data-tinyfin-drawer]');
	await expect(drawerGroup).toBeVisible({ timeout: 15_000 });
	await expect(drawerGroup.getByRole('link', { name: 'API keys' })).toBeVisible();
	const pluginsLink = drawerGroup.getByRole('link', { name: 'Plugins' });
	await expect(pluginsLink).toBeVisible();
	await pluginsLink.click();

	await expect(page).toHaveURL(/configurationpage\?name=tinyfin-plugins/);
	await expect(page.getByRole('heading', { name: 'Plugins', exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(pluginsLink).toHaveAttribute('aria-current', 'page');
	const card = page.locator('[data-tfp-plugin="tmdb"]');
	await expect(card).toBeVisible({ timeout: 15_000 });
	await expect(card.locator('[data-tfp-status="ready"]')).toHaveText('Ready');
	await expect(card).toContainText('subprocess');
	await expect(card).toContainText('configured');
	await expect(card).toContainText('tinyfin-plugin-tmdb');
	await expect(page.locator('.tfp-wrap')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

	// Open the confirmation dialog and cancel first.
	await card.getByRole('button', { name: 'Restart plugin' }).click();
	const dialog = page.locator('dialog[open]');
	await expect(dialog).toBeVisible();
	await expect(dialog.getByRole('heading', { name: 'Restart plugin?' })).toBeVisible();
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(page.locator('dialog[open]')).toHaveCount(0);

	// Confirm the restart; the page reports success and the card stays ready.
	const restartsValue = card.locator('dt:text-is("Restarts") + dd');
	const before = Number(await restartsValue.textContent());
	await card.getByRole('button', { name: 'Restart plugin' }).click();
	await page.locator('[data-tfp-action="confirm-restart"]').click();
	await expect(page.getByRole('status').filter({ hasText: 'Restarted TMDB.' })).toBeVisible({ timeout: 20_000 });
	await expect(card.locator('[data-tfp-status="ready"]')).toHaveText('Ready');
	await expect(card.locator('dt:text-is("Restarts") + dd')).toHaveText(String(before + 1));

	// Mobile width: no horizontal overflow, and the same content stays usable.
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(card).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native plugins: failed, disabled, empty and error states', async ({ page, request }) => {
	await login(page);
	await forwardV1(page, request);
	await injectShell(page, request);

	let mode: 'failed' | 'disabled' | 'empty' | 'error' = 'failed';
	const readyItem = {
		id: 'tmdb', kind: 'metadata', name: 'tmdb', display_name: 'TMDB',
		description: 'Fetch movie, series and episode metadata and artwork from TMDB.',
		mode: 'subprocess', source: 'configured', status: 'ready',
		executable: '/opt/tinyfin/plugins/tinyfin-plugin-tmdb', version: '1', protocol: 1,
		restartable: true, restarts: 0, started_at: '2026-12-24T12:00:00Z', last_error: '',
	};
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
			items = [{ ...readyItem, status: 'failed', restartable: true, restarts: 2, last_error: 'plugin process exited: missing metadata key' }];
		} else if (mode === 'disabled') {
			items = [{ ...readyItem, mode: 'disabled', source: 'built-in', status: 'disabled', executable: '', version: '', protocol: 0, restartable: false, restarts: 0, last_error: '' }];
		}
		await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items }) });
	});

	await page.goto('/#/configurationpage?name=tinyfin-plugins');
	const heading = page.getByRole('heading', { name: 'Plugins', exact: true });
	await expect(heading).toBeVisible({ timeout: 15_000 });

	// Failed state: error box, restart action and no overflow.
	let card = page.locator('[data-tfp-plugin="tmdb"]');
	await expect(card.locator('[data-tfp-status="failed"]')).toHaveText('Failed');
	await expect(card.getByRole('alert')).toContainText('missing metadata key');
	await expect(card.getByRole('button', { name: 'Restart plugin' })).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

	// Disabled state: guidance callout and no restart button.
	mode = 'disabled';
	await page.getByRole('button', { name: 'Refresh' }).click();
	card = page.locator('[data-tfp-plugin="tmdb"]');
	await expect(card.locator('[data-tfp-status="disabled"]')).toHaveText('Disabled');
	await expect(card).toContainText('TINYFIN_METADATA_PLUGIN');
	await expect(card).toContainText('TINYFIN_TMDB_API_KEY');
	await expect(card.getByRole('button', { name: 'Restart plugin' })).toHaveCount(0);

	// Empty state.
	mode = 'empty';
	await page.getByRole('button', { name: 'Refresh' }).click();
	await expect(page.locator('.tfp-state')).toContainText('No plugins registered');
	await expect(page.locator('[data-tfp-plugin]')).toHaveCount(0);

	// Error state: alert + retry state.
	mode = 'error';
	await page.getByRole('button', { name: 'Refresh' }).click();
	await expect(page.getByRole('alert')).toContainText('registry unavailable');
	await expect(page.locator('.tfp-state')).toContainText('Could not load plugins');
	await expect(page.getByRole('button', { name: 'Refresh' })).toBeEnabled();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});
