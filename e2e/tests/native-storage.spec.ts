import fs from 'node:fs/promises';
import { test, expect } from '@playwright/test';
import { login, TINYFIN_URL } from './fixtures';
import { TINY_PNG, emptyContentInsights, expectNoOverflow, injectShell, json, openAnalyticsPage } from './analytics-helpers';

test.setTimeout(120_000);

const now = '2026-12-22T12:00:00Z';
const longLibrary = 'A very long library name that must wrap safely on narrow screens without overflow';
const storage = {
	generated_at: now, total_bytes: 8 * 1024 * 1024, items: 6,
	libraries: [
		{ id: 'lib-1', name: 'Movies', collection_type: 'movies', items: 4, movies: 4, series: 0, episodes: 0, audio: 0, total_bytes: 6 * 1024 * 1024, watched_items: 2 },
		{ id: 'lib-2', name: longLibrary, collection_type: 'music', items: 2, movies: 0, series: 0, episodes: 0, audio: 2, total_bytes: 2 * 1024 * 1024, watched_items: 1 },
	],
	largest: { id: 'big', name: 'Big Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 3 * 1024 * 1024, runtime_seconds: 7200, primary_image_tag: 'img-big' },
	smallest: { id: 'audio-none', name: 'No Art Song', type: 'Audio', library_id: 'lib-2', library_name: longLibrary, size_bytes: 30, runtime_seconds: 60 },
};
const filteredStorage = {
	...storage,
	total_bytes: 2 * 1024 * 1024,
	items: 2,
	libraries: [storage.libraries[1]],
};
const firstDay = { date: '2026-12-20', items: 7, total_bytes: 8200, watched_items: 1, libraries: 2 };
const lastDay = { date: '2026-12-22', items: 3, total_bytes: 9000, watched_items: 2, libraries: 1 };
const contentInsights = {
	...emptyContentInsights(now),
	snapshot_window: { from: '2026-09-24', to: '2026-12-22', days: 90 },
	growth: {
		status: 'ok', from: '2026-12-20', to: '2026-12-22', snapshot_days: 3,
		days: [firstDay, { date: '2026-12-21', items: 9, total_bytes: 9080, watched_items: 2, libraries: 3 }, lastDay],
		first: firstDay, last: lastDay, delta_bytes: 800, delta_items: -4, estimated_daily_bytes: 400,
	},
	quality: {
		snapshot_days: 3,
		days: [
			{
				date: '2026-12-20',
				resolutions: [
					{ value: '1920x1080', items: 4 },
					{ value: '640x480', items: 3 },
					{ value: '720x480', items: 2 },
					{ value: '1280x720', items: 3 },
					{ value: '1440x1080', items: 1 },
					{ value: '960x720', items: 1 },
					{ value: '720x540', items: 1 },
					{ value: '512x384', items: 1 },
				],
				video_codecs: [{ value: 'h264', items: 5 }, { value: 'hevc', items: 2 }],
				profile_missing: false,
				libraries_with_profile: 2,
				libraries_without_profile: 0,
			},
			{ date: '2026-12-21', resolutions: [{ value: '1920x1080', items: 5 }, { value: '1280x720', items: 2 }], video_codecs: [{ value: 'h264', items: 6 }, { value: 'hevc', items: 1 }], profile_missing: false, libraries_with_profile: 2, libraries_without_profile: 1 },
			{ date: '2026-12-22', resolutions: [], video_codecs: [], profile_missing: true, libraries_with_profile: 0, libraries_without_profile: 1 },
		],
	},
};

test('native storage page: real server storage, snapshot growth/quality and mobile layout', async ({ page, request }) => {
	await login(page);
	await page.route('**/v1/**', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		const headers: Record<string, string> = {};
		const authorization = req.headers()['authorization'];
		if (authorization) headers['Authorization'] = authorization;
		const response = await request.fetch(TINYFIN_URL + url.pathname + url.search, {
			method: req.method(),
			headers,
			failOnStatusCode: false,
		});
		await route.fulfill({ status: response.status(), contentType: response.headers()['content-type'], body: await response.body() });
	});
	await injectShell(page, request);
	await openAnalyticsPage(page, 'Storage & quality', 'tinyfin-storage', 'Storage & quality');

	await expect(page.locator('[data-tfa-storage-row="lib-e2e-movies"]')).toContainText('E2E Movies', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-storage-extreme="largest"]')).toContainText('Tinyfin E2E Sample');
	await expect(page.locator('[data-tfa-growth-insufficient]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-growth-insufficient]')).toContainText('Need at least two daily snapshots');
	await expect(page.locator('[data-tfa-growth-coverage]')).toContainText('1 day');
	await expect(page.locator('[data-tfa-growth-estimate]')).toHaveText('');
	await expect(page.locator('[data-tfa-growth-bar]')).toHaveCount(1);
	await expect(page.locator('[data-tfa-quality-coverage]')).toContainText('1 snapshot day');
	await expect(page.locator('[data-tfa-quality-chart="resolution"] svg')).toBeVisible();
	await expect(page.locator('[data-tfa-quality-day]')).toHaveCount(1);
	const extremeArt = page.locator('[data-tfa-storage-extreme="largest"] [data-tfa-art-state="loaded"]');
	await expect(extremeArt).toBeVisible({ timeout: 15_000 });
	expect(await extremeArt.locator('img').evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-section="quality"]')).toBeVisible();
	await expectNoOverflow(page);
});

