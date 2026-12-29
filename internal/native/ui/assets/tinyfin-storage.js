// Analytics Storage & quality page (docs/24-telemetry-analytics.md,
// docs/17-native-api.md). Owns storage totals/extremes/libraries plus the
// snapshot-backed storage growth and quality evolution charts. Loaded by
// jellyfin-web's configuration-page mechanism as the controller of
// tinyfin-storage; shared helpers/CSS come from
// tinyfin-analytics-common.js.

const COMMON_PATH = '/web/tinyfin/tinyfin-analytics-common.js';

function commonModuleUrl() {
    try {
        return new URL(COMMON_PATH, import.meta.url).href;
    } catch (err) {
        return COMMON_PATH;
    }
}

function buildStoragePage(common, view) {
    const {
        el, formatNumber, formatBytes, formatSignedBytes, formatInsightBuckets,
        renderGrowthChartSvg, renderQualityProfileChart,
        metricCard, stateCell, cell, artworkNode, textOrDash, formatDateOnly, downloadCsv,
        artKindFor,
    } = common;

    const ctx = common.createAnalyticsPage(view, {
        pageName: 'tinyfin-storage',
        title: 'Storage & quality',
        subtitle: 'Storage totals by library, snapshot growth and quality evolution.',
        showRange: false,
        showLibrary: true,
    });

    const state = {
        library: '',
        storage: { status: 'idle', data: null, error: null },
        insights: { status: 'idle', data: null, error: null },
        optionsError: null,
    };
    let libraryOptions = null;
    let libraryOptionsPending = null;

    // --- Storage section ---
    const storageSection = el('section', 'tfa-section');
    storageSection.setAttribute('data-tfa-section', 'storage');
    storageSection.setAttribute('aria-labelledby', 'tfa-storage-title');
    const storageHead = el('div', 'tfa-section-head');
    const storageTitle = el('h2', '', 'Storage');
    storageTitle.id = 'tfa-storage-title';
    storageHead.appendChild(storageTitle);
    const exportStorageBtn = el('button', 'tfa-btn small', 'Export CSV');
    exportStorageBtn.type = 'button';
    exportStorageBtn.setAttribute('data-tfa-export', 'storage');
    storageHead.appendChild(exportStorageBtn);
    storageSection.appendChild(storageHead);
    storageSection.appendChild(ctx.makeErrorBox('storage', () => loadStorageData()));
    const storageCards = el('dl', 'tfa-cards');
    const storageMetrics = {};
    [['libraries', 'Libraries'], ['items', 'Media items'], ['total-bytes', 'Total storage']].forEach(([key, label]) => {
        storageMetrics[key] = metricCard(storageCards, label, key, 'storage-metric');
    });
    storageSection.appendChild(storageCards);
    const storageExtremes = el('dl', 'tfa-extremes');
    const storageLargest = el('div', 'tfa-extreme');
    storageLargest.setAttribute('data-tfa-storage-extreme', 'largest');
    storageLargest.appendChild(el('dt', '', 'Largest file'));
    const storageLargestDd = el('dd', '', '—');
    storageLargest.appendChild(storageLargestDd);
    storageExtremes.appendChild(storageLargest);
    const storageSmallest = el('div', 'tfa-extreme');
    storageSmallest.setAttribute('data-tfa-storage-extreme', 'smallest');
    storageSmallest.appendChild(el('dt', '', 'Smallest file'));
    const storageSmallestDd = el('dd', '', '—');
    storageSmallest.appendChild(storageSmallestDd);
    storageExtremes.appendChild(storageSmallest);
    storageSection.appendChild(storageExtremes);
    const storageCard = el('div', 'tfa-card');
    const storageWrap = el('div', 'tfa-table-wrap');
    const storageTable = el('table', 'tfa-table');
    storageTable.setAttribute('aria-label', 'Storage by library');
    const storageThead = document.createElement('thead');
    const storageHeadRow = document.createElement('tr');
    ['Library', 'Type', 'Items', 'Movies', 'Series', 'Episodes', 'Audio', 'Watched', 'Storage'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        storageHeadRow.appendChild(th);
    });
    storageThead.appendChild(storageHeadRow);
    storageTable.appendChild(storageThead);
    const storageBody = document.createElement('tbody');
    storageBody.setAttribute('data-tfa-storage-body', '1');
    storageTable.appendChild(storageBody);
    storageWrap.appendChild(storageTable);
    storageCard.appendChild(storageWrap);
    storageSection.appendChild(storageCard);
    ctx.content.appendChild(storageSection);

    // --- Growth section ---
    const growthSection = el('section', 'tfa-section');
    growthSection.setAttribute('data-tfa-section', 'growth');
    growthSection.setAttribute('aria-labelledby', 'tfa-growth-title');
    const growthHead = el('div', 'tfa-section-head');
    const growthTitle = el('h2', '', 'Storage growth trend');
    growthTitle.id = 'tfa-growth-title';
    growthHead.appendChild(growthTitle);
    const exportGrowthBtn = el('button', 'tfa-btn small', 'Export CSV');
    exportGrowthBtn.type = 'button';
    exportGrowthBtn.setAttribute('data-tfa-export', 'insights-growth');
    growthHead.appendChild(exportGrowthBtn);
    growthSection.appendChild(growthHead);
    growthSection.appendChild(ctx.makeErrorBox('growth', () => loadInsights()));
    const growthChartCard = el('div', 'tfa-chart');
    const insightsGrowthCoverage = el('p', 'tfa-insight-note', '');
    insightsGrowthCoverage.setAttribute('data-tfa-growth-coverage', '1');
    growthChartCard.appendChild(insightsGrowthCoverage);
    const insightsGrowthInsufficient = el('p', 'tfa-insight-note', '');
    insightsGrowthInsufficient.setAttribute('data-tfa-growth-insufficient', '1');
    insightsGrowthInsufficient.hidden = true;
    growthChartCard.appendChild(insightsGrowthInsufficient);
    const insightsGrowthHost = el('div', '');
    insightsGrowthHost.setAttribute('data-tfa-insights-growth', '1');
    growthChartCard.appendChild(insightsGrowthHost);
    const insightsGrowthEstimate = el('p', 'tfa-insight-note', '');
    insightsGrowthEstimate.setAttribute('data-tfa-growth-estimate', '1');
    growthChartCard.appendChild(insightsGrowthEstimate);
    growthSection.appendChild(growthChartCard);
    const growthTableCard = el('div', 'tfa-card');
    const growthWrap = el('div', 'tfa-table-wrap');
    const growthTable = el('table', 'tfa-table');
    growthTable.setAttribute('aria-label', 'Snapshot growth by day');
    const growthThead = document.createElement('thead');
    const growthHeadRow = document.createElement('tr');
    ['Date', 'Items', 'Total storage', 'Watched', 'Libraries'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        growthHeadRow.appendChild(th);
    });
    growthThead.appendChild(growthHeadRow);
    growthTable.appendChild(growthThead);
    const insightsGrowthBody = document.createElement('tbody');
    insightsGrowthBody.setAttribute('data-tfa-growth-body', '1');
    growthTable.appendChild(insightsGrowthBody);
    growthWrap.appendChild(growthTable);
    growthTableCard.appendChild(growthWrap);
    growthSection.appendChild(growthTableCard);
    ctx.content.appendChild(growthSection);

    // --- Quality section ---
    const qualitySection = el('section', 'tfa-section');
    qualitySection.setAttribute('data-tfa-section', 'quality');
    qualitySection.setAttribute('aria-labelledby', 'tfa-quality-title');
    const qualityHead = el('div', 'tfa-section-head');
    const qualityTitle = el('h2', '', 'Quality evolution');
    qualityTitle.id = 'tfa-quality-title';
    qualityHead.appendChild(qualityTitle);
    const exportQualityBtn = el('button', 'tfa-btn small', 'Export CSV');
    exportQualityBtn.type = 'button';
    exportQualityBtn.setAttribute('data-tfa-export', 'insights-quality');
    qualityHead.appendChild(exportQualityBtn);
    qualitySection.appendChild(qualityHead);
    qualitySection.appendChild(ctx.makeErrorBox('quality', () => loadInsights()));
    const qualityChartCard = el('div', 'tfa-chart');
    const insightsQualityCoverage = el('p', 'tfa-insight-note', '');
    insightsQualityCoverage.setAttribute('data-tfa-quality-coverage', '1');
    qualityChartCard.appendChild(insightsQualityCoverage);
    const qualityGrid = el('div', 'tfa-insights-grid');
    const resolutionChartBlock = el('div', 'tfa-insights-chart');
    resolutionChartBlock.appendChild(el('h4', '', 'Resolution profile'));
    const insightsQualityResolutionHost = el('div', '');
    insightsQualityResolutionHost.setAttribute('data-tfa-quality-chart', 'resolution');
    resolutionChartBlock.appendChild(insightsQualityResolutionHost);
    const codecChartBlock = el('div', 'tfa-insights-chart');
    codecChartBlock.appendChild(el('h4', '', 'Video codec profile'));
    const insightsQualityCodecHost = el('div', '');
    insightsQualityCodecHost.setAttribute('data-tfa-quality-chart', 'video_codec');
    codecChartBlock.appendChild(insightsQualityCodecHost);
    qualityGrid.append(resolutionChartBlock, codecChartBlock);
    qualityChartCard.appendChild(qualityGrid);
    qualitySection.appendChild(qualityChartCard);
    qualitySection.appendChild(el('p', 'tfa-insight-note', 'Days marked "Profile not recorded" are snapshot rows written before profile capture or without stored profile data.'));
    const qualityTableCard = el('div', 'tfa-card');
    const qualityWrap = el('div', 'tfa-table-wrap');
    const qualityTable = el('table', 'tfa-table');
    qualityTable.setAttribute('aria-label', 'Snapshot quality profile by day');
    const qualityThead = document.createElement('thead');
    const qualityHeadRow = document.createElement('tr');
    ['Date', 'Profile', 'Resolution profile', 'Video codec profile'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        qualityHeadRow.appendChild(th);
    });
    qualityThead.appendChild(qualityHeadRow);
    qualityTable.appendChild(qualityThead);
    const insightsQualityBody = document.createElement('tbody');
    insightsQualityBody.setAttribute('data-tfa-quality-body', '1');
    qualityTable.appendChild(insightsQualityBody);
    qualityWrap.appendChild(qualityTable);
    qualityTableCard.appendChild(qualityWrap);
    qualitySection.appendChild(qualityTableCard);
    ctx.content.appendChild(qualitySection);

    function pick(value, pending, formatter) {
        if (value !== undefined && value !== null) return formatter ? formatter(value) : formatNumber(value);
        return pending ? 'Loading…' : '—';
    }
    function refreshErrors() {
        ctx.setForbidden([state.storage.error, state.insights.error, state.optionsError]);
    }

    function renderStorageExtreme(container, item, pending) {
        container.textContent = '';
        if (pending) { container.textContent = 'Loading…'; return; }
        if (!item) { container.textContent = '—'; return; }
        const head = el('div', 'tfa-extreme-head');
        head.appendChild(artworkNode(item, artKindFor(item)));
        const text = el('div', 'tfa-extreme-text');
        text.appendChild(el('span', 'tfa-extreme-name', textOrDash(item.name || item.id)));
        text.appendChild(el('span', 'tfa-extreme-meta', [textOrDash(item.type), textOrDash(item.library_name), formatBytes(item.size_bytes)].filter((p) => p && p !== '—').join(' · ')));
        head.appendChild(text);
        container.appendChild(head);
    }

    function renderStorage() {
        const data = state.storage.status === 'ok' ? state.storage.data : null;
        const pending = state.storage.status === 'loading' || state.storage.status === 'idle';
        storageMetrics.libraries.textContent = pick(data && Array.isArray(data.libraries) ? data.libraries.length : undefined, pending);
        storageMetrics.items.textContent = pick(data && data.items, pending);
        storageMetrics['total-bytes'].textContent = pick(data && data.total_bytes, pending, formatBytes);
        renderStorageExtreme(storageLargestDd, data && data.largest, pending);
        renderStorageExtreme(storageSmallestDd, data && data.smallest, pending);
        storageBody.textContent = '';
        if (pending) {
            storageBody.appendChild(stateCell(9, 'Loading storage…'));
            return;
        }
        if (!data || state.storage.status === 'error') {
            storageBody.appendChild(stateCell(9, 'Storage data unavailable.'));
            return;
        }
        const libs = Array.isArray(data.libraries) ? data.libraries : [];
        if (libs.length === 0) {
            storageBody.appendChild(stateCell(9, 'No libraries', 'Libraries appear here after they are created.'));
            return;
        }
        libs.forEach((lib) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tfa-storage-row', lib.id || '');
            tr.append(
                cell('Library', el('span', 'tfa-strong', textOrDash(lib.name))),
                cell('Type', el('span', '', textOrDash(lib.collection_type))),
                cell('Items', el('span', '', formatNumber(lib.items))),
                cell('Movies', el('span', '', formatNumber(lib.movies))),
                cell('Series', el('span', '', formatNumber(lib.series))),
                cell('Episodes', el('span', '', formatNumber(lib.episodes))),
                cell('Audio', el('span', '', formatNumber(lib.audio))),
                cell('Watched', el('span', '', formatNumber(lib.watched_items))),
                cell('Storage', el('span', '', formatBytes(lib.total_bytes))),
            );
            storageBody.appendChild(tr);
        });
    }

    function renderGrowth() {
        const pending = state.insights.status === 'loading' || state.insights.status === 'idle';
        const data = state.insights.status === 'ok' ? state.insights.data : null;
        const win = data && data.snapshot_window ? data.snapshot_window : {};
        if (pending) {
            insightsGrowthCoverage.textContent = 'Loading snapshot growth trend…';
            insightsGrowthInsufficient.hidden = true;
            insightsGrowthHost.textContent = '';
            insightsGrowthHost.appendChild(el('p', 'tfa-chart-empty', 'Loading snapshot history…'));
            insightsGrowthEstimate.textContent = '';
            insightsGrowthBody.textContent = '';
            insightsGrowthBody.appendChild(stateCell(5, 'Loading snapshot growth…'));
            return;
        }
        if (!data) {
            insightsGrowthCoverage.textContent = 'Snapshot growth unavailable.';
            insightsGrowthInsufficient.hidden = true;
            insightsGrowthHost.textContent = '';
            insightsGrowthHost.appendChild(el('p', 'tfa-chart-empty', 'No snapshot data available.'));
            insightsGrowthEstimate.textContent = '';
            insightsGrowthBody.textContent = '';
            insightsGrowthBody.appendChild(stateCell(5, 'Snapshot growth unavailable.'));
            return;
        }
        const growth = data.growth || {};
        const days = Array.isArray(growth.days) ? growth.days : [];
        const windowLabel = textOrDash(win.from) + ' to ' + textOrDash(win.to) + ' (' + formatNumber(win.days || 0) + '-day window)';
        if (Number(growth.snapshot_days || 0) === 0) {
            insightsGrowthCoverage.textContent = 'No daily snapshots in the ' + windowLabel + '.';
        } else if (growth.from && growth.to && growth.from !== growth.to) {
            insightsGrowthCoverage.textContent = 'Snapshot coverage: ' + formatNumber(growth.snapshot_days) + ' days (' + growth.from + ' → ' + growth.to + '); ' + windowLabel + '.';
        } else {
            insightsGrowthCoverage.textContent = 'Snapshot coverage: ' + formatNumber(growth.snapshot_days) + ' day (' + textOrDash(growth.from) + '); ' + windowLabel + '.';
        }
        if (growth.status === 'insufficient') {
            insightsGrowthInsufficient.textContent = 'Need at least two daily snapshots to show a trend.';
            insightsGrowthInsufficient.hidden = false;
        } else {
            insightsGrowthInsufficient.textContent = '';
            insightsGrowthInsufficient.hidden = true;
        }
        renderGrowthChartSvg(insightsGrowthHost, days);
        if (growth.estimated_daily_bytes !== null && growth.estimated_daily_bytes !== undefined) {
            insightsGrowthEstimate.textContent = 'Estimated daily change: ' + formatSignedBytes(growth.estimated_daily_bytes) + ' per day (estimate from ' + formatNumber(growth.snapshot_days) + ' snapshot days).';
        } else {
            insightsGrowthEstimate.textContent = '';
        }
        insightsGrowthBody.textContent = '';
        if (days.length === 0) {
            insightsGrowthBody.appendChild(stateCell(5, 'No snapshot days recorded in this window.'));
            return;
        }
        days.forEach((day) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tfa-growth-day', day.date || '');
            tr.append(
                cell('Date', el('span', 'tfa-strong', textOrDash(day.date))),
                cell('Items', el('span', '', formatNumber(day.items))),
                cell('Total storage', el('span', 'tfa-nowrap', formatBytes(day.total_bytes))),
                cell('Watched', el('span', '', formatNumber(day.watched_items))),
                cell('Libraries', el('span', '', formatNumber(day.libraries))),
            );
            insightsGrowthBody.appendChild(tr);
        });
    }

    function renderQuality() {
        const pending = state.insights.status === 'loading' || state.insights.status === 'idle';
        const data = state.insights.status === 'ok' ? state.insights.data : null;
        const win = data && data.snapshot_window ? data.snapshot_window : {};
        if (pending) {
            insightsQualityCoverage.textContent = 'Loading snapshot quality profiles…';
            insightsQualityResolutionHost.textContent = '';
            insightsQualityResolutionHost.appendChild(el('p', 'tfa-chart-empty', 'Loading profile history…'));
            insightsQualityCodecHost.textContent = '';
            insightsQualityCodecHost.appendChild(el('p', 'tfa-chart-empty', 'Loading profile history…'));
            insightsQualityBody.textContent = '';
            insightsQualityBody.appendChild(stateCell(4, 'Loading quality evolution…'));
            return;
        }
        if (!data) {
            insightsQualityCoverage.textContent = 'Snapshot quality profiles unavailable.';
            insightsQualityResolutionHost.textContent = '';
            insightsQualityResolutionHost.appendChild(el('p', 'tfa-chart-empty', 'No profile history available.'));
            insightsQualityCodecHost.textContent = '';
            insightsQualityCodecHost.appendChild(el('p', 'tfa-chart-empty', 'No profile history available.'));
            insightsQualityBody.textContent = '';
            insightsQualityBody.appendChild(stateCell(4, 'Quality evolution unavailable.'));
            return;
        }
        const quality = data.quality || {};
        const qdays = Array.isArray(quality.days) ? quality.days : [];
        const windowLabel = textOrDash(win.from) + ' to ' + textOrDash(win.to) + ' (' + formatNumber(win.days || 0) + '-day window)';
        const missingDays = qdays.filter((day) => day.profile_missing).length;
        if (qdays.length === 0) {
            insightsQualityCoverage.textContent = 'No snapshot days in the ' + windowLabel + '.';
        } else {
            insightsQualityCoverage.textContent = 'Snapshot profile coverage: ' + formatNumber(qdays.length) + ' snapshot day(s) (' +
                qdays[0].date + ' → ' + qdays[qdays.length - 1].date + '); ' +
                (missingDays > 0 ? formatNumber(missingDays) + ' day(s) missing profile data.' : 'all days have profile data.') +
                ' ' + windowLabel + '.';
        }
        renderQualityProfileChart(insightsQualityResolutionHost, qdays, 'resolutions', 'resolution');
        renderQualityProfileChart(insightsQualityCodecHost, qdays, 'video_codecs', 'video_codec');
        insightsQualityBody.textContent = '';
        if (qdays.length === 0) {
            insightsQualityBody.appendChild(stateCell(4, 'No snapshot profile history yet.'));
            return;
        }
        qdays.forEach((day) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tfa-quality-day', day.date || '');
            tr.setAttribute('data-tfa-quality-missing', day.profile_missing ? 'true' : 'false');
            const profileNode = day.profile_missing
                ? el('span', 'tfa-badge failed', 'Profile not recorded')
                : el('span', 'tfa-badge finished', 'Recorded');
            if (day.profile_missing) profileNode.setAttribute('data-tfa-quality-missing-badge', '1');
            const profileNodes = [profileNode];
            if (Number(day.libraries_without_profile || 0) > 0) {
                profileNodes.push(el('span', 'tfa-meta', formatNumber(day.libraries_without_profile) + ' library row(s) without profile'));
            }
            const resolutionNode = el('span', '', formatInsightBuckets(day.resolutions));
            resolutionNode.setAttribute('data-tfa-quality-bucket', 'resolution');
            const codecNode = el('span', '', formatInsightBuckets(day.video_codecs));
            codecNode.setAttribute('data-tfa-quality-bucket', 'video_codec');
            tr.append(
                cell('Date', el('span', 'tfa-strong', textOrDash(day.date))),
                cell('Profile', ...profileNodes),
                cell('Resolution profile', resolutionNode),
                cell('Video codec profile', codecNode),
            );
            insightsQualityBody.appendChild(tr);
        });
    }

    async function loadLibraryOptions() {
        if (libraryOptionsPending) return libraryOptionsPending;
        libraryOptionsPending = (async () => {
            try {
                const data = await common.apiGet('/analytics/storage');
                state.optionsError = null;
                libraryOptions = Array.isArray(data.libraries) ? data.libraries : [];
                ctx.setLibraryOptions(libraryOptions);
            } catch (err) {
                state.optionsError = err;
                refreshErrors();
            } finally {
                libraryOptionsPending = null;
            }
        })();
        return libraryOptionsPending;
    }

    async function loadStorageData() {
        state.storage = { status: 'loading', data: null, error: null };
        ctx.setError('storage', null);
        renderStorage();
        try {
            const params = new URLSearchParams();
            if (state.library) params.set('library', state.library);
            const query = params.toString();
            const data = await common.apiGet('/analytics/storage' + (query ? '?' + query : ''));
            state.storage = { status: 'ok', data, error: null };
            if (Array.isArray(data.libraries)) {
                if (!state.library) {
                    libraryOptions = data.libraries;
                    ctx.setLibraryOptions(data.libraries);
                } else if (libraryOptions === null) {
                    loadLibraryOptions();
                }
            }
        } catch (err) {
            state.storage = { status: 'error', data: null, error: err };
        }
        ctx.setError('storage', state.storage.error);
        renderStorage();
        refreshErrors();
    }

    async function loadInsights() {
        state.insights = { status: 'loading', data: null, error: null };
        ctx.setError('growth', null);
        ctx.setError('quality', null);
        renderGrowth();
        renderQuality();
        try {
            const params = new URLSearchParams();
            params.set('limit', '1');
            params.set('days', '90');
            if (state.library) params.set('library', state.library);
            const data = await common.apiGet('/analytics/content-insights?' + params.toString());
            state.insights = { status: 'ok', data, error: null };
        } catch (err) {
            state.insights = { status: 'error', data: null, error: err };
        }
        ctx.setError('growth', state.insights.error);
        ctx.setError('quality', state.insights.error);
        renderGrowth();
        renderQuality();
        refreshErrors();
    }

    async function refreshAll() {
        await Promise.all([loadStorageData(), loadInsights()]);
    }

    ctx.onLibraryChange((value) => {
        state.library = value;
        loadStorageData();
        loadInsights();
    });

    exportStorageBtn.addEventListener('click', () => {
        const data = state.storage.status === 'ok' ? state.storage.data : null;
        if (!data) return;
        const rows = [['library', 'collection_type', 'items', 'movies', 'series', 'episodes', 'audio', 'watched_items', 'total_bytes']];
        (data.libraries || []).forEach((lib) => rows.push([lib.name, lib.collection_type, lib.items, lib.movies, lib.series, lib.episodes, lib.audio, lib.watched_items, lib.total_bytes]));
        downloadCsv('tinyfin-storage.csv', rows);
    });
    exportGrowthBtn.addEventListener('click', () => {
        const data = state.insights.status === 'ok' ? state.insights.data : null;
        if (!data) return;
        const rows = [['date', 'total_bytes', 'items', 'watched_items', 'libraries']];
        ((data.growth && data.growth.days) || []).forEach((day) => rows.push([day.date, day.total_bytes, day.items, day.watched_items, day.libraries]));
        downloadCsv('tinyfin-insights-growth.csv', rows);
    });
    exportQualityBtn.addEventListener('click', () => {
        const data = state.insights.status === 'ok' ? state.insights.data : null;
        if (!data) return;
        const rows = [['date', 'profile_missing', 'dimension', 'value', 'items']];
        ((data.quality && data.quality.days) || []).forEach((day) => {
            if (day.profile_missing) {
                rows.push([day.date, true, '', '', 0]);
                return;
            }
            const resolutions = Array.isArray(day.resolutions) ? day.resolutions : [];
            const codecs = Array.isArray(day.video_codecs) ? day.video_codecs : [];
            if (resolutions.length === 0 && codecs.length === 0) rows.push([day.date, false, '', '', 0]);
            resolutions.forEach((bucket) => rows.push([day.date, false, 'resolution', bucket.value, bucket.items]));
            codecs.forEach((bucket) => rows.push([day.date, false, 'video_codec', bucket.value, bucket.items]));
        });
        downloadCsv('tinyfin-insights-quality.csv', rows);
    });

    ctx.start(refreshAll, () => {
        renderStorage();
        renderGrowth();
        renderQuality();
    });
}

export default function TinyfinStoragePage(view) {
    import(commonModuleUrl()).then((common) => buildStoragePage(common, view)).catch((err) => {
        console.error('tinyfin-storage: failed to load shared module', err);
        view.textContent = '';
        const box = document.createElement('div');
        box.textContent = 'Analytics assets failed to load.';
        view.appendChild(box);
    });
}
