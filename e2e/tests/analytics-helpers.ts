import { expect, type APIRequestContext, type Page, type Route } from '@playwright/test';
import { TINYFIN_URL } from './fixtures';

// 1x1 opaque PNG returned by mocked item-image routes so naturalWidth is > 0.
export const TINY_PNG = Buffer.from(
	'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==',
	'base64',
);

export async function injectShell(page: Page, request: APIRequestContext) {
	const shellResponse = await request.get(`${TINYFIN_URL}/web/tinyfin/shell.js`);
	expect(shellResponse.status()).toBe(200);
	await page.addScriptTag({ type: 'module', content: await shellResponse.text() });
}

export function json(route: Route, status: number, body: unknown) {
	return route.fulfill({
		status,
		contentType: status >= 400 ? 'application/problem+json' : 'application/json',
		body: JSON.stringify(body),
	});
}

export async function openAnalyticsPage(
	page: Page,
	label: string,
	pageName: string,
	heading: string,
) {
	await page.goto('/#/dashboard');
	const drawer = page.locator('[data-tinyfin-drawer]');
	await expect(drawer).toBeVisible({ timeout: 15_000 });
	await expect(drawer.getByRole('button', { name: 'Analytics' })).toHaveAttribute('aria-expanded', 'true');
	await expect(drawer.getByRole('button', { name: 'Advanced' })).toHaveAttribute('aria-expanded', 'true');
	for (const name of ['Overview', 'Playback', 'Content', 'Storage & quality', 'Transcoding', 'Performance']) {
		await expect(drawer.getByRole('link', { name, exact: true })).toBeVisible();
	}
	await expect(drawer.getByRole('link', { name: 'API keys', exact: true })).toBeVisible();
	await expect(drawer.getByRole('link', { name: 'Plugins', exact: true })).toBeVisible();
	const link = drawer.getByRole('link', { name: label, exact: true });
	await link.click();
	await expect(page).toHaveURL(new RegExp(`configurationpage\\?name=${pageName}`));
	await expect(page.getByRole('heading', { name: heading, level: 1, exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(link).toHaveAttribute('aria-current', 'page');
	return link;
}

export async function expectNoOverflow(page: Page) {
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
}

export function emptyContentInsights(now = '2026-12-28T12:00:00Z') {
	return {
		generated_at: now,
		limit: 20,
		snapshot_window: { from: '2026-09-30', to: now.slice(0, 10), days: 90 },
		movies: { total: 0, total_bytes: 0, returned: 0, omitted: 0, truncated: false, items: [] },
		series: { total: 0, total_bytes: 0, returned: 0, omitted: 0, truncated: false, items: [] },
		rating_scatter: { total: 0, unrated: 0, returned: 0, omitted: 0, truncated: false, items: [] },
		growth: { status: 'empty', from: null, to: null, snapshot_days: 0, days: [], first: null, last: null, delta_bytes: 0, delta_items: 0, estimated_daily_bytes: null },
		quality: { snapshot_days: 0, days: [] },
		audio: {
			items: 0, total_bytes: 0, runtime_seconds: 0, watched_items: 0, watched_percent: 0,
			distributions: { audio_codec: [], container: [], genre: [], decade: [] },
			top_items: [],
		},
	};
}
