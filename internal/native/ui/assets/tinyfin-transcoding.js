// Analytics page (docs/24-telemetry-analytics.md, docs/17-native-api.md).
// Loaded by jellyfin-web's configuration-page mechanism as the controller of
// tinyfin-analytics. Read-only: it reads the session token the web client
// already stored in localStorage and queries the admin /v1 analytics and
// transcode routes with the MediaBrowser Authorization header. Plain DOM and
// CSS with the Jellyfin theme variables; no chart library.

const TOKEN_KEY = 'jellyfin_credentials';
const STYLE_ID = 'tinyfin-transcoding-style';
const SVG_NS = 'http://www.w3.org/2000/svg';
const WAIT_METRIC = 'transcode.job.wait_ms';
const RUN_METRIC = 'transcode.job.run_ms';

let activeCleanup = null;

function sessionToken() {
    try {
        const raw = window.localStorage.getItem(TOKEN_KEY);
        if (!raw) return '';
        const creds = JSON.parse(raw);
        const servers = Array.isArray(creds.Servers) ? creds.Servers : [];
        if (servers.length === 0) return '';
        const origin = window.location.origin;
        const matching = servers.find((s) => {
            return [s.ManualAddress, s.LocalAddress, s.RemoteAddress].some((addr) => {
                if (!addr) return false;
                try { return new URL(addr, window.location.href).origin === origin; } catch (err) { return false; }
            });
        });
        const best = matching || servers.slice().sort((a, b) => (b.DateLastAccessed || 0) - (a.DateLastAccessed || 0))[0];
        const token = best && best.AccessToken;
        if (typeof token !== 'string') return '';
        return token.replace(/[^\x20-\x7e]/g, '').replace(/"/g, '');
    } catch (err) {
        return '';
    }
}

function authHeader() {
    return 'MediaBrowser Client="Tinyfin Page", Device="Dashboard", DeviceId="tinyfin-native-ui", Version="1", Token="' + sessionToken() + '"';
}

class ApiError extends Error {
    constructor(message, status, problem) {
        super(message);
        this.name = 'ApiError';
        this.status = status;
        this.problem = problem;
    }
}

function problemText(data, status) {
    if (!data) return 'Request failed (HTTP ' + status + ')';
    let text = data.detail || data.title || ('Request failed (HTTP ' + status + ')');
    if (Array.isArray(data.errors) && data.errors.length > 0) {
        text += ': ' + data.errors.map((e) => (e.field || '') + ' ' + (e.message || '')).join('; ');
    }
    return text;
}

async function apiGet(path) {
    let res;
    try {
        res = await fetch('/v1' + path, { headers: { Authorization: authHeader() } });
    } catch (err) {
        console.error('tinyfin-analytics: request failed', path, err);
        throw new ApiError('Network error. Check the server connection and try again.', 0, null);
    }
    const text = await res.text();
    let data = null;
    if (text) {
        try { data = JSON.parse(text); } catch (err) { data = null; }
    }
    if (!res.ok) {
        throw new ApiError(problemText(data, res.status), res.status, data);
    }
    return data === null ? {} : data;
}

function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
}

function svgIcon(pathD, className) {
    const svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('width', '18');
    svg.setAttribute('height', '18');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('focusable', 'false');
    svg.setAttribute('class', className);
    const path = document.createElementNS(SVG_NS, 'path');
    path.setAttribute('d', pathD);
    path.setAttribute('fill', 'currentColor');
    svg.appendChild(path);
    return svg;
}

function refreshIcon() {
    return svgIcon('M17.65 6.35A7.95 7.95 0 0 0 12 4a8 8 0 1 0 7.73 10h-2.08A6 6 0 1 1 12 6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z', 'tft-icon');
}

function warningIcon() {
    return svgIcon('M1 21h22L12 2 1 21zm12-3h-2v-2h2v2zm0-4h-2v-4h2v4z', 'tft-icon');
}

function dateObj(value) {
    if (!value) return null;
    const d = new Date(value);
    return isNaN(d.getTime()) ? null : d;
}

function fmtDate(value) {
    const d = dateObj(value);
    if (!d) return '—';
    return d.toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'medium' });
}

function timeEl(value) {
    const d = dateObj(value);
    if (!d) return el('span', 'tft-muted', '—');
    const time = document.createElement('time');
    time.dateTime = d.toISOString();
    time.title = d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
    time.textContent = fmtDate(d);
    return time;
}

function formatNumber(value) {
    if (value === undefined || value === null || value === '') return '—';
    const n = Number(value);
    if (!isFinite(n)) return String(value);
    if (Number.isInteger(n)) return String(n);
    return String(Math.round(n * 100) / 100);
}

function formatMs(value) {
    if (value === undefined || value === null || value === '') return '—';
    const n = Number(value);
    if (!isFinite(n)) return String(value);
    return formatNumber(n) + ' ms';
}

function textOrDash(value) {
    if (value === undefined || value === null) return '—';
    const text = String(value);
    return text ? text : '—';
}

function formatAge(value, referenceValue) {
    const d = dateObj(value);
    if (!d) return 'No events';
    const ref = dateObj(referenceValue) || new Date();
    const diff = Math.max(0, Math.round((ref.getTime() - d.getTime()) / 1000));
    if (diff < 5) return 'just now';
    if (diff < 60) return diff + ' s ago';
    if (diff < 3600) return Math.round(diff / 60) + ' min ago';
    if (diff < 86400) return Math.round(diff / 3600) + ' h ago';
    return fmtDate(d);
}

function errorMessage(err) {
    if (!err) return 'Request failed.';
    if (err.status === 403) return 'Access denied (403). Administrator access with the system:read scope is required.';
    if (err.status === 401) return 'Session expired or not signed in (401). Sign in again in the web client.';
    return err.message || 'Request failed.';
}

