import fs from 'node:fs/promises';
import { test, expect } from '@playwright/test';
import { login, TINYFIN_URL } from './fixtures';
import { TINY_PNG, emptyContentInsights, expectNoOverflow, injectShell, json, openAnalyticsPage } from './analytics-helpers';

test.setTimeout(120_000);

const now = '2026-12-28T12:00:00Z';
const longLibrary = 'A very long television library display name used to verify wrapping on mobile screens';
const storage = {
	generated_at: now, total_bytes: 8 * 1024 * 1024, items: 6,
	libraries: [
		{ id: 'lib-1', name: 'Movies', collection_type: 'movies', items: 3, movies: 3, series: 0, episodes: 0, audio: 0, total_bytes: 6 * 1024 * 1024, watched_items: 1 },
		{ id: 'lib-2', name: longLibrary, collection_type: 'tvshows', items: 3, movies: 0, series: 1, episodes: 1, audio: 2, total_bytes: 2 * 1024 * 1024, watched_items: 0 },
	],
	largest: null, smallest: null,
};
const content = {
	generated_at: now, media_type: 'all',
	summary: { items: 6, movies: 3, series: 1, episodes: 1, audio: 2, total_bytes: 8 * 1024 * 1024, runtime_seconds: 36000, watched_items: 1, watched_percent: 16.67 },
	extremes: {
		largest: { id: 'big', name: 'Big Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 3 * 1024 * 1024, runtime_seconds: 7200, primary_image_tag: 'img-big' },
		smallest: { id: 'audio-none', name: 'No Art Song', type: 'Audio', library_id: 'lib-2', library_name: longLibrary, size_bytes: 30, runtime_seconds: 60 },
		longest: { id: 'big', name: 'Big Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 3 * 1024 * 1024, runtime_seconds: 7200, primary_image_tag: 'img-big' },
		shortest: { id: 'audio-none', name: 'No Art Song', type: 'Audio', library_id: 'lib-2', library_name: longLibrary, size_bytes: 30, runtime_seconds: 60 },
		newest: { id: 'big', name: 'Big Movie', type: 'Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 3 * 1024 * 1024, date_created: now, primary_image_tag: 'img-big' },
		oldest: { id: 'audio-none', name: 'No Art Song', type: 'Audio', library_id: 'lib-2', library_name: longLibrary, size_bytes: 30, date_created: '2025-01-02T00:00:00Z' },
	},
	distributions: {
		resolution: [
			{ value: '1920x1080', items: 4, bytes: 4 * 1024 * 1024 },
			{ value: '1280x720', items: 2, bytes: 1024 * 1024 },
		],
		video_codec: [
			{ value: 'h264', items: 5, bytes: 4 * 1024 * 1024 },
			{ value: 'hevc', items: 1, bytes: 1024 * 1024 },
		],
	},
	additions: Array.from({ length: 12 }, (_, i) => ({ month: `2026-${String(i + 1).padStart(2, '0')}`, count: i < 6 ? 2 : 0 })),
};
const contentInsights = {
	...emptyContentInsights(now),
	limit: 20,
	movies: {
		total: 3, total_bytes: 6 * 1024 * 1024, returned: 3, omitted: 0, truncated: false,
		items: [
			{ id: 'big', name: 'Big Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 3 * 1024 * 1024, resolution: '1920x1080', video_codec: 'h264', watched: true, primary_image_tag: 'img-big' },
			{ id: 'small', name: 'Small Movie With A Deliberately Long Name That Wraps', library_id: 'lib-1', library_name: 'Movies', size_bytes: 2 * 1024 * 1024, resolution: '1280x720', video_codec: 'hevc', watched: false, primary_image_tag: 'img-bad' },
			{ id: 'none', name: 'No Poster Movie', library_id: 'lib-1', library_name: 'Movies', size_bytes: 1024 * 1024, resolution: '1280x720', video_codec: 'h264', watched: false },
		],
	},
	series: {
		total: 1, total_bytes: 2 * 1024 * 1024, returned: 1, omitted: 0, truncated: false,
		items: [
			{ id: 'series-1', name: 'Long Show', library_id: 'lib-2', library_name: longLibrary, size_bytes: 2 * 1024 * 1024, episode_count: 12, season_count: 2, community_rating: 8.2, watched: true, primary_image_tag: 'img-series' },
		],
	},
	rating_scatter: {
		total: 1, unrated: 2, returned: 1, omitted: 0, truncated: false,
		items: [
			{ id: 'big', name: 'Big Movie', community_rating: 8.5, production_year: 2020, runtime_seconds: 7200, size_bytes: 3 * 1024 * 1024, primary_image_tag: 'img-big' },
		],
	},
	audio: {
		items: 2, total_bytes: 80, runtime_seconds: 300, watched_items: 1, watched_percent: 50,
		distributions: {
			audio_codec: [{ value: 'flac', items: 1, bytes: 50 }, { value: 'mp3', items: 1, bytes: 30 }],
			container: [{ value: 'flac', items: 1, bytes: 50 }, { value: 'mp3', items: 1, bytes: 30 }],
			genre: [
				{ value: 'rock', items: 1, bytes: 50 },
				{ value: 'jazz', items: 1, bytes: 30 },
				{ value: 'alternative;ambient;downtempo;electronic;electronic;house;pop;rock;rock;techno;trip hop', items: 1, bytes: 10 },
			],
			decade: [{ value: '2010s', items: 1, bytes: 50 }, { value: '1990s', items: 1, bytes: 30 }],
		},
		top_items: [
			{
				id: 'song-1', name: 'An Extraordinarily Long Song Title That Still Wraps Cleanly', album: 'Long Album', album_artist: 'The Artist',
				size_bytes: 50, runtime_seconds: 180, watched: true, primary_image_tag: 'img-album', primary_image_item_id: 'album-1',
			},
			{ id: 'song-2', name: 'No Cover Song', album: 'Second Album', album_artist: 'Another Artist', size_bytes: 30, runtime_seconds: 120, watched: false },
		],
	},
};

test('native content page: real server data, seeded artwork and mobile layout', async ({ page, request }) => {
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
	await openAnalyticsPage(page, 'Content', 'tinyfin-content', 'Content');

	await expect(page.locator('[data-tfa-content-metric="items"]')).toHaveText('1', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-content-metric="movies"]')).toHaveText('1');
	await expect(page.locator('[data-tfa-extreme="largest"]')).toContainText('Tinyfin E2E Sample');
	await expect(page.locator('[data-tfa-additions] svg')).toBeVisible();
	await expect(page.locator('[data-tfa-distribution] [data-tfa-dist-row]').first()).toBeVisible();
	await expect(page.locator('[data-tfa-movie-row="item-e2e-sample"]')).toContainText('Tinyfin E2E Sample');
	await expect(page.locator('[data-tfa-audio-empty]')).toBeVisible();
	await expect(page.locator('[data-tfa-audio-empty]')).toContainText('No audio items in scope');

	const extremeArt = page.locator('[data-tfa-extreme="largest"] [data-tfa-art-state="loaded"]');
	await expect(extremeArt).toBeVisible({ timeout: 15_000 });
	const extremeImg = extremeArt.locator('img');
	expect(await extremeImg.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
	expect(await extremeImg.getAttribute('src')).toContain('/Items/item-e2e-sample/Images/Primary?tag=e2e-poster&fillWidth=96&fillHeight=144&quality=85');
	const movieArt = page.locator('[data-tfa-movie-row="item-e2e-sample"] [data-tfa-art-state="loaded"]');
	await expect(movieArt).toBeVisible({ timeout: 15_000 });

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-section="insights"]')).toBeVisible();
	await expectNoOverflow(page);
});

test('native content page: populated content, audio top items, artwork fallbacks, filters and exports', async ({ page, request }) => {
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
		if (path === '/v1/analytics/content') return json(route, 200, content);
		if (path === '/v1/analytics/content-insights') return json(route, 200, contentInsights);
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
	await openAnalyticsPage(page, 'Content', 'tinyfin-content', 'Content');

	await expect(page.locator('[data-tfa-content-metric="items"]')).toHaveText('6', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-content-metric="watched-percent"]')).toHaveText('16.67 %');
	await expect(page.locator('[data-tfa-extreme="largest"]')).toContainText('Big Movie');
	await expect(page.locator('[data-tfa-extreme="smallest"]')).toContainText('No Art Song');
	const largestArt = page.locator('[data-tfa-extreme="largest"] [data-tfa-art-state="loaded"]');
	await expect(largestArt).toBeVisible({ timeout: 15_000 });
	const smallestArt = page.locator('[data-tfa-extreme="smallest"] [data-tfa-art-state="missing"]');
	await expect(smallestArt.locator('.tfa-art-placeholder')).toBeVisible();
	await expect(smallestArt).toHaveAttribute('data-tfa-art', 'audio');
	await expect(page.locator('[data-tfa-additions] svg')).toBeVisible();
	await expect(page.locator('[data-tfa-distribution] [data-tfa-dist-row]')).toContainText(['1920x1080', '1280x720']);

	// Movie/series/rating tables carry artwork; a broken image falls back to the placeholder.
	await expect(page.locator('[data-tfa-insights-movies] svg[data-tfa-treemap="movies"]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-movie-row="big"] [data-tfa-art-state="loaded"]')).toBeVisible({ timeout: 15_000 });
	const badArt = page.locator('[data-tfa-movie-row="small"] [data-tfa-art-state="error"]');
	await expect(badArt).toBeVisible({ timeout: 15_000 });
	await expect(badArt.locator('.tfa-art-placeholder')).toBeVisible();
	await expect(badArt.locator('img')).toHaveCount(0);
	await expect(page.locator('[data-tfa-movie-row="none"] [data-tfa-art-state="missing"] .tfa-art-placeholder')).toBeVisible();
	expect(imageRequests.some((u) => u.includes('/Items/none/'))).toBe(false);
	await expect(page.locator('[data-tfa-series-row="series-1"] [data-tfa-art-state="loaded"]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-rating-row="big"] [data-tfa-art-state="loaded"]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-insights-ratings] svg[data-tfa-scatter="ratings"]')).toBeVisible();
	await expect(page.locator('[data-tfa-ratings-note]')).toContainText('2 unrated movie(s) omitted');

	// Audio coverage includes top items (album-art inheritance) and distributions.
	await expect(page.locator('[data-tfa-audio-metric="items"]')).toHaveText('2');
	await expect(page.locator('[data-tfa-audio-empty]')).toBeHidden();
	const audioRow1 = page.locator('[data-tfa-audio-item="song-1"]');
	await expect(audioRow1).toContainText('Long Album · The Artist');
	await expect(audioRow1).toContainText('50 B');
	await expect(audioRow1).toContainText('3 min');
	await expect(audioRow1).toContainText('Watched');
	const audioArt = audioRow1.locator('[data-tfa-art-state="loaded"]');
	await expect(audioArt).toBeVisible({ timeout: 15_000 });
	await expect(audioArt).toHaveAttribute('data-tfa-art', 'audio');
	const audioImg = audioArt.locator('img');
	expect(await audioImg.getAttribute('src')).toContain('/Items/album-1/Images/Primary?tag=img-album&fillWidth=96&fillHeight=96&quality=85');
	expect(await audioImg.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
	const audioRow2 = page.locator('[data-tfa-audio-item="song-2"]');
	await expect(audioRow2).toContainText('No Cover Song');
	await expect(audioRow2.locator('[data-tfa-art-state="missing"] .tfa-art-placeholder')).toBeVisible();
	expect(imageRequests.some((u) => u.includes('/Items/song-2/'))).toBe(false);
	await expect(page.locator('[data-tfa-audio-dist="audio_codec"] [data-tfa-audio-row="audio_codec:flac"]')).toContainText('flac');
	await expect(page.locator('[data-tfa-audio-dist="genre"] [data-tfa-audio-row^="genre:alternative;"]')).toBeVisible();

	// Filters target the content and content-insights endpoints.
	await expect.poll(() => page.locator('[data-tfa-library] option').count()).toBeGreaterThan(1);
	await page.locator('[data-tfa-content-media]').selectOption('movie');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/content?') && r.includes('media_type=movie'))).toBe(true);
	await page.locator('[data-tfa-content-dimension]').selectOption('video_codec');
	await expect(page.locator('[data-tfa-distribution] [data-tfa-dist-row]')).toContainText(['h264', 'hevc']);
	await page.locator('[data-tfa-library]').selectOption('lib-2');
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/content?') && r.includes('library=lib-2'))).toBe(true);
	await expect.poll(() => requests.some((r) => r.startsWith('/v1/analytics/content-insights?') && r.includes('library=lib-2'))).toBe(true);
	await expect(page.locator('[data-tfa-movie-row="big"]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-audio-item="song-1"]')).toBeVisible({ timeout: 15_000 });

	// Client-side CSV exports for every block.
	const contentCsv = await (async () => {
		const [download] = await Promise.all([page.waitForEvent('download'), page.locator('[data-tfa-export="content"]').click()]);
		expect(download.suggestedFilename()).toBe('tinyfin-content.csv');
		return fs.readFile(await download.path() as string, 'utf8');
	})();
	expect(contentCsv).toContain('dimension,value,items,bytes');
	expect(contentCsv).toContain('video_codec,h264,5');
	for (const [selector, filename, needle] of [
		['[data-tfa-export="insights-movies"]', 'tinyfin-insights-movies.csv', 'big,Big Movie,Movies,3145728,1920x1080,h264,true'],
		['[data-tfa-export="insights-series"]', 'tinyfin-insights-series.csv', 'series-1,Long Show'],
		['[data-tfa-export="insights-ratings"]', 'tinyfin-insights-ratings.csv', 'big,Big Movie,8.5,2020,7200,3145728'],
		['[data-tfa-export="insights-audio"]', 'tinyfin-insights-audio.csv', 'distribution,audio_codec,flac,1,50'],
	] as const) {
		const [download] = await Promise.all([page.waitForEvent('download'), page.locator(selector).click()]);
		expect(download.suggestedFilename()).toBe(filename);
		const csv = await fs.readFile(await download.path() as string, 'utf8');
		expect(csv).toContain(needle);
	}

	for (const header of authHeaders) {
		expect(header).toContain('MediaBrowser');
		expect(header).toContain('Token="');
	}
	for (const requested of requests) {
		expect(requested).not.toMatch(/token|api_key|apikey/i);
	}

	await page.setViewportSize({ width: 1440, height: 900 });
	await expect(page.getByRole('heading', { name: 'Content insights', level: 2, exact: true })).toBeVisible();
	await expectNoOverflow(page);
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-treemap="movies"]')).toBeVisible();
	await expect(page.locator('[data-tfa-audio-item="song-1"]')).toBeVisible();
	await expectNoOverflow(page);
});

test('native content page: empty, partial error retry and 403 states', async ({ page, request }) => {
	await login(page);
	const emptyContent = {
		generated_at: now, media_type: 'all',
		summary: { items: 0, movies: 0, series: 0, episodes: 0, audio: 0, total_bytes: 0, runtime_seconds: 0, watched_items: 0, watched_percent: 0 },
		extremes: {}, distributions: {}, additions: [],
	};
	let contentFail = false;
	let insightsFail = false;
	let forbidden = false;
	await page.route('**/v1/**', async (route) => {
		const path = new URL(route.request().url()).pathname;
		if (forbidden) return json(route, 403, { type: 'about:blank', title: 'Forbidden', status: 403, code: 'scope_not_grantable', detail: 'missing scope: system:read' });
		if (path === '/v1/analytics/storage') return json(route, 200, { ...storage, libraries: [] });
		if (path === '/v1/analytics/content') {
			if (contentFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'content unavailable' });
			return json(route, 200, emptyContent);
		}
		if (path === '/v1/analytics/content-insights') {
			if (insightsFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'insights unavailable' });
			return json(route, 200, emptyContentInsights(now));
		}
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await injectShell(page, request);
	await openAnalyticsPage(page, 'Content', 'tinyfin-content', 'Content');

	await expect(page.locator('[data-tfa-content-metric="items"]')).toHaveText('0', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-insights-empty="movies"]')).toContainText('No movies in scope');
	await expect(page.locator('[data-tfa-insights-empty="series"]')).toContainText('No series with episodes');
	await expect(page.locator('[data-tfa-insights-empty="ratings"]')).toContainText('No rated movies');
	await expect(page.locator('[data-tfa-audio-empty]')).toBeVisible();
	await expect(page.locator('[data-tfa-audio-dist="audio_codec"]')).toContainText('No audio data for this dimension');
	await expect(page.locator('[data-tfa-audio-items] li')).toHaveCount(0);

	// Content fails while insights still renders.
	contentFail = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const contentError = page.locator('[data-tfa-error="content"]');
	await expect(contentError).toBeVisible({ timeout: 15_000 });
	await expect(contentError).toContainText('content unavailable');
	await expect(page.locator('[data-tfa-insights-empty="movies"]')).toBeVisible();
	contentFail = false;
	await contentError.getByRole('button', { name: 'Retry' }).click();
	await expect(contentError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-content-metric="items"]')).toHaveText('0');

	// Insights fails while content still renders.
	insightsFail = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const insightsError = page.locator('[data-tfa-error="insights"]');
	await expect(insightsError).toBeVisible({ timeout: 15_000 });
	await expect(insightsError).toContainText('insights unavailable');
	await expect(page.locator('[data-tfa-content-metric="items"]')).toHaveText('0');
	insightsFail = false;
	await insightsError.getByRole('button', { name: 'Retry' }).click();
	await expect(insightsError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-insights-empty="movies"]')).toBeVisible();

	forbidden = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const forbiddenBanner = page.locator('[data-tfa-forbidden]');
	await expect(forbiddenBanner).toBeVisible({ timeout: 15_000 });
	await expect(forbiddenBanner).toContainText('system:read');
	await expect(page.locator('[data-tfa-error="content"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="insights"]')).toContainText('Access denied (403)');

	await page.setViewportSize({ width: 390, height: 844 });
	await expectNoOverflow(page);
});
