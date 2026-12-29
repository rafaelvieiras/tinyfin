// Analytics Overview page (docs/24-telemetry-analytics.md,
// docs/17-native-api.md). Condensed quick-read dashboard: KPI cards,
// warnings, playback-activity chart and links to the focused Analytics pages.
// Loaded by jellyfin-web's configuration-page mechanism as the controller of
// tinyfin-analytics; the shared helpers/CSS live in
// tinyfin-analytics-common.js.

const COMMON_PATH = '/web/tinyfin/tinyfin-analytics-common.js';

function commonModuleUrl() {
    try {
        return new URL(COMMON_PATH, import.meta.url).href;
    } catch (err) {
        return COMMON_PATH;
    }
}

function pick(value, pending, formatter) {
    if (value !== undefined && value !== null) return formatter ? formatter(value) : String(value);
    return pending ? 'Loading…' : '—';
}

function buildOverviewPage(common, view) {
    const { el, warningIcon, formatNumber, formatBytes, renderColumnChart, metricCard } = common;

    const ctx = common.createAnalyticsPage(view, {
        pageName: 'tinyfin-analytics',
        title: 'Analytics',
        subtitle: 'Read-only catalog, storage and playback activity overview.',
        showRange: true,
        showLibrary: true,
    });

    const state = {
        range: '24h',
        library: '',
        overview: { status: 'idle', data: null, error: null },
        optionsError: null,
    };

    const overviewSection = el('section', 'tfa-section');
    overviewSection.setAttribute('data-tfa-section', 'overview');
    overviewSection.setAttribute('aria-labelledby', 'tfa-overview-title');
    const overviewHead = el('div', 'tfa-section-head');
    const overviewTitle = el('h2', '', 'Overview');
    overviewTitle.id = 'tfa-overview-title';
    overviewHead.appendChild(overviewTitle);
    overviewSection.appendChild(overviewHead);
    overviewSection.appendChild(ctx.makeErrorBox('overview', () => loadOverview()));
    const overviewCards = el('dl', 'tfa-cards');
    const overviewMetrics = {};
    [
        ['active-streams', 'Active streams'],
        ['sessions', 'Sessions'],
        ['plays', 'Plays (range)'],
        ['active-users', 'Active users'],
        ['items', 'Media items'],
        ['total-bytes', 'Total storage'],
        ['watched-items', 'Watched items'],
        ['stale-items', 'Stale items'],
        ['transcode-running', 'Transcode running'],
        ['transcode-queued', 'Transcode queued'],
    ].forEach(([key, label]) => {
        overviewMetrics[key] = metricCard(overviewCards, label, key, 'metric');
    });
    overviewSection.appendChild(overviewCards);
    const warningsList = el('ul', 'tfa-warnings');
    warningsList.setAttribute('data-tfa-warnings', '1');
    warningsList.hidden = true;
    overviewSection.appendChild(warningsList);
    const activityBlock = el('div', 'tfa-chart');
    const activityTitle = el('h3', '', 'Playback activity');
    activityTitle.style.margin = '0 0 8px';
    activityBlock.appendChild(activityTitle);
    const activityHost = el('div', '');
    activityHost.setAttribute('data-tfa-activity', '1');
    activityBlock.appendChild(activityHost);
    overviewSection.appendChild(activityBlock);
    ctx.content.appendChild(overviewSection);

    const glanceSection = el('section', 'tfa-section');
    glanceSection.setAttribute('data-tfa-section', 'at-a-glance');
    glanceSection.setAttribute('aria-labelledby', 'tfa-glance-title');
    const glanceHead = el('div', 'tfa-section-head');
    const glanceTitle = el('h2', '', 'At a glance');
    glanceTitle.id = 'tfa-glance-title';
    glanceHead.appendChild(glanceTitle);
    glanceSection.appendChild(glanceHead);
    glanceSection.appendChild(el('p', 'tfa-sub', 'Jump to a focused Analytics page for the full tables, charts and exports.'));
    const glanceGrid = el('ul', 'tfa-glance-grid');
    const glanceValues = {};
    [
        ['playback', 'Playback', 'tinyfin-playback'],
        ['content', 'Content', 'tinyfin-content'],
        ['storage', 'Storage & quality', 'tinyfin-storage'],
        ['transcoding', 'Transcoding', 'tinyfin-transcoding'],
        ['performance', 'Performance', 'tinyfin-performance'],
    ].forEach(([key, label, page]) => {
        const li = el('li', 'tfa-glance-item');
        const link = el('a', 'tfa-glance-link');
        link.href = '#/configurationpage?name=' + encodeURIComponent(page);
        link.setAttribute('data-tfa-overview-link', key);
        const heading = el('h3', 'tfa-glance-title');
        heading.append(el('span', '', label), el('span', 'tfa-glance-arrow', '→'));
        const value = el('p', 'tfa-glance-value', 'Loading…');
        value.setAttribute('data-tfa-overview-value', key);
        link.append(heading, value);
        li.appendChild(link);
        glanceGrid.appendChild(li);
        glanceValues[key] = value;
    });
    glanceSection.appendChild(glanceGrid);
    ctx.content.appendChild(glanceSection);

    function renderOverview() {
        const data = state.overview.status === 'ok' ? state.overview.data : null;
        const pending = state.overview.status === 'loading' || state.overview.status === 'idle';
        const values = {
            'active-streams': [data && data.active_streams, formatNumber],
            'sessions': [data && data.sessions, formatNumber],
            'plays': [data && data.plays, formatNumber],
            'active-users': [data && data.active_users, formatNumber],
            'items': [data && data.items, formatNumber],
            'total-bytes': [data && data.total_bytes, formatBytes],
            'watched-items': [data && data.watched_items, formatNumber],
            'stale-items': [data && data.stale_items, formatNumber],
            'transcode-running': [data && data.transcode && data.transcode.running, formatNumber],
            'transcode-queued': [data && data.transcode && data.transcode.queued, formatNumber],
        };
        Object.keys(values).forEach((key) => {
            const [value, fmt] = values[key];
            overviewMetrics[key].textContent = pick(value, pending, fmt);
        });
        warningsList.textContent = '';
        const warnings = data && Array.isArray(data.warnings) ? data.warnings : [];
        warningsList.hidden = warnings.length === 0;
        warnings.forEach((w) => {
            const li = el('li', 'tfa-callout warning tfa-warning-item');
            li.setAttribute('data-tfa-warning', w.code || '');
            li.appendChild(warningIcon());
            const body = el('div', '');
            body.appendChild(el('span', 'tfa-strong', w.severity === 'warning' ? 'Warning' : 'Info'));
            body.appendChild(el('span', 'tfa-warning-code', ' ' + (w.code || '—')));
            body.appendChild(el('p', '', w.message || '—'));
            li.appendChild(body);
            warningsList.appendChild(li);
        });
        activityHost.textContent = '';
        if (pending) {
            activityHost.appendChild(el('p', 'tfa-chart-empty', 'Loading playback activity…'));
            return;
        }
        if (!data) {
            activityHost.appendChild(el('p', 'tfa-chart-empty', 'Playback activity unavailable.'));
            return;
        }
        const series = (data.activity || []).map((b) => {
            const period = String(b.period || '');
            let label = period;
            if (period.length >= 16) label = period.slice(11, 16);
            else if (period.length >= 10) label = period.slice(5);
            return {
                label,
                value: b.plays || 0,
                title: period + ': ' + formatNumber(b.plays || 0) + ' play(s), ' + formatNumber(b.active_users || 0) + ' active user(s)',
            };
        });
        renderColumnChart(activityHost, series, { ariaLabel: 'Playback activity over the selected range', emptyTitle: 'No playback activity in this range.' });
    }

    function renderGlance() {
        const data = state.overview.status === 'ok' ? state.overview.data : null;
        const pending = state.overview.status === 'loading' || state.overview.status === 'idle';
        if (pending) {
            Object.values(glanceValues).forEach((node) => { node.textContent = 'Loading…'; });
            return;
        }
        if (!data) {
            Object.values(glanceValues).forEach((node) => { node.textContent = 'Unavailable'; });
            return;
        }
        const tc = data.transcode || {};
        const summaries = {
            playback: formatNumber(data.sessions) + ' session(s) · ' + formatNumber(data.plays) + ' play(s) · ' +
                formatNumber(data.active_users) + ' active user(s) · ' + formatNumber(data.stale_items) + ' stale item(s)',
            content: formatNumber(data.items) + ' item(s) · ' + formatNumber(data.movies) + ' movie(s) · ' +
                formatNumber(data.series) + ' series · ' + formatNumber(data.episodes) + ' episode(s) · ' +
                formatNumber(data.audio) + ' audio',
            storage: formatBytes(data.total_bytes) + ' across ' + formatNumber(data.libraries) + ' library(ies)',
            transcoding: formatNumber(tc.running) + ' running · ' + formatNumber(tc.queued) + ' queued · ' +
                formatNumber(tc.workers) + ' worker(s) · ' + formatNumber(tc.failed) + ' failed · ' + formatNumber(tc.rejected) + ' rejected',
            performance: formatNumber(data.active_streams) + ' active stream(s) · ' + formatNumber(data.sessions) + ' session(s)',
        };
        Object.keys(summaries).forEach((key) => { glanceValues[key].textContent = summaries[key]; });
    }

    function refreshErrors() {
        ctx.setForbidden([state.overview.error, state.optionsError]);
    }

    async function loadLibraryOptions() {
        try {
            const data = await common.apiGet('/analytics/storage');
            state.optionsError = null;
            ctx.setLibraryOptions(data && Array.isArray(data.libraries) ? data.libraries : []);
        } catch (err) {
            state.optionsError = err;
        }
        refreshErrors();
    }

    async function loadOverview() {
        state.overview = { status: 'loading', data: null, error: null };
        ctx.setError('overview', null);
        renderOverview();
        renderGlance();
        try {
            const params = new URLSearchParams();
            params.set('range', state.range);
            if (state.library) params.set('library', state.library);
            const data = await common.apiGet('/analytics/overview?' + params.toString());
            state.overview = { status: 'ok', data, error: null };
        } catch (err) {
            state.overview = { status: 'error', data: null, error: err };
        }
        ctx.setError('overview', state.overview.error);
        renderOverview();
        renderGlance();
        refreshErrors();
    }

    async function refreshAll() {
        await Promise.all([loadOverview(), loadLibraryOptions()]);
    }

    ctx.onRangeChange((value) => {
        state.range = value;
        loadOverview();
    });
    ctx.onLibraryChange((value) => {
        state.library = value;
        loadOverview();
    });

    ctx.start(refreshAll, () => {
        renderOverview();
        renderGlance();
    });
}

export default function TinyfinAnalyticsPage(view) {
    import(commonModuleUrl()).then((common) => buildOverviewPage(common, view)).catch((err) => {
        console.error('tinyfin-analytics: failed to load shared module', err);
        view.textContent = '';
        const box = document.createElement('div');
        box.textContent = 'Analytics assets failed to load.';
        view.appendChild(box);
    });
}
