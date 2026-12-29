import fs from 'node:fs/promises';
import { test, expect } from '@playwright/test';
import { login, TINYFIN_URL } from './fixtures';
import { TINY_PNG, expectNoOverflow, injectShell, json, openAnalyticsPage } from './analytics-helpers';

test.setTimeout(120_000);

const now = '2026-12-28T12:00:00Z';
const longLibrary = 'A very long library name that must wrap safely without causing horizontal overflow on mobile';
const longItem = 'An extraordinary long media title that keeps wrapping inside the playback table cell on every viewport size without clipping';
const storage = {
	generated_at: now, total_bytes: 1000, items: 2,
	libraries: [
		{ id: 'lib-1', name: 'Movies', collection_type: 'movies', items: 1, movies: 1, series: 0, episodes: 0, audio: 0, total_bytes: 500, watched_items: 0 },
		{ id: 'lib-2', name: longLibrary, collection_type: 'tvshows', items: 1, movies: 0, series: 0, episodes: 1, audio: 0, total_bytes: 500, watched_items: 0 },
	],
	largest: null, smallest: null,
};
const buckets = [
	{ period: '2026-12-28T10:00Z', plays: 2, active_users: 2, completed: 2 },
	{ period: '2026-12-28T11:00Z', plays: 1, active_users: 1, completed: 0 },
];
const activityPage = (offset: number) => ({
	generated_at: now,
	range: { key: '24h', from: '2026-12-27T12:00:00Z', to: now },
	limit: 25, offset, total: 3, has_more: offset === 0,
	buckets: offset === 0 ? buckets : buckets,
	history: offset === 0 ? [
		{
			play_session_id: 'ps-1', owner: 'owner-admin', owner_name: 'Admin User',
			device_id: 'dev-1', device_name: 'Living Room TV',
			item_id: 'item-1', item_name: longItem,
			play_method: 'DirectPlay', position_ticks: 300000000, position_seconds: 30,
			runtime_ticks: 7200000000, runtime_seconds: 720, duration_seconds: 600,
			started_at: '2026-12-28T11:45:00Z', last_activity_at: '2026-12-28T11:55:00Z', ended_at: null, completed: true,
			primary_image_tag: 'img-ep', primary_image_item_id: 'series-1',
		},
		{
			play_session_id: 'ps-2', owner: 'owner-guest', owner_name: 'Guest User',
			device_id: 'dev-2', device_name: 'Phone',
			item_id: 'item-noart', item_name: 'No Art Item',
			play_method: 'Transcode', position_ticks: 100000000, position_seconds: 10,
			runtime_ticks: 1800000000, runtime_seconds: 180, duration_seconds: 120,
			started_at: '2026-12-28T11:10:00Z', last_activity_at: '2026-12-28T11:12:00Z', ended_at: '2026-12-28T11:12:00Z', completed: false,
		},
	] : [
		{
			play_session_id: 'ps-3', owner: 'owner-admin', owner_name: 'Admin User',
			device_id: 'dev-1', device_name: 'Living Room TV',
			item_id: 'item-error', item_name: 'Broken Art Item',
			play_method: 'DirectStream', position_ticks: 0, position_seconds: 0,
			runtime_ticks: 600000000, runtime_seconds: 60, duration_seconds: 30,
			started_at: '2026-12-28T09:00:00Z', last_activity_at: '2026-12-28T09:05:00Z', ended_at: '2026-12-28T09:05:00Z', completed: false,
			primary_image_tag: 'img-bad',
		},
	],
});
const stalePage = (offset: number, days = 30) => ({
	generated_at: now, days, total: 3,
	items: offset === 0 ? [
		{ id: 'stale-movie', name: longItem, type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 1000, last_played_at: null, never_played: true, primary_image_tag: 'img-stale' },
		{ id: 'stale-audio', name: 'Audio Track', type: 'Audio', library_id: 'lib-2', library_name: longLibrary, size_bytes: 500, last_played_at: '2025-01-01T00:00:00Z', never_played: false, primary_image_tag: 'img-album', primary_image_item_id: 'album-1' },
	] : [
		{ id: 'stale-ep', name: 'Episode Without Art', type: 'Episode', library_id: 'lib-2', library_name: longLibrary, size_bytes: 200, last_played_at: null, never_played: true },
	],
});

