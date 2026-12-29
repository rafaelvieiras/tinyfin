import fs from 'node:fs/promises';
import { test, expect } from '@playwright/test';
import { login, TINYFIN_URL } from './fixtures';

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

async function injectShell(page: import('@playwright/test').Page, request: import('@playwright/test').APIRequestContext) {
	const shellResponse = await request.get(`${TINYFIN_URL}/web/tinyfin/shell.js`);
	expect(shellResponse.status()).toBe(200);
	await page.addScriptTag({ type: 'module', content: await shellResponse.text() });
}

function json(route: import('@playwright/test').Route, status: number, body: unknown) {
	return route.fulfill({
		status,
		contentType: status >= 400 ? 'application/problem+json' : 'application/json',
		body: JSON.stringify(body),
	});
}

async function openOverviewFromDrawer(page: import('@playwright/test').Page) {
	await page.goto('/#/dashboard');
	const drawer = page.locator('[data-tinyfin-drawer]');
	await expect(drawer).toBeVisible({ timeout: 15_000 });
	await expect(drawer.getByRole('button', { name: 'Analytics' })).toHaveAttribute('aria-expanded', 'true');
	await expect(drawer.getByRole('button', { name: 'Advanced' })).toHaveAttribute('aria-expanded', 'true');
	await expect(drawer.getByRole('link', { name: 'API keys' })).toBeVisible();
	await expect(drawer.getByRole('link', { name: 'Plugins' })).toBeVisible();
	await expect(drawer.getByRole('link', { name: 'Transcoding' })).toBeVisible();
	const overview = drawer.getByRole('link', { name: 'Overview' });
	await expect(overview).toBeVisible();
	await overview.click();
	await expect(page).toHaveURL(/configurationpage\?name=tinyfin-analytics/);
	await expect(page.getByRole('heading', { name: 'Analytics', level: 1, exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(overview).toHaveAttribute('aria-current', 'page');
	return overview;
}

test('native analytics overview: three-level drawer, real server data and mobile layout', async ({ page, request }) => {
	await login(page);
	await forwardV1(page, request);
	await injectShell(page, request);
	await openOverviewFromDrawer(page);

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
	await expect(page.locator('[data-tfa-content-metric="movies"]')).toHaveText('1');
	await expect(page.locator('[data-tfa-extreme="largest"]')).toContainText('Tinyfin E2E Sample');
	await expect(page.locator('[data-tfa-additions] svg')).toBeVisible();
	await expect(page.locator('[data-tfa-distribution] [data-tfa-dist-row]').first()).toBeVisible();
	await expect(page.locator('[data-tfa-storage-row]')).toContainText('E2E Movies');
	await expect(page.locator('[data-tfa-stale-row]')).toContainText('Tinyfin E2E Sample');
	await expect(page.locator('[data-tfa-stale-row]')).toContainText('Never');
	await expect(page.locator('[data-tfa-section="activity"]')).toContainText('No playback history', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-activity-more]')).toBeHidden();

	// Collapsing and reopening the Analytics group keeps the three-menu-level structure.
	const drawer = page.locator('[data-tinyfin-drawer]');
	await drawer.getByRole('button', { name: 'Analytics' }).click();
	await expect(drawer.getByRole('button', { name: 'Analytics' })).toHaveAttribute('aria-expanded', 'false');
	await expect(drawer.getByRole('link', { name: 'Overview' })).toBeHidden();
	await drawer.getByRole('button', { name: 'Analytics' }).click();
	await expect(drawer.getByRole('link', { name: 'Overview' })).toBeVisible();

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.getByRole('heading', { name: 'Analytics', level: 1, exact: true })).toBeVisible();
	await expect(page.locator('[data-tfa-section="stale"]')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native analytics overview: populated sections, filters, CSV exports and pagination', async ({ page, request }) => {
	await login(page);
	const requests: string[] = [];
	const authHeaders: string[] = [];
	const now = '2026-12-28T12:00:00Z';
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
			{ code: 'transcode_queue_waiting', severity: 'info', message: '2 transcode request(s) waiting in the admission queue.' },
			{ code: 'transcode_failures', severity: 'warning', message: '1 transcode failure(s) and 2 rejection(s) since server start.' },
		],
	};
	const content = {
		generated_at: now, media_type: 'all',
		summary: { items: 12, movies: 4, series: 2, episodes: 6, audio: 0, total_bytes: 5 * 1024 * 1024, runtime_seconds: 36000, watched_items: 5, watched_percent: 41.67 },
		extremes: {
			largest: { id: 'big', name: 'Big Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 3 * 1024 * 1024, runtime_seconds: 7200 },
			smallest: { id: 'small', name: 'Small Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 1000, runtime_seconds: 1800 },
			longest: { id: 'big', name: 'Big Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 3 * 1024 * 1024, runtime_seconds: 7200 },
			shortest: { id: 'small', name: 'Small Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 1000, runtime_seconds: 1800 },
			newest: { id: 'small', name: 'Small Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 1000, date_created: now },
			oldest: { id: 'big', name: 'Big Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 3 * 1024 * 1024, date_created: '2025-01-02T00:00:00Z' },
		},
		distributions: {
			resolution: [
				{ value: '1920x1080', items: 9, bytes: 4 * 1024 * 1024 },
				{ value: '1280x720', items: 3, bytes: 1024 * 1024 },
			],
			video_codec: [
				{ value: 'h264', items: 10, bytes: 4 * 1024 * 1024 },
				{ value: 'hevc', items: 2, bytes: 1024 * 1024 },
			],
		},
		additions: Array.from({ length: 12 }, (_, i) => ({ month: `2026-${String(i + 1).padStart(2, '0')}`, count: i < 6 ? 2 : 0 })),
	};
	const storage = {
		generated_at: now, total_bytes: 5 * 1024 * 1024, items: 12,
		libraries: [
			{ id: 'lib-1', name: 'Movies', collection_type: 'movies', items: 4, movies: 4, series: 0, episodes: 0, audio: 0, total_bytes: 4 * 1024 * 1024, watched_items: 2 },
			{ id: 'lib-2', name: 'TV', collection_type: 'tvshows', items: 8, movies: 0, series: 2, episodes: 6, audio: 0, total_bytes: 1024 * 1024, watched_items: 3 },
		],
		largest: { id: 'big', name: 'Big Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 3 * 1024 * 1024, runtime_seconds: 7200 },
		smallest: { id: 'small', name: 'Small Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 1000, runtime_seconds: 1800 },
	};
	const stalePage = (offset: number) => ({
		generated_at: now, days: 30, total: 3,
		items: (offset === 0 ? [
			{ id: 'small', name: 'Small Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 1000, last_played_at: null, never_played: true },
			{ id: 'old', name: 'Old Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 2000, last_played_at: '2025-01-01T00:00:00Z', never_played: false },
		] : [
			{ id: 'ep', name: 'Old Episode', type: 'Episode', library_id: 'lib-2', library_name: 'TV', size_bytes: 500, last_played_at: null, never_played: true },
		]),
	});
	const activityPage = (offset: number) => ({
		generated_at: now,
		range: { key: '24h', from: '2026-12-27T12:00:00Z', to: now },
		limit: 25, offset, total: 2, has_more: offset === 0,
		buckets: [
			{ period: '2026-12-28T10:00Z', plays: 1, active_users: 1, completed: 1 },
			{ period: '2026-12-28T11:00Z', plays: 1, active_users: 1, completed: 0 },
		],
		history: offset === 0 ? [
			{
				play_session_id: 'ps-1', owner: 'owner-admin', owner_name: 'Admin User',
				device_id: 'dev-1', device_name: 'Living Room TV',
				item_id: 'item-42', item_name: 'Big Movie',
				play_method: 'DirectPlay', position_ticks: 300000000, position_seconds: 30,
				runtime_ticks: 7200000000, runtime_seconds: 720, duration_seconds: 600,
				started_at: '2026-12-28T11:45:00Z', last_activity_at: '2026-12-28T11:55:00Z', ended_at: null, completed: true,
			},
		] : [
			{
				play_session_id: 'ps-2', owner: 'owner-guest', owner_name: 'Guest User',
				device_id: 'dev-2', device_name: 'Phone',
				item_id: 'item-43', item_name: 'Small Movie',
				play_method: 'Transcode', position_ticks: 100000000, position_seconds: 10,
				runtime_ticks: 1800000000, runtime_seconds: 180, duration_seconds: 120,
				started_at: '2026-12-28T11:10:00Z', last_activity_at: '2026-12-28T11:12:00Z', ended_at: '2026-12-28T11:12:00Z', completed: false,
			},
		],
	});

	await page.route('**/v1/**', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		const path = url.pathname;
		requests.push(path + url.search);
		authHeaders.push(req.headers()['authorization'] || '');
		if (path === '/v1/analytics/overview') return json(route, 200, overview);
		if (path === '/v1/analytics/content') return json(route, 200, content);
		if (path === '/v1/analytics/storage') return json(route, 200, storage);
		if (path === '/v1/analytics/stale') return json(route, 200, stalePage(Number(url.searchParams.get('offset') || 0)));
		if (path === '/v1/analytics/activity') return json(route, 200, activityPage(Number(url.searchParams.get('offset') || 0)));
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await injectShell(page, request);
	await openOverviewFromDrawer(page);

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
	await expect(page.locator('[data-tfa-content-metric="items"]')).toHaveText('12');
	await expect(page.locator('[data-tfa-content-metric="watched-percent"]')).toHaveText('41.67 %');
	await expect(page.locator('[data-tfa-extreme="largest"]')).toContainText('Big Movie');
	await expect(page.locator('[data-tfa-extreme="largest"]')).toContainText('3 MiB');
	await expect(page.locator('[data-tfa-extreme="oldest"]')).toContainText('Big Movie');
	await expect(page.locator('[data-tfa-additions] svg')).toBeVisible();
	await expect(page.locator('[data-tfa-distribution] [data-tfa-dist-row]')).toContainText(['1920x1080', '1280x720']);
	await expect(page.locator('[data-tfa-storage-row="lib-1"]')).toContainText('4 MiB');
	await expect(page.locator('[data-tfa-storage-row="lib-2"]')).toContainText('TV');
	await expect(page.locator('[data-tfa-storage-extreme="largest"]')).toContainText('Big Movie');
	await expect(page.locator('[data-tfa-stale-row]')).toHaveCount(2, { timeout: 15_000 });
	await expect(page.locator('[data-tfa-stale-row="old"]')).not.toContainText('Never');
	await expect(page.locator('[data-tfa-activity-row="ps-1"]')).toContainText('Admin User', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-activity-row="ps-1"]')).toContainText('Living Room TV');
	await expect(page.locator('[data-tfa-activity-row="ps-1"]')).toContainText('Big Movie');
	await expect(page.locator('[data-tfa-activity-row="ps-1"]')).toContainText('DirectPlay');
	await expect(page.locator('[data-tfa-activity-summary]')).toContainText('2');

	// Filters are sent to the API and update the affected sections.
	await page.locator('[data-tfa-range]').selectOption('7d');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/overview?') && r.includes('range=7d'))).toBe(true);
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/activity?') && r.includes('range=7d'))).toBe(true);
	await expect.poll(() => page.locator('[data-tfa-library] option').count()).toBeGreaterThan(1);
	await page.locator('[data-tfa-library]').selectOption('lib-2');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/overview?') && r.includes('library=lib-2'))).toBe(true);
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/content?') && r.includes('library=lib-2'))).toBe(true);
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/activity?') && r.includes('library=lib-2'))).toBe(true);
	await page.locator('[data-tfa-library]').selectOption('');
	await page.locator('[data-tfa-content-media]').selectOption('movie');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/content?') && r.includes('media_type=movie'))).toBe(true);
	await page.locator('[data-tfa-content-dimension]').selectOption('video_codec');
	await expect(page.locator('[data-tfa-distribution] [data-tfa-dist-row]')).toContainText(['h264', 'hevc']);
	await page.locator('[data-tfa-stale-days]').selectOption('90');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/stale?') && r.includes('days=90'))).toBe(true);

	// Stale Load more appends the next page.
	await page.locator('[data-tfa-stale-more]').click();
	await expect(page.locator('[data-tfa-stale-row]')).toHaveCount(3);
	await expect(page.locator('[data-tfa-stale-row="ep"]')).toContainText('Old Episode');
	await expect(page.locator('[data-tfa-stale-more]')).toBeHidden();
	// Playback history Load more appends the next page from the activity route.
	await page.locator('[data-tfa-activity-more]').click();
	await expect(page.locator('[data-tfa-activity-row]')).toHaveCount(2);
	await expect(page.locator('[data-tfa-activity-row="ps-2"]')).toContainText('Guest User');
	await expect(page.locator('[data-tfa-activity-more]')).toBeHidden();

	// Client-side CSV exports download real files.
	const [download] = await Promise.all([
		page.waitForEvent('download'),
		page.locator('[data-tfa-export="content"]').click(),
	]);
	expect(download.suggestedFilename()).toBe('tinyfin-content.csv');
	const csvPath = await download.path();
	expect(csvPath).not.toBeNull();
	const csvText = await fs.readFile(csvPath as string, 'utf8');
	expect(csvText).toContain('dimension,value,items,bytes');
	expect(csvText).toContain('video_codec,h264,10');
	const [storageDownload] = await Promise.all([
		page.waitForEvent('download'),
		page.locator('[data-tfa-export="storage"]').click(),
	]);
	expect(storageDownload.suggestedFilename()).toBe('tinyfin-storage.csv');
	const [staleDownload] = await Promise.all([
		page.waitForEvent('download'),
		page.locator('[data-tfa-export="stale"]').click(),
	]);
	expect(staleDownload.suggestedFilename()).toBe('tinyfin-stale.csv');
	const [activityDownload] = await Promise.all([
		page.waitForEvent('download'),
		page.locator('[data-tfa-export="activity"]').click(),
	]);
	expect(activityDownload.suggestedFilename()).toBe('tinyfin-playback-history.csv');

	for (const header of authHeaders) {
		expect(header).toContain('MediaBrowser');
		expect(header).toContain('Token="');
	}
	for (const requested of requests) {
		expect(requested).not.toMatch(/token|api_key|apikey/i);
	}

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-stale-row="ep"]')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native analytics overview: partial failure retry, 403 and sign-in states', async ({ page, request }) => {
	await login(page);
	let overviewFail = true;
	let forbidden = false;
	const overview = {
		generated_at: '2026-12-28T12:00:00Z',
		range: { key: '24h', from: '2026-12-27T12:00:00Z', to: '2026-12-28T12:00:00Z' },
		sessions: 1, active_streams: 0, plays: 1, active_users: 1,
		libraries: 1, items: 1, movies: 1, series: 0, episodes: 0, audio: 0,
		total_bytes: 1000, watched_items: 0, stale_items: 1, stale_days: 30,
		transcode: { workers: 1, running: 0, starting: 0, queued: 0, finished_held: 0, failed: 0, rejected: 0 },
		activity: [], warnings: [],
	};
	const content = {
		generated_at: '2026-12-28T12:00:00Z', media_type: 'all',
		summary: { items: 1, movies: 1, series: 0, episodes: 0, audio: 0, total_bytes: 1000, runtime_seconds: 1800, watched_items: 0, watched_percent: 0 },
		extremes: {}, distributions: {}, additions: [],
	};
	const storage = {
		generated_at: '2026-12-28T12:00:00Z', total_bytes: 1000, items: 1,
		libraries: [{ id: 'lib-1', name: 'Movies', collection_type: 'movies', items: 1, movies: 1, series: 0, episodes: 0, audio: 0, total_bytes: 1000, watched_items: 0 }],
		largest: null, smallest: null,
	};
	const stale = { generated_at: '2026-12-28T12:00:00Z', days: 30, total: 0, items: [] };
	const activity = { generated_at: '2026-12-28T12:00:00Z', range: { key: '24h', from: '2026-12-27T12:00:00Z', to: '2026-12-28T12:00:00Z' }, limit: 25, offset: 0, total: 0, has_more: false, buckets: [], history: [] };
	await page.route('**/v1/**', async (route) => {
		const url = new URL(route.request().url());
		const path = url.pathname;
		if (forbidden) return json(route, 403, { type: 'about:blank', title: 'Forbidden', status: 403, code: 'scope_not_grantable', detail: 'missing scope: system:read' });
		if (path === '/v1/analytics/overview') {
			if (overviewFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'overview unavailable' });
			return json(route, 200, overview);
		}
		if (path === '/v1/analytics/content') return json(route, 200, content);
		if (path === '/v1/analytics/storage') return json(route, 200, storage);
		if (path === '/v1/analytics/stale') return json(route, 200, stale);
		if (path === '/v1/analytics/activity') return json(route, 200, activity);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await injectShell(page, request);
	await openOverviewFromDrawer(page);

	const overviewError = page.locator('[data-tfa-error="overview"]');
	await expect(overviewError).toBeVisible({ timeout: 15_000 });
	await expect(overviewError).toContainText('overview unavailable');
	await expect(page.locator('[data-tfa-metric="items"]')).toHaveText('—');
	await expect(page.locator('[data-tfa-content-metric="items"]')).toHaveText('1');
	await expect(page.locator('[data-tfa-storage-row="lib-1"]')).toBeVisible();
	await expect(page.locator('[data-tfa-stale-body]')).toContainText('No stale media');
	await expect(page.locator('[data-tfa-activity-body]')).toContainText('No playback history');
	overviewFail = false;
	await overviewError.getByRole('button', { name: 'Retry' }).click();
	await expect(overviewError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-metric="items"]')).toHaveText('1');

	forbidden = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const forbiddenBanner = page.locator('[data-tfa-forbidden]');
	await expect(forbiddenBanner).toBeVisible({ timeout: 15_000 });
	await expect(forbiddenBanner).toContainText('system:read');
	await expect(page.locator('[data-tfa-error="overview"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="content"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="storage"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="stale"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="activity"]')).toContainText('Access denied (403)');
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
