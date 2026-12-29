// Analytics Content page (docs/24-telemetry-analytics.md,
// docs/17-native-api.md). Owns catalog content summaries, distributions,
// movie/series treemaps, movie rating scatter and audio coverage with
// artwork. Loaded by jellyfin-web's configuration-page mechanism as the
// controller of tinyfin-content; shared helpers/CSS come from
// tinyfin-analytics-common.js.

const COMMON_PATH = '/web/tinyfin/tinyfin-analytics-common.js';

function commonModuleUrl() {
    try {
        return new URL(COMMON_PATH, import.meta.url).href;
    } catch (err) {
        return COMMON_PATH;
    }
}

function buildContentPage(common, view) {
    const {
        el, formatNumber, formatBytes, formatDuration, formatDateOnly,
        renderColumnChart, renderTreemapSvg, renderRatingScatterSvg,
        metricCard, stateCell, cell, emptyState, nameWithArt, artworkNode,
        textOrDash, downloadCsv, artKindFor,
    } = common;

    const ctx = common.createAnalyticsPage(view, {
        pageName: 'tinyfin-content',
        title: 'Content',
        subtitle: 'Catalog summary, distributions, treemaps, ratings and audio coverage.',
        showRange: false,
        showLibrary: true,
    });

    const state = {
        library: '',
        mediaType: 'all',
        dimension: 'resolution',
        content: { status: 'idle', data: null, error: null },
        insights: { status: 'idle', data: null, error: null },
        optionsError: null,
    };

    // --- Content section ---
    const contentSection = el('section', 'tfa-section');
    contentSection.setAttribute('data-tfa-section', 'content');
    contentSection.setAttribute('aria-labelledby', 'tfa-content-title');
    const contentHead = el('div', 'tfa-section-head');
    const contentTitle = el('h2', '', 'Content');
    contentTitle.id = 'tfa-content-title';
    contentHead.appendChild(contentTitle);
    const contentActions = el('div', 'tfa-section-actions');
    const contentMediaLabel = el('label', 'tfa-sr-only', 'Media type');
    contentMediaLabel.htmlFor = 'tfa-content-media';
    const contentMediaSelect = el('select', 'tfa-select');
    contentMediaSelect.id = 'tfa-content-media';
    contentMediaSelect.setAttribute('data-tfa-content-media', '1');
    [['all', 'All media'], ['movie', 'Movies'], ['episode', 'Episodes'], ['audio', 'Audio'], ['video', 'Video'], ['musicvideo', 'Music videos']].forEach(([value, text]) => {
        const option = el('option', '', text);
        option.value = value;
        contentMediaSelect.appendChild(option);
    });
    contentMediaLabel.appendChild(contentMediaSelect);
    const exportContentBtn = el('button', 'tfa-btn small', 'Export CSV');
    exportContentBtn.type = 'button';
    exportContentBtn.setAttribute('data-tfa-export', 'content');
    contentActions.append(contentMediaLabel, exportContentBtn);
    contentHead.appendChild(contentActions);
    contentSection.appendChild(contentHead);
    contentSection.appendChild(ctx.makeErrorBox('content', () => loadContent()));
    const contentSummaryCards = el('dl', 'tfa-cards');
    const contentSummary = {};
    [
        ['items', 'Items'], ['movies', 'Movies'], ['series', 'Series'], ['episodes', 'Episodes'],
        ['audio', 'Audio'], ['total-bytes', 'Storage'], ['runtime-seconds', 'Runtime'],
        ['watched-items', 'Watched items'], ['watched-percent', 'Watched'],
    ].forEach(([key, label]) => {
        contentSummary[key] = metricCard(contentSummaryCards, label, key, 'content-metric');
    });
    contentSection.appendChild(contentSummaryCards);
    const extremesTitle = el('h3', 'tfa-subsection-title', 'Extremes');
    contentSection.appendChild(extremesTitle);
    const extremesList = el('dl', 'tfa-extremes tfa-extremes-wide');
    extremesList.setAttribute('data-tfa-extremes', '1');
    const extremeCards = {};
    [
        ['largest', 'Largest file'], ['smallest', 'Smallest file'],
        ['longest', 'Longest runtime'], ['shortest', 'Shortest runtime'],
        ['newest', 'Newest addition'], ['oldest', 'Oldest addition'],
    ].forEach(([key, label]) => {
        const card = el('div', 'tfa-extreme');
        card.setAttribute('data-tfa-extreme', key);
        card.appendChild(el('dt', '', label));
        const dd = el('dd', '', '—');
        card.appendChild(dd);
        extremesList.appendChild(card);
        extremeCards[key] = dd;
    });
    contentSection.appendChild(extremesList);
    const contentGrid = el('div', 'tfa-content-grid');
    const additionsBlock = el('div', 'tfa-chart');
    const additionsTitle = el('h3', '', 'Additions over the last 12 months');
    additionsTitle.style.margin = '0 0 8px';
    additionsBlock.appendChild(additionsTitle);
    const additionsHost = el('div', '');
    additionsHost.setAttribute('data-tfa-additions', '1');
    additionsBlock.appendChild(additionsHost);
    contentGrid.appendChild(additionsBlock);
    const distributionBlock = el('div', 'tfa-chart');
    const distributionHead = el('div', 'tfa-section-head');
    const distributionTitle = el('h3', '', 'Distribution');
    distributionTitle.style.margin = '0';
    const dimensionLabel = el('label', 'tfa-sr-only', 'Content dimension');
    dimensionLabel.htmlFor = 'tfa-content-dimension';
    const dimensionSelect = el('select', 'tfa-select');
    dimensionSelect.id = 'tfa-content-dimension';
    dimensionSelect.setAttribute('data-tfa-content-dimension', '1');
    [['resolution', 'Resolution'], ['video_codec', 'Video codec'], ['audio_codec', 'Audio codec'],
     ['container', 'Container'], ['genre', 'Genre'], ['decade', 'Decade'], ['rating', 'Rating'],
     ['studio', 'Studio'], ['actor', 'Actor'], ['director', 'Director'], ['writer', 'Writer']].forEach(([value, text]) => {
        const option = el('option', '', text);
        option.value = value;
        dimensionSelect.appendChild(option);
    });
    dimensionLabel.appendChild(dimensionSelect);
    distributionHead.append(distributionTitle, dimensionLabel);
    distributionBlock.appendChild(distributionHead);
    const distributionHost = el('div', '');
    distributionHost.setAttribute('data-tfa-distribution', '1');
    distributionBlock.appendChild(distributionHost);
    contentGrid.appendChild(distributionBlock);
    contentSection.appendChild(contentGrid);
    ctx.content.appendChild(contentSection);

    // --- Content insights section (movies, series, ratings, audio) ---
    const insightsExports = {};
    function makeInsightsHead(title, key) {
        const head = el('div', 'tfa-subhead');
        head.appendChild(el('h3', '', title));
        const btn = el('button', 'tfa-btn small', 'Export CSV');
        btn.type = 'button';
        btn.setAttribute('data-tfa-export', 'insights-' + key);
        insightsExports[key] = btn;
        head.appendChild(btn);
        return head;
    }
    function insightsTable(headers, label, bodyAttr) {
        const card = el('div', 'tfa-card');
        const tableWrap = el('div', 'tfa-table-wrap');
        const table = el('table', 'tfa-table');
        table.setAttribute('aria-label', label);
        const thead = document.createElement('thead');
        const headRow = document.createElement('tr');
        headers.forEach((headerLabel) => {
            const th = el('th', '', headerLabel);
            th.scope = 'col';
            headRow.appendChild(th);
        });
        thead.appendChild(headRow);
        table.appendChild(thead);
        const body = document.createElement('tbody');
        body.setAttribute('data-tfa-' + bodyAttr, '1');
        table.appendChild(body);
        tableWrap.appendChild(table);
        card.appendChild(tableWrap);
        return { card, body };
    }
    const insightsSection = el('section', 'tfa-section');
    insightsSection.setAttribute('data-tfa-section', 'insights');
    insightsSection.setAttribute('aria-labelledby', 'tfa-insights-title');
    const insightsHead = el('div', 'tfa-section-head');
    const insightsTitle = el('h2', '', 'Content insights');
    insightsTitle.id = 'tfa-insights-title';
    insightsHead.appendChild(insightsTitle);
    insightsSection.appendChild(insightsHead);
    insightsSection.appendChild(ctx.makeErrorBox('insights', () => loadInsights()));
    insightsSection.appendChild(el('p', 'tfa-sub', 'Treemaps, rating spread and audio coverage for the selected library. Storage growth and quality evolution live on Storage & quality.'));

    const moviesSub = el('div', 'tfa-subsection');
    moviesSub.appendChild(makeInsightsHead('Movie storage treemap', 'movies'));
    moviesSub.appendChild(el('p', 'tfa-export-note', 'Top movies by file size in scope; labels and tooltips name each block and a table fallback lists every returned block.'));
    const moviesChart = el('div', 'tfa-chart');
    const insightsMoviesHost = el('div', '');
    insightsMoviesHost.setAttribute('data-tfa-insights-movies', '1');
    moviesChart.appendChild(insightsMoviesHost);
    moviesSub.appendChild(moviesChart);
    const insightsMoviesNote = el('p', 'tfa-insight-note', '');
    insightsMoviesNote.setAttribute('data-tfa-movies-note', '1');
    moviesSub.appendChild(insightsMoviesNote);
    const moviesTable = insightsTable(['Name', 'Library', 'Size', 'Resolution', 'Codec', 'Watched'], 'Movie storage treemap data', 'movies-body');
    moviesSub.appendChild(moviesTable.card);
    const insightsMoviesBody = moviesTable.body;
    insightsSection.appendChild(moviesSub);

    const seriesSub = el('div', 'tfa-subsection');
    seriesSub.appendChild(makeInsightsHead('Series storage treemap', 'series'));
    seriesSub.appendChild(el('p', 'tfa-export-note', 'Top series by summed episode bytes in scope (episode rows aggregated by series; series row sizes are not counted separately).'));
    const seriesChart = el('div', 'tfa-chart');
    const insightsSeriesHost = el('div', '');
    insightsSeriesHost.setAttribute('data-tfa-insights-series', '1');
    seriesChart.appendChild(insightsSeriesHost);
    seriesSub.appendChild(seriesChart);
    const insightsSeriesNote = el('p', 'tfa-insight-note', '');
    insightsSeriesNote.setAttribute('data-tfa-series-note', '1');
    seriesSub.appendChild(insightsSeriesNote);
    const seriesTable = insightsTable(['Name', 'Library', 'Size', 'Episodes', 'Seasons', 'Rating', 'Watched'], 'Series storage treemap data', 'series-body');
    seriesSub.appendChild(seriesTable.card);
    const insightsSeriesBody = seriesTable.body;
    insightsSection.appendChild(seriesSub);

    const ratingsSub = el('div', 'tfa-subsection');
    ratingsSub.appendChild(makeInsightsHead('Movie rating scatter', 'ratings'));
    ratingsSub.appendChild(el('p', 'tfa-export-note', 'Bounded rated movies in scope plotted by production year and community rating; point size reflects file size.'));
    const ratingsChart = el('div', 'tfa-chart');
    const insightsRatingsHost = el('div', '');
    insightsRatingsHost.setAttribute('data-tfa-insights-ratings', '1');
    ratingsChart.appendChild(insightsRatingsHost);
    ratingsSub.appendChild(ratingsChart);
    const insightsRatingsNote = el('p', 'tfa-insight-note', '');
    insightsRatingsNote.setAttribute('data-tfa-ratings-note', '1');
    ratingsSub.appendChild(insightsRatingsNote);
    const ratingsTable = insightsTable(['Name', 'Rating', 'Year', 'Runtime', 'Size'], 'Movie rating scatter data', 'ratings-body');
    ratingsSub.appendChild(ratingsTable.card);
    const insightsRatingsBody = ratingsTable.body;
    insightsSection.appendChild(ratingsSub);

    const audioSub = el('div', 'tfa-subsection');
    audioSub.appendChild(makeInsightsHead('Audio coverage', 'audio'));
    const audioNote = el('p', 'tfa-insight-note', 'Limited coverage: only Audio items in the selected library scope are counted; other media types are excluded and each top list is capped by the request limit.');
    audioNote.setAttribute('data-tfa-audio-note', '1');
    audioSub.appendChild(audioNote);
    const audioCards = el('dl', 'tfa-cards');
    const insightsAudioMetrics = {};
    [
        ['items', 'Audio items'],
        ['total-bytes', 'Audio storage'],
        ['runtime-seconds', 'Runtime'],
        ['watched-items', 'Watched items'],
        ['watched-percent', 'Watched'],
    ].forEach(([key, label]) => {
        insightsAudioMetrics[key] = metricCard(audioCards, label, key, 'audio-metric');
    });
    audioSub.appendChild(audioCards);
    const insightsAudioEmpty = el('p', 'tfa-chart-empty', 'No audio items in scope for the selected library.');
    insightsAudioEmpty.setAttribute('data-tfa-audio-empty', '1');
    insightsAudioEmpty.hidden = true;
    audioSub.appendChild(insightsAudioEmpty);
    const insightsAudioItems = el('ul', 'tfa-audio-items');
    insightsAudioItems.setAttribute('data-tfa-audio-items', '1');
    audioSub.appendChild(insightsAudioItems);
    const audioGrid = el('div', 'tfa-insights-grid');
    const insightsAudioDist = {};
    [
        ['audio_codec', 'Audio codecs'],
        ['container', 'Containers'],
        ['genre', 'Genres'],
        ['decade', 'Decades'],
    ].forEach(([dimension, label]) => {
        const card = el('div', 'tfa-audio-card');
        card.setAttribute('data-tfa-audio-dist', dimension);
        card.appendChild(el('h4', '', label));
        const host = el('div', '');
        host.setAttribute('data-tfa-audio-dist-host', dimension);
        card.appendChild(host);
        audioGrid.appendChild(card);
        insightsAudioDist[dimension] = host;
    });
    audioSub.appendChild(audioGrid);
    insightsSection.appendChild(audioSub);
    ctx.content.appendChild(insightsSection);

    function pick(value, pending, formatter) {
        if (value !== undefined && value !== null) return formatter ? formatter(value) : formatNumber(value);
        return pending ? 'Loading…' : '—';
    }
    function refreshErrors() {
        ctx.setForbidden([state.content.error, state.insights.error, state.optionsError]);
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

    function renderContent() {
        const data = state.content.status === 'ok' ? state.content.data : null;
        const pending = state.content.status === 'loading' || state.content.status === 'idle';
        const summary = data && data.summary ? data.summary : null;
        const summaryValues = {
            items: [summary && summary.items, formatNumber],
            movies: [summary && summary.movies, formatNumber],
            series: [summary && summary.series, formatNumber],
            episodes: [summary && summary.episodes, formatNumber],
            audio: [summary && summary.audio, formatNumber],
            'total-bytes': [summary && summary.total_bytes, formatBytes],
            'runtime-seconds': [summary && summary.runtime_seconds, formatDuration],
            'watched-items': [summary && summary.watched_items, formatNumber],
            'watched-percent': [summary && summary.watched_percent, (v) => formatNumber(v) + ' %'],
        };
        Object.keys(summaryValues).forEach((key) => {
            const [value, fmt] = summaryValues[key];
            contentSummary[key].textContent = pick(value, pending, fmt);
        });
        const extremes = data && data.extremes ? data.extremes : {};
        Object.keys(extremeCards).forEach((key) => {
            const dd = extremeCards[key];
            dd.textContent = '';
            const item = extremes[key];
            if (pending) { dd.textContent = 'Loading…'; return; }
            if (!item) { dd.textContent = '—'; return; }
            const head = el('div', 'tfa-extreme-head');
            head.appendChild(artworkNode(item, artKindFor(item)));
            const text = el('div', 'tfa-extreme-text');
            text.appendChild(el('span', 'tfa-extreme-name', textOrDash(item.name || item.id)));
            const parts = [textOrDash(item.type), textOrDash(item.library_name)];
            if (key === 'largest' || key === 'smallest') parts.push(formatBytes(item.size_bytes));
            else if (key === 'longest' || key === 'shortest') parts.push(formatDuration(item.runtime_seconds));
            else parts.push(formatDateOnly(item.date_created));
            text.appendChild(el('span', 'tfa-extreme-meta', parts.filter((p) => p && p !== '—').join(' · ')));
            head.appendChild(text);
            dd.appendChild(head);
        });
        additionsHost.textContent = '';
        if (pending) {
            additionsHost.appendChild(el('p', 'tfa-chart-empty', 'Loading additions…'));
        } else if (!data) {
            additionsHost.appendChild(el('p', 'tfa-chart-empty', 'Additions unavailable.'));
        } else {
            const series = (data.additions || []).map((a) => ({
                label: String(a.month || '').slice(5),
                value: a.count || 0,
                title: a.month + ': ' + formatNumber(a.count || 0) + ' item(s) added',
            }));
            renderColumnChart(additionsHost, series, { ariaLabel: 'Items added per month', emptyTitle: 'No items added in the last 12 months.' });
        }
        distributionHost.textContent = '';
        if (pending) {
            distributionHost.appendChild(el('p', 'tfa-chart-empty', 'Loading distributions…'));
            return;
        }
        if (!data) {
            distributionHost.appendChild(el('p', 'tfa-chart-empty', 'Distributions unavailable.'));
            return;
        }
        const rows = (data.distributions && data.distributions[state.dimension]) || [];
        if (!rows.length) {
            distributionHost.appendChild(emptyState('No items for this dimension', 'Try another media type, library or dimension.'));
            return;
        }
        const max = rows.reduce((m, row) => Math.max(m, Number(row.items || 0)), 0);
        const list = el('ol', 'tfa-bars');
        list.setAttribute('aria-label', 'Content distribution');
        rows.forEach((row) => {
            const li = el('li', 'tfa-bar-row');
            li.setAttribute('data-tfa-dist-row', row.value || '');
            li.title = textOrDash(row.value) + ': ' + formatNumber(row.items) + ' item(s), ' + formatBytes(row.bytes);
            const label = el('span', 'tfa-bar-label', textOrDash(row.value));
            const track = el('span', 'tfa-bar-track');
            track.setAttribute('aria-hidden', 'true');
            const fill = el('span', 'tfa-bar-fill');
            fill.style.width = (max > 0 ? Math.round((Number(row.items || 0) / max) * 100) : 0) + '%';
            track.appendChild(fill);
            const count = el('span', 'tfa-bar-count', formatNumber(row.items));
            li.append(label, track, count);
            list.appendChild(li);
        });
        distributionHost.appendChild(list);
    }

    function renderInsights() {
        const pending = state.insights.status === 'loading' || state.insights.status === 'idle';
        const error = state.insights.status === 'error';
        const data = state.insights.status === 'ok' ? state.insights.data : null;

        // Movies treemap + accessible table fallback.
        if (pending) {
            insightsMoviesHost.textContent = '';
            insightsMoviesHost.appendChild(el('p', 'tfa-chart-empty', 'Loading movie storage treemap…'));
            insightsMoviesBody.textContent = '';
            insightsMoviesBody.appendChild(stateCell(6, 'Loading content insights…'));
            insightsMoviesNote.textContent = '';
        } else if (!data) {
            insightsMoviesHost.textContent = '';
            insightsMoviesHost.appendChild(el('p', 'tfa-chart-empty', 'Movie treemap unavailable.'));
            insightsMoviesBody.textContent = '';
            insightsMoviesBody.appendChild(stateCell(6, error ? 'Content insights unavailable.' : 'No movies in scope.'));
            insightsMoviesNote.textContent = '';
        } else {
            const movies = data.movies || {};
            const movieItems = Array.isArray(movies.items) ? movies.items : [];
            renderTreemapSvg(insightsMoviesHost, movieItems, 'movies');
            insightsMoviesBody.textContent = '';
            if (movieItems.length === 0) {
                insightsMoviesBody.appendChild(stateCell(6, 'No movies in scope', 'Movies from the selected library appear here after a scan.'));
            } else {
                movieItems.forEach((item) => {
                    const tr = document.createElement('tr');
                    tr.setAttribute('data-tfa-movie-row', item.id || '');
                    tr.append(
                        cell('Name', nameWithArt(item, 'poster', item.name, el('span', 'tfa-meta', item.id || ''))),
                        cell('Library', el('span', '', textOrDash(item.library_name))),
                        cell('Size', el('span', 'tfa-nowrap', formatBytes(item.size_bytes))),
                        cell('Resolution', el('span', '', textOrDash(item.resolution))),
                        cell('Codec', el('span', '', textOrDash(item.video_codec))),
                        cell('Watched', el('span', 'tfa-badge' + (item.watched ? ' finished' : ''), item.watched ? 'Yes' : 'No')),
                    );
                    insightsMoviesBody.appendChild(tr);
                });
            }
            insightsMoviesNote.textContent = Number(movies.total || 0) > 0
                ? 'Showing ' + formatNumber(movies.returned) + ' of ' + formatNumber(movies.total) + ' movie(s) by size' + (Number(movies.omitted || 0) > 0 ? ' (' + formatNumber(movies.omitted) + ' omitted)' : '') + '.'
                : 'No movies in scope.';
        }

        // Series treemap + accessible table fallback.
        if (pending) {
            insightsSeriesHost.textContent = '';
            insightsSeriesHost.appendChild(el('p', 'tfa-chart-empty', 'Loading series storage treemap…'));
            insightsSeriesBody.textContent = '';
            insightsSeriesBody.appendChild(stateCell(7, 'Loading content insights…'));
            insightsSeriesNote.textContent = '';
        } else if (!data) {
            insightsSeriesHost.textContent = '';
            insightsSeriesHost.appendChild(el('p', 'tfa-chart-empty', 'Series treemap unavailable.'));
            insightsSeriesBody.textContent = '';
            insightsSeriesBody.appendChild(stateCell(7, error ? 'Content insights unavailable.' : 'No series in scope.'));
            insightsSeriesNote.textContent = '';
        } else {
            const series = data.series || {};
            const seriesItems = Array.isArray(series.items) ? series.items : [];
            renderTreemapSvg(insightsSeriesHost, seriesItems, 'series');
            insightsSeriesBody.textContent = '';
            if (seriesItems.length === 0) {
                insightsSeriesBody.appendChild(stateCell(7, 'No series in scope', 'Series with episodes from the selected library appear here after a scan.'));
            } else {
                seriesItems.forEach((item) => {
                    const tr = document.createElement('tr');
                    tr.setAttribute('data-tfa-series-row', item.id || '');
                    const ratingText = item.community_rating === null || item.community_rating === undefined ? '—' : formatNumber(item.community_rating);
                    tr.append(
                        cell('Name', nameWithArt(item, 'poster', item.name, el('span', 'tfa-meta', item.id || ''))),
                        cell('Library', el('span', '', textOrDash(item.library_name))),
                        cell('Size', el('span', 'tfa-nowrap', formatBytes(item.size_bytes))),
                        cell('Episodes', el('span', '', formatNumber(item.episode_count))),
                        cell('Seasons', el('span', '', formatNumber(item.season_count))),
                        cell('Rating', el('span', '', ratingText)),
                        cell('Watched', el('span', 'tfa-badge' + (item.watched ? ' finished' : ''), item.watched ? 'Yes' : 'No')),
                    );
                    insightsSeriesBody.appendChild(tr);
                });
            }
            insightsSeriesNote.textContent = Number(series.total || 0) > 0
                ? 'Showing ' + formatNumber(series.returned) + ' of ' + formatNumber(series.total) + ' series by summed episode bytes' + (Number(series.omitted || 0) > 0 ? ' (' + formatNumber(series.omitted) + ' omitted)' : '') + '.'
                : 'No series in scope.';
        }

        // Rating scatter + accessible table fallback.
        if (pending) {
            insightsRatingsHost.textContent = '';
            insightsRatingsHost.appendChild(el('p', 'tfa-chart-empty', 'Loading movie rating scatter…'));
            insightsRatingsBody.textContent = '';
            insightsRatingsBody.appendChild(stateCell(5, 'Loading content insights…'));
            insightsRatingsNote.textContent = '';
        } else if (!data) {
            insightsRatingsHost.textContent = '';
            insightsRatingsHost.appendChild(el('p', 'tfa-chart-empty', 'Rating scatter unavailable.'));
            insightsRatingsBody.textContent = '';
            insightsRatingsBody.appendChild(stateCell(5, error ? 'Content insights unavailable.' : 'No rated movies in scope.'));
            insightsRatingsNote.textContent = '';
        } else {
            const ratings = data.rating_scatter || {};
            const ratingItems = Array.isArray(ratings.items) ? ratings.items : [];
            renderRatingScatterSvg(insightsRatingsHost, ratings);
            insightsRatingsBody.textContent = '';
            if (ratingItems.length === 0) {
                insightsRatingsBody.appendChild(stateCell(5, 'No rated movies in scope', 'Movies without a positive community rating are omitted and counted in the note above.'));
            } else {
                ratingItems.forEach((item) => {
                    const tr = document.createElement('tr');
                    tr.setAttribute('data-tfa-rating-row', item.id || '');
                    tr.append(
                        cell('Name', nameWithArt(item, 'poster', item.name, el('span', 'tfa-meta', item.id || ''))),
                        cell('Rating', el('span', 'tfa-nowrap', formatNumber(item.community_rating))),
                        cell('Year', el('span', 'tfa-nowrap', textOrDash(item.production_year))),
                        cell('Runtime', el('span', 'tfa-nowrap', formatDuration(item.runtime_seconds))),
                        cell('Size', el('span', 'tfa-nowrap', formatBytes(item.size_bytes))),
                    );
                    insightsRatingsBody.appendChild(tr);
                });
            }
            if (Number(ratings.total || 0) === 0 && Number(ratings.unrated || 0) === 0) {
                insightsRatingsNote.textContent = 'No movies in scope.';
            } else {
                insightsRatingsNote.textContent = 'Showing ' + formatNumber(ratings.returned) + ' of ' + formatNumber(ratings.total) + ' rated movie(s)' +
                    (Number(ratings.omitted || 0) > 0 ? ' (' + formatNumber(ratings.omitted) + ' omitted)' : '') +
                    (Number(ratings.unrated || 0) > 0 ? '; ' + formatNumber(ratings.unrated) + ' unrated movie(s) omitted.' : '.');
            }
        }

        // Audio coverage panel with top items.
        const audio = data && data.audio ? data.audio : null;
        const audioValues = {
            items: [audio && audio.items, formatNumber],
            'total-bytes': [audio && audio.total_bytes, formatBytes],
            'runtime-seconds': [audio && audio.runtime_seconds, formatDuration],
            'watched-items': [audio && audio.watched_items, formatNumber],
            'watched-percent': [audio && audio.watched_percent, (v) => formatNumber(v) + ' %'],
        };
        Object.keys(audioValues).forEach((key) => {
            const [value, fmt] = audioValues[key];
            insightsAudioMetrics[key].textContent = pick(value, pending, fmt);
        });
        const audioIsEmpty = !!data && (!audio || Number(audio.items || 0) === 0);
        insightsAudioEmpty.hidden = !audioIsEmpty;
        if (audioIsEmpty) insightsAudioEmpty.textContent = 'No audio items in scope for the selected library.';
        insightsAudioItems.textContent = '';
        if (pending) {
            const loading = el('li', 'tfa-audio-item');
            loading.appendChild(el('span', 'tfa-meta', 'Loading top audio items…'));
            insightsAudioItems.appendChild(loading);
        } else if (!audio) {
            const unavailable = el('li', 'tfa-audio-item');
            unavailable.appendChild(el('span', 'tfa-meta', 'Audio top items unavailable.'));
            insightsAudioItems.appendChild(unavailable);
        } else {
            const topItems = Array.isArray(audio.top_items) ? audio.top_items : [];
            topItems.forEach((item) => {
                const li = el('li', 'tfa-audio-item');
                li.setAttribute('data-tfa-audio-item', item.id || '');
                li.appendChild(artworkNode(item, 'audio'));
                const text = el('div', 'tfa-audio-item-text');
                text.appendChild(el('span', 'tfa-audio-item-name', textOrDash(item.name || item.id)));
                const metaParts = [item.album, item.album_artist].filter((part) => part && String(part).trim() !== '');
                text.appendChild(el('span', 'tfa-audio-item-meta', metaParts.length ? metaParts.join(' · ') : '—'));
                const side = el('div', 'tfa-audio-item-side');
                side.appendChild(el('span', 'tfa-strong', formatBytes(item.size_bytes)));
                side.appendChild(el('span', 'tfa-meta', formatDuration(item.runtime_seconds)));
                if (item.watched) side.appendChild(el('span', 'tfa-badge finished', 'Watched'));
                li.append(text, side);
                insightsAudioItems.appendChild(li);
            });
        }
        Object.keys(insightsAudioDist).forEach((dim) => {
            const host = insightsAudioDist[dim];
            host.textContent = '';
            if (pending) {
                host.appendChild(el('p', 'tfa-chart-empty', 'Loading audio coverage…'));
                return;
            }
            if (!audio) {
                host.appendChild(el('p', 'tfa-chart-empty', 'Audio coverage unavailable.'));
                return;
            }
            const rows = (audio.distributions && audio.distributions[dim]) || [];
            if (!rows.length) {
                host.appendChild(el('p', 'tfa-chart-empty', 'No audio data for this dimension.'));
                return;
            }
            const max = rows.reduce((m, row) => Math.max(m, Number(row.items || 0)), 0);
            const list = el('ol', 'tfa-bars');
            list.setAttribute('aria-label', 'Audio coverage by ' + dim);
            rows.forEach((row) => {
                const li = el('li', 'tfa-bar-row');
                li.setAttribute('data-tfa-audio-row', dim + ':' + (row.value || ''));
                li.title = textOrDash(row.value) + ': ' + formatNumber(row.items) + ' item(s), ' + formatBytes(row.bytes);
                const label = el('span', 'tfa-bar-label', textOrDash(row.value));
                const track = el('span', 'tfa-bar-track');
                track.setAttribute('aria-hidden', 'true');
                const fill = el('span', 'tfa-bar-fill');
                fill.style.width = (max > 0 ? Math.round((Number(row.items || 0) / max) * 100) : 0) + '%';
                track.appendChild(fill);
                const count = el('span', 'tfa-bar-count', formatNumber(row.items));
                li.append(label, track, count);
                list.appendChild(li);
            });
            host.appendChild(list);
        });
    }

    async function loadContent() {
        state.content = { status: 'loading', data: null, error: null };
        ctx.setError('content', null);
        renderContent();
        try {
            const params = new URLSearchParams();
            params.set('media_type', state.mediaType);
            params.set('limit', '10');
            if (state.library) params.set('library', state.library);
            const data = await common.apiGet('/analytics/content?' + params.toString());
            state.content = { status: 'ok', data, error: null };
        } catch (err) {
            state.content = { status: 'error', data: null, error: err };
        }
        ctx.setError('content', state.content.error);
        renderContent();
        refreshErrors();
    }

    async function loadInsights() {
        state.insights = { status: 'loading', data: null, error: null };
        ctx.setError('insights', null);
        renderInsights();
        try {
            const params = new URLSearchParams();
            params.set('limit', '20');
            params.set('days', '1');
            if (state.library) params.set('library', state.library);
            const data = await common.apiGet('/analytics/content-insights?' + params.toString());
            state.insights = { status: 'ok', data, error: null };
        } catch (err) {
            state.insights = { status: 'error', data: null, error: err };
        }
        ctx.setError('insights', state.insights.error);
        renderInsights();
        refreshErrors();
    }

    async function refreshAll() {
        await Promise.all([loadLibraryOptions(), loadContent(), loadInsights()]);
    }

    ctx.onLibraryChange((value) => {
        state.library = value;
        loadContent();
        loadInsights();
    });
    contentMediaSelect.addEventListener('change', () => { state.mediaType = contentMediaSelect.value; loadContent(); });
    dimensionSelect.addEventListener('change', () => { state.dimension = dimensionSelect.value; renderContent(); });

    exportContentBtn.addEventListener('click', () => {
        const data = state.content.status === 'ok' ? state.content.data : null;
        if (!data) return;
        const rows = [['dimension', 'value', 'items', 'bytes']];
        Object.keys(data.distributions || {}).forEach((dim) => {
            (data.distributions[dim] || []).forEach((row) => rows.push([dim, row.value, row.items, row.bytes]));
        });
        downloadCsv('tinyfin-content.csv', rows);
    });
    insightsExports.movies.addEventListener('click', () => {
        const data = state.insights.status === 'ok' ? state.insights.data : null;
        if (!data) return;
        const rows = [['id', 'name', 'library_name', 'size_bytes', 'resolution', 'video_codec', 'watched']];
        ((data.movies && data.movies.items) || []).forEach((item) => rows.push([item.id, item.name, item.library_name, item.size_bytes, item.resolution, item.video_codec, item.watched]));
        downloadCsv('tinyfin-insights-movies.csv', rows);
    });
    insightsExports.series.addEventListener('click', () => {
        const data = state.insights.status === 'ok' ? state.insights.data : null;
        if (!data) return;
        const rows = [['id', 'name', 'library_name', 'size_bytes', 'episode_count', 'season_count', 'community_rating', 'watched']];
        ((data.series && data.series.items) || []).forEach((item) => rows.push([item.id, item.name, item.library_name, item.size_bytes, item.episode_count, item.season_count, item.community_rating, item.watched]));
        downloadCsv('tinyfin-insights-series.csv', rows);
    });
    insightsExports.ratings.addEventListener('click', () => {
        const data = state.insights.status === 'ok' ? state.insights.data : null;
        if (!data) return;
        const rows = [['id', 'name', 'community_rating', 'production_year', 'runtime_seconds', 'size_bytes']];
        ((data.rating_scatter && data.rating_scatter.items) || []).forEach((item) => rows.push([item.id, item.name, item.community_rating, item.production_year, item.runtime_seconds, item.size_bytes]));
        downloadCsv('tinyfin-insights-ratings.csv', rows);
    });
    insightsExports.audio.addEventListener('click', () => {
        const data = state.insights.status === 'ok' ? state.insights.data : null;
        if (!data || !data.audio) return;
        const audio = data.audio;
        const rows = [['section', 'dimension', 'value', 'items', 'bytes']];
        rows.push(['summary', 'items', '', audio.items, '']);
        rows.push(['summary', 'total_bytes', '', audio.total_bytes, '']);
        rows.push(['summary', 'runtime_seconds', '', audio.runtime_seconds, '']);
        rows.push(['summary', 'watched_items', '', audio.watched_items, '']);
        rows.push(['summary', 'watched_percent', '', audio.watched_percent, '']);
        Object.keys(audio.distributions || {}).forEach((dim) => {
            (audio.distributions[dim] || []).forEach((row) => rows.push(['distribution', dim, row.value, row.items, row.bytes]));
        });
        downloadCsv('tinyfin-insights-audio.csv', rows);
    });

    ctx.start(refreshAll, () => {
        renderContent();
        renderInsights();
    });
}

export default function TinyfinContentPage(view) {
    import(commonModuleUrl()).then((common) => buildContentPage(common, view)).catch((err) => {
        console.error('tinyfin-content: failed to load shared module', err);
        view.textContent = '';
        const box = document.createElement('div');
        box.textContent = 'Analytics assets failed to load.';
        view.appendChild(box);
    });
}