test('native playback page: real server empty states and mobile layout', async ({ page, request }) => {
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
	await openAnalyticsPage(page, 'Playback', 'tinyfin-playback', 'Playback');

	await expect(page.locator('[data-tfa-activity-metric="sessions"]')).toHaveText('0', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-activity-chart]')).toContainText('No playback activity in this range.');
	await expect(page.locator('[data-tfa-activity-body]')).toContainText('No playback history');
	await expect(page.locator('[data-tfa-activity-more]')).toBeHidden();
	await expect(page.locator('[data-tfa-stale-row]')).toContainText('Tinyfin E2E Sample');
	await expect(page.locator('[data-tfa-stale-row]')).toContainText('Never');
	await expect(page.locator('[data-tfa-stale-row] [data-tfa-art]')).toBeVisible();

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-section="stale"]')).toBeVisible();
	await expectNoOverflow(page);
});

test('native playback page: populated history, stale media, artwork states, filters and exports', async ({ page, request }) => {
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
		if (path === '/v1/analytics/activity') return json(route, 200, activityPage(Number(url.searchParams.get('offset') || 0)));
		if (path === '/v1/analytics/stale') return json(route, 200, stalePage(Number(url.searchParams.get('offset') || 0), Number(url.searchParams.get('days') || 30)));
		if (path === '/v1/analytics/storage') return json(route, 200, storage);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await page.route('**/Items/*/Images/Primary*', async (route) => {
		const url = new URL(route.request().url());
		imageRequests.push(url.pathname + url.search);
		if (url.searchParams.get('tag') === 'img-bad') {
			await route.fulfill({ status: 404, contentType: 'text/plain', body: '' });
			return;
		}
		await route.fulfill({ status: 200, contentType: 'image/png', body: TINY_PNG });
	});
	await injectShell(page, request);
	await openAnalyticsPage(page, 'Playback', 'tinyfin-playback', 'Playback');

	await expect(page.locator('[data-tfa-activity-metric="sessions"]')).toHaveText('3', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-activity-metric="completed"]')).toHaveText('2');
	await expect(page.locator('[data-tfa-activity-metric="completion"]')).toHaveText('66.67 %');
	await expect(page.locator('[data-tfa-activity-metric="range"]')).toHaveText('24h');
	await expect(page.locator('[data-tfa-activity-chart] svg')).toBeVisible();
	expect(await page.locator('[data-tfa-activity-chart] rect[data-tfa-chart-index]').count()).toBe(2);
	await expect(page.locator('[data-tfa-activity-summary]')).toContainText('Showing 2 of 3 playback session(s)');
	await expect(page.locator('[data-tfa-activity-row="ps-1"]')).toContainText('Admin User');
	await expect(page.locator('[data-tfa-activity-row="ps-1"]')).toContainText(longItem);
	await expect(page.locator('[data-tfa-activity-row="ps-1"]')).toContainText('DirectPlay');
	const inheritArt = page.locator('[data-tfa-activity-row="ps-1"] [data-tfa-art-state="loaded"]');
	await expect(inheritArt).toBeVisible({ timeout: 15_000 });
	const inheritImg = inheritArt.locator('img');
	await expect(inheritImg).toHaveAttribute('loading', 'lazy');
	await expect(inheritImg).toHaveAttribute('decoding', 'async');
	expect(await inheritImg.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
	expect(await inheritImg.getAttribute('src')).toContain('/Items/series-1/Images/Primary?tag=img-ep&fillWidth=96&fillHeight=144&quality=85');

	const missingArt = page.locator('[data-tfa-activity-row="ps-2"] [data-tfa-art-state="missing"]');
	await expect(missingArt.locator('.tfa-art-placeholder')).toBeVisible();
	expect(imageRequests.some((u) => u.includes('/Items/item-noart/'))).toBe(false);

	// Playback history Load more loads the row whose image falls back on error.
	await page.locator('[data-tfa-activity-more]').click();
	await expect(page.locator('[data-tfa-activity-row="ps-3"]')).toContainText('Broken Art Item');
	const errorArt = page.locator('[data-tfa-activity-row="ps-3"] [data-tfa-art-state="error"]');
	await expect(errorArt).toBeVisible({ timeout: 15_000 });
	await expect(errorArt.locator('.tfa-art-placeholder')).toBeVisible();
	await expect(errorArt.locator('img')).toHaveCount(0);
	await expect(page.locator('[data-tfa-activity-more]')).toBeHidden();

	// Stale rows carry own and inherited (MusicAlbum) artwork.
	await page.locator('[data-tfa-section="stale"]').scrollIntoViewIfNeeded();
	const staleMovieArt = page.locator('[data-tfa-stale-row="stale-movie"] [data-tfa-art-state="loaded"]');
	await expect(staleMovieArt).toBeVisible({ timeout: 15_000 });
	expect(await staleMovieArt.locator('img').getAttribute('src')).toContain('/Items/stale-movie/Images/Primary?tag=img-stale&fillWidth=96&fillHeight=144&quality=85');
	const staleAudioArt = page.locator('[data-tfa-stale-row="stale-audio"] [data-tfa-art-state="loaded"]');
	await expect(staleAudioArt).toBeVisible({ timeout: 15_000 });
	expect(await staleAudioArt.locator('img').getAttribute('src')).toContain('/Items/album-1/Images/Primary?tag=img-album&fillWidth=96&fillHeight=96&quality=85');
	await expect(staleAudioArt).toHaveAttribute('data-tfa-art', 'audio');

	await page.locator('[data-tfa-stale-more]').click();
	await expect(page.locator('[data-tfa-stale-row="stale-ep"]')).toContainText('Episode Without Art');
	await expect(page.locator('[data-tfa-stale-row="stale-ep"] [data-tfa-art-state="missing"]')).toBeVisible();
	expect(imageRequests.some((u) => u.includes('/Items/stale-ep/'))).toBe(false);
	await expect(page.locator('[data-tfa-stale-more]')).toBeHidden();

	// Filters target the activity and stale endpoints.
	await page.locator('[data-tfa-range]').selectOption('7d');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/activity?') && r.includes('range=7d'))).toBe(true);
	await expect.poll(() => page.locator('[data-tfa-library] option').count()).toBeGreaterThan(1);
	await page.locator('[data-tfa-library]').selectOption('lib-2');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/activity?') && r.includes('library=lib-2'))).toBe(true);
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/stale?') && r.includes('library=lib-2'))).toBe(true);
	await page.locator('[data-tfa-stale-days]').selectOption('90');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/stale?') && r.includes('days=90'))).toBe(true);

	// Client-side CSV exports keep their filenames and rows.
	const [activityDownload] = await Promise.all([
		page.waitForEvent('download'),
		page.locator('[data-tfa-export="activity"]').click(),
	]);
	expect(activityDownload.suggestedFilename()).toBe('tinyfin-playback-history.csv');
	const activityPath = await activityDownload.path();
	const activityCsv = await fs.readFile(activityPath as string, 'utf8');
	expect(activityCsv).toContain('play_session_id,started_at,owner_name,owner');
	expect(activityCsv).toContain('ps-1,2026-12-28T11:45:00Z,Admin User,owner-admin');
	const [staleDownload] = await Promise.all([
		page.waitForEvent('download'),
		page.locator('[data-tfa-export="stale"]').click(),
	]);
	expect(staleDownload.suggestedFilename()).toBe('tinyfin-stale.csv');
	const stalePath = await staleDownload.path();
	const staleCsv = await fs.readFile(stalePath as string, 'utf8');
	expect(staleCsv).toContain('id,name,type,library_name,size_bytes,last_played_at,never_played');
	expect(staleCsv).toContain('stale-movie');

	for (const header of authHeaders) {
		expect(header).toContain('MediaBrowser');
		expect(header).toContain('Token="');
	}
	for (const requested of requests) {
		expect(requested).not.toMatch(/token|api_key|apikey/i);
	}

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-stale-row="stale-movie"]')).toBeVisible();
	await expectNoOverflow(page);
});

