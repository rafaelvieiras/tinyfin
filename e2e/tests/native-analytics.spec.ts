import { test, expect } from '@playwright/test';
import { login, TINYFIN_URL } from './fixtures';

test.setTimeout(120_000);

// Native analytics page and shell link (docs/24-telemetry-analytics.md,
// docs/17-native-api.md) driven against a real unmodified jellyfin-web build.
//
// As in native-keys.spec.ts and native-plugins.spec.ts, the /v1 requests made
// from the webpack dev-server origin are forwarded to Tinyfin, and the shell
// script the production server injects into index.html is loaded explicitly.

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

async function openAnalyticsFromDrawer(page: import('@playwright/test').Page) {
	await page.goto('/#/dashboard');
	const drawerGroup = page.locator('[data-tinyfin-drawer]');
	await expect(drawerGroup).toBeVisible({ timeout: 15_000 });
	await expect(drawerGroup.getByRole('link', { name: 'API keys' })).toBeVisible();
	await expect(drawerGroup.getByRole('link', { name: 'Plugins' })).toBeVisible();
	const analyticsLink = drawerGroup.getByRole('link', { name: 'Analytics' });
	await expect(analyticsLink).toBeVisible();
	await analyticsLink.click();
	await expect(page).toHaveURL(/configurationpage\?name=tinyfin-analytics/);
	await expect(page.getByRole('heading', { name: 'Analytics', level: 1, exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(analyticsLink).toHaveAttribute('aria-current', 'page');
	return analyticsLink;
}

test('native analytics: drawer link, real server empty state and mobile layout', async ({ page, request }) => {
	await login(page);
	await forwardV1(page, request);
	await injectShell(page, request);
	await openAnalyticsFromDrawer(page);

	await expect(page.locator('.tfa-wrap')).toBeVisible();
	await expect(page.locator('[data-tfa-in-memory]')).toContainText('in memory');
	await expect(page.locator('[data-tfa-in-memory]')).toContainText('resets when the server restarts');
	await expect(page.locator('[data-tfa-auto-status]')).toHaveText('Auto-refresh off');
	await expect(page.locator('[data-tfa-auto-interval]')).toBeDisabled();
	await page.locator('[data-tfa-auto-refresh]').check();
	await expect(page.locator('[data-tfa-auto-status]')).toContainText('every 10 s');
	await expect(page.locator('[data-tfa-auto-interval]')).toBeEnabled();
	await page.locator('[data-tfa-auto-refresh]').uncheck();
	await expect(page.locator('[data-tfa-auto-status]')).toHaveText('Auto-refresh off');
	await expect(page.locator('[data-tfa-updated]')).not.toHaveText('Never', { timeout: 15_000 });

	// Against the real server the recorder starts with empty event/histogram
	// windows and the scheduler has no jobs: the empty states are shown.
	await expect(page.locator('[data-tfa-metric="invalid"]')).toHaveText('0', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-metric="running-jobs"]')).toHaveText('0');
	await expect(page.locator('[data-tfa-metric="ring-capacity"]')).not.toHaveText('Loading…');
	await expect(page.locator('[data-tfa-section="jobs"]')).toContainText('No transcode jobs', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-section="jobs"]')).toContainText('No owner quotas');
	await expect(page.locator('[data-tfa-events-body]')).toContainText('No events recorded yet', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-histogram]')).toContainText('No wait-time samples recorded yet');
	await expect(page.locator('[data-tfa-histogram-count]')).toHaveText('0');
	await expect(page.locator('[data-tfa-histogram-sum]')).toHaveText('0 ms');
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

	// Mobile width: no horizontal overflow and the page stays usable.
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.getByRole('heading', { name: 'Analytics', level: 1, exact: true })).toBeVisible();
	await expect(page.locator('[data-tfa-section="jobs"]')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native analytics: populated overview, workers, jobs, events filter, load more and histogram', async ({ page, request }) => {
	await login(page);

	const now = '2026-12-28T12:00:00Z';
	let jobsTruncated = false;
	const eventRequests: string[] = [];
	const authHeaders: string[] = [];

	const summary = {
		generated_at: now,
		counters: { 'analytics.api.requests': 8, 'transcode.worker.errors': 0 },
		gauges: { 'transcode.jobs.running': 1, 'transcode.jobs.queued': 1 },
		histograms: {
			'transcode.job.wait_ms': { count: 3, sum: 420, buckets: [1, 5, 10], counts: [0, 1, 1, 1] },
		},
		event_counts: { 'transcode.job.queued': 2, 'transcode.job.started': 1 },
		invalid: 4,
		ring: {
			capacity: 512,
			retained: 7,
			oldest_event_at: '2026-12-28T11:50:00Z',
			newest_event_at: '2026-12-28T11:59:30Z',
		},
		recent_events: [],
	};
	const workers = {
		generated_at: now,
		workers: [
			{
				id: 'local', kind: 'local',
				capacity: { cpu: 8, gpu: 0 }, used: { cpu: 1, gpu: 0 }, reserved: { cpu: 2, gpu: 0 },
				running_jobs: 1, finished_jobs: 3,
			},
			{
				id: 'remote-gpu', kind: 'remote',
				capacity: { cpu: 4, gpu: 2 }, used: { cpu: 2, gpu: 1 }, reserved: { cpu: 2, gpu: 1 },
				running_jobs: 1, finished_jobs: 0,
			},
		],
	};
	const jobs = () => ({
		generated_at: now,
		jobs: [
			{
				key: 'job-1', owner: 'owner-admin', owner_name: 'Admin User',
				item_id: 'item-42', item_name: 'Heavy Gear S01E02 · Episódio 2',
				video_codec: 'copy', audio_codec: 'aac', transcode_reasons: ['AudioCodecNotSupported'],
				worker_id: 'local', state: 'running',
				cost: { cpu: 1, gpu: 0 },
				enqueued_at: '2026-12-28T11:59:50Z', started_at: now, finished_at: null,
				wait_ms: 120, run_ms: 4000,
			},
			{
				key: 'job-2', owner: 'owner-guest', owner_name: 'Guest User',
				item_id: 'item-43', item_name: 'Another Movie',
				video_codec: 'h264', audio_codec: 'aac', transcode_reasons: ['VideoCodecNotSupported', 'AudioCodecNotSupported'],
				worker_id: null, state: 'queued',
				cost: { cpu: 1, gpu: 0 }, enqueued_at: '2026-12-28T11:59:59Z',
				started_at: null, finished_at: null, wait_ms: 300, run_ms: null,
			},
		],
		owners: [
			{ owner: 'owner-admin', owner_name: 'Admin User', active: 1, queued: 0, quota: 3 },
			{ owner: 'owner-guest', owner_name: 'Guest User', active: 0, queued: 1, quota: null },
		],
		summary: {
			workers: 2, running: 1, starting: 0, queued: 1, finished_held: 2,
			tracked: 3, owners: 2, max_per_user: 3,
		},
		truncated: jobsTruncated,
	});
	const ev = (seq: number, name: string, extra: Record<string, unknown> = {}) => ({
		seq, name, at: '2026-12-28T11:59:0' + (seq % 10) + 'Z',
		description: name === 'transcode.job.failed' ? 'A transcode worker or ffmpeg process failed.' : 'Lifecycle event description.',
		owner: 'owner-admin', owner_name: 'Admin User', device_id: '', job_key: 'job-1', worker: 'local',
		item_id: 'item-42', item_name: 'Heavy Gear S01E02 · Episódio 2', result: 'ok', reason: '', duration_ms: 120, ...extra,
	});
	const histogram = {
		metric: 'transcode.job.wait_ms', unit: 'ms',
		count: 3, sum: 420, buckets: [1, 5, 10], counts: [0, 1, 1, 1],
	};

	await page.route('**/v1/**', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		const path = url.pathname;
		authHeaders.push(req.headers()['authorization'] || '');
		if (path === '/v1/analytics/summary') return json(route, 200, summary);
		if (path === '/v1/transcode/workers') return json(route, 200, workers);
		if (path === '/v1/transcode/jobs') return json(route, 200, jobs());
		if (path === '/v1/analytics/histograms/transcode.job.wait_ms') return json(route, 200, histogram);
		if (path === '/v1/analytics/history') {
			eventRequests.push(url.pathname + url.search);
			const params = url.searchParams;
			const type = params.get('type');
			const cursor = params.get('cursor');
			if (type === 'transcode.job.queued') {
				return json(route, 200, { events: [ev(12, 'transcode.job.queued', { result: '', reason: 'admitted', duration_ms: 0 })], next_cursor: null });
			}
			if (cursor === 'cursor-1') {
				return json(route, 200, { events: [ev(14, 'transcode.job.failed', { result: 'failed', reason: 'worker start failed', duration_ms: 45 })], next_cursor: null });
			}
			return json(route, 200, {
				events: [
					ev(12, 'transcode.job.queued', { result: '', reason: 'admitted', duration_ms: 0 }),
					ev(13, 'transcode.job.started', { result: 'ok', reason: '', duration_ms: 120 }),
				],
				next_cursor: 'cursor-1',
			});
		}
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});

	await injectShell(page, request);
	await openAnalyticsFromDrawer(page);

	// Every /v1 request used the stored MediaBrowser session credential, none
	// put a token in the query string.
	expect(authHeaders.length).toBeGreaterThan(0);
	for (const header of authHeaders) {
		expect(header).toContain('MediaBrowser');
		expect(header).toContain('Token="');
	}
	for (const requested of eventRequests) {
		expect(requested).not.toMatch(/token|api_key|apikey/i);
	}

	// Overview cards.
	await expect(page.locator('[data-tfa-metric="running-jobs"]')).toHaveText('1', { timeout: 15_000 });
	await expect(page.locator('[data-tfa-metric="queued-jobs"]')).toHaveText('1');
	await expect(page.locator('[data-tfa-metric="owners"]')).toHaveText('2');
	await expect(page.locator('[data-tfa-metric="workers"]')).toHaveText('2');
	await expect(page.locator('[data-tfa-metric="invalid"]')).toHaveText('4');
	await expect(page.locator('[data-tfa-metric="ring-capacity"]')).toHaveText('512');
	await expect(page.locator('[data-tfa-metric="ring-retained"]')).toHaveText('7');
	await expect(page.locator('[data-tfa-metric="ring-freshness"]')).not.toHaveText('—');

	// Workers table.
	const localWorker = page.locator('[data-tfa-worker="local"]');
	await expect(localWorker).toBeVisible();
	await expect(localWorker).toContainText('local');
	await expect(localWorker).toContainText('CPU 8');
	await expect(localWorker).toContainText('CPU 2');
	await expect(localWorker).toContainText('3');
	const remoteWorker = page.locator('[data-tfa-worker="remote-gpu"]');
	await expect(remoteWorker).toContainText('remote');
	await expect(remoteWorker).toContainText('GPU 2');

	// Jobs summary, rows and owner quotas.
	await expect(page.locator('[data-tfa-job-summary="running"]')).toHaveText('1');
	await expect(page.locator('[data-tfa-job-summary="starting"]')).toHaveText('0');
	await expect(page.locator('[data-tfa-job-summary="queued"]')).toHaveText('1');
	await expect(page.locator('[data-tfa-job-summary="finished-held"]')).toHaveText('2');
	await expect(page.locator('[data-tfa-job-summary="owners"]')).toHaveText('2');
	await expect(page.locator('[data-tfa-job-summary="max-per-user"]')).toHaveText('3');
	const runningJob = page.locator('[data-tfa-job-key="job-1"]');
	await expect(runningJob).toContainText('Admin User');
	await expect(runningJob).toContainText('owner-admin');
	await expect(runningJob).toContainText('Heavy Gear S01E02 · Episódio 2');
	await expect(runningJob).toContainText('item-42');
	await expect(runningJob).toContainText('Audio transcode');
	await expect(runningJob).toContainText('audio codec not supported');
	await expect(runningJob).toContainText('local');
	await expect(runningJob).toContainText('running');
	await expect(runningJob).toContainText('120 ms');
	await expect(runningJob).toContainText('4000 ms');
	const queuedJob = page.locator('[data-tfa-job-key="job-2"]');
	await expect(queuedJob).toContainText('queued');
	await expect(queuedJob).toContainText('300 ms');
	await expect(page.locator('[data-tfa-owner="owner-admin"]')).toContainText('Admin User');
	await expect(page.locator('[data-tfa-owner="owner-admin"]')).toContainText('owner-admin');
	await expect(page.locator('[data-tfa-owner="owner-admin"]')).toContainText('3');
	await expect(page.locator('[data-tfa-owner="owner-guest"]')).toContainText('Unlimited');
	await expect(page.locator('[data-tfa-truncated]')).toBeHidden();

	// Events: initial page, next_cursor Load more, then type filtering.
	await expect(page.locator('[data-tfa-events-body] tr[data-tfa-event-seq]')).toHaveCount(2, { timeout: 15_000 });
	const firstEventRow = page.locator('[data-tfa-event-seq="12"]');
	await expect(firstEventRow).toContainText('Transcode job queued');
	await expect(firstEventRow).toContainText('Admin User');
	await expect(firstEventRow).toContainText('Heavy Gear S01E02 · Episódio 2');
	await expect(firstEventRow).toContainText('Lifecycle event description.');
	let eventsText = await page.locator('[data-tfa-events-body]').innerText();
	expect(eventsText).not.toContain('undefined');
	expect(eventsText).not.toContain('null');
	await expect(page.locator('[data-tfa-events-status]')).toContainText('Showing 2 events');
	const loadMore = page.locator('[data-tfa-action="load-more"]');
	await expect(loadMore).toBeVisible();
	await loadMore.click();
	await expect(page.locator('[data-tfa-events-body] tr[data-tfa-event-seq]')).toHaveCount(3);
	await expect(page.locator('[data-tfa-event-seq="14"]')).toContainText('Transcode job failed');
	await expect(page.locator('[data-tfa-event-seq="14"]')).toContainText('transcode.job.failed');
	await expect(page.locator('[data-tfa-event-seq="14"]')).toContainText('A transcode worker or ffmpeg process failed.');
	await expect(page.locator('[data-tfa-event-seq="14"]')).toContainText('worker start failed');
	await expect(page.locator('[data-tfa-event-seq="14"]')).toContainText('45 ms');
	await expect(loadMore).toBeHidden();
	expect(eventRequests.every((u) => u.startsWith('/v1/analytics/history'))).toBe(true);
	expect(eventRequests.some((u) => u.includes('cursor=cursor-1'))).toBe(true);

	const filter = page.locator('[data-tfa-event-filter]');
	await expect(filter.locator('option')).toContainText(['All events', 'transcode.job.queued', 'transcode.job.started']);
	await filter.selectOption('transcode.job.queued');
	await expect(page.locator('[data-tfa-events-body] tr[data-tfa-event-seq]')).toHaveCount(1);
	await expect(page.locator('[data-tfa-event-seq="12"]')).toContainText('transcode.job.queued');
	await expect(page.locator('[data-tfa-events-body]')).toContainText('admitted');
	await expect(loadMore).toBeHidden();
	expect(eventRequests.some((u) => u.includes('type=transcode.job.queued'))).toBe(true);
	await filter.selectOption('');
	await expect(page.locator('[data-tfa-events-body] tr[data-tfa-event-seq]')).toHaveCount(2);

	// Histogram: accessible CSS bars with bucket labels and counts plus numeric stats.
	await expect(page.locator('[data-tfa-histogram-count]')).toHaveText('3');
	await expect(page.locator('[data-tfa-histogram-sum]')).toHaveText('420 ms');
	const buckets = page.locator('[data-tfa-bucket]');
	await expect(buckets).toHaveCount(4);
	await expect(buckets.nth(0)).toContainText('≤ 1 ms');
	await expect(buckets.nth(0).locator('[data-tfa-bucket-count]')).toHaveText('0');
	await expect(buckets.nth(1)).toContainText('≤ 5 ms');
	await expect(buckets.nth(1).locator('[data-tfa-bucket-count]')).toHaveText('1');
	await expect(buckets.nth(2)).toContainText('≤ 10 ms');
	await expect(buckets.nth(3)).toContainText('> 10 ms');
	await expect(buckets.nth(3)).toHaveAttribute('aria-label', /> 10 ms: 1 sample/);

	// Truncated warning appears when the server signals truncation.
	jobsTruncated = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	await expect(page.locator('[data-tfa-truncated]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-job-summary="running"]')).toHaveText('1');

	// No horizontal overflow on mobile with populated tables.
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tfa-job-key="job-1"]')).toBeVisible();

	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native analytics: partial failure retry, summary retry and 403 forbidden state', async ({ page, request }) => {
	await login(page);

	let jobsFail = true;
	let summaryFail = false;
	let forbidden = false;

	const summary = {
		generated_at: '2026-12-28T12:00:00Z',
		counters: {},
		gauges: { 'transcode.jobs.running': 5, 'transcode.jobs.queued': 2 },
		histograms: {},
		event_counts: { 'transcode.job.started': 5 },
		invalid: 1,
		ring: { capacity: 128, retained: 2, oldest_event_at: null, newest_event_at: null },
		recent_events: [],
	};
	const workers = {
		generated_at: '2026-12-28T12:00:00Z',
		workers: [{
			id: 'local', kind: 'local',
			capacity: { cpu: 4, gpu: 0 }, used: { cpu: 0, gpu: 0 }, reserved: { cpu: 0, gpu: 0 },
			running_jobs: 0, finished_jobs: 0,
		}],
	};
	const jobs = {
		generated_at: '2026-12-28T12:00:00Z',
		jobs: [{
			key: 'job-retry', owner: 'owner-admin', item_id: 'item-1', worker_id: 'local', state: 'running',
			cost: { cpu: 1, gpu: 0 }, enqueued_at: '2026-12-28T11:59:59Z',
			started_at: '2026-12-28T12:00:00Z', finished_at: null, wait_ms: 15, run_ms: 900,
		}],
		owners: [{ owner: 'owner-admin', active: 1, queued: 0, quota: 2 }],
		summary: { workers: 1, running: 1, starting: 0, queued: 0, finished_held: 0, tracked: 1, owners: 1, max_per_user: 2 },
		truncated: false,
	};
	const events = {
		events: [{
			seq: 21, name: 'transcode.job.started', at: '2026-12-28T12:00:00Z',
			owner: 'owner-admin', device_id: '', job_key: 'job-retry', worker: 'local',
			item_id: 'item-1', result: 'ok', reason: '', duration_ms: 100,
		}],
		next_cursor: null,
	};
	const histogram = { metric: 'transcode.job.wait_ms', unit: 'ms', count: 1, sum: 15, buckets: [10], counts: [0, 1] };

	await page.route('**/v1/**', async (route) => {
		const url = new URL(route.request().url());
		const path = url.pathname;
		if (forbidden) {
			return json(route, 403, { type: 'about:blank', title: 'Forbidden', status: 403, code: 'scope_not_grantable', detail: 'missing scope: system:read' });
		}
		if (path === '/v1/analytics/summary') {
			if (summaryFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'summary unavailable' });
			return json(route, 200, summary);
		}
		if (path === '/v1/transcode/workers') return json(route, 200, workers);
		if (path === '/v1/transcode/jobs') {
			if (jobsFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'jobs snapshot unavailable' });
			return json(route, 200, jobs);
		}
		if (path === '/v1/analytics/history') return json(route, 200, events);
		if (path === '/v1/analytics/histograms/transcode.job.wait_ms') return json(route, 200, histogram);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});

	await injectShell(page, request);
	await openAnalyticsFromDrawer(page);

	// Jobs failure is isolated: overview falls back to summary gauges, workers
	// and events still render, and the jobs section offers Retry.
	const jobsError = page.locator('[data-tfa-error="jobs"]');
	await expect(jobsError).toBeVisible({ timeout: 15_000 });
	await expect(jobsError).toContainText('jobs snapshot unavailable');
	await expect(page.locator('[data-tfa-metric="running-jobs"]')).toHaveText('5');
	await expect(page.locator('[data-tfa-metric="workers"]')).toHaveText('1');
	await expect(page.locator('[data-tfa-worker="local"]')).toBeVisible();
	await expect(page.locator('[data-tfa-event-seq="21"]')).toBeVisible();
	await expect(page.locator('[data-tfa-job-key="job-retry"]')).toHaveCount(0);
	await expect(page.locator('[data-tfa-section="jobs"]')).toContainText('Jobs unavailable.');

	jobsFail = false;
	await jobsError.getByRole('button', { name: 'Retry' }).click();
	await expect(jobsError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-job-key="job-retry"]')).toBeVisible();
	await expect(page.locator('[data-tfa-job-summary="running"]')).toHaveText('1');

	// Summary failure shows an overview error with Retry while the rest of
	// the page stays populated.
	summaryFail = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const overviewError = page.locator('[data-tfa-error="overview"]');
	await expect(overviewError).toBeVisible({ timeout: 15_000 });
	await expect(overviewError).toContainText('summary unavailable');
	await expect(page.locator('[data-tfa-metric="invalid"]')).toHaveText('—');
	await expect(page.locator('[data-tfa-worker="local"]')).toBeVisible();
	await expect(page.locator('[data-tfa-event-seq="21"]')).toBeVisible();

	summaryFail = false;
	await overviewError.getByRole('button', { name: 'Retry' }).click();
	await expect(overviewError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tfa-metric="invalid"]')).toHaveText('1');

	// 403 forbidden: explicit banner and per-section permission errors, page
	// chrome still present rather than a blank screen.
	forbidden = true;
	await page.locator('[data-tfa-action="refresh"]').click();
	const forbiddenBanner = page.locator('[data-tfa-forbidden]');
	await expect(forbiddenBanner).toBeVisible({ timeout: 15_000 });
	await expect(forbiddenBanner).toContainText('Access denied');
	await expect(forbiddenBanner).toContainText('system:read');
	await expect(page.locator('[data-tfa-error="overview"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="workers"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="jobs"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="events"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tfa-error="histogram"]')).toContainText('Access denied (403)');
	await expect(page.getByRole('heading', { name: 'Analytics', level: 1, exact: true })).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native analytics: sign-in state without a stored session token', async ({ page, request }) => {
	await login(page);
	await injectShell(page, request);
	await page.goto('/#/dashboard');
	await expect(page.locator('[data-tinyfin-drawer]')).toBeVisible({ timeout: 15_000 });

	// Hide the stored credentials only from the page controller while the
	// client keeps its in-memory session, then navigate by hash so the web
	// client renders the configuration page without a full reload.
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
	await expect(signIn).toContainText('No signed-in session was found');
	await expect(page.locator('[data-tfa-content]')).toBeHidden();
	await expect(page.locator('[data-tfa-action="refresh"]')).toBeDisabled();
});