test('native storage page: populated storage, growth/quality charts, artwork, filters and exports', async ({ page, request }) => {
	await login(page);
	const requests: string[] = [];
	const imageRequests: string[] = [];
	const authHeaders: string[] = [];
	await page.route('**/v1/**', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		const path = url.pathname;
		requests.push(path + url.search);
		authHeaders.push(req.headers()['authorization'] || '');
		if (path === '/v1/analytics/storage') {
			if (url.searchParams.get('library') === 'lib-2') return json(route, 200, filteredStorage);
			return json(route, 200, storage);
		}
		if (path === '/v1/analytics/content-insights') return json(route, 200, contentInsights);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await page.route('**/Items/*/Images/Primary*', async (route) => {
		const url = new URL(route.request().url());
		imageRequests.push(url.pathname + url.search);
		await route.fulfill({ status: 200, contentType: 'image/png', body: TINY_PNG });
	});
	await injectShell(page, request);
	await openAnalyticsPage(page, 'Storage & quality', 'tinyfin-storage', 'Storage & quality');

	await expect(page.locator('[data-tfa-storage-metric="libraries"]')).toHaveText('2', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-storage-metric="items"]')).toHaveText('6');
	await expect(page.locator('[data-tfa-storage-metric="total-bytes"]')).toHaveText('8 MiB');
	await expect(page.locator('[data-tfa-storage-row="lib-1"]')).toContainText('Movies');
	await expect(page.locator('[data-tfa-storage-row="lib-2"]')).toContainText(longLibrary);
	const largestArt = page.locator('[data-tfa-storage-extreme="largest"] [data-tfa-art-state="loaded"]');
	await expect(largestArt).toBeVisible({ timeout: 15_000 });
	expect(await largestArt.locator('img').getAttribute('src')).toContain('/Items/big/Images/Primary?tag=img-big&fillWidth=96&fillHeight=144&quality=85');
	const smallestArt = page.locator('[data-tfa-storage-extreme="smallest"] [data-tfa-art-state="missing"]');
	await expect(smallestArt.locator('.tfa-art-placeholder')).toBeVisible();
	await expect(smallestArt).toHaveAttribute('data-tfa-art', 'audio');
	expect(imageRequests.some((u) => u.includes('/Items/audio-none/'))).toBe(false);

	await expect(page.locator('[data-tfa-growth-coverage]')).toContainText('3 days (2026-12-20 → 2026-12-22)');
	await expect(page.locator('[data-tfa-growth-coverage]')).toContainText('2026-09-24 to 2026-12-22 (90-day window)');
	await expect(page.locator('[data-tfa-growth-insufficient]')).toBeHidden();
	await expect(page.locator('[data-tfa-growth-estimate]')).toHaveText('Estimated daily change: +400 B per day (estimate from 3 snapshot days).');
	await expect(page.locator('[data-tfa-insights-growth] svg[data-tfa-growth-chart]')).toBeVisible();
	await expect(page.locator('[data-tfa-growth-bar]')).toHaveCount(3);
	await expect(page.locator('[data-tfa-growth-day="2026-12-21"]')).toContainText('9');
	await expect(page.locator('[data-tfa-growth-day="2026-12-22"]')).toContainText('8.8 KiB');

	await expect(page.locator('[data-tfa-quality-coverage]')).toContainText('3 snapshot day(s) (2026-12-20 → 2026-12-22)');
	await expect(page.locator('[data-tfa-quality-coverage]')).toContainText('1 day(s) missing profile data');
	await expect(page.locator('[data-tfa-quality-chart="resolution"] svg')).toBeVisible();
	await expect(page.locator('[data-tfa-quality-chart="video_codec"] svg')).toBeVisible();
	await expect(page.locator('[data-tfa-quality-chart="resolution"] [data-tfa-quality-missing-bar="2026-12-22"]')).toBeVisible();
	await expect(page.locator('[data-tfa-quality-day="2026-12-22"]')).toHaveAttribute('data-tfa-quality-missing', 'true');
	await expect(page.locator('[data-tfa-quality-day="2026-12-22"]')).toContainText('Profile not recorded');
	await expect(page.locator('[data-tfa-quality-day="2026-12-20"]')).toContainText('1920x1080 (4)');

	// Library filter refetches storage and insights for the selected library while keeping options.
	await expect.poll(() => page.locator('[data-tfa-library] option').count()).toBeGreaterThan(1);
	await page.locator('[data-tfa-library]').selectOption('lib-2');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/storage?') && r.includes('library=lib-2'))).toBe(true);
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/content-insights?') && r.includes('library=lib-2'))).toBe(true);
	await expect(page.locator('[data-tfa-storage-row="lib-2"]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-storage-row="lib-1"]')).toHaveCount(0);
	await expect.poll(() => page.locator('[data-tfa-library] option').count()).toBeGreaterThan(1);
	await expect(page.locator('[data-tfa-growth-day="2026-12-21"]')).toBeVisible({ timeout: 15_000 });

	// Client-side CSV exports for storage, growth and quality.
	const storageCsv = await (async () => {
		const [download] = await Promise.all([page.waitForEvent('download'), page.locator('[data-tfa-export="storage"]').click()]);
		expect(download.suggestedFilename()).toBe('tinyfin-storage.csv');
		return fs.readFile(await download.path() as string, 'utf8');
	})();
	expect(storageCsv).toContain('library,collection_type,items,movies,series,episodes,audio,watched_items,total_bytes');
	expect(storageCsv).toContain('music,2,0,0,0,2,1,2097152');
	const growthCsv = await (async () => {
		const [download] = await Promise.all([page.waitForEvent('download'), page.locator('[data-tfa-export="insights-growth"]').click()]);
		expect(download.suggestedFilename()).toBe('tinyfin-insights-growth.csv');
		return fs.readFile(await download.path() as string, 'utf8');
	})();
	expect(growthCsv).toContain('date,total_bytes,items,watched_items,libraries');
	expect(growthCsv).toContain('2026-12-20,8200,7,1,2');
	const qualityCsv = await (async () => {
		const [download] = await Promise.all([page.waitForEvent('download'), page.locator('[data-tfa-export="insights-quality"]').click()]);
		expect(download.suggestedFilename()).toBe('tinyfin-insights-quality.csv');
		return fs.readFile(await download.path() as string, 'utf8');
	})();
	expect(qualityCsv).toContain('date,profile_missing,dimension,value,items');
	expect(qualityCsv).toContain('2026-12-20,false,resolution,1920x1080,4');
	expect(qualityCsv).toContain('2026-12-22,true,,,0');

	for (const header of authHeaders) {
		expect(header).toContain('MediaBrowser');
		expect(header).toContain('Token="');
	}
	for (const requested of requests) {
		expect(requested).not.toMatch(/token|api_key|apikey/i);
	}

	await page.setViewportSize({ width: 1440, height: 900 });
	await expectNoOverflow(page);
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-quality-day="2026-12-22"]')).toBeVisible();
	await expectNoOverflow(page);
	const resolutionCell = page.locator('[data-tfa-quality-day="2026-12-20"] td').nth(2);
	await expect(resolutionCell).toHaveAttribute('data-label', 'Resolution profile');
	const resolutionLayout = await resolutionCell.evaluate((td) => {
		const cell = td.querySelector('.tfa-cell');
		if (!cell) return { ok: false, reason: 'missing .tfa-cell' };
		const tdRect = td.getBoundingClientRect();
		const cellRect = cell.getBoundingClientRect();
		return {
			ok: cellRect.left >= tdRect.left - 0.5 && cellRect.right <= tdRect.right + 0.5 &&
				td.scrollWidth <= td.clientWidth + 1 && cell.scrollWidth <= cell.clientWidth + 1,
			td: { left: tdRect.left, right: tdRect.right, scrollWidth: td.scrollWidth, clientWidth: td.clientWidth },
			cell: { left: cellRect.left, right: cellRect.right, scrollWidth: cell.scrollWidth, clientWidth: cell.clientWidth },
		};
	});
	expect(resolutionLayout.ok, JSON.stringify(resolutionLayout)).toBe(true);
});

