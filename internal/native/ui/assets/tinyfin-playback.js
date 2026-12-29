// Analytics Playback page (docs/24-telemetry-analytics.md,
// docs/17-native-api.md). Owns persisted playback activity/history and stale
// media. Loaded by jellyfin-web's configuration-page mechanism as the
// controller of tinyfin-playback; shared helpers/CSS come from
// tinyfin-analytics-common.js.

const COMMON_PATH = '/web/tinyfin/tinyfin-analytics-common.js';

function commonModuleUrl() {
    try {
        return new URL(COMMON_PATH, import.meta.url).href;
    } catch (err) {
        return COMMON_PATH;
    }
}

function buildPlaybackPage(common, view) {
    const {
        el, formatNumber, formatDuration, formatDateOnly, formatBytes, renderColumnChart,
        metricCard, stateCell, cell, nameWithArt, textOrDash, timeEl, downloadCsv,
        artKindFor,
    } = common;

    const ctx = common.createAnalyticsPage(view, {
        pageName: 'tinyfin-playback',
        title: 'Playback',
        subtitle: 'Persisted playback sessions, activity history and stale media.',
        showRange: true,
        showLibrary: true,
    });

    const state = {
        range: '24h',
        library: '',
        staleDays: '30',
        activity: { status: 'idle', data: null, items: [], buckets: [], total: 0, offset: 0, error: null, loadingMore: false },
        stale: { status: 'idle', data: null, items: [], total: 0, offset: 0, error: null, loadingMore: false },
        optionsError: null,
    };
    let staleSeq = 0;
    let activitySeq = 0;

    // --- Playback activity + history section ---
    const activitySection = el('section', 'tfa-section');
    activitySection.setAttribute('data-tfa-section', 'activity');
    activitySection.setAttribute('aria-labelledby', 'tfa-activity-title');
    const activityHead = el('div', 'tfa-section-head');
    const activityTitle = el('h2', '', 'Playback activity');
    activityTitle.id = 'tfa-activity-title';
    activityHead.appendChild(activityTitle);
    const exportActivityBtn = el('button', 'tfa-btn small', 'Export CSV');
    exportActivityBtn.type = 'button';
    exportActivityBtn.setAttribute('data-tfa-export', 'activity');
    activityHead.appendChild(exportActivityBtn);
    activitySection.appendChild(activityHead);
    activitySection.appendChild(ctx.makeErrorBox('activity', () => loadActivity(true)));
    const activityCards = el('dl', 'tfa-cards');
    const activityMetrics = {
        sessions: metricCard(activityCards, 'Sessions', 'sessions', 'activity-metric'),
        completed: metricCard(activityCards, 'Completed sessions', 'completed', 'activity-metric'),
        completion: metricCard(activityCards, 'Completion', 'completion', 'activity-metric'),
        range: metricCard(activityCards, 'Range', 'range', 'activity-metric'),
    };
    activitySection.appendChild(activityCards);
    const activityChartBlock = el('div', 'tfa-chart');
    activityChartBlock.style.marginBottom = '14px';
    const activityChartTitle = el('h3', '', 'Sessions over time');
    activityChartTitle.style.margin = '0 0 8px';
    activityChartBlock.appendChild(activityChartTitle);
    const activityChartHost = el('div', '');
    activityChartHost.setAttribute('data-tfa-activity-chart', '1');
    activityChartBlock.appendChild(activityChartHost);
    activitySection.appendChild(activityChartBlock);

    const historyBlock = el('div', 'tfa-subsection');
    const historyHead = el('div', 'tfa-subhead');
    historyHead.appendChild(el('h3', '', 'Playback history'));
    historyBlock.appendChild(historyHead);
    historyBlock.appendChild(el('p', 'tfa-sub', 'Persisted play sessions from the local database for the selected range.'));
    const activitySummary = el('p', 'tfa-sub', '');
    activitySummary.setAttribute('data-tfa-activity-summary', '1');
    historyBlock.appendChild(activitySummary);
    const activityCard = el('div', 'tfa-card');
    const activityWrap = el('div', 'tfa-table-wrap');
    const activityTable = el('table', 'tfa-table');
    activityTable.setAttribute('aria-label', 'Playback history');
    const activityThead = document.createElement('thead');
    const activityHeadRow = document.createElement('tr');
    ['Started', 'Owner', 'Device', 'Item', 'Method', 'Position', 'Duration', 'Completed'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        activityHeadRow.appendChild(th);
    });
    activityThead.appendChild(activityHeadRow);
    activityTable.appendChild(activityThead);
    const activityBody = document.createElement('tbody');
    activityBody.setAttribute('data-tfa-activity-body', '1');
    activityTable.appendChild(activityBody);
    activityWrap.appendChild(activityTable);
    activityCard.appendChild(activityWrap);
    const activityFoot = el('div', 'tfa-card-foot');
    const activityMoreBtn = el('button', 'tfa-btn small', 'Load more');
    activityMoreBtn.type = 'button';
    activityMoreBtn.setAttribute('data-tfa-activity-more', '1');
    activityMoreBtn.hidden = true;
    const activityStatus = el('span', 'tfa-events-status', '');
    activityStatus.setAttribute('data-tfa-activity-status', '1');
    activityStatus.setAttribute('role', 'status');
    activityStatus.setAttribute('aria-live', 'polite');
    activityFoot.append(activityMoreBtn, activityStatus);
    activityCard.appendChild(activityFoot);
    historyBlock.appendChild(activityCard);
    activitySection.appendChild(historyBlock);
    ctx.content.appendChild(activitySection);

    // --- Stale media section ---
    const staleSection = el('section', 'tfa-section');
    staleSection.setAttribute('data-tfa-section', 'stale');
    staleSection.setAttribute('aria-labelledby', 'tfa-stale-title');
    const staleHead = el('div', 'tfa-section-head');
    const staleTitle = el('h2', '', 'Stale media');
    staleTitle.id = 'tfa-stale-title';
    staleHead.appendChild(staleTitle);
    const staleActions = el('div', 'tfa-section-actions');
    const staleLabel = el('label', 'tfa-sr-only', 'Stale period');
    staleLabel.htmlFor = 'tfa-stale-days';
    const staleDaysSelect = el('select', 'tfa-select');
    staleDaysSelect.id = 'tfa-stale-days';
    staleDaysSelect.setAttribute('data-tfa-stale-days', '1');
    [['30', 'Not played in 30 days'], ['90', 'Not played in 90 days'], ['180', 'Not played in 180 days'], ['365', 'Not played in 365 days']].forEach(([value, text]) => {
        const option = el('option', '', text);
        option.value = value;
        staleDaysSelect.appendChild(option);
    });
    staleLabel.appendChild(staleDaysSelect);
    const exportStaleBtn = el('button', 'tfa-btn small', 'Export CSV');
    exportStaleBtn.type = 'button';
    exportStaleBtn.setAttribute('data-tfa-export', 'stale');
    staleActions.append(staleLabel, exportStaleBtn);
    staleHead.appendChild(staleActions);
    staleSection.appendChild(staleHead);
    staleSection.appendChild(ctx.makeErrorBox('stale', () => loadStale(true)));
    const staleSummary = el('p', 'tfa-sub', 'Never played by any user, or last played before the selected period.');
    staleSummary.setAttribute('data-tfa-stale-total', '1');
    staleSection.appendChild(staleSummary);
    const staleCard = el('div', 'tfa-card');
    const staleWrap = el('div', 'tfa-table-wrap');
    const staleTable = el('table', 'tfa-table');
    staleTable.setAttribute('aria-label', 'Stale media');
    const staleThead = document.createElement('thead');
    const staleHeadRow = document.createElement('tr');
    ['Item', 'Type', 'Library', 'Size', 'Last played'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        staleHeadRow.appendChild(th);
    });
    staleThead.appendChild(staleHeadRow);
    staleTable.appendChild(staleThead);
    const staleBody = document.createElement('tbody');
    staleBody.setAttribute('data-tfa-stale-body', '1');
    staleTable.appendChild(staleBody);
    staleWrap.appendChild(staleTable);
    staleCard.appendChild(staleWrap);
    const staleFoot = el('div', 'tfa-card-foot');
    const staleMoreBtn = el('button', 'tfa-btn small', 'Load more');
    staleMoreBtn.type = 'button';
    staleMoreBtn.setAttribute('data-tfa-stale-more', '1');
    staleMoreBtn.hidden = true;
    const staleStatus = el('span', 'tfa-events-status', '');
    staleStatus.setAttribute('data-tfa-stale-status', '1');
    staleStatus.setAttribute('role', 'status');
    staleStatus.setAttribute('aria-live', 'polite');
    staleFoot.append(staleMoreBtn, staleStatus);
    staleCard.appendChild(staleFoot);
    staleSection.appendChild(staleCard);
    ctx.content.appendChild(staleSection);

    function refreshErrors() {
        ctx.setForbidden([state.activity.error, state.stale.error, state.optionsError]);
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

    function renderActivity() {
        const activity = state.activity;
        const pending = activity.status === 'loading' || activity.status === 'idle';
        const data = activity.status === 'ok' ? activity.data : null;
        const buckets = activity.buckets || [];
        const plays = buckets.reduce((sum, b) => sum + Number(b.plays || 0), 0);
        const completed = buckets.reduce((sum, b) => sum + Number(b.completed || 0), 0);

        activityMetrics.sessions.textContent = pending ? 'Loading…' : (data ? formatNumber(activity.total) : '—');
        activityMetrics.completed.textContent = pending ? 'Loading…' : (data ? formatNumber(completed) : '—');
        const percent = plays > 0 ? Math.round((completed * 10000) / plays) / 100 : 0;
        activityMetrics.completion.textContent = pending ? 'Loading…' : (data ? formatNumber(percent) + ' %' : '—');
        activityMetrics.range.textContent = pending ? 'Loading…' : (data ? textOrDash(data.range && data.range.key) : '—');

        activityChartHost.textContent = '';
        if (pending) {
            activityChartHost.appendChild(el('p', 'tfa-chart-empty', 'Loading playback activity…'));
        } else if (!data) {
            activityChartHost.appendChild(el('p', 'tfa-chart-empty', 'Playback activity unavailable.'));
        } else {
            const series = buckets.map((b) => {
                const period = String(b.period || '');
                let label = period;
                if (period.length >= 16) label = period.slice(11, 16);
                else if (period.length >= 10) label = period.slice(5);
                return {
                    label,
                    value: b.plays || 0,
                    title: period + ': ' + formatNumber(b.plays || 0) + ' play(s), ' +
                        formatNumber(b.completed || 0) + ' completed, ' +
                        formatNumber(b.active_users || 0) + ' active user(s)',
                };
            });
            renderColumnChart(activityChartHost, series, {
                ariaLabel: 'Persisted playback sessions over the selected range',
                emptyTitle: 'No playback activity in this range.',
            });
        }

        activityBody.textContent = '';
        activityMoreBtn.hidden = true;
        activityMoreBtn.disabled = activity.loadingMore;
        activityMoreBtn.textContent = activity.loadingMore ? 'Loading…' : 'Load more';
        activityStatus.textContent = '';
        if (pending) {
            activityBody.appendChild(stateCell(8, 'Loading playback history…'));
            activitySummary.textContent = 'Loading playback history…';
            return;
        }
        if (activity.status === 'error' && activity.items.length === 0) {
            activityBody.appendChild(stateCell(8, 'Playback history unavailable.', 'Retry above to reload persisted playback sessions.'));
            activitySummary.textContent = 'Playback history unavailable.';
            return;
        }
        if (activity.items.length === 0) {
            activityBody.appendChild(stateCell(8, 'No playback history', 'Play sessions appear here after clients report playback to the server.'));
            activitySummary.textContent = '0 playback sessions in the selected range.';
            return;
        }
        activitySummary.textContent = 'Showing ' + activity.items.length + ' of ' + formatNumber(activity.total) + ' playback session(s) in this range (' + formatNumber(plays) + ' play(s), ' + formatNumber(completed) + ' completed).';
        activity.items.forEach((item) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tfa-activity-row', item.play_session_id || '');
            const started = document.createElement('td');
            started.setAttribute('data-label', 'Started');
            const startedCell = el('div', 'tfa-cell');
            startedCell.appendChild(timeEl(item.started_at));
            started.appendChild(startedCell);
            const owner = el('span', 'tfa-strong', textOrDash(item.owner_name || item.owner));
            const ownerNodes = [owner];
            if (item.owner_name && item.owner) ownerNodes.push(el('span', 'tfa-meta', item.owner));
            const device = el('span', '', textOrDash(item.device_name || item.device_id));
            const itemArt = {
                id: item.item_id || '',
                name: item.item_name || item.item_id || '',
                primary_image_tag: item.primary_image_tag,
                primary_image_item_id: item.primary_image_item_id,
            };
            const itemName = item.item_name || item.item_id;
            const itemContent = nameWithArt(itemArt, 'poster', itemName, el('span', 'tfa-meta', item.item_id || ''));
            const method = el('span', 'tfa-badge', textOrDash(item.play_method));
            const position = el('span', 'tfa-nowrap', formatDuration(item.position_seconds));
            const duration = el('span', 'tfa-nowrap', formatDuration(item.duration_seconds));
            const completedBadge = el('span', 'tfa-badge' + (item.completed ? ' finished' : ''), item.completed ? 'Yes' : 'No');
            tr.append(
                started,
                cell('Owner', ...ownerNodes),
                cell('Device', device),
                cell('Item', itemContent),
                cell('Method', method),
                cell('Position', position),
                cell('Duration', duration),
                cell('Completed', completedBadge),
            );
            activityBody.appendChild(tr);
        });
        const more = activity.items.length < activity.total;
        activityMoreBtn.hidden = !more;
        activityStatus.textContent = 'Showing ' + activity.items.length + ' of ' + formatNumber(activity.total) + (more ? ' (more available)' : '');
    }

    function renderStale() {
        const stale = state.stale;
        staleBody.textContent = '';
        staleMoreBtn.hidden = true;
        staleMoreBtn.disabled = stale.loadingMore;
        staleMoreBtn.textContent = stale.loadingMore ? 'Loading…' : 'Load more';
        staleStatus.textContent = '';
        if (stale.status === 'loading' || stale.status === 'idle') {
            staleBody.appendChild(stateCell(5, 'Loading stale media…'));
            return;
        }
        if (stale.status === 'error' && stale.items.length === 0) {
            staleBody.appendChild(stateCell(5, 'Stale media unavailable.', 'Retry above to reload stale media.'));
            return;
        }
        if (stale.items.length === 0) {
            staleBody.appendChild(stateCell(5, 'No stale media', 'Nothing matches in this library and period.'));
            staleSummary.textContent = '0 stale items in the selected period.';
            return;
        }
        staleSummary.textContent = 'Showing ' + stale.items.length + ' of ' + formatNumber(stale.total) + ' stale item(s).';
        stale.items.forEach((item) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tfa-stale-row', item.id || '');
            const itemContent = nameWithArt(item, artKindFor(item), item.name, el('span', 'tfa-meta', item.id || ''));
            tr.append(
                cell('Item', itemContent),
                cell('Type', el('span', '', textOrDash(item.type))),
                cell('Library', el('span', '', textOrDash(item.library_name))),
                cell('Size', el('span', 'tfa-nowrap', formatBytes(item.size_bytes))),
                cell('Last played', el('span', '', item.never_played ? 'Never' : formatDateOnly(item.last_played_at))),
            );
            staleBody.appendChild(tr);
        });
        const more = stale.items.length < stale.total;
        staleMoreBtn.hidden = !more;
        staleStatus.textContent = 'Showing ' + stale.items.length + ' of ' + formatNumber(stale.total) + (more ? ' (more available)' : '');
    }

    async function loadActivity(reset) {
        const seq = ++activitySeq;
        if (reset) {
            state.activity = { status: 'loading', data: null, items: [], buckets: [], total: 0, offset: 0, error: null, loadingMore: false };
            ctx.setError('activity', null);
        } else {
            state.activity.loadingMore = true;
            state.activity.error = null;
            ctx.setError('activity', null);
        }
        renderActivity();
        try {
            const params = new URLSearchParams();
            params.set('range', state.range);
            params.set('limit', '25');
            params.set('offset', String(reset ? 0 : state.activity.offset));
            if (state.library) params.set('library', state.library);
            const data = await common.apiGet('/analytics/activity?' + params.toString());
            if (seq !== activitySeq) return;
            const incoming = Array.isArray(data.history) ? data.history : [];
            if (reset) {
                state.activity.items = incoming;
            } else {
                const seen = new Set(state.activity.items.map((it) => it.play_session_id));
                incoming.forEach((it) => {
                    if (!seen.has(it.play_session_id)) {
                        seen.add(it.play_session_id);
                        state.activity.items.push(it);
                    }
                });
            }
            state.activity.status = 'ok';
            state.activity.data = data;
            state.activity.buckets = Array.isArray(data.buckets) ? data.buckets : [];
            state.activity.total = Number(data.total || 0);
            state.activity.offset = (reset ? 0 : state.activity.offset) + incoming.length;
            state.activity.error = null;
            state.activity.loadingMore = false;
        } catch (err) {
            if (seq !== activitySeq) return;
            state.activity.error = err;
            state.activity.loadingMore = false;
            if (reset) state.activity.status = 'error';
            else state.activity.status = 'ok';
        }
        ctx.setError('activity', state.activity.error);
        renderActivity();
        refreshErrors();
    }

    async function loadStale(reset) {
        const seq = ++staleSeq;
        if (reset) {
            state.stale = { status: 'loading', data: null, items: [], total: 0, offset: 0, error: null, loadingMore: false };
            ctx.setError('stale', null);
        } else {
            state.stale.loadingMore = true;
            state.stale.error = null;
            ctx.setError('stale', null);
        }
        renderStale();
        try {
            const params = new URLSearchParams();
            params.set('days', state.staleDays);
            params.set('limit', '50');
            params.set('offset', String(reset ? 0 : state.stale.items.length));
            if (state.library) params.set('library', state.library);
            const data = await common.apiGet('/analytics/stale?' + params.toString());
            if (seq !== staleSeq) return;
            const incoming = Array.isArray(data.items) ? data.items : [];
            if (reset) state.stale.items = incoming;
            else {
                const seen = new Set(state.stale.items.map((it) => it.id));
                incoming.forEach((it) => { if (!seen.has(it.id)) { seen.add(it.id); state.stale.items.push(it); } });
            }
            state.stale.status = 'ok';
            state.stale.data = data;
            state.stale.total = Number(data.total || 0);
            state.stale.offset = state.stale.items.length;
            state.stale.error = null;
            state.stale.loadingMore = false;
        } catch (err) {
            if (seq !== staleSeq) return;
            state.stale.error = err;
            state.stale.loadingMore = false;
            if (reset) state.stale.status = 'error';
            else state.stale.status = 'ok';
        }
        ctx.setError('stale', state.stale.error);
        renderStale();
        refreshErrors();
    }

    async function refreshAll() {
        await Promise.all([loadLibraryOptions(), loadActivity(true), loadStale(true)]);
    }

    ctx.onRangeChange((value) => {
        state.range = value;
        loadActivity(true);
    });
    ctx.onLibraryChange((value) => {
        state.library = value;
        loadActivity(true);
        loadStale(true);
    });
    staleDaysSelect.addEventListener('change', () => { state.staleDays = staleDaysSelect.value; loadStale(true); });
    staleMoreBtn.addEventListener('click', () => {
        if (state.stale.loadingMore || state.stale.items.length >= state.stale.total) return;
        loadStale(false);
    });
    activityMoreBtn.addEventListener('click', () => {
        if (state.activity.loadingMore || state.activity.items.length >= state.activity.total) return;
        loadActivity(false);
    });
    exportActivityBtn.addEventListener('click', () => {
        const rows = [['play_session_id', 'started_at', 'owner_name', 'owner', 'device_name', 'device_id', 'item_name', 'item_id', 'play_method', 'position_seconds', 'duration_seconds', 'runtime_seconds', 'completed']];
        (state.activity.items || []).forEach((item) => rows.push([
            item.play_session_id, item.started_at, item.owner_name || '', item.owner, item.device_name || '', item.device_id,
            item.item_name || '', item.item_id, item.play_method, item.position_seconds, item.duration_seconds,
            item.runtime_seconds, item.completed,
        ]));
        downloadCsv('tinyfin-playback-history.csv', rows);
    });
    exportStaleBtn.addEventListener('click', () => {
        const rows = [['id', 'name', 'type', 'library_name', 'size_bytes', 'last_played_at', 'never_played']];
        (state.stale.items || []).forEach((item) => rows.push([item.id, item.name, item.type, item.library_name, item.size_bytes, item.last_played_at || '', item.never_played]));
        downloadCsv('tinyfin-stale.csv', rows);
    });

    ctx.start(refreshAll, () => {
        renderActivity();
        renderStale();
    });
}

export default function TinyfinPlaybackPage(view) {
    import(commonModuleUrl()).then((common) => buildPlaybackPage(common, view)).catch((err) => {
        console.error('tinyfin-playback: failed to load shared module', err);
        view.textContent = '';
        const box = document.createElement('div');
        box.textContent = 'Analytics assets failed to load.';
        view.appendChild(box);
    });
}