function ensureStyle() {
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement('style');
    style.id = STYLE_ID;
    style.textContent = `
.tft-wrap {
  --tft-primary: var(--jf-palette-primary-main, #00a4dc);
  --tft-on-primary: var(--jf-palette-primary-contrastText, rgba(0,0,0,.87));
  --tft-bg: var(--jf-palette-background-paper, #202020);
  --tft-fg: var(--jf-palette-text-primary, #fff);
  --tft-muted: var(--jf-palette-text-secondary, rgba(255,255,255,.7));
  --tft-divider: var(--jf-palette-divider, rgba(255,255,255,.12));
  --tft-error: var(--jf-palette-error-main, #c62828);
  --tft-warning: var(--jf-palette-warning-main, #ffa726);
  --tft-success: var(--jf-palette-success-main, #66bb6a);
  box-sizing: border-box;
  width: 100%;
  max-width: 1400px;
  padding: 14px 16px 56px;
  color: var(--tft-fg);
  font-family: inherit;
}
.tft-wrap *, .tft-wrap *::before, .tft-wrap *::after { box-sizing: border-box; }
.tft-head { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 16px; margin: 0 0 20px; }
.tft-titleblock { min-width: 0; flex: 1 1 320px; }
.tft-title { margin: 0; color: var(--tft-fg); font-size: clamp(1.55rem, 2.2vw, 1.8rem); font-weight: 400; line-height: 1.25; letter-spacing: -.01em; }
.tft-sub { margin: 6px 0 0; max-width: 72ch; color: var(--tft-muted); font-size: .95rem; line-height: 1.5; }
.tft-note { display: flex; align-items: flex-start; gap: 8px; margin: 8px 0 0; max-width: 72ch; color: var(--tft-muted); font-size: .84rem; line-height: 1.45; }
.tft-note .tft-icon { flex: 0 0 auto; margin-top: 1px; color: var(--tft-warning); }
.tft-controls { flex: 0 1 auto; min-width: 0; }
.tft-control-row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.tft-check { display: inline-flex; align-items: center; gap: 7px; min-height: 38px; padding: 0 4px; color: var(--tft-fg); font-size: .88rem; font-weight: 600; cursor: pointer; }
.tft-check input { width: 18px; height: 18px; margin: 0; accent-color: var(--tft-primary); cursor: pointer; }
.tft-check input:focus-visible { outline: 2px solid var(--tft-primary); outline-offset: 2px; }
.tft-select {
  min-width: 0; max-width: 100%; min-height: 38px; padding: 6px 28px 6px 10px;
  border: 1px solid var(--tft-divider); border-radius: 8px;
  background-color: rgba(128,128,128,.08); color: var(--tft-fg);
  font: inherit; font-size: .88rem;
}
.tft-select:focus-visible { outline: 2px solid var(--tft-primary); outline-offset: 2px; }
.tft-select:disabled { opacity: .5; cursor: not-allowed; }
.tft-select option { background: var(--tft-bg); color: var(--tft-fg); }
.tft-auto-status { margin: 6px 0 0; color: var(--tft-muted); font-size: .78rem; line-height: 1.35; }
.tft-updated { margin: 4px 0 0; color: var(--tft-muted); font-size: .78rem; line-height: 1.35; }
.tft-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  min-height: 38px; padding: 0 14px;
  border: 1px solid var(--tft-divider); border-radius: 8px;
  background: transparent; color: var(--tft-fg);
  font: inherit; font-size: .9rem; font-weight: 600; line-height: 1.2; white-space: nowrap;
  cursor: pointer; transition: background .15s ease, border-color .15s ease, filter .15s ease;
}
.tft-btn:hover { background: rgba(128,128,128,.16); }
.tft-btn:focus-visible { outline: 2px solid var(--tft-primary); outline-offset: 2px; }
.tft-btn:disabled { opacity: .5; cursor: not-allowed; }
.tft-btn.primary { border-color: var(--tft-primary); background: var(--tft-primary); color: var(--tft-on-primary); }
.tft-btn.primary:hover { background: var(--tft-primary); filter: brightness(1.08); }
.tft-btn.small { min-height: 32px; padding: 0 10px; border-radius: 6px; font-size: .8rem; }
.tft-icon { flex: 0 0 auto; width: 18px; height: 18px; display: block; }
.tft-error {
  display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px;
  margin: 0 0 14px; padding: 12px 14px;
  border: 1px solid rgba(198,40,40,.55);
  border-color: color-mix(in srgb, var(--tft-error) 55%, transparent);
  border-radius: 8px;
  background: rgba(198,40,40,.12);
  background: color-mix(in srgb, var(--tft-error) 12%, transparent);
  color: var(--tft-fg); font-size: .9rem; line-height: 1.45;
}
.tft-error[hidden] { display: none; }
.tft-error-text { margin: 0; min-width: 0; flex: 1 1 240px; overflow-wrap: anywhere; white-space: pre-wrap; }
.tft-callout {
  display: flex; align-items: flex-start; gap: 10px;
  margin: 0 0 14px; padding: 12px 13px;
  border: 1px solid var(--tft-divider); border-radius: 8px;
  background: rgba(128,128,128,.08); color: var(--tft-fg);
  font-size: .88rem; line-height: 1.45;
}
.tft-callout[hidden] { display: none; }
.tft-callout.warning {
  border-color: color-mix(in srgb, var(--tft-warning) 55%, transparent);
  background: color-mix(in srgb, var(--tft-warning) 12%, transparent);
}
.tft-callout .tft-icon { flex: 0 0 auto; margin-top: 1px; color: var(--tft-warning); }
.tft-state-card {
  display: flex; flex-direction: column; align-items: center; gap: 8px;
  margin: 0 0 20px; padding: 36px 20px;
  border: 1px solid var(--tft-divider); border-radius: 12px; background: var(--tft-bg);
  text-align: center;
}
.tft-state-card[hidden] { display: none; }
.tft-state-card h2 { margin: 0; color: var(--tft-fg); font-size: 1.1rem; font-weight: 600; }
.tft-state-card p { margin: 0; max-width: 54ch; color: var(--tft-muted); font-size: .92rem; line-height: 1.5; }
.tft-section { margin: 0 0 26px; }
.tft-section[hidden] { display: none; }
.tft-section-head { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 10px; margin: 0 0 12px; }
.tft-section h2 { margin: 0 0 12px; color: var(--tft-fg); font-size: 1.18rem; font-weight: 600; line-height: 1.3; }
.tft-section-head h2 { margin: 0; }
.tft-section h3 { margin: 18px 0 10px; color: var(--tft-fg); font-size: 1rem; font-weight: 600; line-height: 1.3; }
.tft-subsection { margin: 0 0 22px; }
.tft-subsection:last-child { margin-bottom: 0; }
.tft-subhead { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 10px; margin: 18px 0 10px; }
.tft-subhead h3 { margin: 0; }
.tft-filter { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; min-width: 0; }
.tft-filter label { display: inline-flex; align-items: center; gap: 8px; min-width: 0; max-width: 100%; color: var(--tft-muted); font-size: .8rem; font-weight: 600; }
.tft-cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(155px, 1fr)); gap: 10px; margin: 0 0 16px; padding: 0; }
.tft-metric-card { min-width: 0; padding: 11px 13px; border: 1px solid var(--tft-divider); border-radius: 8px; background: rgba(128,128,128,.06); }
.tft-metric-card dt { margin: 0; color: var(--tft-muted); font-size: .69rem; font-weight: 700; letter-spacing: .06em; line-height: 1.3; text-transform: uppercase; }
.tft-metric-card dd { margin: 5px 0 0; color: var(--tft-fg); font-size: 1.15rem; font-weight: 600; line-height: 1.25; overflow-wrap: anywhere; }
.tft-stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(110px, 1fr)); gap: 8px; margin: 0 0 14px; padding: 0; }
.tft-stat { min-width: 0; padding: 9px 11px; border: 1px solid var(--tft-divider); border-radius: 8px; background: rgba(128,128,128,.06); }
.tft-stat dt { margin: 0; color: var(--tft-muted); font-size: .66rem; font-weight: 700; letter-spacing: .06em; line-height: 1.3; text-transform: uppercase; }
.tft-stat dd { margin: 4px 0 0; color: var(--tft-fg); font-size: 1rem; font-weight: 600; line-height: 1.25; overflow-wrap: anywhere; }
.tft-card { border: 1px solid var(--tft-divider); border-radius: 12px; background: var(--tft-bg); overflow: hidden; }
.tft-table-wrap { width: 100%; overflow-x: auto; }
.tft-table { width: 100%; border-collapse: collapse; font-size: .88rem; }
.tft-table th { padding: 11px 14px; text-align: left; border-bottom: 1px solid var(--tft-divider); background: rgba(128,128,128,.08); color: var(--tft-muted); font-size: .7rem; font-weight: 700; line-height: 1.25; letter-spacing: .06em; text-transform: uppercase; }
.tft-table td { padding: 12px 14px; border-bottom: 1px solid var(--tft-divider); color: var(--tft-fg); vertical-align: top; }
.tft-table tbody tr:last-child td { border-bottom: 0; }
.tft-table tbody tr:hover { background: rgba(128,128,128,.05); }
.tft-cell { display: flex; flex-direction: column; gap: 3px; min-width: 0; overflow-wrap: anywhere; }
.tft-strong { font-weight: 600; overflow-wrap: anywhere; }
.tft-mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .82rem; overflow-wrap: anywhere; }
.tft-muted { color: var(--tft-muted); }
.tft-meta { display: block; color: var(--tft-muted); font-size: .76rem; line-height: 1.35; overflow-wrap: anywhere; }
.tft-nowrap { white-space: nowrap; }
.tft-badge { display: inline-flex; align-items: center; gap: 6px; padding: 3px 9px; border: 1px solid var(--tft-divider); border-radius: 999px; background: rgba(128,128,128,.10); color: var(--tft-fg); font-size: .78rem; font-weight: 600; line-height: 1.3; white-space: nowrap; }
.tft-badge::before { content: ""; width: 7px; height: 7px; border-radius: 50%; background: var(--tft-muted); flex: 0 0 auto; }
.tft-badge.running { border-color: color-mix(in srgb, var(--tft-primary) 55%, transparent); background: color-mix(in srgb, var(--tft-primary) 14%, transparent); }
.tft-badge.running::before { background: var(--tft-primary); }
.tft-badge.starting { border-color: color-mix(in srgb, var(--tft-warning) 55%, transparent); background: color-mix(in srgb, var(--tft-warning) 14%, transparent); }
.tft-badge.starting::before { background: var(--tft-warning); }
.tft-badge.finished { border-color: color-mix(in srgb, var(--tft-success) 55%, transparent); background: color-mix(in srgb, var(--tft-success) 14%, transparent); }
.tft-badge.finished::before { background: var(--tft-success); }
.tft-badge.failed { border-color: color-mix(in srgb, var(--tft-error) 55%, transparent); background: color-mix(in srgb, var(--tft-error) 12%, transparent); }
.tft-badge.failed::before { background: var(--tft-error); }
.tft-state-cell { padding: 34px 20px !important; text-align: center !important; }
.tft-empty { display: flex; flex-direction: column; align-items: center; gap: 6px; color: var(--tft-muted); }
.tft-empty-title { margin: 0; color: var(--tft-fg); font-size: .98rem; font-weight: 600; }
.tft-empty p { margin: 0; max-width: 50ch; line-height: 1.45; }
.tft-card-foot { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; padding: 10px 14px; border-top: 1px solid var(--tft-divider); }
.tft-card-foot .tft-btn[hidden] { display: none; }
.tft-events-status { color: var(--tft-muted); font-size: .8rem; line-height: 1.35; }
.tft-histogram { padding: 14px; }
.tft-histogram-head { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 10px; margin: 0 0 8px; }
.tft-histogram-title { margin: 0; color: var(--tft-fg); font-size: .92rem; font-weight: 600; }
.tft-histogram-stats { display: flex; flex-wrap: wrap; gap: 8px 18px; margin: 0 0 12px; padding: 0; }
.tft-histogram-stat { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.tft-histogram-stat dt { margin: 0; color: var(--tft-muted); font-size: .66rem; font-weight: 700; letter-spacing: .06em; text-transform: uppercase; }
.tft-histogram-stat dd { margin: 0; color: var(--tft-fg); font-size: 1rem; font-weight: 600; overflow-wrap: anywhere; }
.tft-bars { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 8px; }
.tft-bar-row { display: grid; grid-template-columns: minmax(78px, 140px) minmax(0, 1fr) auto; align-items: center; gap: 10px; font-size: .8rem; min-width: 0; }
.tft-bar-label { color: var(--tft-muted); line-height: 1.3; overflow-wrap: anywhere; }
.tft-bar-track { display: block; height: 14px; border-radius: 999px; background: rgba(128,128,128,.16); overflow: hidden; }
.tft-bar-fill { display: block; height: 100%; min-width: 0; border-radius: 999px; background: var(--tft-primary); transition: width .2s ease; }
.tft-bar-count { min-width: 2ch; color: var(--tft-fg); font-weight: 600; font-variant-numeric: tabular-nums; text-align: right; }
.tft-sr-only { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0; }
@media (max-width: 1100px) {
  .tft-wrap { padding: 12px 12px 40px; }
  .tft-table thead { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0; }
  .tft-table, .tft-table tbody, .tft-table tr { display: block; width: 100%; }
  .tft-table tbody tr { padding: 12px 14px; border-bottom: 1px solid var(--tft-divider); }
  .tft-table tbody tr:last-child { border-bottom: 0; }
  .tft-table td { display: flex; align-items: flex-start; justify-content: space-between; gap: 16px; padding: 6px 0; border: 0; text-align: right; }
  .tft-table td[data-label]::before { content: attr(data-label); flex: 0 0 96px; padding-top: 2px; color: var(--tft-muted); font-size: .68rem; font-weight: 700; letter-spacing: .06em; line-height: 1.35; text-align: left; text-transform: uppercase; }
  .tft-cell { flex: 1 1 auto; align-items: flex-end; text-align: right; }
  .tft-table td.tft-state-cell { display: block; padding: 30px 12px !important; text-align: center !important; }
  .tft-table td.tft-state-cell::before { display: none; }
}
@media (max-width: 600px) {
  .tft-head { margin-bottom: 16px; }
  .tft-control-row { width: 100%; }
  .tft-control-row .tft-btn.primary { flex: 1 1 auto; }
  .tft-btn { min-height: 40px; }
  .tft-btn.small { min-height: 36px; }
  .tft-cards { grid-template-columns: repeat(auto-fit, minmax(135px, 1fr)); }
  .tft-bar-row { grid-template-columns: minmax(70px, 96px) minmax(0, 1fr) auto; gap: 8px; }
  .tft-table td[data-label]::before { flex-basis: 82px; }
}
@media (prefers-reduced-motion: reduce) {
  .tft-wrap *, .tft-wrap *::before, .tft-wrap *::after {
    transition: none !important;
    animation: none !important;
    scroll-behavior: auto !important;
  }
}
`;
    (document.head || document.documentElement).appendChild(style);
}

