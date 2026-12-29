import { test, expect } from '@playwright/test';
import { login, TINYFIN_URL } from './fixtures';

test.setTimeout(120_000);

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

async function openPerformanceFromDrawer(page: import('@playwright/test').Page) {
	await page.goto('/#/dashboard');
	const drawer = page.locator('[data-tinyfin-drawer]');
	await expect(drawer).toBeVisible({ timeout: 15_000 });
	await expect(drawer.getByRole('button', { name: 'Analytics' })).toHaveAttribute('aria-expanded', 'true');
	await expect(drawer.getByRole('link', { name: 'Overview' })).toBeVisible();
	await expect(drawer.getByRole('link', { name: 'Transcoding' })).toBeVisible();
	const link = drawer.getByRole('link', { name: 'Performance' });
	await expect(link).toBeVisible();
	await link.click();
	await expect(page).toHaveURL(/configurationpage\?name=tinyfin-performance/);
	await expect(page.getByRole('heading', { name: 'Performance', level: 1, exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(link).toHaveAttribute('aria-current', 'page');
	return link;
}

const now = '2026-12-28T12:00:00Z';

const bandwidth = {
	sampled_at: now, window_seconds: 10, idle_ttl_seconds: 30,
	active_sessions: 2, combined_bitrate_bps: 9_500_000, peak_combined_bitrate_bps: 12_000_000,
	truncated: false,
	bitrate_bands: [
		{ key: 'under_2_mbps', label: 'Under 2 Mbps', min_bps: 0, max_bps: 2_000_000, sessions: 0 },
		{ key: '2_to_5_mbps', label: '2-5 Mbps', min_bps: 2_000_000, max_bps: 5_000_000, sessions: 1 },
		{ key: '5_to_10_mbps', label: '5-10 Mbps', min_bps: 5_000_000, max_bps: 10_000_000, sessions: 1 },
		{ key: '10_to_20_mbps', label: '10-20 Mbps', min_bps: 10_000_000, max_bps: 20_000_000, sessions: 0 },
		{ key: 'over_20_mbps', label: '20 Mbps and above', min_bps: 20_000_000, max_bps: null, sessions: 0 },
	],
	sessions: [
		{
			play_session_id: 'ps-1', device_id: 'dev-tv', device_name: 'Living Room TV',
			item_id: 'item-1', item_name: 'Heavy Gear S01E02 - Episode 2',
			owner: 'u-admin', owner_name: 'Admin User', kind: 'hls',
			bytes: 5_000_000, bitrate_bps: 4_000_000, peak_bitrate_bps: 5_000_000,
			started_at: '2026-12-28T11:55:00Z', last_activity: '2026-12-28T12:00:00Z',
		},
		{
			play_session_id: 'ps-2', device_id: 'dev-phone', device_name: 'Phone',
			item_id: 'item-2', item_name: 'Second Movie',
			owner: 'u-admin', owner_name: 'Admin User', kind: 'progressive',
			bytes: 2_500_000, bitrate_bps: 5_500_000, peak_bitrate_bps: 6_000_000,
			started_at: '2026-12-28T11:58:00Z', last_activity: '2026-12-28T12:00:00Z',
		},
	],
};

const longDeviceId = 'dev-old-identifier-that-is-definitely-longer-than-thirty-six-characters';

const devices = {
	generated_at: now, activity_days: 7, activity_entries: 3, total: 2, truncated: false,
	devices: [
		{
			device_id: 'dev-tv', name: 'Living Room TV', app_name: 'Jellyfin Web', app_version: '10.10.0',
			client: 'Jellyfin Web', platform: 'Jellyfin Web', last_user_id: 'u-admin', last_user_name: 'Admin User',
			last_activity: '2026-12-28T11:50:00Z', has_session: true, active_streams: 1,
			streaming_bytes: 5_000_000, bitrate_bps: 4_000_000, recent_activity_count: 2,
			recent_activity_at: '2026-12-28T11:00:00Z', health_score: 100,
			health: {
				score: 100,
				components: [
					{ key: 'recency', label: 'Activity recency', score: 30, max: 30, detail: 'within 1 hour' },
					{ key: 'session', label: 'Session', score: 20, max: 20, detail: 'active session' },
					{ key: 'stream', label: 'Live stream', score: 20, max: 20, detail: 'active' },
					{ key: 'activity_log', label: 'Activity log', score: 20, max: 20, detail: 'recent rows' },
					{ key: 'metadata', label: 'Identity metadata', score: 10, max: 10, detail: 'complete' },
				],
			},
		},
		{
			device_id: longDeviceId, name: 'Old Box', app_name: 'Android', app_version: '',
			client: 'Android', platform: 'Android', last_user_id: 'u-guest', last_user_name: 'Guest User',
			last_activity: '2026-10-01T00:00:00Z', has_session: false, active_streams: 0,
			streaming_bytes: 0, bitrate_bps: 0, recent_activity_count: 0, recent_activity_at: null,
			health_score: 18,
			health: {
				score: 18,
				components: [
					{ key: 'recency', label: 'Activity recency', score: 0, max: 30, detail: 'stale' },
					{ key: 'session', label: 'Session', score: 10, max: 20, detail: 'durable record only' },
					{ key: 'stream', label: 'Live stream', score: 0, max: 20, detail: 'none' },
					{ key: 'activity_log', label: 'Activity log', score: 0, max: 20, detail: 'none' },
					{ key: 'metadata', label: 'Identity metadata', score: 8, max: 10, detail: '3 of 4' },
				],
			},
		},
	],
	platforms: [
		{ platform: 'Jellyfin Web', devices: 1, sessions: 1, active_streams: 1 },
		{ platform: 'Android', devices: 1, sessions: 0, active_streams: 0 },
	],
	codec_matrix: [
		{ video_codec: 'h264', audio_codec: 'aac', active_streams: 1, devices: 1, items: 1 },
		{ video_codec: 'hevc', audio_codec: 'ac3', active_streams: 1, devices: 1, items: 1 },
	],
	transcode_hotspots: [
		{ reason: 'AudioCodecNotSupported', video_codec: 'copy', audio_codec: 'aac', jobs: 1 },
		{ reason: 'VideoCodecNotSupported', video_codec: 'hevc', audio_codec: 'ac3', jobs: 1 },
	],
};

const alerts = {
	generated_at: now,
	thresholds: { max_queue: 5, failure_ratio: 0.25, wait_p95_ms: 5000, capacity_pct: 90, invalid_events: 0 },
	alerts: [
		{
			code: 'transcode_queue_depth', severity: 'warning',
			message: '6 transcode job(s) are waiting in the admission queue (threshold 5).',
			value: 6, threshold: 5, unit: 'jobs',
		},
		{
			code: 'transcode_failure_ratio', severity: 'critical',
			message: '2 failure(s) of 4 completed job(s) (ratio 0.5, threshold 0.25).',
			value: 0.5, threshold: 0.25, unit: 'ratio',
		},
	],
};

test('native performance page: mocked bandwidth, devices and alerts rendering', async ({ page, request }) => {
	await login(page);
	const paths: string[] = [];
	await page.route('**/v1/**', async (route) => {
		const url = new URL(route.request().url());
		paths.push(url.pathname + url.search);
		if (url.pathname === '/v1/analytics/bandwidth') return json(route, 200, bandwidth);
		if (url.pathname === '/v1/analytics/devices') return json(route, 200, devices);
		if (url.pathname === '/v1/analytics/alerts') return json(route, 200, alerts);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + url.pathname });
	});
	await injectShell(page, request);
	await openPerformanceFromDrawer(page);

	await expect(page.locator('.tfp-wrap')).toBeVisible();
	await expect(page.locator('[data-tfp-in-memory]')).toContainText('in memory');
	await expect(page.locator('[data-tfp-in-memory]')).toContainText('restarts');
	await expect(page.locator('[data-tfp-auto-status]')).toHaveText('Auto-refresh off');
	await expect(page.locator('[data-tfp-auto-interval]')).toBeDisabled();
	await page.locator('[data-tfp-auto-refresh]').check();
	await expect(page.locator('[data-tfp-auto-status]')).toContainText('every 10 s');
	await page.locator('[data-tfp-auto-refresh]').uncheck();
	await expect(page.locator('[data-tfp-auto-status]')).toHaveText('Auto-refresh off');
	await expect(page.locator('[data-tfp-updated]')).not.toHaveText('Never', { timeout: 15_000 });

	await expect(page.locator('[data-tfp-metric="active-sessions"]')).toHaveText('2');
	await expect(page.locator('[data-tfp-metric="combined-bitrate"]')).toHaveText('9.50 Mbps');
	await expect(page.locator('[data-tfp-metric="peak-bitrate"]')).toHaveText('12.00 Mbps');
	await expect(page.locator('[data-tfp-metric="window"]')).toHaveText('10 s');
	await expect(page.locator('[data-tfp-metric="idle-ttl"]')).toHaveText('30 s');
	await expect(page.locator('[data-tfp-bandwidth-chart] svg')).toBeVisible();
	await expect(page.locator('[data-tfp-bandwidth-chart] rect[data-tfp-chart-index]')).toHaveCount(2);
	await expect(page.locator('[data-tfp-band="2_to_5_mbps"]')).toContainText('1');
	await expect(page.locator('[data-tfp-band="5_to_10_mbps"]')).toContainText('1');
	const firstSession = page.locator('[data-tfp-session="ps-1"]');
	await expect(firstSession).toContainText('ps-1');
	await expect(firstSession).toContainText('Living Room TV');
	await expect(firstSession).toContainText('Heavy Gear S01E02 - Episode 2');
	await expect(firstSession).toContainText('Admin User');
	await expect(firstSession).toContainText('4.00 Mbps');
	await expect(page.locator('[data-tfp-session="ps-2"]')).toContainText('progressive');

	await expect(page.locator('[data-tfp-device-metric="total"]')).toHaveText('2');
	await expect(page.locator('[data-tfp-device-metric="sessions"]')).toHaveText('1');
	await expect(page.locator('[data-tfp-device-metric="active-streams"]')).toHaveText('1');
	const tvRow = page.locator('[data-tfp-device="dev-tv"]');
	await expect(tvRow).toContainText('Living Room TV');
	await expect(tvRow).toContainText('Jellyfin Web');
	await expect(tvRow).toContainText('v10.10.0');
	await expect(tvRow).toContainText('100 / 100');
	await expect(tvRow.locator('[data-tfp-health-component="recency"]')).toContainText('30/30');
	await expect(tvRow.locator('[data-tfp-health-component="activity_log"]')).toContainText('20/20');
	const oldRow = page.locator(`[data-tfp-device="${longDeviceId}"]`);
	await expect(oldRow).toContainText('18 / 100');
	await expect(oldRow).toContainText('…');
	await expect(oldRow.locator(`[title="${longDeviceId}"]`)).toBeVisible();
	await expect(page.locator('table.tfp-devices-table')).toBeVisible();
	await expect(page.locator('[data-tfp-platform="Jellyfin Web"]')).toContainText('1');
	await expect(page.locator('[data-tfp-codec-row="0"]')).toContainText('h264');
	await expect(page.locator('[data-tfp-codec-row="0"]')).toContainText('aac');
	await expect(page.locator('[data-tfp-hotspot="0"]')).toContainText('AudioCodecNotSupported');
	await expect(page.locator('[data-tfp-hotspot="0"]')).toContainText('copy');

	await expect(page.locator('[data-tfp-thresholds]')).toContainText('max queue 5');
	await expect(page.locator('[data-tfp-thresholds]')).toContainText('failure ratio 0.25');
	const queueAlert = page.locator('[data-tfp-alert="transcode_queue_depth"]');
	await expect(queueAlert).toContainText('warning');
	await expect(queueAlert).toContainText('6 transcode job(s)');
	await expect(queueAlert).toContainText('Value 6 jobs | Threshold 5 jobs');
	await expect(page.locator('[data-tfp-alert="transcode_failure_ratio"]')).toContainText('critical');

	expect(paths).toEqual(expect.arrayContaining([
		'/v1/analytics/bandwidth', '/v1/analytics/devices', '/v1/analytics/alerts',
	]));

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.getByRole('heading', { name: 'Performance', level: 1, exact: true })).toBeVisible();
	await expect(page.locator('[data-tfp-section="alerts"]')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native performance page: empty mocked state, 403 and sign-in states', async ({ page, request }) => {
	await login(page);
	const emptyBandwidth = {
		sampled_at: now, window_seconds: 10, idle_ttl_seconds: 30,
		active_sessions: 0, combined_bitrate_bps: 0, peak_combined_bitrate_bps: 0, truncated: false,
		bitrate_bands: bandwidth.bitrate_bands.map((b) => ({ ...b, sessions: 0 })),
		sessions: [],
	};
	const emptyDevices = {
		generated_at: now, activity_days: 7, activity_entries: 0, total: 0, truncated: false,
		devices: [], platforms: [], codec_matrix: [], transcode_hotspots: [],
	};
	const emptyAlerts = {
		generated_at: now,
		thresholds: { max_queue: 5, failure_ratio: 0.25, wait_p95_ms: 5000, capacity_pct: 90, invalid_events: 0 },
		alerts: [],
	};
	let forbidden = false;
	await page.route('**/v1/**', async (route) => {
		if (forbidden) {
			return json(route, 403, {
				title: 'Forbidden', status: 403, code: 'scope_not_grantable', detail: 'missing scope system:read',
			});
		}
		const url = new URL(route.request().url());
		if (url.pathname === '/v1/analytics/bandwidth') return json(route, 200, emptyBandwidth);
		if (url.pathname === '/v1/analytics/devices') return json(route, 200, emptyDevices);
		if (url.pathname === '/v1/analytics/alerts') return json(route, 200, emptyAlerts);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + url.pathname });
	});
	await injectShell(page, request);
	await openPerformanceFromDrawer(page);

	await expect(page.locator('[data-tfp-bandwidth-chart]')).toContainText('No active bandwidth sessions');
	await expect(page.locator('[data-tfp-sessions-body]')).toContainText('No active sessions');
	await expect(page.locator('[data-tfp-devices-body]')).toContainText('No devices reported');
	await expect(page.locator('[data-tfp-platforms-body]')).toContainText('No client platforms');
	await expect(page.locator('[data-tfp-codecs-body]')).toContainText('No active stream codec data');
	await expect(page.locator('[data-tfp-hotspots-body]')).toContainText('No transcode hotspots');
	await expect(page.locator('[data-tfp-alerts-empty]')).toContainText('No active alerts');

	// 403 state: a non-administrator sees the permission callout and section errors.
	forbidden = true;
	await page.locator('[data-tfp-action="refresh"]').click();
	await expect(page.locator('[data-tfp-forbidden]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfp-forbidden]')).toContainText('Access denied');
	await expect(page.locator('[data-tfp-error="bandwidth"]')).toBeVisible();
	await expect(page.locator('[data-tfp-retry="bandwidth"]')).toBeVisible();

});

test('native performance page: sign-in state without stored session token', async ({ page, request }) => {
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
		window.location.hash = '#/configurationpage?name=tinyfin-performance';
	});
	await expect(page.getByRole('heading', { name: 'Performance', level: 1, exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfp-state="sign-in"]')).toBeVisible();
	await expect(page.locator('[data-tfp-content]')).toBeHidden();
	await expect(page.locator('[data-tfp-action="refresh"]')).toBeDisabled();
});