test('native playback page: empty, partial error retry and 403 states', async ({ page, request }) => {
	await login(page);
	const emptyActivity = {
		generated_at: now, range: { key: '24h', from: '2026-12-27T12:00:00Z', to: now },
		limit: 25, offset: 0, total: 0, has_more: false, buckets: [], history: [],
	};
	const emptyStale = { generated_at: now, days: 30, total: 0, items: [] };
	let activityFail = false;
	let forbidden = false;
	let stalePayload: unknown = emptyStale;
	await page.route('**/v1/**', async (route) => {
		const path = new URL(route.request().url()).pathname;
		if (forbidden) return json(route, 403, { type: 'about:blank', title: 'Forbidden', status: 403, code: 'scope_not_grantable', detail: 'missing scope: system:read' });
		if (path === '/v1/analytics/storage') return json(route, 200, storage);
		if (path === '/v1/analytics/activity') {
			if (activityFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'activity unavailable' });
			return json(route, 200, emptyActivity);
		}
		if (path === '/v1/analytics/stale') return json(route, 200, stalePayload);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await injectShell(page, request);
	await openAnalyticsPage(page, 'Playback', 'tinyfin-playback', 'Playback');

	await expect(page.locator('[data-tfa-activity-metric="sessions"]')).toHaveText('0', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-activity-chart]')).toContainText('No playback activity in this range.');
	await expect(page.locator('[data-tfa-activity-body]')).toContainText('No playback history');
	await expect(page.locator('[data-tfa-stale-body]')).toContainText('No stale media');

	// Activity fails while stale keeps rendering its own data.
	activityFail = true;
	stalePayload = { generated_at: now, days: 30, total: 1, items: [{ ...stalePage(0).items[0], primary_image_tag: undefined }] };
	await page.locator('[data-tfa-action="refresh"]').click();
	const activityError = page.locator('[data-tfa-error="activity"]');
	await expect(activityError).toBeVisible({ timeout: 15_000 });
	await expect(activityError).toContainText('activity unavailable');
	await expect(page.locator('[data-tfa-activity-body]')).toContainText('Playback history unavailable');
	await expect(page.locator('[data-tfa-stale-row="stale-movie"]')).toBeVisible();
	activityFail = false;
	await activityError.getByRole('button', { name: 'Retry' }).click();
	await expect(activityError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-activity-body]')).toContainText('No playback history');

	forbidden = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const forbiddenBanner = page.locator('[data-tfa-forbidden]');
	await expect(forbiddenBanner).toBeVisible({ timeout: 15_000 });
	await expect(forbiddenBanner).toContainText('system:read');
	await expect(page.locator('[data-tfa-error="activity"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="stale"]')).toContainText('Access denied (403)');

	await page.setViewportSize({ width: 390, height: 844 });
	await expectNoOverflow(page);
});

test('native playback page: sign-in state without stored session token', async ({ page, request }) => {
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
		window.location.hash = '#/configurationpage?name=tinyfin-playback';
	});
	await expect(page.getByRole('heading', { name: 'Playback', level: 1, exact: true })).toBeVisible({ timeout: 15_000 });
	const signIn = page.locator('[data-tfa-state="sign-in"]');
	await expect(signIn).toBeVisible();
	await expect(signIn).toContainText('Sign in to view analytics');
	await expect(page.locator('[data-tfa-content]')).toBeHidden();
	await expect(page.locator('[data-tfa-action="refresh"]')).toBeDisabled();
});
