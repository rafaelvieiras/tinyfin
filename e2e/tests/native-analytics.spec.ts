import { test, expect } from '@playwright/test';
import { login, TINYFIN_URL } from './fixtures';
import { expectNoOverflow, injectShell, json, openAnalyticsPage } from './analytics-helpers';

test.setTimeout(120_000);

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
			failOnStatusCode: false,
		});
		await route.fulfill({
			status: response.status(),
			contentType: response.headers()['content-type'],
			body: await response.body(),
		});
	});
}

test('native analytics overview: real server summary, three-level drawer and mobile layout', async ({ page, request }) => {
	await login(page);
	await forwardV1(page, request);
	await injectShell(page, request);
	await openAnalyticsPage(page, 'Overview', 'tinyfin-analytics', 'Analytics');

	await expect(page.locator('.tfa-wrap')).toBeVisible();
	await expect(page.locator('[data-tfa-in-memory]')).toContainText('in memory');
	await expect(page.locator('[data-tfa-in-memory]')).toContainText('resets when the server restarts');
	await expect(page.locator('[data-tfa-auto-status]')).toHaveText('Auto-refresh off');
	await expect(page.locator('[data-tfa-auto-interval]')).toBeDisabled();
	await page.locator('[data-tfa-auto-refresh]').check();
	await expect(page.locator('[data-tfa-auto-status]')).toContainText('every 10 s');
	await page.locator('[data-tfa-auto-refresh]').uncheck();
	await expect(page.locator('[data-tfa-auto-status]')).toHaveText('Auto-refresh off');
	await expect(page.locator('[data-tfa-updated]')).not.toHaveText('Never', { timeout: 15_000 });

	// The e2eseed server has one movie library/item and no playback history.
	await expect(page.locator('[data-tfa-metric="items"]')).toHaveText('1', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-metric="stale-items"]')).toHaveText('1');
	await expect(page.locator('[data-tfa-metric="active-streams"]')).toHaveText('0');
	await expect(page.locator('[data-tfa-metric="total-bytes"]')).not.toHaveText('—');
	await expect(page.locator('[data-tfa-activity]')).toContainText('No playback activity in this range');

	// The condensed Overview keeps only the quick-read sections and links out.
	await expect(page.locator('[data-tfa-section="content"]')).toHaveCount(0);
	await expect(page.locator('[data-tfa-section="insights"]')).toHaveCount(0);
	await expect(page.locator('[data-tfa-section="storage"]')).toHaveCount(0);
	await expect(page.locator('[data-tfa-section="activity"]')).toHaveCount(0);
	await expect(page.locator('[data-tfa-section="stale"]')).toHaveCount(0);
	await expect(page.locator('[data-tfa-overview-link="playback"]')).toHaveAttribute('href', '#/configurationpage?name=tinyfin-playback');
	await expect(page.locator('[data-tfa-overview-link="content"]')).toHaveAttribute('href', '#/configurationpage?name=tinyfin-content');
	await expect(page.locator('[data-tfa-overview-link="storage"]')).toHaveAttribute('href', '#/configurationpage?name=tinyfin-storage');
	await expect(page.locator('[data-tfa-overview-link="transcoding"]')).toHaveAttribute('href', '#/configurationpage?name=tinyfin-transcoding');
	await expect(page.locator('[data-tfa-overview-link="performance"]')).toHaveAttribute('href', '#/configurationpage?name=tinyfin-performance');
	await expect(page.locator('[data-tfa-overview-value="playback"]')).toContainText('1 stale item(s)');
	await expect(page.locator('[data-tfa-overview-value="content"]')).toContainText('1 item(s)');
	await expect(page.locator('[data-tfa-overview-value="storage"]')).toContainText('1 library(ies)');
	await expect(page.locator('[data-tfa-overview-value="storage"]')).not.toHaveText('Unavailable');

	// Collapsing and reopening the Analytics group keeps the three-menu-level structure.
	const drawer = page.locator('[data-tinyfin-drawer]');
	await drawer.getByRole('button', { name: 'Analytics' }).click();
	await expect(drawer.getByRole('button', { name: 'Analytics' })).toHaveAttribute('aria-expanded', 'false');
	await expect(drawer.getByRole('link', { name: 'Overview', exact: true })).toBeHidden();
	await drawer.getByRole('button', { name: 'Analytics' }).click();
	await expect(drawer.getByRole('link', { name: 'Overview', exact: true })).toBeVisible();

	// A glance link navigates to the focused Content page.
	await page.locator('[data-tfa-overview-link="content"]').click();
	await expect(page).toHaveURL(/configurationpage\?name=tinyfin-content/);
	await expect(page.getByRole('heading', { name: 'Content', level: 1, exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(drawer.getByRole('link', { name: 'Content', exact: true })).toHaveAttribute('aria-current', 'page');

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-section="content"]')).toBeVisible();
	await expectNoOverflow(page);
});

test('native analytics overview: populated metrics, filters, glance links, retry and forbidden states', async ({ page, request }) => {
	await login(page);
	const requests: string[] = [];
	const authHeaders: string[] = [];
	const now = '2026-12-28T12:00:00Z';
	const longLibrary = 'A very long library display name used to check wrapping on narrow screens without overflow';
	const overview = {
		generated_at: now,
		range: { key: '24h', from: '2026-12-27T12:00:00Z', to: now },
		sessions: 4, active_streams: 2, plays: 6, active_users: 3,
		libraries: 2, items: 12, movies: 4, series: 2, episodes: 6, audio: 0,
		total_bytes: 5 * 1024 * 1024, watched_items: 5, stale_items: 7, stale_days: 30,
		transcode: { workers: 2, running: 1, starting: 0, queued: 2, finished_held: 1, failed: 1, rejected: 2 },
		activity: [
			{ period: '2026-12-28T10:00Z', plays: 3, active_users: 2 },
			{ period: '2026-12-28T11:00Z', plays: 3, active_users: 1 },
		],
		warnings: [
			{ code: 'transcode_queue_waiting', severity: 'info', message: '2 transcode request(s) waiting in the admission queue with a deliberately long explanatory message that wraps cleanly on narrow mobile layouts.' },
			{ code: 'transcode_failures', severity: 'warning', message: '1 transcode failure(s) and 2 rejection(s) since server start.' },
		],
	};
	const storage = {
		generated_at: now, total_bytes: 5 * 1024 * 1024, items: 12,
		libraries: [
			{ id: 'lib-1', name: 'Movies', collection_type: 'movies', items: 4, movies: 4, series: 0, episodes: 0, audio: 0, total_bytes: 4 * 1024 * 1024, watched_items: 2 },
			{ id: 'lib-2', name: longLibrary, collection_type: 'tvshows', items: 8, movies: 0, series: 2, episodes: 6, audio: 0, total_bytes: 1024 * 1024, watched_items: 3 },
		],
		largest: null, smallest: null,
	};
	let overviewFail = false;
	let forbidden = false;
	await page.route('**/v1/**', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		const path = url.pathname;
		requests.push(path + url.search);
		authHeaders.push(req.headers()['authorization'] || '');
		if (forbidden) return json(route, 403, { type: 'about:blank', title: 'Forbidden', status: 403, code: 'scope_not_grantable', detail: 'missing scope: system:read' });
		if (path === '/v1/analytics/overview') {
			if (overviewFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'overview unavailable' });
			return json(route, 200, overview);
		}
		if (path === '/v1/analytics/storage') return json(route, 200, storage);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await injectShell(page, request);
	await openAnalyticsPage(page, 'Overview', 'tinyfin-analytics', 'Analytics');

	await expect(page.locator('[data-tfa-metric="active-streams"]')).toHaveText('2', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-metric="sessions"]')).toHaveText('4');
	await expect(page.locator('[data-tfa-metric="plays"]')).toHaveText('6');
	await expect(page.locator('[data-tfa-metric="watched-items"]')).toHaveText('5');
	await expect(page.locator('[data-tfa-metric="stale-items"]')).toHaveText('7');
	await expect(page.locator('[data-tfa-metric="transcode-running"]')).toHaveText('1');
	await expect(page.locator('[data-tfa-metric="transcode-queued"]')).toHaveText('2');
	await expect(page.locator('[data-tfa-warnings]')).toContainText('transcode_queue_waiting');
	await expect(page.locator('[data-tfa-warnings]')).toContainText('transcode_failures');
	await expect(page.locator('[data-tfa-activity] svg')).toBeVisible();
	expect(await page.locator('[data-tfa-activity] rect[data-tfa-chart-index]').count()).toBe(2);

	await expect(page.locator('[data-tfa-overview-value="playback"]')).toHaveText('4 session(s) · 6 play(s) · 3 active user(s) · 7 stale item(s)');
	await expect(page.locator('[data-tfa-overview-value="content"]')).toHaveText('12 item(s) · 4 movie(s) · 2 series · 6 episode(s) · 0 audio');
	await expect(page.locator('[data-tfa-overview-value="storage"]')).toHaveText('5 MiB across 2 library(ies)');
	await expect(page.locator('[data-tfa-overview-value="transcoding"]')).toHaveText('1 running · 2 queued · 2 worker(s) · 1 failed · 2 rejected');
	await expect(page.locator('[data-tfa-overview-value="performance"]')).toHaveText('2 active stream(s) · 4 session(s)');

	// Filters are sent to the shared overview endpoint.
	await page.locator('[data-tfa-range]').selectOption('7d');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/overview?') && r.includes('range=7d'))).toBe(true);
	await expect.poll(() => page.locator('[data-tfa-library] option').count()).toBeGreaterThan(1);
	await page.locator('[data-tfa-library]').selectOption('lib-2');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/overview?') && r.includes('library=lib-2'))).toBe(true);
	await page.locator('[data-tfa-library]').selectOption('');

	// Partial failure shows only the Overview error box and keeps Retry working.
	overviewFail = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const overviewError = page.locator('[data-tfa-error="overview"]');
	await expect(overviewError).toBeVisible({ timeout: 15_000 });
	await expect(overviewError).toContainText('overview unavailable');
	await expect(page.locator('[data-tfa-metric="items"]')).toHaveText('—');
	await expect(page.locator('[data-tfa-overview-value="playback"]')).toHaveText('Unavailable');
	overviewFail = false;
	await overviewError.getByRole('button', { name: 'Retry' }).click();
	await expect(overviewError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-metric="items"]')).toHaveText('12');

	forbidden = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const forbiddenBanner = page.locator('[data-tfa-forbidden]');
	await expect(forbiddenBanner).toBeVisible({ timeout: 15_000 });
	await expect(forbiddenBanner).toContainText('system:read');
	await expect(page.locator('[data-tfa-error="overview"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-overview-value="content"]')).toHaveText('Unavailable');

	for (const header of authHeaders) {
		expect(header).toContain('MediaBrowser');
		expect(header).toContain('Token="');
	}
	for (const requested of requests) {
		expect(requested).not.toMatch(/token|api_key|apikey/i);
	}

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-forbidden]')).toBeVisible();
	await expectNoOverflow(page);
});

test('native analytics overview: empty state hides warnings and shows zero summaries', async ({ page, request }) => {
	await login(page);
	const now = '2026-12-28T12:00:00Z';
	const overview = {
		generated_at: now,
		range: { key: '24h', from: '2026-12-27T12:00:00Z', to: now },
		sessions: 0, active_streams: 0, plays: 0, active_users: 0,
		libraries: 0, items: 0, movies: 0, series: 0, episodes: 0, audio: 0,
		total_bytes: 0, watched_items: 0, stale_items: 0, stale_days: 30,
		transcode: { workers: 0, running: 0, starting: 0, queued: 0, finished_held: 0, failed: 0, rejected: 0 },
		activity: [], warnings: [],
	};
	const storage = { generated_at: now, total_bytes: 0, items: 0, libraries: [], largest: null, smallest: null };
	await page.route('**/v1/**', async (route) => {
		const path = new URL(route.request().url()).pathname;
		if (path === '/v1/analytics/overview') return json(route, 200, overview);
		if (path === '/v1/analytics/storage') return json(route, 200, storage);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await injectShell(page, request);
	await openAnalyticsPage(page, 'Overview', 'tinyfin-analytics', 'Analytics');

	await expect(page.locator('[data-tfa-metric="items"]')).toHaveText('0', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-warnings]')).toBeHidden();
	await expect(page.locator('[data-tfa-activity]')).toContainText('No playback activity in this range.');
	await expect(page.locator('[data-tfa-overview-value="playback"]')).toHaveText('0 session(s) · 0 play(s) · 0 active user(s) · 0 stale item(s)');
	await expect(page.locator('[data-tfa-overview-value="content"]')).toHaveText('0 item(s) · 0 movie(s) · 0 series · 0 episode(s) · 0 audio');
	await expect(page.locator('[data-tfa-overview-value="storage"]')).toHaveText('0 B across 0 library(ies)');
	await expect(page.locator('[data-tfa-overview-value="transcoding"]')).toHaveText('0 running · 0 queued · 0 worker(s) · 0 failed · 0 rejected');
	await expect(page.locator('[data-tfa-overview-value="performance"]')).toHaveText('0 active stream(s) · 0 session(s)');

	await page.setViewportSize({ width: 390, height: 844 });
	await expectNoOverflow(page);
});

test('native analytics overview: sign-in state without stored session token', async ({ page, request }) => {
	await login(page);
	await injectShell(page, request);
	await page.goto('/#/dashboard');
	await expect(page.locator('[data-tinyfin-drawer]')).toBeVisible({ timeout: 15_000 });
	await page.evaluate(() => {
		const original = Storage.prototype.getItem;
		Storage.prototype.getItem = function (key: string) {
			if (key === 'jellyfin_credentials') return null;
			return original.call(this, key);
		};
		window.location.hash = '#/configurationpage?name=tinyfin-analytics';
	});
	await expect(page.getByRole('heading', { name: 'Analytics', level: 1, exact: true })).toBeVisible({ timeout: 15_000 });
	const signIn = page.locator('[data-tfa-state="sign-in"]');
	await expect(signIn).toBeVisible();
	await expect(signIn).toContainText('Sign in to view analytics');
	await expect(page.locator('[data-tfa-content]')).toBeHidden();
	await expect(page.locator('[data-tfa-action="refresh"]')).toBeDisabled();
});
