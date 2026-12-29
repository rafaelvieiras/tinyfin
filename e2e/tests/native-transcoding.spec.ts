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

async function openTranscodingFromDrawer(page: import('@playwright/test').Page) {
	await page.goto('/#/dashboard');
	const drawer = page.locator('[data-tinyfin-drawer]');
	await expect(drawer).toBeVisible({ timeout: 15_000 });
	const link = drawer.getByRole('link', { name: 'Transcoding' });
	await expect(link).toBeVisible();
	await link.click();
	await expect(page).toHaveURL(/configurationpage\?name=tinyfin-transcoding/);
	await expect(page.getByRole('heading', { name: 'Transcoding', level: 1, exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(link).toHaveAttribute('aria-current', 'page');
	return link;
}

test('native transcoding page: drawer navigation, real server empty state and mobile layout', async ({ page, request }) => {
	await login(page);
	await forwardV1(page, request);
	await injectShell(page, request);
	await openTranscodingFromDrawer(page);

	await expect(page.locator('.tft-wrap')).toBeVisible();
	await expect(page.locator('[data-tft-in-memory]')).toContainText('in memory');
	await expect(page.locator('[data-tft-in-memory]')).toContainText('resets when the server restarts');
	await expect(page.locator('[data-tft-auto-status]')).toHaveText('Auto-refresh off');
	await expect(page.locator('[data-tft-updated]')).not.toHaveText('Never', { timeout: 15_000 });
	await expect(page.locator('[data-tft-metric="running-jobs"]')).toHaveText('0', { timeout: 15_000 });
	await expect(page.locator('[data-tft-metric="queued-jobs"]')).toHaveText('0');
	await expect(page.locator('[data-tft-metric="failed-jobs"]')).toHaveText('0');
	await expect(page.locator('[data-tft-metric="rejected-jobs"]')).toHaveText('0');
	await expect(page.locator('[data-tft-worker="local"]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tft-section="jobs"]')).toContainText('No transcode jobs');
	await expect(page.locator('[data-tft-section="jobs"]')).toContainText('No owner quotas');
	// Phase 1 records the startup library snapshot, so the event ring is not empty.
	await expect(page.locator('[data-tft-events-body]')).toContainText('Analytics snapshot recorded');
	await expect(page.locator('[data-tft-events-body]')).toContainText('analytics.snapshot.recorded');
	await expect(page.locator('[data-tft-histogram]')).toContainText('No wait-time samples recorded yet');
	await expect(page.locator('[data-tft-run-histogram]')).toContainText('No run-time samples recorded yet');
	await expect(page.locator('[data-tft-histogram-count]')).toHaveText('0');
	await expect(page.locator('[data-tft-run-histogram-count]')).toHaveText('0');
	await expect(page.locator('[data-tft-stat="total"]')).toHaveText('0', { timeout: 15_000 });
	await expect(page.locator('[data-tft-stats-samples]')).toContainText('Wait samples: 0');
	await expect(page.locator('[data-tft-history-body]')).toContainText('No transcode history', { timeout: 15_000 });

	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.getByRole('heading', { name: 'Transcoding', level: 1, exact: true })).toBeVisible();
	await expect(page.locator('[data-tft-section="jobs"]')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native transcoding page: populated workers, jobs, events and wait/run histograms', async ({ page, request }) => {
	await login(page);
	const now = '2026-12-28T12:00:00Z';
	let jobsTruncated = false;
	const eventRequests: string[] = [];
	const authHeaders: string[] = [];
	const summary = {
		generated_at: now,
		counters: { 'analytics.api.requests': 8, 'transcode.worker.errors': 0 },
		gauges: { 'transcode.jobs.running': 1, 'transcode.jobs.queued': 1 },
		histograms: {},
		event_counts: { 'transcode.job.queued': 2, 'transcode.job.started': 1, 'transcode.job.failed': 2, 'transcode.job.rejected': 3 },
		invalid: 4,
		ring: { capacity: 512, retained: 7, oldest_event_at: '2026-12-28T11:50:00Z', newest_event_at: '2026-12-28T11:59:30Z' },
		recent_events: [],
	};
	const workers = {
		generated_at: now,
		workers: [
			{ id: 'local', kind: 'local', capacity: { cpu: 8, gpu: 0 }, used: { cpu: 1, gpu: 0 }, reserved: { cpu: 2, gpu: 0 }, running_jobs: 1, finished_jobs: 3 },
			{ id: 'remote-gpu', kind: 'remote', capacity: { cpu: 4, gpu: 2 }, used: { cpu: 2, gpu: 1 }, reserved: { cpu: 2, gpu: 1 }, running_jobs: 1, finished_jobs: 0 },
		],
	};
	const jobs = () => ({
		generated_at: now,
		jobs: [
			{
				key: 'job-1', owner: 'owner-admin', owner_name: 'Admin User', item_id: 'item-42', item_name: 'Heavy Gear S01E02 · Episódio 2',
				video_codec: 'copy', audio_codec: 'aac', transcode_reasons: ['AudioCodecNotSupported'],
				worker_id: 'local', state: 'running', cost: { cpu: 1, gpu: 0 },
				enqueued_at: '2026-12-28T11:59:50Z', started_at: now, finished_at: null, wait_ms: 120, run_ms: 4000,
			},
			{
				key: 'job-2', owner: 'owner-guest', owner_name: 'Guest User', item_id: 'item-43', item_name: 'Another Movie',
				video_codec: 'h264', audio_codec: 'aac', transcode_reasons: ['VideoCodecNotSupported', 'AudioCodecNotSupported'],
				worker_id: null, state: 'queued', cost: { cpu: 1, gpu: 0 }, enqueued_at: '2026-12-28T11:59:59Z', started_at: null, finished_at: null, wait_ms: 300, run_ms: null,
			},
		],
		owners: [
			{ owner: 'owner-admin', owner_name: 'Admin User', active: 1, queued: 0, quota: 3 },
			{ owner: 'owner-guest', owner_name: 'Guest User', active: 0, queued: 1, quota: null },
		],
		summary: { workers: 2, running: 1, starting: 0, queued: 1, finished_held: 2, tracked: 3, owners: 2, max_per_user: 3 },
		truncated: jobsTruncated,
	});
	const ev = (seq: number, name: string, extra: Record<string, unknown> = {}) => ({
		seq, name, at: '2026-12-28T11:59:0' + (seq % 10) + 'Z',
		description: name === 'transcode.job.failed' ? 'A transcode worker or ffmpeg process failed.' : 'Lifecycle event description.',
		owner: 'owner-admin', owner_name: 'Admin User', device_id: '', job_key: 'job-1', worker: 'local',
		item_id: 'item-42', item_name: 'Heavy Gear S01E02 · Episódio 2', result: 'ok', reason: '', duration_ms: 120, ...extra,
	});
	const waitHistogram = { metric: 'transcode.job.wait_ms', unit: 'ms', count: 3, sum: 420, buckets: [1, 5, 10], counts: [0, 1, 1, 1] };
	const runHistogram = { metric: 'transcode.job.run_ms', unit: 'ms', count: 2, sum: 5200, buckets: [1000, 5000], counts: [1, 1, 0] };
	const stats = {
		generated_at: now,
		range: { key: '24h', from: '2026-12-27T12:00:00Z', to: now },
		total: 5,
		states: { queued: 1, started: 0, finished: 2, failed: 1, stopped: 1, rejected: 0 },
		finished: 2, failed: 1, stopped: 1, rejected: 0, workers: 2,
		wait_ms: { samples: 4, p50_ms: 120, p95_ms: 300 },
		run_ms: { samples: 3, p50_ms: 4000, p95_ms: 9000 },
		top_owners: [
			{ owner: 'owner-admin', owner_name: 'Admin User', jobs: 3 },
			{ owner: 'owner-guest', owner_name: 'Guest User', jobs: 2 },
		],
		top_items: [
			{ item_id: 'item-42', item_name: 'Heavy Gear S01E02 · Episódio 2', jobs: 3 },
			{ item_id: 'item-43', item_name: 'Another Movie', jobs: 2 },
		],
	};
	const historyItem = (key: string, state: string, owner: string, ownerName: string, reason: string) => ({
		job_key: key, owner, owner_name: ownerName, device_id: 'dev-1', device_name: 'Living Room TV',
		item_id: 'item-42', item_name: 'Heavy Gear S01E02 · Episódio 2', worker_id: 'local', state,
		cost: { cpu: 1, gpu: 0 }, video_codec: 'copy', audio_codec: 'aac', transcode_reasons: ['AudioCodecNotSupported'],
		reason, wait_ms: 120, run_ms: state === 'failed' ? 0 : 4000,
		enqueued_at: '2026-12-28T11:59:50Z', started_at: now, finished_at: state === 'queued' ? null : now,
	});
	const historyPage = (offset: number, state: string, owner: string) => {
		let items = [
			historyItem('hist-1', 'finished', 'owner-admin', 'Admin User', ''),
			historyItem('hist-2', 'failed', 'owner-guest', 'Guest User', 'ffmpeg exit'),
			historyItem('hist-3', 'stopped', 'owner-admin', 'Admin User', 'idle'),
		];
		if (state) items = items.filter((it) => it.state === state);
		if (owner) items = items.filter((it) => it.owner === owner);
		const total = items.length;
		return { generated_at: now, total, limit: 25, offset, has_more: offset + 2 < total, items: items.slice(offset, offset + 2) };
	};
	const historyRequests: string[] = [];
	const statsRequests: string[] = [];
	await page.route('**/v1/**', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		const path = url.pathname;
		authHeaders.push(req.headers()['authorization'] || '');
		if (path === '/v1/analytics/summary') return json(route, 200, summary);
		if (path === '/v1/transcode/workers') return json(route, 200, workers);
		if (path === '/v1/transcode/jobs') return json(route, 200, jobs());
		if (path === '/v1/analytics/histograms/transcode.job.wait_ms') return json(route, 200, waitHistogram);
		if (path === '/v1/analytics/histograms/transcode.job.run_ms') return json(route, 200, runHistogram);
		if (path === '/v1/analytics/history') {
			eventRequests.push(path + url.search);
			const type = url.searchParams.get('type');
			const cursor = url.searchParams.get('cursor');
			if (type === 'transcode.job.queued') {
				return json(route, 200, { events: [ev(12, 'transcode.job.queued', { result: '', reason: 'admitted', duration_ms: 0 })], next_cursor: null });
			}
			if (cursor === 'cursor-1') {
				return json(route, 200, { events: [ev(14, 'transcode.job.failed', { result: 'failed', reason: 'worker start failed', duration_ms: 45 })], next_cursor: null });
			}
			return json(route, 200, {
				events: [ev(12, 'transcode.job.queued', { result: '', reason: 'admitted', duration_ms: 0 }), ev(13, 'transcode.job.started', { result: 'ok', reason: '', duration_ms: 120 })],
				next_cursor: 'cursor-1',
			});
		}
		if (path === '/v1/transcode/stats') {
			statsRequests.push(path + url.search);
			return json(route, 200, { ...stats, range: { ...stats.range, key: url.searchParams.get('range') || '24h' } });
		}
		if (path === '/v1/transcode/history') {
			historyRequests.push(path + url.search);
			return json(route, 200, historyPage(
				Number(url.searchParams.get('offset') || 0),
				url.searchParams.get('state') || '',
				url.searchParams.get('owner') || '',
			));
		}
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await injectShell(page, request);
	await openTranscodingFromDrawer(page);

	await expect(page.locator('[data-tft-metric="running-jobs"]')).toHaveText('1', { timeout: 15_000 });
	await expect(page.locator('[data-tft-metric="queued-jobs"]')).toHaveText('1');
	await expect(page.locator('[data-tft-metric="failed-jobs"]')).toHaveText('2');
	await expect(page.locator('[data-tft-metric="rejected-jobs"]')).toHaveText('3');
	await expect(page.locator('[data-tft-metric="invalid"]')).toHaveText('4');
	await expect(page.locator('[data-tft-metric="ring-capacity"]')).toHaveText('512');
	await expect(page.locator('[data-tft-worker="local"]')).toContainText('CPU 8');
	await expect(page.locator('[data-tft-worker="remote-gpu"]')).toContainText('GPU 2');
	await expect(page.locator('[data-tft-job-summary="running"]')).toHaveText('1');
	await expect(page.locator('[data-tft-job-summary="finished-held"]')).toHaveText('2');
	await expect(page.locator('[data-tft-job-summary="max-per-user"]')).toHaveText('3');
	const runningJob = page.locator('[data-tft-job-key="job-1"]');
	await expect(runningJob).toContainText('Admin User');
	await expect(runningJob).toContainText('Heavy Gear S01E02 · Episódio 2');
	await expect(runningJob).toContainText('Audio transcode');
	await expect(runningJob).toContainText('audio codec not supported');
	await expect(runningJob).toContainText('local');
	await expect(runningJob).toContainText('running');
	await expect(runningJob).toContainText('120 ms');
	await expect(runningJob).toContainText('4000 ms');
	await expect(page.locator('[data-tft-job-key="job-2"]')).toContainText('queued');
	await expect(page.locator('[data-tft-owner="owner-admin"]')).toContainText('Admin User');
	await expect(page.locator('[data-tft-owner="owner-admin"]')).toContainText('3');
	await expect(page.locator('[data-tft-owner="owner-guest"]')).toContainText('Unlimited');
	await expect(page.locator('[data-tft-truncated]')).toBeHidden();

	// Events: initial page, Load more, and type filtering.
	await expect(page.locator('[data-tft-events-body] tr[data-tft-event-seq]')).toHaveCount(2, { timeout: 15_000 });
	await expect(page.locator('[data-tft-event-seq="12"]')).toContainText('Transcode job queued');
	await expect(page.locator('[data-tft-event-seq="12"]')).toContainText('Admin User');
	await expect(page.locator('[data-tft-event-seq="12"]')).toContainText('Lifecycle event description.');
	await expect(page.locator('[data-tft-events-status]')).toContainText('Showing 2 events');
	const loadMore = page.locator('[data-tft-action="load-more"]');
	await expect(loadMore).toBeVisible();
	await loadMore.click();
	await expect(page.locator('[data-tft-events-body] tr[data-tft-event-seq]')).toHaveCount(3);
	await expect(page.locator('[data-tft-event-seq="14"]')).toContainText('Transcode job failed');
	await expect(page.locator('[data-tft-event-seq="14"]')).toContainText('worker start failed');
	await expect(loadMore).toBeHidden();
	expect(eventRequests.every((u) => u.startsWith('/v1/analytics/history'))).toBe(true);
	expect(eventRequests.some((u) => u.includes('cursor=cursor-1'))).toBe(true);
	const filter = page.locator('[data-tft-event-filter]');
	await expect(filter.locator('option')).toContainText(['All events', 'transcode.job.queued', 'transcode.job.started']);
	await filter.selectOption('transcode.job.queued');
	await expect(page.locator('[data-tft-events-body] tr[data-tft-event-seq]')).toHaveCount(1);
	await expect(page.locator('[data-tft-event-seq="12"]')).toContainText('transcode.job.queued');
	await expect(loadMore).toBeHidden();
	expect(eventRequests.some((u) => u.includes('type=transcode.job.queued'))).toBe(true);
	await filter.selectOption('');
	await expect(page.locator('[data-tft-events-body] tr[data-tft-event-seq]')).toHaveCount(2);

	// Both histograms render with accessible labels and counts.
	await expect(page.locator('[data-tft-histogram-count]')).toHaveText('3');
	await expect(page.locator('[data-tft-histogram-sum]')).toHaveText('420 ms');
	const waitBuckets = page.locator('[data-tft-histogram] [data-tft-bucket]');
	await expect(waitBuckets).toHaveCount(4);
	await expect(waitBuckets.nth(0)).toContainText('≤ 1 ms');
	await expect(waitBuckets.nth(3)).toHaveAttribute('aria-label', /> 10 ms: 1 sample/);
	await expect(page.locator('[data-tft-run-histogram-count]')).toHaveText('2');
	await expect(page.locator('[data-tft-run-histogram-sum]')).toHaveText('5200 ms');
	const runBuckets = page.locator('[data-tft-run-histogram] [data-tft-bucket]');
	await expect(runBuckets).toHaveCount(3);
	await expect(runBuckets.nth(0)).toContainText('≤ 1000 ms');
	await expect(page.locator('[data-tft-run-histogram]')).toContainText('transcode.job.run_ms');

	// Persisted transcode stats: aggregate cards, percentiles and top lists.
	await expect(page.locator('[data-tft-stat="total"]')).toHaveText('5', { timeout: 15_000 });
	await expect(page.locator('[data-tft-stat="finished"]')).toHaveText('2');
	await expect(page.locator('[data-tft-stat="failed"]')).toHaveText('1');
	await expect(page.locator('[data-tft-stat="stopped"]')).toHaveText('1');
	await expect(page.locator('[data-tft-stat="workers"]')).toHaveText('2');
	await expect(page.locator('[data-tft-stat="wait-p50"]')).toHaveText('120 ms');
	await expect(page.locator('[data-tft-stat="wait-p95"]')).toHaveText('300 ms');
	await expect(page.locator('[data-tft-stat="run-p50"]')).toHaveText('4000 ms');
	await expect(page.locator('[data-tft-stat="run-p95"]')).toHaveText('9000 ms');
	await expect(page.locator('[data-tft-stats-samples]')).toContainText('Wait samples: 4');
	await expect(page.locator('[data-tft-top-owner="owner-admin"]')).toContainText('Admin User');
	await expect(page.locator('[data-tft-top-owner="owner-admin"]')).toContainText('3');
	await expect(page.locator('[data-tft-top-item="item-42"]')).toContainText('Heavy Gear S01E02 · Episódio 2');
	await page.locator('[data-tft-stats-range]').selectOption('7d');
	await expect.poll(() => statsRequests.some((u) => u.includes('range=7d'))).toBe(true);
	await expect(page.locator('[data-tft-stat="total"]')).toHaveText('5');

	// Persisted transcode history: initial page, Load more and filters.
	await expect(page.locator('[data-tft-history-row]')).toHaveCount(2, { timeout: 15_000 });
	await expect(page.locator('[data-tft-history-row="hist-1"]')).toContainText('Admin User');
	await expect(page.locator('[data-tft-history-row="hist-1"]')).toContainText('finished');
	await expect(page.locator('[data-tft-history-row="hist-2"]')).toContainText('ffmpeg exit');
	await page.locator('[data-tft-history-more]').click();
	await expect(page.locator('[data-tft-history-row]')).toHaveCount(3);
	await expect(page.locator('[data-tft-history-row="hist-3"]')).toContainText('idle');
	await expect(page.locator('[data-tft-history-more]')).toBeHidden();
	await page.locator('[data-tft-history-state]').selectOption('failed');
	await expect.poll(() => historyRequests.some((u) => u.includes('state=failed'))).toBe(true);
	await expect(page.locator('[data-tft-history-row]')).toHaveCount(1);
	await expect(page.locator('[data-tft-history-row="hist-2"]')).toBeVisible();
	await page.locator('[data-tft-history-state]').selectOption('');
	await expect(page.locator('[data-tft-history-row]')).toHaveCount(2);
	await page.locator('[data-tft-history-owner]').selectOption('owner-admin');
	await expect.poll(() => historyRequests.some((u) => u.includes('owner=owner-admin'))).toBe(true);
	await expect(page.locator('[data-tft-history-row="hist-1"]')).toBeVisible();
	await page.locator('[data-tft-history-owner]').selectOption('');

	jobsTruncated = true;
	await page.locator('[data-tft-action="refresh"]').click();
	await expect(page.locator('[data-tft-truncated]')).toBeVisible({ timeout: 15_000 });
	await expect(page.locator('[data-tft-job-summary="running"]')).toHaveText('1');
	for (const header of authHeaders) {
		expect(header).toContain('MediaBrowser');
		expect(header).toContain('Token="');
	}
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.locator('[data-tft-job-key="job-1"]')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('native transcoding page: partial failure retry and 403 forbidden state', async ({ page, request }) => {
	await login(page);
	let jobsFail = true;
	let forbidden = false;
	const summary = {
		generated_at: '2026-12-28T12:00:00Z', counters: {}, gauges: { 'transcode.jobs.running': 5, 'transcode.jobs.queued': 2 },
		histograms: {}, event_counts: { 'transcode.job.started': 5 }, invalid: 1,
		ring: { capacity: 128, retained: 2, oldest_event_at: null, newest_event_at: null }, recent_events: [],
	};
	const workers = { generated_at: '2026-12-28T12:00:00Z', workers: [{ id: 'local', kind: 'local', capacity: { cpu: 4, gpu: 0 }, used: { cpu: 0, gpu: 0 }, reserved: { cpu: 0, gpu: 0 }, running_jobs: 0, finished_jobs: 0 }] };
	const jobs = {
		generated_at: '2026-12-28T12:00:00Z',
		jobs: [{ key: 'job-retry', owner: 'owner-admin', item_id: 'item-1', worker_id: 'local', state: 'running', cost: { cpu: 1, gpu: 0 }, enqueued_at: '2026-12-28T11:59:59Z', started_at: '2026-12-28T12:00:00Z', finished_at: null, wait_ms: 15, run_ms: 900 }],
		owners: [{ owner: 'owner-admin', active: 1, queued: 0, quota: 2 }],
		summary: { workers: 1, running: 1, starting: 0, queued: 0, finished_held: 0, tracked: 1, owners: 1, max_per_user: 2 }, truncated: false,
	};
	const events = { events: [{ seq: 21, name: 'transcode.job.started', at: '2026-12-28T12:00:00Z', owner: 'owner-admin', device_id: '', job_key: 'job-retry', worker: 'local', item_id: 'item-1', result: 'ok', reason: '', duration_ms: 100 }], next_cursor: null };
	const hist = { metric: 'transcode.job.wait_ms', unit: 'ms', count: 1, sum: 15, buckets: [10], counts: [0, 1] };
	const runHist = { metric: 'transcode.job.run_ms', unit: 'ms', count: 1, sum: 900, buckets: [1000], counts: [1, 0] };
	const emptyStats = { generated_at: '2026-12-28T12:00:00Z', range: { key: '24h', from: '2026-12-27T12:00:00Z', to: '2026-12-28T12:00:00Z' }, total: 0, states: { queued: 0, started: 0, finished: 0, failed: 0, stopped: 0, rejected: 0 }, finished: 0, failed: 0, stopped: 0, rejected: 0, workers: 0, wait_ms: { samples: 0, p50_ms: null, p95_ms: null }, run_ms: { samples: 0, p50_ms: null, p95_ms: null }, top_owners: [], top_items: [] };
	const emptyHistory = { generated_at: '2026-12-28T12:00:00Z', total: 0, limit: 25, offset: 0, has_more: false, items: [] };
	await page.route('**/v1/**', async (route) => {
		const path = new URL(route.request().url()).pathname;
		if (forbidden) return json(route, 403, { type: 'about:blank', title: 'Forbidden', status: 403, code: 'scope_not_grantable', detail: 'missing scope: system:read' });
		if (path === '/v1/analytics/summary') return json(route, 200, summary);
		if (path === '/v1/transcode/workers') return json(route, 200, workers);
		if (path === '/v1/transcode/jobs') {
			if (jobsFail) return json(route, 500, { title: 'Internal Server Error', status: 500, code: 'internal_error', detail: 'jobs snapshot unavailable' });
			return json(route, 200, jobs);
		}
		if (path === '/v1/analytics/history') return json(route, 200, events);
		if (path === '/v1/analytics/histograms/transcode.job.wait_ms') return json(route, 200, hist);
		if (path === '/v1/analytics/histograms/transcode.job.run_ms') return json(route, 200, runHist);
		if (path === '/v1/transcode/stats') return json(route, 200, emptyStats);
		if (path === '/v1/transcode/history') return json(route, 200, emptyHistory);
		return json(route, 404, { code: 'not_found', detail: 'unexpected ' + path });
	});
	await injectShell(page, request);
	await openTranscodingFromDrawer(page);

	const jobsError = page.locator('[data-tft-error="jobs"]');
	await expect(jobsError).toBeVisible({ timeout: 15_000 });
	await expect(jobsError).toContainText('jobs snapshot unavailable');
	await expect(page.locator('[data-tft-metric="running-jobs"]')).toHaveText('5');
	await expect(page.locator('[data-tft-worker="local"]')).toBeVisible();
	await expect(page.locator('[data-tft-event-seq="21"]')).toBeVisible();
	await expect(page.locator('[data-tft-section="jobs"]')).toContainText('Jobs unavailable.');
	jobsFail = false;
	await jobsError.getByRole('button', { name: 'Retry' }).click();
	await expect(jobsError).toBeHidden({ timeout: 15_000 });
	await expect(page.locator('[data-tft-job-key="job-retry"]')).toBeVisible();
	await expect(page.locator('[data-tft-job-summary="running"]')).toHaveText('1');

	forbidden = true;
	await page.locator('[data-tft-action="refresh"]').click();
	const forbiddenBanner = page.locator('[data-tft-forbidden]');
	await expect(forbiddenBanner).toBeVisible({ timeout: 15_000 });
	await expect(forbiddenBanner).toContainText('system:read');
	await expect(page.locator('[data-tft-error="overview"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tft-error="jobs"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tft-error="histogram"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tft-error="run-histogram"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tft-error="stats"]')).toContainText('Access denied (403)');
	await expect(page.locator('[data-tft-error="history"]')).toContainText('Access denied (403)');
	await expect(page.getByRole('heading', { name: 'Transcoding', level: 1, exact: true })).toBeVisible();
});
