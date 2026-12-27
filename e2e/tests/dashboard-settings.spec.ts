import { test, expect, type APIRequestContext } from '@playwright/test';
import { login, PASSWORD, USERNAME, TINYFIN_URL } from './fixtures';

// Every stock settings screen the dashboard saves (docs/11): each save is
// driven through the real jellyfin-web form, then read back from the API it
// posts to, so a form that sends a type the server refuses (the encoding
// page's numeric strings, issue #85 follow-up) fails here instead of looking
// fine because the page merely rendered.
async function apiToken(request: APIRequestContext) {
	const response = await request.post(`${TINYFIN_URL}/Users/AuthenticateByName`, {
		headers: { Authorization: 'MediaBrowser Client="e2e", Device="dashboard-settings", DeviceId="e2e-dashboard-settings", Version="1.0"' },
		data: { Username: USERNAME, Pw: PASSWORD },
	});
	expect(response.status()).toBe(200);
	return (await response.json()).AccessToken as string;
}

async function api(request: APIRequestContext, token: string, method: string, path: string, data?: unknown) {
	const response = await request.fetch(`${TINYFIN_URL}${path}`, {
		method,
		headers: { Authorization: `MediaBrowser Token="${token}"`, 'Content-Type': 'application/json' },
		data: data === undefined ? undefined : JSON.stringify(data),
	});
	return { status: response.status(), body: await response.text() };
}

async function readJson(request: APIRequestContext, token: string, path: string) {
	const r = await api(request, token, 'GET', path);
	expect(r.status, `GET ${path}`).toBe(200);
	return JSON.parse(r.body);
}

async function postOk(request: APIRequestContext, token: string, path: string, data: unknown) {
	expect((await api(request, token, 'POST', path, data)).status, `POST ${path}`).toBe(204);
}

async function clickSave(page: import('@playwright/test').Page) {
	await page.getByRole('button', { name: 'Save', exact: true }).click();
	const gotIt = page.getByRole('button', { name: 'Got It', exact: true });
	if (await gotIt.isVisible().catch(() => false)) await gotIt.click();
	await expect(page.getByRole('alert')).toContainText('Settings saved.', { timeout: 15_000 });
}

test.setTimeout(180_000);