test('native storage page: empty, insufficient snapshots, partial retry and 403 states', async ({ page, request }) => {
	await login(page);
	const emptyStorage = { generated_at: now, total_bytes: 0, items: 0, libraries: [], largest: null, smallest: null };
	let storagePayload: unknown = emptyStorage;
	let insightsPayload: unknown = emptyContentInsights(now);
	let storageFail = false;
	let insightsFail = false;
	let forbidden = false;
	await page.route('**/v1/**', async (route) => {
		const path = new URL(route.request().url()).pathname;
		if (forbidden) return json(route, 403, { type: 'about:blank', title: 'Forbidden', status: 403, code: 'scope_not_grantable', detail: 'missing scope: system:read' });
		if (path === '/v1/analytics/storage') {
			if (storageFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'storage unavailable' });
			return json(route, 200, storagePayload);
		}
		if (path === '/v1/analytics/content-insights') {
			if (insightsFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'insights unavailable' });
			return json(route, 200, insightsPayload);
		}
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await injectShell(page, request);
	await openAnalyticsPage(page, 'Storage & quality', 'tinyfin-storage', 'Storage & quality');

	await expect(page.locator('[data-tfa-storage-body]')).toContainText('No libraries', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-growth-coverage]')).toContainText('No daily snapshots');
	await expect(page.locator('[data-tfa-insights-growth]')).toContainText('No daily snapshots recorded');
	await expect(page.locator('[data-tfa-growth-insufficient]')).toBeHidden();
	await expect(page.locator('[data-tfa-growth-body]')).toContainText('No snapshot days recorded');
	await expect(page.locator('[data-tfa-quality-coverage]')).toContainText('No snapshot days');
	await expect(page.locator('[data-tfa-quality-chart="resolution"]')).toContainText('No snapshot profile history yet');
	await expect(page.locator('[data-tfa-quality-body]')).toContainText('No snapshot profile history yet');

	// One snapshot day reports insufficient history and a profile-missing day.
	const first = { date: '2026-12-22', items: 3, total_bytes: 9000, watched_items: 2, libraries: 1 };
	insightsPayload = {
		...emptyContentInsights(now),
		growth: { status: 'insufficient', from: '2026-12-22', to: '2026-12-22', snapshot_days: 1, days: [first], first, last: first, delta_bytes: 0, delta_items: 0, estimated_daily_bytes: null },
		quality: {
			snapshot_days: 1,
			days: [{ date: '2026-12-22', resolutions: [], video_codecs: [], profile_missing: true, libraries_with_profile: 0, libraries_without_profile: 1 }],
		},
	};
	storagePayload = { ...storage, libraries: [storage.libraries[0]], largest: null, smallest: null };
	await page.locator('[data-tfa-action="refresh"]').click();
	await expect(page.locator('[data-tfa-growth-insufficient]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-growth-insufficient]')).toContainText('Need at least two daily snapshots');
	await expect(page.locator('[data-tfa-growth-coverage]')).toContainText('1 day (2026-12-22)');
	await expect(page.locator('[data-tfa-growth-estimate]')).toHaveText('');
	await expect(page.locator('[data-tfa-growth-bar]')).toHaveCount(1);
	await expect(page.locator('[data-tfa-growth-day="2026-12-22"]')).toContainText('8.8 KiB');
	await expect(page.locator('[data-tfa-quality-coverage]')).toContainText('1 snapshot day(s) (2026-12-22 → 2026-12-22)');
	await expect(page.locator('[data-tfa-quality-coverage]')).toContainText('1 day(s) missing profile data');
	await expect(page.locator('[data-tfa-quality-day="2026-12-22"]')).toHaveAttribute('data-tfa-quality-missing', 'true');
	await expect(page.locator('[data-tfa-quality-day="2026-12-22"]')).toContainText('Profile not recorded');
	await expect(page.locator('[data-tfa-quality-chart="resolution"] [data-tfa-quality-missing-bar="2026-12-22"]')).toBeVisible();
	await expect(page.locator('[data-tfa-storage-row="lib-1"]')).toBeVisible();

	// Storage fails while growth/quality still render.
	storageFail = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const storageError = page.locator('[data-tfa-error="storage"]');
	await expect(storageError).toBeVisible({ timeout: 15_000 });
	await expect(storageError).toContainText('storage unavailable');
	await expect(page.locator('[data-tfa-growth-day="2026-12-22"]')).toBeVisible();
	storageFail = false;
	await storageError.getByRole('button', { name: 'Retry' }).click();
	await expect(storageError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-storage-row="lib-1"]')).toBeVisible();

	// Insights fails: both growth and quality report errors and recover with Retry.
	insightsFail = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const growthError = page.locator('[data-tfa-error="growth"]');
	const qualityError = page.locator('[data-tfa-error="quality"]');
	await expect(growthError).toBeVisible({ timeout: 15_000 });
	await expect(growthError).toContainText('insights unavailable');
	await expect(qualityError).toBeVisible();
	await expect(qualityError).toContainText('insights unavailable');
	await expect(page.locator('[data-tfa-storage-row="lib-1"]')).toBeVisible();
	insightsFail = false;
	await growthError.getByRole('button', { name: 'Retry' }).click();
	await expect(growthError).toBeHidden({ timeout: 15_000 });
	await expect(qualityError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-quality-day="2026-12-22"]')).toBeVisible();

	forbidden = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const forbiddenBanner = page.locator('[data-tfa-forbidden]');
	await expect(forbiddenBanner).toBeVisible({ timeout: 15_000 });
	await expect(forbiddenBanner).toContainText('system:read');
	await expect(page.locator('[data-tfa-error="storage"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="growth"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="quality"]')).toContainText('Access denied (403)');

	await page.setViewportSize({ width: 390, height: 844 });
	await expectNoOverflow(page);
});
