import { test, expect } from '@playwright/test';
import { login, TINYFIN_URL } from './fixtures';

test.setTimeout(120_000);

// Native /v1 keys page and dashboard shell (docs/17-native-api.md) driven
// against a real unmodified jellyfin-web build.
//
// Two harness shims exist only because this suite serves jellyfin-web from
// its own webpack dev server (port 8080) while Tinyfin answers on 8096:
//   - the production server injects /web/tinyfin/shell.js into the index.html
//     it serves; the dev server does not, so the test loads the same script
//     from Tinyfin explicitly (the server-side injection is covered by
//     cmd/tinyfin/native_integration_test.go);
//   - the page calls /v1 same-origin, so /v1 requests from 8080 are forwarded
//     to Tinyfin (in production both are the same origin).
test('native API keys: drawer group, warning, create, show-once, use and revoke', async ({ page, request }) => {
	await login(page);

	// Forward /v1 requests from the dev-server origin to the Tinyfin server
	// and load the shell script the production index.html would carry.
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
	const shellResponse = await request.get(`${TINYFIN_URL}/web/tinyfin/shell.js`);
	expect(shellResponse.status()).toBe(200);
	await page.addScriptTag({ type: 'module', content: await shellResponse.text() });

	// Dashboard layout: the injected Tinyfin group sits below the server
	// branding and before the stock Server group, with Advanced -> API keys.
	await page.goto('/#/dashboard');
	const drawerGroup = page.locator('[data-tinyfin-drawer]');
	await expect(drawerGroup).toBeVisible({ timeout: 15_000 });
	await expect(drawerGroup).toContainText('Tinyfin');
	await expect(drawerGroup).toContainText('Advanced');
	await expect(drawerGroup.getByRole('button', { name: 'Advanced' })).toHaveAttribute('aria-expanded', 'true');
	await expect(drawerGroup.getByRole('link', { name: 'API keys' })).toBeVisible();
	expect(await drawerGroup.evaluate((node) => {
		const prev = node.previousElementSibling;
		const next = node.nextElementSibling;
		return Boolean(prev && prev.tagName === 'UL' && next && next.classList.contains('MuiList-subheader'));
	})).toBe(true);

	// The stock keys page carries the warning and links to the native page.
	await page.goto('/#/dashboard/keys');
	await expect(page.locator('[data-tinyfin-warning]')).toBeVisible({ timeout: 15_000 });
	await page.locator('[data-tinyfin-warning] a').click();
	await expect(page).toHaveURL(/configurationpage\?name=tinyfin-keys/);
	await expect(page.getByRole('heading', { name: 'API keys' })).toBeVisible({ timeout: 15_000 });

	// The keys page renders its header and an overflow-free layout at the
	// desktop viewport before the dialog opens.
	await expect(page.locator('.tfk-wrap')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

	// Create a key limited to catalog:read; the secret is shown once.
	await page.getByRole('button', { name: 'Create key' }).click();
	await page.locator('[data-tfk-field="name"]').fill('e2e-key');
	await page.locator('[data-tfk-scope="catalog:read"]').check();
	await page.getByRole('button', { name: 'Create', exact: true }).click();
	const secretInput = page.locator('[data-tfk-field="secret"]');
	await expect(secretInput).toBeVisible();
	const secret = await secretInput.inputValue();
	expect(secret.startsWith('tfk_')).toBeTruthy();
	expect(secret.length).toBe(47);
	await expect(page.getByRole('button', { name: 'Copy' })).toBeVisible();
	await page.locator('dialog[open]').getByRole('button', { name: 'Close' }).click();

	const row = page.locator('tr[data-tfk-key]', { hasText: 'e2e-key' });
	await expect(row).toBeVisible();
	await expect(row).toContainText('active');

	// The key works on a compatibility read (200) and is refused on a write
	// it has no scope for (403, no body).
	const compatAuth = `MediaBrowser Client="e2e", Device="test", DeviceId="e2e-native", Version="1", Token="${secret}"`;
	const allowed = await request.get(`${TINYFIN_URL}/UserViews`, {
		headers: { Authorization: compatAuth },
	});
	expect(allowed.status()).toBe(200);
	const denied = await request.post(`${TINYFIN_URL}/Library/Refresh`, {
		headers: { Authorization: compatAuth },
	});
	expect(denied.status()).toBe(403);
	expect(await denied.text()).toBe('');

	// Revoke through the page; the status becomes revoked and the key is 401
	// on both surfaces.
	await row.getByRole('button', { name: 'Revoke' }).click();
	await page.getByRole('button', { name: 'Revoke key' }).click();
	await expect(row).toContainText('revoked');
	const afterCompat = await request.get(`${TINYFIN_URL}/UserViews`, {
		headers: { Authorization: compatAuth },
	});
	expect(afterCompat.status()).toBe(401);
	const afterNative = await request.get(`${TINYFIN_URL}/v1/me`, {
		headers: { Authorization: `Bearer ${secret}` },
	});
	expect(afterNative.status()).toBe(401);
});