function buildPage(view) {
    ensureStyle();
    view.textContent = '';

    const wrap = el('div', 'tft-wrap');
    wrap.setAttribute('data-tft-page', '1');
    view.appendChild(wrap);

    const header = el('header', 'tft-head');
    const titleBlock = el('div', 'tft-titleblock');
    titleBlock.appendChild(el('h1', 'tft-title', 'Transcoding'));
    titleBlock.appendChild(el('p', 'tft-sub', 'Dedicated transcode workers, jobs, queue and timings.'));
    const note = el('p', 'tft-note');
    note.setAttribute('role', 'note');
    note.setAttribute('data-tft-in-memory', '1');
    note.appendChild(warningIcon());
    note.appendChild(el('span', '', 'Live telemetry is kept in memory and resets when the server restarts; persisted transcode history and stats come from the local database.'));
    titleBlock.appendChild(note);
    header.appendChild(titleBlock);

    const controls = el('div', 'tft-controls');
    const controlRow = el('div', 'tft-control-row');

    const autoLabel = el('label', 'tft-check');
    autoLabel.htmlFor = 'tft-auto-refresh';
    const autoToggle = document.createElement('input');
    autoToggle.type = 'checkbox';
    autoToggle.id = 'tft-auto-refresh';
    autoToggle.setAttribute('data-tft-auto-refresh', '1');
    autoLabel.append(autoToggle, el('span', '', 'Auto-refresh'));

    const intervalLabel = el('label', 'tft-sr-only', 'Auto-refresh interval');
    intervalLabel.htmlFor = 'tft-auto-interval';
    const intervalSelect = el('select', 'tft-select');
    intervalSelect.id = 'tft-auto-interval';
    intervalSelect.setAttribute('data-tft-auto-interval', '1');
    [['5', 'Every 5 s'], ['10', 'Every 10 s'], ['30', 'Every 30 s']].forEach(([value, label]) => {
        const option = el('option', '', label);
        option.value = value;
        if (value === '10') option.selected = true;
        intervalSelect.appendChild(option);
    });

    const refreshBtn = el('button', 'tft-btn primary');
    refreshBtn.type = 'button';
    refreshBtn.setAttribute('data-tft-action', 'refresh');
    refreshBtn.append(refreshIcon(), el('span', '', 'Refresh'));

    controlRow.append(autoLabel, intervalLabel, intervalSelect, refreshBtn);
    controls.appendChild(controlRow);
    const autoStatus = el('p', 'tft-auto-status', 'Auto-refresh off');
    autoStatus.setAttribute('data-tft-auto-status', '1');
    autoStatus.setAttribute('role', 'status');
    autoStatus.setAttribute('aria-live', 'polite');
    controls.appendChild(autoStatus);
    const updatedLine = el('p', 'tft-updated');
    updatedLine.append(document.createTextNode('Last updated: '));
    const updatedValue = el('span', '', 'Never');
    updatedValue.setAttribute('data-tft-updated', '1');
    updatedLine.appendChild(updatedValue);
    controls.appendChild(updatedLine);
    header.appendChild(controls);
    wrap.appendChild(header);

    const forbiddenBox = el('div', 'tft-error');
    forbiddenBox.setAttribute('data-tft-forbidden', '1');
    forbiddenBox.setAttribute('role', 'alert');
    forbiddenBox.hidden = true;
    wrap.appendChild(forbiddenBox);

    const signInBox = el('div', 'tft-state-card');
    signInBox.setAttribute('data-tft-state', 'sign-in');
    signInBox.hidden = true;
    signInBox.appendChild(el('h2', '', 'Sign in to view analytics'));
    signInBox.appendChild(el('p', '', 'No signed-in session was found. Sign in to the web client first.'));
    wrap.appendChild(signInBox);

    const content = el('div', 'tft-content');
    content.setAttribute('data-tft-content', '1');
    wrap.appendChild(content);

    // --- sections and shared builders ---

    const errorBoxes = {};
    function makeErrorBox(section) {
        const box = el('div', 'tft-error');
        box.setAttribute('data-tft-error', section);
        box.setAttribute('role', 'alert');
        box.hidden = true;
        errorBoxes[section] = box;
        return box;
    }

    function setSectionError(section, err) {
        const box = errorBoxes[section];
        if (!box) return;
        box.textContent = '';
        if (!err) {
            box.hidden = true;
            return;
        }
        box.appendChild(el('p', 'tft-error-text', errorMessage(err)));
        const retry = el('button', 'tft-btn small', 'Retry');
        retry.type = 'button';
        retry.setAttribute('data-tft-retry', section);
        retry.addEventListener('click', () => {
            if (section === 'overview') loadSummary();
            else if (section === 'workers') loadWorkers();
            else if (section === 'jobs') loadJobs();
            else if (section === 'events') retryEvents();
            else if (section === 'histogram') loadHistogram();
            else if (section === 'run-histogram') loadRunHistogram();
            else if (section === 'stats') loadStats();
            else if (section === 'history') loadHistory(true);
        });
        box.appendChild(retry);
        box.hidden = false;
    }

    function cell(label, ...nodes) {
        const td = document.createElement('td');
        td.setAttribute('data-label', label);
        const holder = el('div', 'tft-cell');
        nodes.forEach((node) => holder.appendChild(node));
        td.appendChild(holder);
        return td;
    }

    function stateCell(colSpan, title, hint) {
        const tr = document.createElement('tr');
        const td = el('td', 'tft-state-cell');
        td.colSpan = colSpan;
        const empty = el('div', 'tft-empty');
        if (title) empty.appendChild(el('p', 'tft-empty-title', title));
        if (hint) empty.appendChild(el('p', '', hint));
        td.appendChild(empty);
        tr.appendChild(td);
        return tr;
    }

    // Overview
    const overviewSection = el('section', 'tft-section');
    overviewSection.setAttribute('data-tft-section', 'overview');
    overviewSection.setAttribute('aria-labelledby', 'tft-overview-title');
    const overviewHead = el('div', 'tft-section-head');
    const overviewTitle = el('h2', '', 'Overview');
    overviewTitle.id = 'tft-overview-title';
    overviewHead.appendChild(overviewTitle);
    overviewSection.appendChild(overviewHead);
    overviewSection.appendChild(makeErrorBox('overview'));
    const overviewList = el('dl', 'tft-cards');
    overviewList.setAttribute('data-tft-overview', '1');
    const overviewMetrics = {};
    const overviewDefs = [
        ['running-jobs', 'Running jobs'],
        ['queued-jobs', 'Queued jobs'],
        ['owners', 'Owners'],
        ['workers', 'Workers'],
        ['invalid', 'Telemetry invalid'],
        ['failed-jobs', 'Failed jobs'],
        ['rejected-jobs', 'Rejected jobs'],
        ['ring-capacity', 'Ring capacity'],
        ['ring-retained', 'Ring retained'],
        ['ring-freshness', 'Ring freshness'],
    ];
    overviewDefs.forEach(([key, label]) => {
        const card = el('div', 'tft-metric-card');
        card.appendChild(el('dt', '', label));
        const dd = el('dd', '', '—');
        dd.setAttribute('data-tft-metric', key);
        card.appendChild(dd);
        overviewList.appendChild(card);
        overviewMetrics[key] = dd;
    });
    overviewSection.appendChild(overviewList);
    content.appendChild(overviewSection);

    // Workers
    const workersSection = el('section', 'tft-section');
    workersSection.setAttribute('data-tft-section', 'workers');
    workersSection.setAttribute('aria-labelledby', 'tft-workers-title');
    const workersTitle = el('h2', '', 'Workers');
    workersTitle.id = 'tft-workers-title';
    workersSection.appendChild(workersTitle);
    workersSection.appendChild(makeErrorBox('workers'));
    const workersCard = el('div', 'tft-card');
    const workersWrap = el('div', 'tft-table-wrap');
    const workersTable = el('table', 'tft-table');
    workersTable.setAttribute('aria-label', 'Transcode workers');
    const workersThead = document.createElement('thead');
    const workersHeadRow = document.createElement('tr');
    ['Worker', 'Kind', 'Capacity', 'Used', 'Reserved', 'Running jobs', 'Finished jobs'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        workersHeadRow.appendChild(th);
    });
    workersThead.appendChild(workersHeadRow);
    workersTable.appendChild(workersThead);
    const workersBody = document.createElement('tbody');
    workersBody.setAttribute('data-tft-workers-body', '1');
    workersTable.appendChild(workersBody);
    workersWrap.appendChild(workersTable);
    workersCard.appendChild(workersWrap);
    workersSection.appendChild(workersCard);
    content.appendChild(workersSection);

    // Jobs
    const jobsSection = el('section', 'tft-section');
    jobsSection.setAttribute('data-tft-section', 'jobs');
    jobsSection.setAttribute('aria-labelledby', 'tft-jobs-title');
    const jobsTitle = el('h2', '', 'Jobs');
    jobsTitle.id = 'tft-jobs-title';
    jobsSection.appendChild(jobsTitle);
    jobsSection.appendChild(makeErrorBox('jobs'));

    const jobStats = el('dl', 'tft-stats');
    jobStats.setAttribute('data-tft-job-stats', '1');
    const jobStatMetrics = {};
    [
        ['running', 'Running'],
        ['starting', 'Starting'],
        ['queued', 'Queued'],
        ['finished-held', 'Finished held'],
        ['owners', 'Owners'],
        ['max-per-user', 'Max per user'],
    ].forEach(([key, label]) => {
        const stat = el('div', 'tft-stat');
        stat.appendChild(el('dt', '', label));
        const dd = el('dd', '', '—');
        dd.setAttribute('data-tft-job-summary', key);
        stat.appendChild(dd);
        jobStats.appendChild(stat);
        jobStatMetrics[key] = dd;
    });
    jobsSection.appendChild(jobStats);

    const truncatedBox = el('div', 'tft-callout warning');
    truncatedBox.setAttribute('data-tft-truncated', '1');
    truncatedBox.setAttribute('role', 'status');
    truncatedBox.hidden = true;
    truncatedBox.appendChild(warningIcon());
    truncatedBox.appendChild(el('span', '', 'The job or owner list was truncated to the server query limit.'));
    jobsSection.appendChild(truncatedBox);

    const jobsCard = el('div', 'tft-card');
    const jobsWrap = el('div', 'tft-table-wrap');
    const jobsTable = el('table', 'tft-table');
    jobsTable.setAttribute('aria-label', 'Transcode jobs');
    const jobsThead = document.createElement('thead');
    const jobsHeadRow = document.createElement('tr');
    ['Owner', 'Item', 'Mode', 'Worker', 'State', 'Wait', 'Run'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        jobsHeadRow.appendChild(th);
    });
    jobsThead.appendChild(jobsHeadRow);
    jobsTable.appendChild(jobsThead);
    const jobsBody = document.createElement('tbody');
    jobsBody.setAttribute('data-tft-jobs-body', '1');
    jobsTable.appendChild(jobsBody);
    jobsWrap.appendChild(jobsTable);
    jobsCard.appendChild(jobsWrap);
    jobsSection.appendChild(jobsCard);

    const ownersHeading = el('h3', '', 'Owner quotas');
    ownersHeading.id = 'tft-owners-title';
    jobsSection.appendChild(ownersHeading);
    const ownersCard = el('div', 'tft-card');
    const ownersWrap = el('div', 'tft-table-wrap');
    const ownersTable = el('table', 'tft-table');
    ownersTable.setAttribute('aria-label', 'Owner quotas');
    const ownersThead = document.createElement('thead');
    const ownersHeadRow = document.createElement('tr');
    ['Owner', 'Active', 'Queued', 'Quota'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        ownersHeadRow.appendChild(th);
    });
    ownersThead.appendChild(ownersHeadRow);
    ownersTable.appendChild(ownersThead);
    const ownersBody = document.createElement('tbody');
    ownersBody.setAttribute('data-tft-owners-body', '1');
    ownersTable.appendChild(ownersBody);
    ownersWrap.appendChild(ownersTable);
    ownersCard.appendChild(ownersWrap);
    jobsSection.appendChild(ownersCard);
    content.appendChild(jobsSection);

    // Analytics (events + histogram)
    const analyticsSection = el('section', 'tft-section');
    analyticsSection.setAttribute('data-tft-section', 'analytics');
    analyticsSection.setAttribute('aria-labelledby', 'tft-analytics-title');
    const analyticsTitle = el('h2', '', 'Events and timings');
    analyticsTitle.id = 'tft-analytics-title';
    analyticsSection.appendChild(analyticsTitle);

    const eventsSub = el('div', 'tft-subsection');
    eventsSub.setAttribute('data-tft-subsection', 'events');
    const eventsHead = el('div', 'tft-subhead');
    const eventsTitle = el('h3', '', 'Events');
    eventsTitle.id = 'tft-events-title';
    eventsHead.appendChild(eventsTitle);
    const filterWrap = el('div', 'tft-filter');
    const filterLabel = el('label', '', 'Event type');
    filterLabel.htmlFor = 'tft-event-filter';
    const filterSelect = el('select', 'tft-select');
    filterSelect.id = 'tft-event-filter';
    filterSelect.setAttribute('data-tft-event-filter', '1');
    const allOption = el('option', '', 'All events');
    allOption.value = '';
    filterSelect.appendChild(allOption);
    filterWrap.append(filterLabel, filterSelect);
    eventsHead.appendChild(filterWrap);
    eventsSub.appendChild(eventsHead);
    eventsSub.appendChild(makeErrorBox('events'));

    const eventsCard = el('div', 'tft-card');
    const eventsWrap = el('div', 'tft-table-wrap');
    const eventsTable = el('table', 'tft-table');
    eventsTable.setAttribute('aria-label', 'Recent telemetry events');
    const eventsThead = document.createElement('thead');
    const eventsHeadRow = document.createElement('tr');
    ['Time', 'Event', 'Owner', 'Item', 'Worker', 'Result / reason', 'Duration'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        eventsHeadRow.appendChild(th);
    });
    eventsThead.appendChild(eventsHeadRow);
    eventsTable.appendChild(eventsThead);
    const eventsBody = document.createElement('tbody');
    eventsBody.setAttribute('data-tft-events-body', '1');
    eventsTable.appendChild(eventsBody);
    eventsWrap.appendChild(eventsTable);
    eventsCard.appendChild(eventsWrap);
    const eventsFoot = el('div', 'tft-card-foot');
    const loadMoreBtn = el('button', 'tft-btn small', 'Load more');
    loadMoreBtn.type = 'button';
    loadMoreBtn.setAttribute('data-tft-action', 'load-more');
    loadMoreBtn.hidden = true;
    const eventsStatus = el('span', 'tft-events-status', '');
    eventsStatus.setAttribute('data-tft-events-status', '1');
    eventsStatus.setAttribute('role', 'status');
    eventsStatus.setAttribute('aria-live', 'polite');
    eventsFoot.append(loadMoreBtn, eventsStatus);
    eventsCard.appendChild(eventsFoot);
    eventsSub.appendChild(eventsCard);
    analyticsSection.appendChild(eventsSub);

    const histSub = el('div', 'tft-subsection');
    histSub.setAttribute('data-tft-subsection', 'histogram');
    const histTitle = el('h3', '', 'Job wait time');
    histTitle.id = 'tft-histogram-title';
    histSub.appendChild(histTitle);
    histSub.appendChild(makeErrorBox('histogram'));
    const histCard = el('div', 'tft-card tft-histogram');
    histCard.setAttribute('data-tft-histogram', '1');
    histSub.appendChild(histCard);
    analyticsSection.appendChild(histSub);
    const runHistSub = el('div', 'tft-subsection');
    runHistSub.setAttribute('data-tft-subsection', 'run-histogram');
    const runHistTitle = el('h3', '', 'Job run time');
    runHistTitle.id = 'tft-run-histogram-title';
    runHistSub.appendChild(runHistTitle);
    runHistSub.appendChild(makeErrorBox('run-histogram'));
    const runHistCard = el('div', 'tft-card tft-histogram');
    runHistCard.setAttribute('data-tft-run-histogram', '1');
    runHistSub.appendChild(runHistCard);
    analyticsSection.appendChild(runHistSub);
    content.appendChild(analyticsSection);

    // Persisted transcode stats section
    const statsSection = el('section', 'tft-section');
    statsSection.setAttribute('data-tft-section', 'stats');
    statsSection.setAttribute('aria-labelledby', 'tft-stats-title');
    const statsHead = el('div', 'tft-section-head');
    const statsTitle = el('h2', '', 'Transcode stats');
    statsTitle.id = 'tft-stats-title';
    statsHead.appendChild(statsTitle);
    const statsRangeWrap = el('div', 'tft-filter');
    const statsRangeLabel = el('label', '', 'Range');
    statsRangeLabel.htmlFor = 'tft-stats-range';
    const statsRangeSelect = el('select', 'tft-select');
    statsRangeSelect.id = 'tft-stats-range';
    statsRangeSelect.setAttribute('data-tft-stats-range', '1');
    [['24h', 'Last 24 hours'], ['7d', 'Last 7 days'], ['30d', 'Last 30 days'], ['90d', 'Last 90 days']].forEach(([value, text]) => {
        const option = el('option', '', text);
        option.value = value;
        statsRangeSelect.appendChild(option);
    });
    statsRangeLabel.appendChild(statsRangeSelect);
    statsRangeWrap.appendChild(statsRangeLabel);
    statsHead.appendChild(statsRangeWrap);
    statsSection.appendChild(statsHead);
    statsSection.appendChild(makeErrorBox('stats'));
    const statsCards = el('dl', 'tft-cards');
    statsCards.setAttribute('data-tft-stats', '1');
    const statMetrics = {};
    [
        ['total', 'Total jobs'], ['queued', 'Queued'], ['started', 'Started'],
        ['finished', 'Finished'], ['failed', 'Failed'], ['stopped', 'Stopped'], ['rejected', 'Rejected'],
        ['workers', 'Workers'], ['wait-p50', 'Wait p50'], ['wait-p95', 'Wait p95'],
        ['run-p50', 'Run p50'], ['run-p95', 'Run p95'],
    ].forEach(([key, label]) => {
        const stat = el('div', 'tft-stat');
        stat.appendChild(el('dt', '', label));
        const dd = el('dd', '', '—');
        dd.setAttribute('data-tft-stat', key);
        stat.appendChild(dd);
        statsCards.appendChild(stat);
        statMetrics[key] = dd;
    });
    statsSection.appendChild(statsCards);
    const statsSamples = el('p', 'tft-muted', '');
    statsSamples.setAttribute('data-tft-stats-samples', '1');
    statsSection.appendChild(statsSamples);
    const topGrid = el('div', 'tft-content-grid');
    function makeTopTable(title, bodyAttr) {
        const block = el('div', 'tft-card');
        block.appendChild(el('h3', '', title));
        const wrap = el('div', 'tft-table-wrap');
        const table = el('table', 'tft-table');
        table.setAttribute('aria-label', title);
        const thead = document.createElement('thead');
        const headRow = document.createElement('tr');
        ['Name', 'Jobs'].forEach((label) => {
            const th = el('th', '', label);
            th.scope = 'col';
            headRow.appendChild(th);
        });
        thead.appendChild(headRow);
        table.appendChild(thead);
        const body = document.createElement('tbody');
        body.setAttribute(bodyAttr, '1');
        table.appendChild(body);
        wrap.appendChild(table);
        block.appendChild(wrap);
        return { block, body };
    }
    const topOwners = makeTopTable('Top owners', 'data-tft-top-owners-body');
    const topItems = makeTopTable('Top items', 'data-tft-top-items-body');
    topGrid.append(topOwners.block, topItems.block);
    statsSection.appendChild(topGrid);
    content.appendChild(statsSection);

    // Persisted transcode history section
    const historySection = el('section', 'tft-section');
    historySection.setAttribute('data-tft-section', 'history');
    historySection.setAttribute('aria-labelledby', 'tft-history-title');
    const historyHead = el('div', 'tft-section-head');
    const historyTitle = el('h2', '', 'Transcode history');
    historyTitle.id = 'tft-history-title';
    historyHead.appendChild(historyTitle);
    const historyFilters = el('div', 'tft-filter');
    const historyStateLabel = el('label', '', 'State');
    historyStateLabel.htmlFor = 'tft-history-state';
    const historyStateSelect = el('select', 'tft-select');
    historyStateSelect.id = 'tft-history-state';
    historyStateSelect.setAttribute('data-tft-history-state', '1');
    [['', 'All states'], ['queued', 'Queued'], ['started', 'Started'], ['finished', 'Finished'], ['failed', 'Failed'], ['stopped', 'Stopped'], ['rejected', 'Rejected']].forEach(([value, text]) => {
        const option = el('option', '', text);
        option.value = value;
        historyStateSelect.appendChild(option);
    });
    historyStateLabel.appendChild(historyStateSelect);
    const historyOwnerLabel = el('label', '', 'Owner');
    historyOwnerLabel.htmlFor = 'tft-history-owner';
    const historyOwnerSelect = el('select', 'tft-select');
    historyOwnerSelect.id = 'tft-history-owner';
    historyOwnerSelect.setAttribute('data-tft-history-owner', '1');
    const historyOwnerAll = el('option', '', 'All owners');
    historyOwnerAll.value = '';
    historyOwnerSelect.appendChild(historyOwnerAll);
    historyOwnerLabel.appendChild(historyOwnerSelect);
    historyFilters.append(historyStateLabel, historyOwnerLabel);
    historyHead.appendChild(historyFilters);
    historySection.appendChild(historyHead);
    historySection.appendChild(makeErrorBox('history'));
    const historySummary = el('p', 'tft-sub', '');
    historySummary.setAttribute('data-tft-history-summary', '1');
    historySection.appendChild(historySummary);
    const historyCard = el('div', 'tft-card');
    const historyWrap = el('div', 'tft-table-wrap');
    const historyTable = el('table', 'tft-table');
    historyTable.setAttribute('aria-label', 'Transcode history');
    const historyThead = document.createElement('thead');
    const historyHeadRow = document.createElement('tr');
    ['Enqueued', 'Job', 'Owner', 'Item', 'Worker', 'State', 'Mode', 'Reason', 'Wait', 'Run', 'Cost'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        historyHeadRow.appendChild(th);
    });
    historyThead.appendChild(historyHeadRow);
    historyTable.appendChild(historyThead);
    const historyBody = document.createElement('tbody');
    historyBody.setAttribute('data-tft-history-body', '1');
    historyTable.appendChild(historyBody);
    historyWrap.appendChild(historyTable);
    historyCard.appendChild(historyWrap);
    const historyFoot = el('div', 'tft-card-foot');
    const historyMoreBtn = el('button', 'tft-btn small', 'Load more');
    historyMoreBtn.type = 'button';
    historyMoreBtn.setAttribute('data-tft-history-more', '1');
    historyMoreBtn.hidden = true;
    const historyStatus = el('span', 'tft-events-status', '');
    historyStatus.setAttribute('data-tft-history-status', '1');
    historyStatus.setAttribute('role', 'status');
    historyStatus.setAttribute('aria-live', 'polite');
    historyFoot.append(historyMoreBtn, historyStatus);
    historyCard.appendChild(historyFoot);
    historySection.appendChild(historyCard);
    content.appendChild(historySection);

    // --- state ---

    const state = {
        summary: { status: 'idle', data: null, error: null },
        workers: { status: 'idle', data: null, error: null },
        jobs: { status: 'idle', data: null, error: null },
        histogram: { status: 'idle', data: null, error: null },
        runHistogram: { status: 'idle', data: null, error: null },
        events: { status: 'idle', items: [], nextCursor: null, error: null, loadingMore: false, filter: '' },
        stats: { status: 'idle', data: null, error: null },
        history: { status: 'idle', items: [], owners: [], total: 0, offset: 0, error: null, loadingMore: false, state: '', owner: '' },
        statsRange: '24h',
        refreshing: false,
        lastUpdated: null,
    };
    let eventsSeq = 0;
    let historySeq = 0;
    let cleaned = false;
    let autoTimer = null;
    const noToken = !sessionToken();

    function updateGlobalErrors() {
        const errs = [state.summary.error, state.workers.error, state.jobs.error, state.events.error, state.histogram.error, state.runHistogram.error, state.stats.error, state.history.error];
        const forbidden = errs.find((e) => e && e.status === 403);
        if (forbidden) {
            forbiddenBox.textContent = 'Access denied. Administrator access with the system:read scope is required to view analytics.';
            forbiddenBox.hidden = false;
        } else {
            forbiddenBox.textContent = '';
            forbiddenBox.hidden = true;
        }
    }

    function renderLastUpdated() {
        updatedValue.textContent = '';
        if (!state.lastUpdated) {
            updatedValue.textContent = 'Never';
            return;
        }
        const time = document.createElement('time');
        time.dateTime = state.lastUpdated.toISOString();
        time.textContent = state.lastUpdated.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
        updatedValue.appendChild(time);
    }

    function renderOverview() {
        const summary = state.summary.status === 'ok' ? state.summary.data : null;
        const jobs = state.jobs.status === 'ok' ? state.jobs.data : null;
        const workers = state.workers.status === 'ok' ? state.workers.data : null;
        const summaryPending = state.summary.status === 'loading' || state.summary.status === 'idle';
        const jobsPending = state.jobs.status === 'loading' || state.jobs.status === 'idle';
        const workersPending = state.workers.status === 'loading' || state.workers.status === 'idle';
        const pick = (value, pending) => {
            if (value !== undefined && value !== null) return formatNumber(value);
            return pending ? 'Loading…' : '—';
        };
        const gauges = (summary && summary.gauges) || {};
        overviewMetrics['running-jobs'].textContent = pick(
            (jobs && jobs.summary ? jobs.summary.running : undefined) ?? gauges['transcode.jobs.running'] ?? (jobs ? 0 : undefined),
            summaryPending || jobsPending,
        );
        overviewMetrics['queued-jobs'].textContent = pick(
            (jobs && jobs.summary ? jobs.summary.queued : undefined) ?? gauges['transcode.jobs.queued'] ?? (jobs ? 0 : undefined),
            summaryPending || jobsPending,
        );
        overviewMetrics.owners.textContent = pick(jobs && jobs.summary ? jobs.summary.owners : undefined, jobsPending);
        const workerCount = workers ? (Array.isArray(workers.workers) ? workers.workers.length : 0)
            : (jobs && jobs.summary ? jobs.summary.workers : undefined);
        overviewMetrics.workers.textContent = pick(workerCount, workersPending || jobsPending);
        overviewMetrics.invalid.textContent = pick(summary ? summary.invalid : undefined, summaryPending);
        const eventCounts = (summary && summary.event_counts) || {};
        overviewMetrics['failed-jobs'].textContent = pick(eventCounts['transcode.job.failed'] ?? (summary ? 0 : undefined), summaryPending);
        overviewMetrics['rejected-jobs'].textContent = pick(eventCounts['transcode.job.rejected'] ?? (summary ? 0 : undefined), summaryPending);
        overviewMetrics['ring-capacity'].textContent = pick(summary && summary.ring ? summary.ring.capacity : undefined, summaryPending);
        overviewMetrics['ring-retained'].textContent = pick(summary && summary.ring ? summary.ring.retained : undefined, summaryPending);
        const freshness = overviewMetrics['ring-freshness'];
        freshness.textContent = '';
        freshness.removeAttribute('title');
        if (summary && summary.ring && summary.ring.newest_event_at) {
            freshness.textContent = formatAge(summary.ring.newest_event_at, summary.generated_at);
            freshness.title = 'Newest retained event: ' + fmtDate(summary.ring.newest_event_at);
        } else if (summary) {
            freshness.textContent = 'No events';
        } else {
            freshness.textContent = summaryPending ? 'Loading…' : '—';
        }
    }

    function renderWorkers() {
        workersBody.textContent = '';
        if (state.workers.status === 'loading' || state.workers.status === 'idle') {
            workersBody.appendChild(stateCell(7, 'Loading workers…'));
            return;
        }
        if (state.workers.status === 'error') {
            workersBody.appendChild(stateCell(7, 'Workers unavailable.', 'Retry above to reload the worker snapshot.'));
            return;
        }
        const workers = Array.isArray(state.workers.data && state.workers.data.workers) ? state.workers.data.workers : [];
        if (workers.length === 0) {
            workersBody.appendChild(stateCell(7, 'No workers reported', 'Transcode workers appear here when the scheduler exposes them.'));
            return;
        }
        workers.forEach((worker) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tft-worker', worker.id || '');
            const id = el('span', 'tft-mono tft-strong', textOrDash(worker.id));
            const kindText = textOrDash(worker.kind || 'unknown');
            const kind = el('span', 'tft-badge' + (worker.kind === 'local' ? ' running' : (worker.kind === 'remote' ? ' starting' : '')), kindText);
            const capacity = worker.capacity || {};
            const used = worker.used || {};
            const reserved = worker.reserved || {};
            const res = (r) => 'CPU ' + formatNumber(r.cpu || 0) + ' · GPU ' + formatNumber(r.gpu || 0);
            tr.append(
                cell('Worker', id),
                cell('Kind', kind),
                cell('Capacity', el('span', 'tft-nowrap', res(capacity))),
                cell('Used', el('span', 'tft-nowrap', res(used))),
                cell('Reserved', el('span', 'tft-nowrap', res(reserved))),
                cell('Running jobs', el('span', 'tft-strong', formatNumber(worker.running_jobs || 0))),
                cell('Finished jobs', el('span', 'tft-strong', formatNumber(worker.finished_jobs || 0))),
            );
            workersBody.appendChild(tr);
        });
    }

    function formatEventTitle(name) {
        const raw = String(name || '').trim();
        if (!raw) return 'Unknown event';
        const words = raw.split('.').map((part) => part.replace(/[_-]+/g, ' ').trim()).filter(Boolean);
        if (words.length === 0) return raw;
        words[0] = words[0].charAt(0).toUpperCase() + words[0].slice(1);
        return words.join(' ');
    }

    function humanizeReason(value) {
        return String(value || '').replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/_/g, ' ').trim().toLowerCase();
    }

    function transcodeMode(job) {
        const video = String(job.video_codec || '');
        const audio = String(job.audio_codec || '');
        if (!video && !audio) return '';
        if (video === 'none') return audio ? 'Audio only' : '';
        if (video === 'copy' && audio === 'copy') return 'Remux (copy)';
        if (video === 'copy' && audio) return 'Audio transcode';
        if (video && audio === 'copy') return 'Video transcode';
        if (video && audio) return 'Video + audio transcode';
        if (video && video !== 'none') return video === 'copy' ? 'Video copy' : 'Video transcode';
        return audio ? 'Audio transcode' : '';
    }

    function identityNodes(name, id) {
        const nodes = [el('span', 'tft-strong', textOrDash(name || id))];
        if (name && id) nodes.push(el('span', 'tft-meta', id));
        return nodes;
    }

    function renderJobsBody() {
        jobsBody.textContent = '';
        if (state.jobs.status === 'loading' || state.jobs.status === 'idle') {
            jobsBody.appendChild(stateCell(7, 'Loading jobs…'));
            return;
        }
        if (state.jobs.status === 'error') {
            jobsBody.appendChild(stateCell(7, 'Jobs unavailable.', 'Retry above to reload the transcode scheduler snapshot.'));
            return;
        }
        const jobs = Array.isArray(state.jobs.data && state.jobs.data.jobs) ? state.jobs.data.jobs : [];
        if (jobs.length === 0) {
            jobsBody.appendChild(stateCell(7, 'No transcode jobs', 'Queued, starting and running transcode jobs appear here.'));
            return;
        }
        jobs.forEach((job) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tft-job-key', job.key || '');
            const stateName = textOrDash(job.state || 'unknown');
            let badgeClass = 'tft-badge';
            if (stateName === 'running') badgeClass += ' running';
            else if (stateName === 'starting') badgeClass += ' starting';
            else if (stateName === 'finished') badgeClass += ' finished';
            else if (stateName === 'failed') badgeClass += ' failed';
            const ownerNodes = identityNodes(job.owner_name, job.owner);
            ownerNodes.push(el('span', 'tft-meta', 'Job ' + textOrDash(job.key)));
            const itemNodes = identityNodes(job.item_name, job.item_id);
            const modeNodes = [];
            const mode = transcodeMode(job);
            if (mode) modeNodes.push(el('span', 'tft-strong', mode));
            if (job.video_codec || job.audio_codec) {
                modeNodes.push(el('span', 'tft-meta', 'video ' + textOrDash(job.video_codec) + ' · audio ' + textOrDash(job.audio_codec)));
            }
            const reasons = Array.isArray(job.transcode_reasons) ? job.transcode_reasons.filter(Boolean).map(humanizeReason) : [];
            if (reasons.length) modeNodes.push(el('span', 'tft-meta', reasons.join(', ')));
            if (modeNodes.length === 0) modeNodes.push(el('span', 'tft-muted', '—'));
            tr.append(
                cell('Owner', ...ownerNodes),
                cell('Item', ...itemNodes),
                cell('Mode', ...modeNodes),
                cell('Worker', el('span', 'tft-mono', textOrDash(job.worker_id))),
                cell('State', el('span', badgeClass, stateName)),
                cell('Wait', el('span', 'tft-nowrap', formatMs(job.wait_ms))),
                cell('Run', el('span', 'tft-nowrap', job.run_ms === null || job.run_ms === undefined ? '—' : formatMs(job.run_ms))),
            );
            jobsBody.appendChild(tr);
        });
    }

    function renderOwnersBody() {
        ownersBody.textContent = '';
        if (state.jobs.status === 'loading' || state.jobs.status === 'idle') {
            ownersBody.appendChild(stateCell(4, 'Loading owner quotas…'));
            return;
        }
        if (state.jobs.status === 'error') {
            ownersBody.appendChild(stateCell(4, 'Owner quotas unavailable.'));
            return;
        }
        const owners = Array.isArray(state.jobs.data && state.jobs.data.owners) ? state.jobs.data.owners : [];
        if (owners.length === 0) {
            ownersBody.appendChild(stateCell(4, 'No owner quotas', 'Owners with active or queued transcode jobs appear here.'));
            return;
        }
        owners.forEach((owner) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tft-owner', owner.owner || '');
            const quota = owner.quota === null || owner.quota === undefined ? 'Unlimited' : formatNumber(owner.quota);
            tr.append(
                cell('Owner', ...identityNodes(owner.owner_name, owner.owner)),
                cell('Active', el('span', 'tft-strong', formatNumber(owner.active || 0))),
                cell('Queued', el('span', 'tft-strong', formatNumber(owner.queued || 0))),
                cell('Quota', el('span', '', quota)),
            );
            ownersBody.appendChild(tr);
        });
    }

    function renderJobs() {
        jobStatMetrics.running.textContent = state.jobs.status === 'ok' && state.jobs.data && state.jobs.data.summary ? formatNumber(state.jobs.data.summary.running) : '—';
        jobStatMetrics.starting.textContent = state.jobs.status === 'ok' && state.jobs.data && state.jobs.data.summary ? formatNumber(state.jobs.data.summary.starting) : '—';
        jobStatMetrics.queued.textContent = state.jobs.status === 'ok' && state.jobs.data && state.jobs.data.summary ? formatNumber(state.jobs.data.summary.queued) : '—';
        jobStatMetrics['finished-held'].textContent = state.jobs.status === 'ok' && state.jobs.data && state.jobs.data.summary ? formatNumber(state.jobs.data.summary.finished_held) : '—';
        jobStatMetrics.owners.textContent = state.jobs.status === 'ok' && state.jobs.data && state.jobs.data.summary ? formatNumber(state.jobs.data.summary.owners) : '—';
        let maxPerUser = '—';
        if (state.jobs.status === 'ok' && state.jobs.data && state.jobs.data.summary) {
            const max = state.jobs.data.summary.max_per_user;
            maxPerUser = max === null || max === undefined ? 'Unlimited' : formatNumber(max);
        }
        jobStatMetrics['max-per-user'].textContent = maxPerUser;
        const truncated = Boolean(state.jobs.status === 'ok' && state.jobs.data && state.jobs.data.truncated);
        truncatedBox.hidden = !truncated;
        renderJobsBody();
        renderOwnersBody();
    }

    function eventTypeNames() {
        const names = new Set();
        const summary = state.summary.status === 'ok' ? state.summary.data : null;
        if (summary) {
            if (summary.event_counts && typeof summary.event_counts === 'object') {
                Object.keys(summary.event_counts).forEach((name) => { if (name) names.add(name); });
            }
            if (Array.isArray(summary.recent_events)) {
                summary.recent_events.forEach((ev) => { if (ev && ev.name) names.add(ev.name); });
            }
        }
        state.events.items.forEach((ev) => { if (ev && ev.name) names.add(ev.name); });
        if (state.events.filter) names.add(state.events.filter);
        return Array.from(names).sort();
    }

    function syncEventFilterOptions() {
        const names = eventTypeNames();
        filterSelect.textContent = '';
        const all = el('option', '', 'All events');
        all.value = '';
        filterSelect.appendChild(all);
        names.forEach((name) => {
            const option = el('option', '', formatEventTitle(name) + ' (' + name + ')');
            option.value = name;
            filterSelect.appendChild(option);
        });
        filterSelect.value = state.events.filter;
        if (filterSelect.value !== state.events.filter) filterSelect.value = '';
    }

    function renderEvents() {
        eventsBody.textContent = '';
        loadMoreBtn.hidden = true;
        loadMoreBtn.disabled = state.events.loadingMore;
        loadMoreBtn.textContent = state.events.loadingMore ? 'Loading…' : 'Load more';
        eventsStatus.textContent = '';
        if (state.events.status === 'loading' || state.events.status === 'idle') {
            eventsBody.appendChild(stateCell(7, 'Loading events…'));
            eventsStatus.textContent = 'Loading events…';
            return;
        }
        if (state.events.status === 'error' && state.events.items.length === 0) {
            eventsBody.appendChild(stateCell(7, 'Events unavailable.', 'Retry above to reload recent telemetry events.'));
            eventsStatus.textContent = '';
            return;
        }
        if (state.events.items.length === 0) {
            if (state.events.filter) {
                eventsBody.appendChild(stateCell(7, 'No events match this filter', 'Choose another event type or refresh to load recent events.'));
            } else {
                eventsBody.appendChild(stateCell(7, 'No events recorded yet', 'Lifecycle events appear here as the server emits them.'));
            }
            eventsStatus.textContent = '';
            return;
        }
        state.events.items.forEach((ev) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tft-event-seq', ev.seq === undefined || ev.seq === null ? '' : String(ev.seq));
            tr.setAttribute('data-tft-event-name', ev.name || '');
            const resultNodes = [];
            if (ev.result) resultNodes.push(el('span', 'tft-badge', ev.result));
            if (ev.reason) resultNodes.push(el('span', 'tft-meta', ev.reason));
            if (resultNodes.length === 0) resultNodes.push(el('span', 'tft-muted', '—'));
            const when = document.createElement('td');
            when.setAttribute('data-label', 'Time');
            const whenCell = el('div', 'tft-cell');
            whenCell.appendChild(timeEl(ev.at));
            if (ev.seq !== undefined && ev.seq !== null) whenCell.appendChild(el('span', 'tft-meta', '#' + ev.seq));
            when.appendChild(whenCell);
            const eventNodes = [el('span', 'tft-strong', formatEventTitle(ev.name))];
            const eventMeta = [ev.name, ev.description].filter(Boolean).join(' — ');
            if (eventMeta) eventNodes.push(el('span', 'tft-meta', eventMeta));
            const nameCell = cell('Event', ...eventNodes);
            const ownerCell = cell('Owner', ...identityNodes(ev.owner_name, ev.owner));
            const itemCell = cell('Item', ...identityNodes(ev.item_name, ev.item_id));
            const workerCell = cell('Worker', el('span', 'tft-mono', textOrDash(ev.worker)));
            const resultCell = cell('Result / reason', ...resultNodes);
            const durationCell = cell('Duration', el('span', 'tft-nowrap', formatMs(ev.duration_ms)));
            tr.append(when, nameCell, ownerCell, itemCell, workerCell, resultCell, durationCell);
            eventsBody.appendChild(tr);
        });
        const count = state.events.items.length;
        eventsStatus.textContent = 'Showing ' + count + (count === 1 ? ' event' : ' events') + (state.events.nextCursor ? ' (more available)' : '');
        loadMoreBtn.hidden = !state.events.nextCursor;
        loadMoreBtn.disabled = state.events.loadingMore;
    }

    function bucketRows(hist) {
        const buckets = Array.isArray(hist.buckets) ? hist.buckets : [];
        const counts = Array.isArray(hist.counts) ? hist.counts : [];
        const unit = hist.unit || 'ms';
        const total = Math.max(buckets.length + 1, counts.length);
        const rows = [];
        for (let i = 0; i < total; i += 1) {
            let label;
            if (i < buckets.length) label = '≤ ' + formatNumber(buckets[i]) + ' ' + unit;
            else if (buckets.length > 0) label = '> ' + formatNumber(buckets[buckets.length - 1]) + ' ' + unit;
            else label = 'All';
            rows.push({ label, count: Number(counts[i] || 0) });
        }
        return rows;
    }

    function renderHistogram() {
        histCard.textContent = '';
        if (state.histogram.status === 'loading' || state.histogram.status === 'idle') {
            histCard.appendChild(el('p', 'tft-muted', 'Loading job wait time…'));
            return;
        }
        if (state.histogram.status === 'error') {
            histCard.appendChild(el('p', 'tft-muted', 'Wait-time data unavailable.'));
            return;
        }
        const hist = state.histogram.data || {};
        const unit = hist.unit || 'ms';
        const count = Number(hist.count || 0);
        const sum = Number(hist.sum || 0);
        const head = el('div', 'tft-histogram-head');
        head.appendChild(el('p', 'tft-histogram-title', 'Admission wait distribution (' + WAIT_METRIC + ')'));
        histCard.appendChild(head);
        const stats = el('dl', 'tft-histogram-stats');
        const countStat = el('div', 'tft-histogram-stat');
        countStat.appendChild(el('dt', '', 'Samples'));
        const countValue = el('dd', '', formatNumber(count));
        countValue.setAttribute('data-tft-histogram-count', '1');
        countStat.appendChild(countValue);
        const sumStat = el('div', 'tft-histogram-stat');
        sumStat.appendChild(el('dt', '', 'Total wait'));
        const sumValue = el('dd', '', formatMs(sum));
        sumValue.setAttribute('data-tft-histogram-sum', '1');
        sumStat.appendChild(sumValue);
        stats.append(countStat, sumStat);
        histCard.appendChild(stats);

        if (count === 0) {
            const empty = el('div', 'tft-empty');
            empty.appendChild(el('p', 'tft-empty-title', 'No wait-time samples recorded yet'));
            empty.appendChild(el('p', '', 'Admission wait samples appear here after transcode jobs are queued.'));
            histCard.appendChild(empty);
            return;
        }
        const rows = bucketRows(hist);
        const max = rows.reduce((m, row) => Math.max(m, row.count), 0);
        const list = el('ol', 'tft-bars');
        list.setAttribute('aria-label', 'Admission wait buckets');
        rows.forEach((row, index) => {
            const li = el('li', 'tft-bar-row');
            li.setAttribute('data-tft-bucket', String(index));
            li.setAttribute('aria-label', row.label + ': ' + row.count + (row.count === 1 ? ' sample' : ' samples'));
            const label = el('span', 'tft-bar-label', row.label);
            const track = el('span', 'tft-bar-track');
            track.setAttribute('aria-hidden', 'true');
            const fill = el('span', 'tft-bar-fill');
            fill.style.width = (max > 0 ? Math.round((row.count / max) * 100) : 0) + '%';
            track.appendChild(fill);
            const countSpan = el('span', 'tft-bar-count', formatNumber(row.count));
            countSpan.setAttribute('data-tft-bucket-count', '1');
            li.append(label, track, countSpan);
            list.appendChild(li);
        });
        histCard.appendChild(list);
    }

    function renderRunHistogram() {
        runHistCard.textContent = '';
        if (state.runHistogram.status === 'loading' || state.runHistogram.status === 'idle') {
            runHistCard.appendChild(el('p', 'tft-muted', 'Loading job run time…'));
            return;
        }
        if (state.runHistogram.status === 'error') {
            runHistCard.appendChild(el('p', 'tft-muted', 'Run-time data unavailable.'));
            return;
        }
        const hist = state.runHistogram.data || {};
        const unit = hist.unit || 'ms';
        const count = Number(hist.count || 0);
        const sum = Number(hist.sum || 0);
        const head = el('div', 'tft-histogram-head');
        head.appendChild(el('p', 'tft-histogram-title', 'Job run-time distribution (' + RUN_METRIC + ')'));
        runHistCard.appendChild(head);
        const stats = el('dl', 'tft-histogram-stats');
        const countStat = el('div', 'tft-histogram-stat');
        countStat.appendChild(el('dt', '', 'Samples'));
        const countValue = el('dd', '', formatNumber(count));
        countValue.setAttribute('data-tft-run-histogram-count', '1');
        countStat.appendChild(countValue);
        const sumStat = el('div', 'tft-histogram-stat');
        sumStat.appendChild(el('dt', '', 'Total run'));
        const sumValue = el('dd', '', formatMs(sum));
        sumValue.setAttribute('data-tft-run-histogram-sum', '1');
        sumStat.appendChild(sumValue);
        stats.append(countStat, sumStat);
        runHistCard.appendChild(stats);

        if (count === 0) {
            const empty = el('div', 'tft-empty');
            empty.appendChild(el('p', 'tft-empty-title', 'No run-time samples recorded yet'));
            empty.appendChild(el('p', '', 'Run-time samples appear here after transcode jobs finish or fail.'));
            runHistCard.appendChild(empty);
            return;
        }
        const rows = bucketRows(hist);
        const max = rows.reduce((m, row) => Math.max(m, row.count), 0);
        const list = el('ol', 'tft-bars');
        list.setAttribute('aria-label', 'Job run-time buckets');
        rows.forEach((row, index) => {
            const li = el('li', 'tft-bar-row');
            li.setAttribute('data-tft-bucket', String(index));
            li.setAttribute('aria-label', row.label + ': ' + row.count + (row.count === 1 ? ' sample' : ' samples'));
            const label = el('span', 'tft-bar-label', row.label);
            const track = el('span', 'tft-bar-track');
            track.setAttribute('aria-hidden', 'true');
            const fill = el('span', 'tft-bar-fill');
            fill.style.width = (max > 0 ? Math.round((row.count / max) * 100) : 0) + '%';
            track.appendChild(fill);
            const countSpan = el('span', 'tft-bar-count', formatNumber(row.count));
            countSpan.setAttribute('data-tft-bucket-count', '1');
            li.append(label, track, countSpan);
            list.appendChild(li);
        });
        runHistCard.appendChild(list);
    }

    function renderStats() {
        const data = state.stats.status === 'ok' ? state.stats.data : null;
        const pending = state.stats.status === 'loading' || state.stats.status === 'idle';
        const states = (data && data.states) || {};
        const wait = data && data.wait_ms ? data.wait_ms : null;
        const run = data && data.run_ms ? data.run_ms : null;
        const values = {
            total: [data && data.total, formatNumber],
            queued: [data && states.queued, formatNumber],
            started: [data && states.started, formatNumber],
            finished: [data && data.finished, formatNumber],
            failed: [data && data.failed, formatNumber],
            stopped: [data && data.stopped, formatNumber],
            rejected: [data && data.rejected, formatNumber],
            workers: [data && data.workers, formatNumber],
            'wait-p50': [wait, (v) => formatMs(v.p50_ms)],
            'wait-p95': [wait, (v) => formatMs(v.p95_ms)],
            'run-p50': [run, (v) => formatMs(v.p50_ms)],
            'run-p95': [run, (v) => formatMs(v.p95_ms)],
        };
        Object.keys(values).forEach((key) => {
            const [value, fmt] = values[key];
            if (pending) { statMetrics[key].textContent = 'Loading…'; return; }
            if (value === undefined || value === null) { statMetrics[key].textContent = '—'; return; }
            statMetrics[key].textContent = fmt(value);
        });
        statsSamples.textContent = !data ? '' : 'Wait samples: ' + formatNumber(data.wait_ms ? data.wait_ms.samples : 0) + ' · Run samples: ' + formatNumber(data.run_ms ? data.run_ms.samples : 0);
        topOwners.body.textContent = '';
        topItems.body.textContent = '';
        if (pending) {
            topOwners.body.appendChild(stateCell(2, 'Loading top owners…'));
            topItems.body.appendChild(stateCell(2, 'Loading top items…'));
            return;
        }
        if (!data) {
            topOwners.body.appendChild(stateCell(2, 'Transcode stats unavailable.'));
            topItems.body.appendChild(stateCell(2, 'Transcode stats unavailable.'));
            return;
        }
        const owners = Array.isArray(data.top_owners) ? data.top_owners : [];
        if (owners.length === 0) topOwners.body.appendChild(stateCell(2, 'No top owners', 'Owners appear after transcode jobs are recorded.'));
        owners.forEach((row) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tft-top-owner', row.owner || '');
            tr.append(
                cell('Name', ...identityNodes(row.owner_name, row.owner)),
                cell('Jobs', el('span', 'tft-strong', formatNumber(row.jobs || 0))),
            );
            topOwners.body.appendChild(tr);
        });
        const items = Array.isArray(data.top_items) ? data.top_items : [];
        if (items.length === 0) topItems.body.appendChild(stateCell(2, 'No top items', 'Items appear after transcode jobs are recorded.'));
        items.forEach((row) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tft-top-item', row.item_id || '');
            tr.append(
                cell('Name', ...identityNodes(row.item_name, row.item_id)),
                cell('Jobs', el('span', 'tft-strong', formatNumber(row.jobs || 0))),
            );
            topItems.body.appendChild(tr);
        });
    }

    function syncHistoryOwnerOptions() {
        const current = state.history.owner;
        historyOwnerSelect.textContent = '';
        const all = el('option', '', 'All owners');
        all.value = '';
        historyOwnerSelect.appendChild(all);
        const known = new Map();
        (state.history.owners || []).forEach((o) => { if (o.owner) known.set(o.owner, o.label || o.owner); });
        state.history.items.forEach((item) => {
            if (item.owner) known.set(item.owner, item.owner_name || item.owner);
        });
        if (current && !known.has(current)) known.set(current, current);
        Array.from(known.entries()).sort((a, b) => String(a[1]).localeCompare(String(b[1]))).forEach(([id, label]) => {
            const option = el('option', '', label);
            option.value = id;
            historyOwnerSelect.appendChild(option);
        });
        historyOwnerSelect.value = current;
    }

    function renderHistory() {
        const history = state.history;
        historyBody.textContent = '';
        historyMoreBtn.hidden = true;
        historyMoreBtn.disabled = history.loadingMore;
        historyMoreBtn.textContent = history.loadingMore ? 'Loading…' : 'Load more';
        historyStatus.textContent = '';
        if (history.status === 'loading' || history.status === 'idle') {
            historyBody.appendChild(stateCell(11, 'Loading transcode history…'));
            historySummary.textContent = 'Loading transcode history…';
            return;
        }
        if (history.status === 'error' && history.items.length === 0) {
            historyBody.appendChild(stateCell(11, 'Transcode history unavailable.', 'Retry above to reload persisted transcode history.'));
            historySummary.textContent = 'Transcode history unavailable.';
            return;
        }
        if (history.items.length === 0) {
            historyBody.appendChild(stateCell(11, 'No transcode history', 'Jobs appear here after the scheduler admits, finishes, fails, stops or rejects them.'));
            historySummary.textContent = '0 transcode jobs in the selected filters.';
            return;
        }
        historySummary.textContent = 'Showing ' + history.items.length + ' of ' + formatNumber(history.total) + ' transcode job(s).';
        history.items.forEach((job) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tft-history-row', job.job_key || '');
            const when = document.createElement('td');
            when.setAttribute('data-label', 'Enqueued');
            const whenCell = el('div', 'tft-cell');
            whenCell.appendChild(timeEl(job.enqueued_at));
            when.appendChild(whenCell);
            const stateBadge = el('span', 'tft-badge' + (job.state === 'finished' ? ' finished' : (job.state === 'failed' || job.state === 'rejected' ? ' failed' : (job.state === 'started' ? ' running' : ''))), textOrDash(job.state));
            const modeNodes = [];
            const mode = transcodeMode(job);
            if (mode) modeNodes.push(el('span', 'tft-strong', mode));
            if (job.video_codec || job.audio_codec) modeNodes.push(el('span', 'tft-meta', 'video ' + textOrDash(job.video_codec) + ' · audio ' + textOrDash(job.audio_codec)));
            const reasons = Array.isArray(job.transcode_reasons) ? job.transcode_reasons.filter(Boolean).map(humanizeReason) : [];
            if (reasons.length) modeNodes.push(el('span', 'tft-meta', reasons.join(', ')));
            if (modeNodes.length === 0) modeNodes.push(el('span', 'tft-muted', '—'));
            const cost = job.cost || {};
            tr.append(
                when,
                cell('Job', el('span', 'tft-mono', textOrDash(job.job_key))),
                cell('Owner', ...identityNodes(job.owner_name, job.owner)),
                cell('Item', ...identityNodes(job.item_name, job.item_id)),
                cell('Worker', el('span', 'tft-mono', textOrDash(job.worker_id))),
                cell('State', stateBadge),
                cell('Mode', ...modeNodes),
                cell('Reason', el('span', '', textOrDash(job.reason))),
                cell('Wait', el('span', 'tft-nowrap', formatMs(job.wait_ms))),
                cell('Run', el('span', 'tft-nowrap', formatMs(job.run_ms))),
                cell('Cost', el('span', 'tft-nowrap', 'CPU ' + formatNumber(cost.cpu || 0) + ' · GPU ' + formatNumber(cost.gpu || 0))),
            );
            historyBody.appendChild(tr);
        });
        const more = history.items.length < history.total;
        historyMoreBtn.hidden = !more;
        historyStatus.textContent = 'Showing ' + history.items.length + ' of ' + formatNumber(history.total) + (more ? ' (more available)' : '');
    }

    // --- loaders ---

    async function loadSummary() {
        state.summary = { status: 'loading', data: null, error: null };
        setSectionError('overview', null);
        renderOverview();
        try {
            const data = await apiGet('/analytics/summary');
            state.summary = { status: 'ok', data, error: null };
            syncEventFilterOptions();
        } catch (err) {
            state.summary = { status: 'error', data: null, error: err };
        }
        setSectionError('overview', state.summary.error);
        renderOverview();
        updateGlobalErrors();
    }

    async function loadWorkers() {
        state.workers = { status: 'loading', data: null, error: null };
        setSectionError('workers', null);
        renderWorkers();
        renderOverview();
        try {
            const data = await apiGet('/transcode/workers');
            state.workers = { status: 'ok', data, error: null };
        } catch (err) {
            state.workers = { status: 'error', data: null, error: err };
        }
        setSectionError('workers', state.workers.error);
        renderWorkers();
        renderOverview();
        updateGlobalErrors();
    }

    async function loadJobs() {
        state.jobs = { status: 'loading', data: null, error: null };
        setSectionError('jobs', null);
        renderJobs();
        renderOverview();
        try {
            const data = await apiGet('/transcode/jobs');
            state.jobs = { status: 'ok', data, error: null };
        } catch (err) {
            state.jobs = { status: 'error', data: null, error: err };
        }
        setSectionError('jobs', state.jobs.error);
        renderJobs();
        renderOverview();
        updateGlobalErrors();
    }

    async function loadHistogram() {
        state.histogram = { status: 'loading', data: null, error: null };
        setSectionError('histogram', null);
        renderHistogram();
        try {
            const data = await apiGet('/analytics/histograms/' + encodeURIComponent(WAIT_METRIC));
            state.histogram = { status: 'ok', data, error: null };
        } catch (err) {
            state.histogram = { status: 'error', data: null, error: err };
        }
        setSectionError('histogram', state.histogram.error);
        renderHistogram();
        updateGlobalErrors();
    }

    async function loadRunHistogram() {
        state.runHistogram = { status: 'loading', data: null, error: null };
        setSectionError('run-histogram', null);
        renderRunHistogram();
        try {
            const data = await apiGet('/analytics/histograms/' + encodeURIComponent(RUN_METRIC));
            state.runHistogram = { status: 'ok', data, error: null };
        } catch (err) {
            state.runHistogram = { status: 'error', data: null, error: err };
        }
        setSectionError('run-histogram', state.runHistogram.error);
        renderRunHistogram();
        updateGlobalErrors();
    }

    async function loadEvents(reset) {
        const seq = ++eventsSeq;
        if (reset) {
            state.events.items = [];
            state.events.nextCursor = null;
            state.events.error = null;
            state.events.status = 'loading';
            state.events.loadingMore = false;
            setSectionError('events', null);
        } else {
            state.events.loadingMore = true;
            state.events.error = null;
            setSectionError('events', null);
        }
        renderEvents();
        try {
            const params = new URLSearchParams();
            params.set('limit', '50');
            if (state.events.filter) params.set('type', state.events.filter);
            if (!reset && state.events.nextCursor) params.set('cursor', state.events.nextCursor);
            const data = await apiGet('/analytics/history?' + params.toString());
            if (seq !== eventsSeq) return;
            const incoming = Array.isArray(data.events) ? data.events : [];
            if (reset) {
                state.events.items = incoming;
            } else {
                const seen = new Set(state.events.items.map((ev) => ev.seq));
                incoming.forEach((ev) => {
                    if (!seen.has(ev.seq)) {
                        seen.add(ev.seq);
                        state.events.items.push(ev);
                    }
                });
            }
            state.events.nextCursor = data.next_cursor || null;
            state.events.status = 'ok';
            state.events.error = null;
            state.events.loadingMore = false;
            syncEventFilterOptions();
        } catch (err) {
            if (seq !== eventsSeq) return;
            state.events.error = err;
            state.events.loadingMore = false;
            if (reset) state.events.status = 'error';
            else state.events.status = 'ok';
        }
        if (seq !== eventsSeq) return;
        setSectionError('events', state.events.error);
        renderEvents();
        updateGlobalErrors();
    }

    function retryEvents() {
        if (state.events.items.length > 0 && state.events.nextCursor) loadEvents(false);
        else loadEvents(true);
    }

    async function loadStats() {
        state.stats = { status: 'loading', data: null, error: null };
        setSectionError('stats', null);
        renderStats();
        try {
            const params = new URLSearchParams();
            params.set('range', state.statsRange);
            const data = await apiGet('/transcode/stats?' + params.toString());
            state.stats = { status: 'ok', data, error: null };
        } catch (err) {
            state.stats = { status: 'error', data: null, error: err };
        }
        setSectionError('stats', state.stats.error);
        renderStats();
        updateGlobalErrors();
    }

    async function loadHistory(reset) {
        const seq = ++historySeq;
        if (reset) {
            state.history.status = 'loading';
            state.history.items = [];
            state.history.total = 0;
            state.history.offset = 0;
            state.history.error = null;
            state.history.loadingMore = false;
            setSectionError('history', null);
        } else {
            state.history.loadingMore = true;
            state.history.error = null;
            setSectionError('history', null);
        }
        renderHistory();
        try {
            const params = new URLSearchParams();
            params.set('limit', '25');
            params.set('offset', String(reset ? 0 : state.history.offset));
            if (state.history.state) params.set('state', state.history.state);
            if (state.history.owner) params.set('owner', state.history.owner);
            const data = await apiGet('/transcode/history?' + params.toString());
            if (seq !== historySeq) return;
            const incoming = Array.isArray(data.items) ? data.items : [];
            if (reset) {
                state.history.items = incoming;
            } else {
                const seen = new Set(state.history.items.map((it) => it.job_key));
                incoming.forEach((it) => {
                    if (!seen.has(it.job_key)) {
                        seen.add(it.job_key);
                        state.history.items.push(it);
                    }
                });
            }
            state.history.owners = Array.isArray(state.history.owners) ? state.history.owners : [];
            state.history.total = Number(data.total || 0);
            state.history.offset = (reset ? 0 : state.history.offset) + incoming.length;
            state.history.status = 'ok';
            state.history.error = null;
            state.history.loadingMore = false;
            syncHistoryOwnerOptions();
        } catch (err) {
            if (seq !== historySeq) return;
            state.history.error = err;
            state.history.loadingMore = false;
            if (reset) state.history.status = 'error';
            else state.history.status = 'ok';
        }
        if (seq !== historySeq) return;
        setSectionError('history', state.history.error);
        renderHistory();
        updateGlobalErrors();
    }

    async function refreshAll() {
        if (state.refreshing || noToken) return;
        state.refreshing = true;
        refreshBtn.disabled = true;
        wrap.setAttribute('aria-busy', 'true');
        content.setAttribute('aria-busy', 'true');
        try {
            await Promise.all([
                loadSummary(),
                loadWorkers(),
                loadJobs(),
                loadEvents(true),
                loadHistogram(),
                loadRunHistogram(),
                loadStats(),
                loadHistory(true),
            ]);
            state.lastUpdated = new Date();
            renderLastUpdated();
        } finally {
            state.refreshing = false;
            refreshBtn.disabled = false;
            wrap.removeAttribute('aria-busy');
            content.removeAttribute('aria-busy');
        }
    }

    // --- auto-refresh and cleanup ---

    function stopTimer() {
        if (autoTimer !== null) {
            window.clearInterval(autoTimer);
            autoTimer = null;
        }
    }

    function scheduleTimer() {
        stopTimer();
        if (cleaned || noToken || !autoToggle.checked || document.hidden) return;
        const seconds = Math.max(5, Number(intervalSelect.value) || 10);
        autoTimer = window.setInterval(() => {
            if (!view.isConnected) {
                cleanup();
                return;
            }
            if (document.hidden) return;
            if (!state.refreshing) refreshAll();
        }, seconds * 1000);
    }

    function updateAutoUi() {
        const on = autoToggle.checked;
        intervalSelect.disabled = !on || noToken;
        autoToggle.disabled = noToken;
        if (!on) autoStatus.textContent = 'Auto-refresh off';
        else autoStatus.textContent = 'Auto-refresh every ' + intervalSelect.value + ' s';
        scheduleTimer();
    }

    function onVisibility() {
        if (document.hidden) stopTimer();
        else scheduleTimer();
    }

    function onHashChange() {
        const hash = window.location.hash || '';
        if (!view.isConnected || hash.indexOf('configurationpage?name=tinyfin-transcoding') === -1) cleanup();
    }

    function cleanup() {
        if (cleaned) return;
        cleaned = true;
        stopTimer();
        document.removeEventListener('visibilitychange', onVisibility);
        window.removeEventListener('hashchange', onHashChange);
        if (activeCleanup === cleanup) activeCleanup = null;
    }

    autoToggle.addEventListener('change', updateAutoUi);
    intervalSelect.addEventListener('change', updateAutoUi);
    refreshBtn.addEventListener('click', () => { refreshAll(); });
    filterSelect.addEventListener('change', () => {
        state.events.filter = filterSelect.value;
        loadEvents(true);
    });
    loadMoreBtn.addEventListener('click', () => {
        if (state.events.loadingMore || !state.events.nextCursor) return;
        loadEvents(false);
    });
    statsRangeSelect.addEventListener('change', () => {
        state.statsRange = statsRangeSelect.value;
        loadStats();
    });
    historyStateSelect.addEventListener('change', () => {
        state.history.state = historyStateSelect.value;
        loadHistory(true);
    });
    historyOwnerSelect.addEventListener('change', () => {
        state.history.owner = historyOwnerSelect.value;
        loadHistory(true);
    });
    historyMoreBtn.addEventListener('click', () => {
        if (state.history.loadingMore || state.history.items.length >= state.history.total) return;
        loadHistory(false);
    });
    document.addEventListener('visibilitychange', onVisibility);
    window.addEventListener('hashchange', onHashChange);

    if (noToken) {
        content.hidden = true;
        signInBox.hidden = false;
        refreshBtn.disabled = true;
        updateAutoUi();
        return cleanup;
    }

    updateAutoUi();
    renderOverview();
    renderWorkers();
    renderJobs();
    renderEvents();
    renderHistogram();
    renderRunHistogram();
    renderStats();
    syncHistoryOwnerOptions();
    renderHistory();
    renderLastUpdated();
    refreshAll();
    return cleanup;
}

export default function TinyfinTranscodingPage(view) {
    if (activeCleanup) {
        try { activeCleanup(); } catch (err) { /* ignore stale cleanup */ }
    }
    activeCleanup = buildPage(view);
}