test('stock dashboard settings screens save through their forms', async ({ page, request }) => {
	const token = await apiToken(request);
	const failed: string[] = [];
	page.on('response', (response) => {
		const method = response.request().method();
		if (response.url().includes('127.0.0.1:8096') && ['POST', 'PUT', 'PATCH'].includes(method) && response.status() >= 400) {
			failed.push(`${response.status()} ${method} ${response.url().replace(TINYFIN_URL, '')}`);
		}
	});
	await login(page);

	// General settings: two numeric inputs parsed from an HTML form.
	const generalBefore = await readJson(request, token, '/System/Configuration');
	try {
		await page.goto('/#/dashboard/settings');
		await expect(page.getByRole('heading', { name: 'Settings', exact: true })).toBeVisible({ timeout: 30_000 });
		await page.locator('input[name="LibraryScanFanoutConcurrency"]').fill('2');
		await page.locator('input[name="ParallelImageEncodingLimit"]').fill('1');
		await clickSave(page);
		const after = await readJson(request, token, '/System/Configuration');
		expect(after.LibraryScanFanoutConcurrency).toBe(2);
		expect(after.ParallelImageEncodingLimit).toBe(1);
	} finally {
		await postOk(request, token, '/System/Configuration', generalBefore);
	}

	// Branding: textareas saved as the named branding document.
	const brandingBefore = await readJson(request, token, '/System/Configuration/branding');
	try {
		await page.goto('/#/dashboard/branding');
		await expect(page.getByRole('heading', { name: 'Branding', exact: true })).toBeVisible({ timeout: 30_000 });
		await page.locator('textarea[name="LoginDisclaimer"]').fill('Dashboard settings test');
		await page.getByRole('button', { name: 'Save', exact: true }).click();
		await expect(page.getByText('Settings saved.', { exact: false })).toBeVisible({ timeout: 15_000 });
		const after = await readJson(request, token, '/System/Configuration/branding');
		expect(after.LoginDisclaimer).toBe('Dashboard settings test');
	} finally {
		await postOk(request, token, '/System/Configuration/branding', brandingBefore);
	}

	// Display: checkboxes in both the server document and the metadata section.
	const displayBefore = await readJson(request, token, '/System/Configuration');
	const metadataBefore = await readJson(request, token, '/System/Configuration/metadata');
	try {
		await page.goto('/#/dashboard/libraries/display');
		await expect(page.getByRole('heading', { name: 'Display', exact: true })).toBeVisible({ timeout: 30_000 });
		await page.locator('input[name="DisplaySpecialsWithinSeasons"]').click();
		await clickSave(page);
		const after = await readJson(request, token, '/System/Configuration');
		expect(after.DisplaySpecialsWithinSeasons).toBe(!displayBefore.DisplaySpecialsWithinSeasons);
	} finally {
		await postOk(request, token, '/System/Configuration', displayBefore);
		await postOk(request, token, '/System/Configuration/metadata', metadataBefore);
	}

	// Library metadata: numeric chapter duration and selects.
	const libraryMetadataBefore = await readJson(request, token, '/System/Configuration');
	try {
		await page.goto('/#/dashboard/libraries/metadata');
		await expect(page.locator('input[name="DummyChapterDuration"]')).toBeVisible({ timeout: 30_000 });
		await page.locator('input[name="DummyChapterDuration"]').fill('42');
		await clickSave(page);
		const after = await readJson(request, token, '/System/Configuration');
		expect(after.DummyChapterDuration).toBe(42);
	} finally {
		await postOk(request, token, '/System/Configuration', libraryMetadataBefore);
	}

	// NFO: named section behind the confirmation dialog.
	const nfoBefore = await readJson(request, token, '/System/Configuration/xbmcmetadata');
	try {
		await page.goto('/#/dashboard/libraries/nfo');
		await expect(page.getByRole('heading', { name: 'NFO Settings', exact: true })).toBeVisible({ timeout: 30_000 });
		await page.locator('input[name="SaveImagePathsInNfo"]').click();
		await clickSave(page);
		const after = await readJson(request, token, '/System/Configuration/xbmcmetadata');
		expect(after.SaveImagePathsInNfo).toBe(!nfoBefore.SaveImagePathsInNfo);
	} finally {
		await postOk(request, token, '/System/Configuration/xbmcmetadata', nfoBefore);
	}

	// Networking: numeric ports and a boolean, parsed from the form.
	const networkBefore = await readJson(request, token, '/System/Configuration/network');
	try {
		await page.goto('/#/dashboard/networking');
		await expect(page.getByRole('heading', { name: 'Networking', exact: true })).toBeVisible({ timeout: 30_000 });
		await page.locator('input[name="InternalHttpsPort"]').fill('8921');
		await page.locator('input[name="EnableIPv6"]').click();
		await clickSave(page);
		const after = await readJson(request, token, '/System/Configuration/network');
		expect(after.InternalHttpsPort).toBe(8921);
		expect(after.EnableIPv6).toBe(!networkBefore.EnableIPv6);
	} finally {
		await postOk(request, token, '/System/Configuration/network', networkBefore);
	}

	// Resume: five numeric members of the server document.
	const resumeBefore = await readJson(request, token, '/System/Configuration');
	try {
		await page.goto('/#/dashboard/playback/resume');
		await expect(page.getByRole('heading', { name: 'Resume', exact: true })).toBeVisible({ timeout: 30_000 });
		await page.locator('input[name="MinResumePercentage"]').fill('7');
		await page.locator('input[name="MaxResumePercentage"]').fill('95');
		await page.locator('input[name="MinResumeDuration"]').fill('310');
		await clickSave(page);
		const after = await readJson(request, token, '/System/Configuration');
		expect(after.MinResumePct).toBe(7);
		expect(after.MaxResumePct).toBe(95);
		expect(after.MinResumeDurationSeconds).toBe(310);
	} finally {
		await postOk(request, token, '/System/Configuration', resumeBefore);
	}

	// Streaming: a decimal bitrate limit converted to bits per second.
	const streamingBefore = await readJson(request, token, '/System/Configuration');
	try {
		await page.goto('/#/dashboard/playback/streaming');
		await expect(page.getByRole('heading', { name: 'Streaming', exact: true })).toBeVisible({ timeout: 30_000 });
		await page.locator('input[name="StreamingBitrateLimit"]').fill('12.5');
		await clickSave(page);
		const after = await readJson(request, token, '/System/Configuration');
		expect(after.RemoteClientBitrateLimit).toBe(12500000);
	} finally {
		await postOk(request, token, '/System/Configuration', streamingBefore);
	}

	// Trickplay: its nested numeric and list members.
	const trickplayBefore = await readJson(request, token, '/System/Configuration');
	try {
		await page.goto('/#/dashboard/playback/trickplay');
		await expect(page.getByRole('heading', { name: 'Trickplay', exact: true })).toBeVisible({ timeout: 30_000 });
		await page.locator('input[name="ImageInterval"]').fill('11000');
		await page.locator('input[name="WidthResolutions"]').fill('320,640');
		await page.locator('input[name="TileWidth"]').fill('12');
		await clickSave(page);
		const after = await readJson(request, token, '/System/Configuration');
		expect(after.TrickplayOptions.Interval).toBe(11000);
		expect(after.TrickplayOptions.WidthResolutions).toEqual([320, 640]);
		expect(after.TrickplayOptions.TileWidth).toBe(12);
	} finally {
		await postOk(request, token, '/System/Configuration', trickplayBefore);
	}

	// Logs: a numeric slow-response threshold.
	const logsBefore = await readJson(request, token, '/System/Configuration');
	try {
		await page.goto('/#/dashboard/logs');
		await expect(page.getByRole('heading', { name: 'Logs', exact: true })).toBeVisible({ timeout: 30_000 });
		await page.locator('input[name="SlowResponseTime"]').fill('650');
		await clickSave(page);
		const after = await readJson(request, token, '/System/Configuration');
		expect(after.SlowResponseThresholdMs).toBe(650);
	} finally {
		await postOk(request, token, '/System/Configuration', logsBefore);
	}

	expect(failed).toEqual([]);
});
