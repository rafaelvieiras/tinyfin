// Analytics page (docs/24-telemetry-analytics.md, docs/17-native-api.md).
// Loaded by jellyfin-web's configuration-page mechanism as the controller of
// tinyfin-analytics. Read-only: it reads the session token the web client
// already stored in localStorage and queries the admin /v1 analytics and
// transcode routes with the MediaBrowser Authorization header. Plain DOM and
// CSS with the Jellyfin theme variables; no chart library.

const TOKEN_KEY = 'jellyfin_credentials';
const STYLE_ID = 'tinyfin-analytics-style';
const SVG_NS = 'http://www.w3.org/2000/svg';
const WAIT_METRIC = 'transcode.job.wait_ms';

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
    return svgIcon('M17.65 6.35A7.95 7.95 0 0 0 12 4a8 8 0 1 0 7.73 10h-2.08A6 6 0 1 1 12 6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z', 'tfa-icon');
}

function warningIcon() {
    return svgIcon('M1 21h22L12 2 1 21zm12-3h-2v-2h2v2zm0-4h-2v-4h2v4z', 'tfa-icon');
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
    if (!d) return el('span', 'tfa-muted', '—');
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
.tfa-wrap {
  --tfa-primary: var(--jf-palette-primary-main, #00a4dc);
  --tfa-on-primary: var(--jf-palette-primary-contrastText, rgba(0,0,0,.87));
  --tfa-bg: var(--jf-palette-background-paper, #202020);
  --tfa-fg: var(--jf-palette-text-primary, #fff);
  --tfa-muted: var(--jf-palette-text-secondary, rgba(255,255,255,.7));
  --tfa-divider: var(--jf-palette-divider, rgba(255,255,255,.12));
  --tfa-error: var(--jf-palette-error-main, #c62828);
  --tfa-warning: var(--jf-palette-warning-main, #ffa726);
  --tfa-success: var(--jf-palette-success-main, #66bb6a);
  box-sizing: border-box;
  width: 100%;
  max-width: 1400px;
  padding: 14px 16px 56px;
  color: var(--tfa-fg);
  font-family: inherit;
}
.tfa-wrap *, .tfa-wrap *::before, .tfa-wrap *::after { box-sizing: border-box; }
.tfa-head { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 16px; margin: 0 0 20px; }
.tfa-titleblock { min-width: 0; flex: 1 1 320px; }
.tfa-title { margin: 0; color: var(--tfa-fg); font-size: clamp(1.55rem, 2.2vw, 1.8rem); font-weight: 400; line-height: 1.25; letter-spacing: -.01em; }
.tfa-sub { margin: 6px 0 0; max-width: 72ch; color: var(--tfa-muted); font-size: .95rem; line-height: 1.5; }
.tfa-note { display: flex; align-items: flex-start; gap: 8px; margin: 8px 0 0; max-width: 72ch; color: var(--tfa-muted); font-size: .84rem; line-height: 1.45; }
.tfa-note .tfa-icon { flex: 0 0 auto; margin-top: 1px; color: var(--tfa-warning); }
.tfa-controls { flex: 0 1 auto; min-width: 0; }
.tfa-control-row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.tfa-check { display: inline-flex; align-items: center; gap: 7px; min-height: 38px; padding: 0 4px; color: var(--tfa-fg); font-size: .88rem; font-weight: 600; cursor: pointer; }
.tfa-check input { width: 18px; height: 18px; margin: 0; accent-color: var(--tfa-primary); cursor: pointer; }
.tfa-check input:focus-visible { outline: 2px solid var(--tfa-primary); outline-offset: 2px; }
.tfa-select {
  min-height: 38px; padding: 6px 28px 6px 10px;
  border: 1px solid var(--tfa-divider); border-radius: 8px;
  background-color: rgba(128,128,128,.08); color: var(--tfa-fg);
  font: inherit; font-size: .88rem;
}
.tfa-select:focus-visible { outline: 2px solid var(--tfa-primary); outline-offset: 2px; }
.tfa-select:disabled { opacity: .5; cursor: not-allowed; }
.tfa-select option { background: var(--tfa-bg); color: var(--tfa-fg); }
.tfa-auto-status { margin: 6px 0 0; color: var(--tfa-muted); font-size: .78rem; line-height: 1.35; }
.tfa-updated { margin: 4px 0 0; color: var(--tfa-muted); font-size: .78rem; line-height: 1.35; }
.tfa-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  min-height: 38px; padding: 0 14px;
  border: 1px solid var(--tfa-divider); border-radius: 8px;
  background: transparent; color: var(--tfa-fg);
  font: inherit; font-size: .9rem; font-weight: 600; line-height: 1.2; white-space: nowrap;
  cursor: pointer; transition: background .15s ease, border-color .15s ease, filter .15s ease;
}
.tfa-btn:hover { background: rgba(128,128,128,.16); }
.tfa-btn:focus-visible { outline: 2px solid var(--tfa-primary); outline-offset: 2px; }
.tfa-btn:disabled { opacity: .5; cursor: not-allowed; }
.tfa-btn.primary { border-color: var(--tfa-primary); background: var(--tfa-primary); color: var(--tfa-on-primary); }
.tfa-btn.primary:hover { background: var(--tfa-primary); filter: brightness(1.08); }
.tfa-btn.small { min-height: 32px; padding: 0 10px; border-radius: 6px; font-size: .8rem; }
.tfa-icon { flex: 0 0 auto; width: 18px; height: 18px; display: block; }
.tfa-error {
  display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px;
  margin: 0 0 14px; padding: 12px 14px;
  border: 1px solid rgba(198,40,40,.55);
  border-color: color-mix(in srgb, var(--tfa-error) 55%, transparent);
  border-radius: 8px;
  background: rgba(198,40,40,.12);
  background: color-mix(in srgb, var(--tfa-error) 12%, transparent);
  color: var(--tfa-fg); font-size: .9rem; line-height: 1.45;
}
.tfa-error[hidden] { display: none; }
.tfa-error-text { margin: 0; min-width: 0; flex: 1 1 240px; overflow-wrap: anywhere; white-space: pre-wrap; }
.tfa-callout {
  display: flex; align-items: flex-start; gap: 10px;
  margin: 0 0 14px; padding: 12px 13px;
  border: 1px solid var(--tfa-divider); border-radius: 8px;
  background: rgba(128,128,128,.08); color: var(--tfa-fg);
  font-size: .88rem; line-height: 1.45;
}
.tfa-callout[hidden] { display: none; }
.tfa-callout.warning {
  border-color: color-mix(in srgb, var(--tfa-warning) 55%, transparent);
  background: color-mix(in srgb, var(--tfa-warning) 12%, transparent);
}
.tfa-callout .tfa-icon { flex: 0 0 auto; margin-top: 1px; color: var(--tfa-warning); }
.tfa-state-card {
  display: flex; flex-direction: column; align-items: center; gap: 8px;
  margin: 0 0 20px; padding: 36px 20px;
  border: 1px solid var(--tfa-divider); border-radius: 12px; background: var(--tfa-bg);
  text-align: center;
}
.tfa-state-card[hidden] { display: none; }
.tfa-state-card h2 { margin: 0; color: var(--tfa-fg); font-size: 1.1rem; font-weight: 600; }
.tfa-state-card p { margin: 0; max-width: 54ch; color: var(--tfa-muted); font-size: .92rem; line-height: 1.5; }
.tfa-section { margin: 0 0 26px; }
.tfa-section[hidden] { display: none; }
.tfa-section-head { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 10px; margin: 0 0 12px; }
.tfa-section h2 { margin: 0 0 12px; color: var(--tfa-fg); font-size: 1.18rem; font-weight: 600; line-height: 1.3; }
.tfa-section-head h2 { margin: 0; }
.tfa-section h3 { margin: 18px 0 10px; color: var(--tfa-fg); font-size: 1rem; font-weight: 600; line-height: 1.3; }
.tfa-subsection { margin: 0 0 22px; }
.tfa-subsection:last-child { margin-bottom: 0; }
.tfa-subhead { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 10px; margin: 18px 0 10px; }
.tfa-subhead h3 { margin: 0; }
.tfa-filter { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; min-width: 0; }
.tfa-filter label { color: var(--tfa-muted); font-size: .8rem; font-weight: 600; }
.tfa-cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(155px, 1fr)); gap: 10px; margin: 0 0 16px; padding: 0; }
.tfa-metric-card { min-width: 0; padding: 11px 13px; border: 1px solid var(--tfa-divider); border-radius: 8px; background: rgba(128,128,128,.06); }
.tfa-metric-card dt { margin: 0; color: var(--tfa-muted); font-size: .69rem; font-weight: 700; letter-spacing: .06em; line-height: 1.3; text-transform: uppercase; }
.tfa-metric-card dd { margin: 5px 0 0; color: var(--tfa-fg); font-size: 1.15rem; font-weight: 600; line-height: 1.25; overflow-wrap: anywhere; }
.tfa-stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(110px, 1fr)); gap: 8px; margin: 0 0 14px; padding: 0; }
.tfa-stat { min-width: 0; padding: 9px 11px; border: 1px solid var(--tfa-divider); border-radius: 8px; background: rgba(128,128,128,.06); }
.tfa-stat dt { margin: 0; color: var(--tfa-muted); font-size: .66rem; font-weight: 700; letter-spacing: .06em; line-height: 1.3; text-transform: uppercase; }
.tfa-stat dd { margin: 4px 0 0; color: var(--tfa-fg); font-size: 1rem; font-weight: 600; line-height: 1.25; overflow-wrap: anywhere; }
.tfa-card { border: 1px solid var(--tfa-divider); border-radius: 12px; background: var(--tfa-bg); overflow: hidden; }
.tfa-table-wrap { width: 100%; overflow-x: auto; }
.tfa-table { width: 100%; border-collapse: collapse; font-size: .88rem; }
.tfa-table th { padding: 11px 14px; text-align: left; border-bottom: 1px solid var(--tfa-divider); background: rgba(128,128,128,.08); color: var(--tfa-muted); font-size: .7rem; font-weight: 700; line-height: 1.25; letter-spacing: .06em; text-transform: uppercase; }
.tfa-table td { padding: 12px 14px; border-bottom: 1px solid var(--tfa-divider); color: var(--tfa-fg); vertical-align: top; }
.tfa-table tbody tr:last-child td { border-bottom: 0; }
.tfa-table tbody tr:hover { background: rgba(128,128,128,.05); }
.tfa-cell { display: flex; flex-direction: column; gap: 3px; min-width: 0; overflow-wrap: anywhere; }
.tfa-strong { font-weight: 600; overflow-wrap: anywhere; }
.tfa-mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .82rem; overflow-wrap: anywhere; }
.tfa-muted { color: var(--tfa-muted); }
.tfa-meta { display: block; color: var(--tfa-muted); font-size: .76rem; line-height: 1.35; overflow-wrap: anywhere; }
.tfa-nowrap { white-space: nowrap; }
.tfa-badge { display: inline-flex; align-items: center; gap: 6px; padding: 3px 9px; border: 1px solid var(--tfa-divider); border-radius: 999px; background: rgba(128,128,128,.10); color: var(--tfa-fg); font-size: .78rem; font-weight: 600; line-height: 1.3; white-space: nowrap; }
.tfa-badge::before { content: ""; width: 7px; height: 7px; border-radius: 50%; background: var(--tfa-muted); flex: 0 0 auto; }
.tfa-badge.running { border-color: color-mix(in srgb, var(--tfa-primary) 55%, transparent); background: color-mix(in srgb, var(--tfa-primary) 14%, transparent); }
.tfa-badge.running::before { background: var(--tfa-primary); }
.tfa-badge.starting { border-color: color-mix(in srgb, var(--tfa-warning) 55%, transparent); background: color-mix(in srgb, var(--tfa-warning) 14%, transparent); }
.tfa-badge.starting::before { background: var(--tfa-warning); }
.tfa-badge.finished { border-color: color-mix(in srgb, var(--tfa-success) 55%, transparent); background: color-mix(in srgb, var(--tfa-success) 14%, transparent); }
.tfa-badge.finished::before { background: var(--tfa-success); }
.tfa-badge.failed { border-color: color-mix(in srgb, var(--tfa-error) 55%, transparent); background: color-mix(in srgb, var(--tfa-error) 12%, transparent); }
.tfa-badge.failed::before { background: var(--tfa-error); }
.tfa-state-cell { padding: 34px 20px !important; text-align: center !important; }
.tfa-empty { display: flex; flex-direction: column; align-items: center; gap: 6px; color: var(--tfa-muted); }
.tfa-empty-title { margin: 0; color: var(--tfa-fg); font-size: .98rem; font-weight: 600; }
.tfa-empty p { margin: 0; max-width: 50ch; line-height: 1.45; }
.tfa-card-foot { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; padding: 10px 14px; border-top: 1px solid var(--tfa-divider); }
.tfa-card-foot .tfa-btn[hidden] { display: none; }
.tfa-events-status { color: var(--tfa-muted); font-size: .8rem; line-height: 1.35; }
.tfa-histogram { padding: 14px; }
.tfa-histogram-head { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 10px; margin: 0 0 8px; }
.tfa-histogram-title { margin: 0; color: var(--tfa-fg); font-size: .92rem; font-weight: 600; }
.tfa-histogram-stats { display: flex; flex-wrap: wrap; gap: 8px 18px; margin: 0 0 12px; padding: 0; }
.tfa-histogram-stat { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.tfa-histogram-stat dt { margin: 0; color: var(--tfa-muted); font-size: .66rem; font-weight: 700; letter-spacing: .06em; text-transform: uppercase; }
.tfa-histogram-stat dd { margin: 0; color: var(--tfa-fg); font-size: 1rem; font-weight: 600; overflow-wrap: anywhere; }
.tfa-bars { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 8px; }
.tfa-bar-row { display: grid; grid-template-columns: minmax(78px, 140px) minmax(0, 1fr) auto; align-items: center; gap: 10px; font-size: .8rem; min-width: 0; }
.tfa-bar-label { color: var(--tfa-muted); line-height: 1.3; overflow-wrap: anywhere; }
.tfa-bar-track { display: block; height: 14px; border-radius: 999px; background: rgba(128,128,128,.16); overflow: hidden; }
.tfa-bar-fill { display: block; height: 100%; min-width: 0; border-radius: 999px; background: var(--tfa-primary); transition: width .2s ease; }
.tfa-bar-count { min-width: 2ch; color: var(--tfa-fg); font-weight: 600; font-variant-numeric: tabular-nums; text-align: right; }
.tfa-sr-only { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0; }
@media (max-width: 1100px) {
  .tfa-wrap { padding: 12px 12px 40px; }
  .tfa-table thead { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0; }
  .tfa-table, .tfa-table tbody, .tfa-table tr { display: block; width: 100%; }
  .tfa-table tbody tr { padding: 12px 14px; border-bottom: 1px solid var(--tfa-divider); }
  .tfa-table tbody tr:last-child { border-bottom: 0; }
  .tfa-table td { display: flex; align-items: flex-start; justify-content: space-between; gap: 16px; padding: 6px 0; border: 0; text-align: right; }
  .tfa-table td[data-label]::before { content: attr(data-label); flex: 0 0 96px; padding-top: 2px; color: var(--tfa-muted); font-size: .68rem; font-weight: 700; letter-spacing: .06em; line-height: 1.35; text-align: left; text-transform: uppercase; }
  .tfa-cell { flex: 1 1 auto; align-items: flex-end; text-align: right; }
  .tfa-table td.tfa-state-cell { display: block; padding: 30px 12px !important; text-align: center !important; }
  .tfa-table td.tfa-state-cell::before { display: none; }
}
@media (max-width: 600px) {
  .tfa-head { margin-bottom: 16px; }
  .tfa-control-row { width: 100%; }
  .tfa-control-row .tfa-btn.primary { flex: 1 1 auto; }
  .tfa-btn { min-height: 40px; }
  .tfa-btn.small { min-height: 36px; }
  .tfa-cards { grid-template-columns: repeat(auto-fit, minmax(135px, 1fr)); }
  .tfa-bar-row { grid-template-columns: minmax(70px, 96px) minmax(0, 1fr) auto; gap: 8px; }
  .tfa-table td[data-label]::before { flex-basis: 82px; }
}
@media (prefers-reduced-motion: reduce) {
  .tfa-wrap *, .tfa-wrap *::before, .tfa-wrap *::after {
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

    const wrap = el('div', 'tfa-wrap');
    wrap.setAttribute('data-tfa-page', '1');
    view.appendChild(wrap);

    const header = el('header', 'tfa-head');
    const titleBlock = el('div', 'tfa-titleblock');
    titleBlock.appendChild(el('h1', 'tfa-title', 'Analytics'));
    titleBlock.appendChild(el('p', 'tfa-sub', 'Read-only server telemetry and transcode activity.'));
    const note = el('p', 'tfa-note');
    note.setAttribute('role', 'note');
    note.setAttribute('data-tfa-in-memory', '1');
    note.appendChild(warningIcon());
    note.appendChild(el('span', '', 'Telemetry is kept in memory and resets when the server restarts.'));
    titleBlock.appendChild(note);
    header.appendChild(titleBlock);

    const controls = el('div', 'tfa-controls');
    const controlRow = el('div', 'tfa-control-row');

    const autoLabel = el('label', 'tfa-check');
    autoLabel.htmlFor = 'tfa-auto-refresh';
    const autoToggle = document.createElement('input');
    autoToggle.type = 'checkbox';
    autoToggle.id = 'tfa-auto-refresh';
    autoToggle.setAttribute('data-tfa-auto-refresh', '1');
    autoLabel.append(autoToggle, el('span', '', 'Auto-refresh'));

    const intervalLabel = el('label', 'tfa-sr-only', 'Auto-refresh interval');
    intervalLabel.htmlFor = 'tfa-auto-interval';
    const intervalSelect = el('select', 'tfa-select');
    intervalSelect.id = 'tfa-auto-interval';
    intervalSelect.setAttribute('data-tfa-auto-interval', '1');
    [['5', 'Every 5 s'], ['10', 'Every 10 s'], ['30', 'Every 30 s']].forEach(([value, label]) => {
        const option = el('option', '', label);
        option.value = value;
        if (value === '10') option.selected = true;
        intervalSelect.appendChild(option);
    });

    const refreshBtn = el('button', 'tfa-btn primary');
    refreshBtn.type = 'button';
    refreshBtn.setAttribute('data-tfa-action', 'refresh');
    refreshBtn.append(refreshIcon(), el('span', '', 'Refresh'));

    controlRow.append(autoLabel, intervalLabel, intervalSelect, refreshBtn);
    controls.appendChild(controlRow);
    const autoStatus = el('p', 'tfa-auto-status', 'Auto-refresh off');
    autoStatus.setAttribute('data-tfa-auto-status', '1');
    autoStatus.setAttribute('role', 'status');
    autoStatus.setAttribute('aria-live', 'polite');
    controls.appendChild(autoStatus);
    const updatedLine = el('p', 'tfa-updated');
    updatedLine.append(document.createTextNode('Last updated: '));
    const updatedValue = el('span', '', 'Never');
    updatedValue.setAttribute('data-tfa-updated', '1');
    updatedLine.appendChild(updatedValue);
    controls.appendChild(updatedLine);
    header.appendChild(controls);
    wrap.appendChild(header);

    const forbiddenBox = el('div', 'tfa-error');
    forbiddenBox.setAttribute('data-tfa-forbidden', '1');
    forbiddenBox.setAttribute('role', 'alert');
    forbiddenBox.hidden = true;
    wrap.appendChild(forbiddenBox);

    const signInBox = el('div', 'tfa-state-card');
    signInBox.setAttribute('data-tfa-state', 'sign-in');
    signInBox.hidden = true;
    signInBox.appendChild(el('h2', '', 'Sign in to view analytics'));
    signInBox.appendChild(el('p', '', 'No signed-in session was found. Sign in to the web client first.'));
    wrap.appendChild(signInBox);

    const content = el('div', 'tfa-content');
    content.setAttribute('data-tfa-content', '1');
    wrap.appendChild(content);

    // --- sections and shared builders ---

    const errorBoxes = {};
    function makeErrorBox(section) {
        const box = el('div', 'tfa-error');
        box.setAttribute('data-tfa-error', section);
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
        box.appendChild(el('p', 'tfa-error-text', errorMessage(err)));
        const retry = el('button', 'tfa-btn small', 'Retry');
        retry.type = 'button';
        retry.setAttribute('data-tfa-retry', section);
        retry.addEventListener('click', () => {
            if (section === 'overview') loadSummary();
            else if (section === 'workers') loadWorkers();
            else if (section === 'jobs') loadJobs();
            else if (section === 'events') retryEvents();
            else if (section === 'histogram') loadHistogram();
        });
        box.appendChild(retry);
        box.hidden = false;
    }

    function cell(label, ...nodes) {
        const td = document.createElement('td');
        td.setAttribute('data-label', label);
        const holder = el('div', 'tfa-cell');
        nodes.forEach((node) => holder.appendChild(node));
        td.appendChild(holder);
        return td;
    }

    function stateCell(colSpan, title, hint) {
        const tr = document.createElement('tr');
        const td = el('td', 'tfa-state-cell');
        td.colSpan = colSpan;
        const empty = el('div', 'tfa-empty');
        if (title) empty.appendChild(el('p', 'tfa-empty-title', title));
        if (hint) empty.appendChild(el('p', '', hint));
        td.appendChild(empty);
        tr.appendChild(td);
        return tr;
    }

    // Overview
    const overviewSection = el('section', 'tfa-section');
    overviewSection.setAttribute('data-tfa-section', 'overview');
    overviewSection.setAttribute('aria-labelledby', 'tfa-overview-title');
    const overviewHead = el('div', 'tfa-section-head');
    const overviewTitle = el('h2', '', 'Overview');
    overviewTitle.id = 'tfa-overview-title';
    overviewHead.appendChild(overviewTitle);
    overviewSection.appendChild(overviewHead);
    overviewSection.appendChild(makeErrorBox('overview'));
    const overviewList = el('dl', 'tfa-cards');
    overviewList.setAttribute('data-tfa-overview', '1');
    const overviewMetrics = {};
    const overviewDefs = [
        ['running-jobs', 'Running jobs'],
        ['queued-jobs', 'Queued jobs'],
        ['owners', 'Owners'],
        ['workers', 'Workers'],
        ['invalid', 'Telemetry invalid'],
        ['ring-capacity', 'Ring capacity'],
        ['ring-retained', 'Ring retained'],
        ['ring-freshness', 'Ring freshness'],
    ];
    overviewDefs.forEach(([key, label]) => {
        const card = el('div', 'tfa-metric-card');
        card.appendChild(el('dt', '', label));
        const dd = el('dd', '', '—');
        dd.setAttribute('data-tfa-metric', key);
        card.appendChild(dd);
        overviewList.appendChild(card);
        overviewMetrics[key] = dd;
    });
    overviewSection.appendChild(overviewList);
    content.appendChild(overviewSection);

    // Workers
    const workersSection = el('section', 'tfa-section');
    workersSection.setAttribute('data-tfa-section', 'workers');
    workersSection.setAttribute('aria-labelledby', 'tfa-workers-title');
    const workersTitle = el('h2', '', 'Workers');
    workersTitle.id = 'tfa-workers-title';
    workersSection.appendChild(workersTitle);
    workersSection.appendChild(makeErrorBox('workers'));
    const workersCard = el('div', 'tfa-card');
    const workersWrap = el('div', 'tfa-table-wrap');
    const workersTable = el('table', 'tfa-table');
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
    workersBody.setAttribute('data-tfa-workers-body', '1');
    workersTable.appendChild(workersBody);
    workersWrap.appendChild(workersTable);
    workersCard.appendChild(workersWrap);
    workersSection.appendChild(workersCard);
    content.appendChild(workersSection);

    // Jobs
    const jobsSection = el('section', 'tfa-section');
    jobsSection.setAttribute('data-tfa-section', 'jobs');
    jobsSection.setAttribute('aria-labelledby', 'tfa-jobs-title');
    const jobsTitle = el('h2', '', 'Jobs');
    jobsTitle.id = 'tfa-jobs-title';
    jobsSection.appendChild(jobsTitle);
    jobsSection.appendChild(makeErrorBox('jobs'));

    const jobStats = el('dl', 'tfa-stats');
    jobStats.setAttribute('data-tfa-job-stats', '1');
    const jobStatMetrics = {};
    [
        ['running', 'Running'],
        ['starting', 'Starting'],
        ['queued', 'Queued'],
        ['finished-held', 'Finished held'],
        ['owners', 'Owners'],
        ['max-per-user', 'Max per user'],
    ].forEach(([key, label]) => {
        const stat = el('div', 'tfa-stat');
        stat.appendChild(el('dt', '', label));
        const dd = el('dd', '', '—');
        dd.setAttribute('data-tfa-job-summary', key);
        stat.appendChild(dd);
        jobStats.appendChild(stat);
        jobStatMetrics[key] = dd;
    });
    jobsSection.appendChild(jobStats);

    const truncatedBox = el('div', 'tfa-callout warning');
    truncatedBox.setAttribute('data-tfa-truncated', '1');
    truncatedBox.setAttribute('role', 'status');
    truncatedBox.hidden = true;
    truncatedBox.appendChild(warningIcon());
    truncatedBox.appendChild(el('span', '', 'The job or owner list was truncated to the server query limit.'));
    jobsSection.appendChild(truncatedBox);

    const jobsCard = el('div', 'tfa-card');
    const jobsWrap = el('div', 'tfa-table-wrap');
    const jobsTable = el('table', 'tfa-table');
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
    jobsBody.setAttribute('data-tfa-jobs-body', '1');
    jobsTable.appendChild(jobsBody);
    jobsWrap.appendChild(jobsTable);
    jobsCard.appendChild(jobsWrap);
    jobsSection.appendChild(jobsCard);

    const ownersHeading = el('h3', '', 'Owner quotas');
    ownersHeading.id = 'tfa-owners-title';
    jobsSection.appendChild(ownersHeading);
    const ownersCard = el('div', 'tfa-card');
    const ownersWrap = el('div', 'tfa-table-wrap');
    const ownersTable = el('table', 'tfa-table');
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
    ownersBody.setAttribute('data-tfa-owners-body', '1');
    ownersTable.appendChild(ownersBody);
    ownersWrap.appendChild(ownersTable);
    ownersCard.appendChild(ownersWrap);
    jobsSection.appendChild(ownersCard);
    content.appendChild(jobsSection);

    // Analytics (events + histogram)
    const analyticsSection = el('section', 'tfa-section');
    analyticsSection.setAttribute('data-tfa-section', 'analytics');
    analyticsSection.setAttribute('aria-labelledby', 'tfa-analytics-title');
    const analyticsTitle = el('h2', '', 'Analytics');
    analyticsTitle.id = 'tfa-analytics-title';
    analyticsSection.appendChild(analyticsTitle);

    const eventsSub = el('div', 'tfa-subsection');
    eventsSub.setAttribute('data-tfa-subsection', 'events');
    const eventsHead = el('div', 'tfa-subhead');
    const eventsTitle = el('h3', '', 'Events');
    eventsTitle.id = 'tfa-events-title';
    eventsHead.appendChild(eventsTitle);
    const filterWrap = el('div', 'tfa-filter');
    const filterLabel = el('label', '', 'Event type');
    filterLabel.htmlFor = 'tfa-event-filter';
    const filterSelect = el('select', 'tfa-select');
    filterSelect.id = 'tfa-event-filter';
    filterSelect.setAttribute('data-tfa-event-filter', '1');
    const allOption = el('option', '', 'All events');
    allOption.value = '';
    filterSelect.appendChild(allOption);
    filterWrap.append(filterLabel, filterSelect);
    eventsHead.appendChild(filterWrap);
    eventsSub.appendChild(eventsHead);
    eventsSub.appendChild(makeErrorBox('events'));

    const eventsCard = el('div', 'tfa-card');
    const eventsWrap = el('div', 'tfa-table-wrap');
    const eventsTable = el('table', 'tfa-table');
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
    eventsBody.setAttribute('data-tfa-events-body', '1');
    eventsTable.appendChild(eventsBody);
    eventsWrap.appendChild(eventsTable);
    eventsCard.appendChild(eventsWrap);
    const eventsFoot = el('div', 'tfa-card-foot');
    const loadMoreBtn = el('button', 'tfa-btn small', 'Load more');
    loadMoreBtn.type = 'button';
    loadMoreBtn.setAttribute('data-tfa-action', 'load-more');
    loadMoreBtn.hidden = true;
    const eventsStatus = el('span', 'tfa-events-status', '');
    eventsStatus.setAttribute('data-tfa-events-status', '1');
    eventsStatus.setAttribute('role', 'status');
    eventsStatus.setAttribute('aria-live', 'polite');
    eventsFoot.append(loadMoreBtn, eventsStatus);
    eventsCard.appendChild(eventsFoot);
    eventsSub.appendChild(eventsCard);
    analyticsSection.appendChild(eventsSub);

    const histSub = el('div', 'tfa-subsection');
    histSub.setAttribute('data-tfa-subsection', 'histogram');
    const histTitle = el('h3', '', 'Job wait time');
    histTitle.id = 'tfa-histogram-title';
    histSub.appendChild(histTitle);
    histSub.appendChild(makeErrorBox('histogram'));
    const histCard = el('div', 'tfa-card tfa-histogram');
    histCard.setAttribute('data-tfa-histogram', '1');
    histSub.appendChild(histCard);
    analyticsSection.appendChild(histSub);
    content.appendChild(analyticsSection);

    // --- state ---

    const state = {
        summary: { status: 'idle', data: null, error: null },
        workers: { status: 'idle', data: null, error: null },
        jobs: { status: 'idle', data: null, error: null },
        histogram: { status: 'idle', data: null, error: null },
        events: { status: 'idle', items: [], nextCursor: null, error: null, loadingMore: false, filter: '' },
        refreshing: false,
        lastUpdated: null,
    };
    let eventsSeq = 0;
    let cleaned = false;
    let autoTimer = null;
    const noToken = !sessionToken();

    function updateGlobalErrors() {
        const errs = [state.summary.error, state.workers.error, state.jobs.error, state.events.error, state.histogram.error];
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
            tr.setAttribute('data-tfa-worker', worker.id || '');
            const id = el('span', 'tfa-mono tfa-strong', textOrDash(worker.id));
            const kindText = textOrDash(worker.kind || 'unknown');
            const kind = el('span', 'tfa-badge' + (worker.kind === 'local' ? ' running' : (worker.kind === 'remote' ? ' starting' : '')), kindText);
            const capacity = worker.capacity || {};
            const used = worker.used || {};
            const reserved = worker.reserved || {};
            const res = (r) => 'CPU ' + formatNumber(r.cpu || 0) + ' · GPU ' + formatNumber(r.gpu || 0);
            tr.append(
                cell('Worker', id),
                cell('Kind', kind),
                cell('Capacity', el('span', 'tfa-nowrap', res(capacity))),
                cell('Used', el('span', 'tfa-nowrap', res(used))),
                cell('Reserved', el('span', 'tfa-nowrap', res(reserved))),
                cell('Running jobs', el('span', 'tfa-strong', formatNumber(worker.running_jobs || 0))),
                cell('Finished jobs', el('span', 'tfa-strong', formatNumber(worker.finished_jobs || 0))),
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
        const nodes = [el('span', 'tfa-strong', textOrDash(name || id))];
        if (name && id) nodes.push(el('span', 'tfa-meta', id));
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
            tr.setAttribute('data-tfa-job-key', job.key || '');
            const stateName = textOrDash(job.state || 'unknown');
            let badgeClass = 'tfa-badge';
            if (stateName === 'running') badgeClass += ' running';
            else if (stateName === 'starting') badgeClass += ' starting';
            else if (stateName === 'finished') badgeClass += ' finished';
            else if (stateName === 'failed') badgeClass += ' failed';
            const ownerNodes = identityNodes(job.owner_name, job.owner);
            ownerNodes.push(el('span', 'tfa-meta', 'Job ' + textOrDash(job.key)));
            const itemNodes = identityNodes(job.item_name, job.item_id);
            const modeNodes = [];
            const mode = transcodeMode(job);
            if (mode) modeNodes.push(el('span', 'tfa-strong', mode));
            if (job.video_codec || job.audio_codec) {
                modeNodes.push(el('span', 'tfa-meta', 'video ' + textOrDash(job.video_codec) + ' · audio ' + textOrDash(job.audio_codec)));
            }
            const reasons = Array.isArray(job.transcode_reasons) ? job.transcode_reasons.filter(Boolean).map(humanizeReason) : [];
            if (reasons.length) modeNodes.push(el('span', 'tfa-meta', reasons.join(', ')));
            if (modeNodes.length === 0) modeNodes.push(el('span', 'tfa-muted', '—'));
            tr.append(
                cell('Owner', ...ownerNodes),
                cell('Item', ...itemNodes),
                cell('Mode', ...modeNodes),
                cell('Worker', el('span', 'tfa-mono', textOrDash(job.worker_id))),
                cell('State', el('span', badgeClass, stateName)),
                cell('Wait', el('span', 'tfa-nowrap', formatMs(job.wait_ms))),
                cell('Run', el('span', 'tfa-nowrap', job.run_ms === null || job.run_ms === undefined ? '—' : formatMs(job.run_ms))),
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
            tr.setAttribute('data-tfa-owner', owner.owner || '');
            const quota = owner.quota === null || owner.quota === undefined ? 'Unlimited' : formatNumber(owner.quota);
            tr.append(
                cell('Owner', ...identityNodes(owner.owner_name, owner.owner)),
                cell('Active', el('span', 'tfa-strong', formatNumber(owner.active || 0))),
                cell('Queued', el('span', 'tfa-strong', formatNumber(owner.queued || 0))),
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
            tr.setAttribute('data-tfa-event-seq', ev.seq === undefined || ev.seq === null ? '' : String(ev.seq));
            tr.setAttribute('data-tfa-event-name', ev.name || '');
            const resultNodes = [];
            if (ev.result) resultNodes.push(el('span', 'tfa-badge', ev.result));
            if (ev.reason) resultNodes.push(el('span', 'tfa-meta', ev.reason));
            if (resultNodes.length === 0) resultNodes.push(el('span', 'tfa-muted', '—'));
            const when = document.createElement('td');
            when.setAttribute('data-label', 'Time');
            const whenCell = el('div', 'tfa-cell');
            whenCell.appendChild(timeEl(ev.at));
            if (ev.seq !== undefined && ev.seq !== null) whenCell.appendChild(el('span', 'tfa-meta', '#' + ev.seq));
            when.appendChild(whenCell);
            const eventNodes = [el('span', 'tfa-strong', formatEventTitle(ev.name))];
            const eventMeta = [ev.name, ev.description].filter(Boolean).join(' — ');
            if (eventMeta) eventNodes.push(el('span', 'tfa-meta', eventMeta));
            const nameCell = cell('Event', ...eventNodes);
            const ownerCell = cell('Owner', ...identityNodes(ev.owner_name, ev.owner));
            const itemCell = cell('Item', ...identityNodes(ev.item_name, ev.item_id));
            const workerCell = cell('Worker', el('span', 'tfa-mono', textOrDash(ev.worker)));
            const resultCell = cell('Result / reason', ...resultNodes);
            const durationCell = cell('Duration', el('span', 'tfa-nowrap', formatMs(ev.duration_ms)));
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
            histCard.appendChild(el('p', 'tfa-muted', 'Loading job wait time…'));
            return;
        }
        if (state.histogram.status === 'error') {
            histCard.appendChild(el('p', 'tfa-muted', 'Wait-time data unavailable.'));
            return;
        }
        const hist = state.histogram.data || {};
        const unit = hist.unit || 'ms';
        const count = Number(hist.count || 0);
        const sum = Number(hist.sum || 0);
        const head = el('div', 'tfa-histogram-head');
        head.appendChild(el('p', 'tfa-histogram-title', 'Admission wait distribution (' + WAIT_METRIC + ')'));
        histCard.appendChild(head);
        const stats = el('dl', 'tfa-histogram-stats');
        const countStat = el('div', 'tfa-histogram-stat');
        countStat.appendChild(el('dt', '', 'Samples'));
        const countValue = el('dd', '', formatNumber(count));
        countValue.setAttribute('data-tfa-histogram-count', '1');
        countStat.appendChild(countValue);
        const sumStat = el('div', 'tfa-histogram-stat');
        sumStat.appendChild(el('dt', '', 'Total wait'));
        const sumValue = el('dd', '', formatMs(sum));
        sumValue.setAttribute('data-tfa-histogram-sum', '1');
        sumStat.appendChild(sumValue);
        stats.append(countStat, sumStat);
        histCard.appendChild(stats);

        if (count === 0) {
            const empty = el('div', 'tfa-empty');
            empty.appendChild(el('p', 'tfa-empty-title', 'No wait-time samples recorded yet'));
            empty.appendChild(el('p', '', 'Admission wait samples appear here after transcode jobs are queued.'));
            histCard.appendChild(empty);
            return;
        }
        const rows = bucketRows(hist);
        const max = rows.reduce((m, row) => Math.max(m, row.count), 0);
        const list = el('ol', 'tfa-bars');
        list.setAttribute('aria-label', 'Admission wait buckets');
        rows.forEach((row, index) => {
            const li = el('li', 'tfa-bar-row');
            li.setAttribute('data-tfa-bucket', String(index));
            li.setAttribute('aria-label', row.label + ': ' + row.count + (row.count === 1 ? ' sample' : ' samples'));
            const label = el('span', 'tfa-bar-label', row.label);
            const track = el('span', 'tfa-bar-track');
            track.setAttribute('aria-hidden', 'true');
            const fill = el('span', 'tfa-bar-fill');
            fill.style.width = (max > 0 ? Math.round((row.count / max) * 100) : 0) + '%';
            track.appendChild(fill);
            const countSpan = el('span', 'tfa-bar-count', formatNumber(row.count));
            countSpan.setAttribute('data-tfa-bucket-count', '1');
            li.append(label, track, countSpan);
            list.appendChild(li);
        });
        histCard.appendChild(list);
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
        if (!view.isConnected || hash.indexOf('configurationpage?name=tinyfin-analytics') === -1) cleanup();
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
    renderLastUpdated();
    refreshAll();
    return cleanup;
}

export default function TinyfinAnalyticsPage(view) {
    if (activeCleanup) {
        try { activeCleanup(); } catch (err) { /* ignore stale cleanup */ }
    }
    activeCleanup = buildPage(view);
}
