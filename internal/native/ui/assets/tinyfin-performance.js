// Performance page (docs/24-telemetry-analytics.md, docs/17-native-api.md).
// Loaded by jellyfin-web's configuration-page mechanism as the controller of
// tinyfin-performance. Read-only: it reads the session token the web client
// already stored in localStorage and queries the admin /v1 bandwidth, devices
// and alerts routes with the MediaBrowser Authorization header. Plain DOM and
// CSS with the Jellyfin theme variables; no chart library.

const TOKEN_KEY = 'jellyfin_credentials';
const STYLE_ID = 'tinyfin-performance-style';
const SVG_NS = 'http://www.w3.org/2000/svg';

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
        console.error('tinyfin-performance: request failed', path, err);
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
    return svgIcon('M17.65 6.35A7.95 7.95 0 0 0 12 4a8 8 0 1 0 7.73 10h-2.08A6 6 0 1 1 12 6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z', 'tfp-icon');
}

function warningIcon() {
    return svgIcon('M1 21h22L12 2 1 21zm12-3h-2v-2h2v2zm0-4h-2v-4h2v4z', 'tfp-icon');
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
    if (!d) return el('span', 'tfp-muted', '—');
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

function formatBytes(value) {
    if (value === undefined || value === null || value === '') return '—';
    const n = Number(value);
    if (!isFinite(n)) return String(value);
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
    let size = Math.abs(n);
    let idx = 0;
    while (size >= 1024 && idx < units.length - 1) {
        size /= 1024;
        idx += 1;
    }
    const shown = idx === 0 ? String(Math.round(size)) : String(Math.round(size * 100) / 100);
    return (n < 0 ? '-' : '') + shown + ' ' + units[idx];
}

function formatBitrate(value) {
    if (value === undefined || value === null || value === '') return '—';
    const n = Number(value);
    if (!isFinite(n)) return String(value);
    const abs = Math.abs(n);
    if (abs >= 1e9) return (n / 1e9).toFixed(2) + ' Gbps';
    if (abs >= 1e6) return (n / 1e6).toFixed(2) + ' Mbps';
    if (abs >= 1e3) return (n / 1e3).toFixed(1) + ' kbps';
    return formatNumber(n) + ' bps';
}

function formatPercent(value) {
    if (value === undefined || value === null || value === '') return '—';
    const n = Number(value);
    if (!isFinite(n)) return String(value);
    return formatNumber(n) + ' %';
}

function textOrDash(value) {
    if (value === undefined || value === null) return '—';
    const text = String(value);
    return text ? text : '—';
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
.tfp-wrap {
  --tfp-primary: var(--jf-palette-primary-main, #00a4dc);
  --tfp-on-primary: var(--jf-palette-primary-contrastText, rgba(0,0,0,.87));
  --tfp-bg: var(--jf-palette-background-paper, #202020);
  --tfp-fg: var(--jf-palette-text-primary, #fff);
  --tfp-muted: var(--jf-palette-text-secondary, rgba(255,255,255,.7));
  --tfp-divider: var(--jf-palette-divider, rgba(255,255,255,.12));
  --tfp-error: var(--jf-palette-error-main, #c62828);
  --tfp-warning: var(--jf-palette-warning-main, #ffa726);
  --tfp-success: var(--jf-palette-success-main, #66bb6a);
  box-sizing: border-box;
  width: 100%;
  max-width: 1400px;
  padding: 14px 16px 56px;
  color: var(--tfp-fg);
  font-family: inherit;
}
.tfp-wrap *, .tfp-wrap *::before, .tfp-wrap *::after { box-sizing: border-box; }
.tfp-head { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 16px; margin: 0 0 20px; }
.tfp-titleblock { min-width: 0; flex: 1 1 320px; }
.tfp-title { margin: 0; color: var(--tfp-fg); font-size: clamp(1.55rem, 2.2vw, 1.8rem); font-weight: 400; line-height: 1.25; letter-spacing: -.01em; }
.tfp-sub { margin: 6px 0 0; max-width: 72ch; color: var(--tfp-muted); font-size: .95rem; line-height: 1.5; }
.tfp-note { display: flex; align-items: flex-start; gap: 8px; margin: 8px 0 0; max-width: 72ch; color: var(--tfp-muted); font-size: .84rem; line-height: 1.45; }
.tfp-note .tfp-icon { flex: 0 0 auto; margin-top: 1px; color: var(--tfp-warning); }
.tfp-controls { flex: 0 1 auto; min-width: 0; }
.tfp-control-row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.tfp-check { display: inline-flex; align-items: center; gap: 7px; min-height: 38px; padding: 0 4px; color: var(--tfp-fg); font-size: .88rem; font-weight: 600; cursor: pointer; }
.tfp-check input { width: 18px; height: 18px; margin: 0; accent-color: var(--tfp-primary); cursor: pointer; }
.tfp-check input:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-select {
  min-height: 38px; padding: 6px 28px 6px 10px;
  border: 1px solid var(--tfp-divider); border-radius: 8px;
  background-color: rgba(128,128,128,.08); color: var(--tfp-fg);
  font: inherit; font-size: .88rem;
}
.tfp-select:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-select:disabled { opacity: .5; cursor: not-allowed; }
.tfp-select option { background: var(--tfp-bg); color: var(--tfp-fg); }
.tfp-auto-status { margin: 6px 0 0; color: var(--tfp-muted); font-size: .78rem; line-height: 1.35; }
.tfp-updated { margin: 4px 0 0; color: var(--tfp-muted); font-size: .78rem; line-height: 1.35; }
.tfp-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  min-height: 38px; padding: 0 14px;
  border: 1px solid var(--tfp-divider); border-radius: 8px;
  background: transparent; color: var(--tfp-fg);
  font: inherit; font-size: .9rem; font-weight: 600; line-height: 1.2; white-space: nowrap;
  cursor: pointer; transition: background .15s ease, border-color .15s ease, filter .15s ease;
}
.tfp-btn:hover { background: rgba(128,128,128,.16); }
.tfp-btn:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-btn:disabled { opacity: .5; cursor: not-allowed; }
.tfp-btn.primary { border-color: var(--tfp-primary); background: var(--tfp-primary); color: var(--tfp-on-primary); }
.tfp-btn.primary:hover { background: var(--tfp-primary); filter: brightness(1.08); }
.tfp-btn.small { min-height: 32px; padding: 0 10px; border-radius: 6px; font-size: .8rem; }
.tfp-icon { flex: 0 0 auto; width: 18px; height: 18px; display: block; }
.tfp-error {
  display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px;
  margin: 0 0 14px; padding: 12px 14px;
  border: 1px solid rgba(198,40,40,.55);
  border-color: color-mix(in srgb, var(--tfp-error) 55%, transparent);
  border-radius: 8px;
  background: rgba(198,40,40,.12);
  background: color-mix(in srgb, var(--tfp-error) 12%, transparent);
  color: var(--tfp-fg); font-size: .9rem; line-height: 1.45;
}
.tfp-error[hidden] { display: none; }
.tfp-error-text { margin: 0; min-width: 0; flex: 1 1 240px; overflow-wrap: anywhere; white-space: pre-wrap; }
.tfp-callout {
  display: flex; align-items: flex-start; gap: 10px;
  margin: 0 0 14px; padding: 12px 13px;
  border: 1px solid var(--tfp-divider); border-radius: 8px;
  background: rgba(128,128,128,.08); color: var(--tfp-fg);
  font-size: .88rem; line-height: 1.45;
}
.tfp-callout[hidden] { display: none; }
.tfp-callout.warning {
  border-color: color-mix(in srgb, var(--tfp-warning) 55%, transparent);
  background: color-mix(in srgb, var(--tfp-warning) 12%, transparent);
}
.tfp-callout .tfp-icon { flex: 0 0 auto; margin-top: 1px; color: var(--tfp-warning); }
.tfp-state-card {
  display: flex; flex-direction: column; align-items: center; gap: 8px;
  margin: 0 0 20px; padding: 36px 20px;
  border: 1px solid var(--tfp-divider); border-radius: 12px; background: var(--tfp-bg);
  text-align: center;
}
.tfp-state-card[hidden] { display: none; }
.tfp-state-card h2 { margin: 0; color: var(--tfp-fg); font-size: 1.1rem; font-weight: 600; }
.tfp-state-card p { margin: 0; max-width: 54ch; color: var(--tfp-muted); font-size: .92rem; line-height: 1.5; }
.tfp-section { margin: 0 0 26px; }
.tfp-section[hidden] { display: none; }
.tfp-section-head { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 10px; margin: 0 0 12px; }
.tfp-section h2 { margin: 0 0 12px; color: var(--tfp-fg); font-size: 1.18rem; font-weight: 600; line-height: 1.3; }
.tfp-section-head h2 { margin: 0; }
.tfp-section h3 { margin: 18px 0 10px; color: var(--tfp-fg); font-size: 1rem; font-weight: 600; line-height: 1.3; }
.tfp-cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(155px, 1fr)); gap: 10px; margin: 0 0 16px; padding: 0; }
.tfp-metric-card { min-width: 0; padding: 11px 13px; border: 1px solid var(--tfp-divider); border-radius: 8px; background: rgba(128,128,128,.06); }
.tfp-metric-card dt { margin: 0; color: var(--tfp-muted); font-size: .69rem; font-weight: 700; letter-spacing: .06em; line-height: 1.3; text-transform: uppercase; }
.tfp-metric-card dd { margin: 5px 0 0; color: var(--tfp-fg); font-size: 1.15rem; font-weight: 600; line-height: 1.25; overflow-wrap: anywhere; }
.tfp-card { border: 1px solid var(--tfp-divider); border-radius: 12px; background: var(--tfp-bg); overflow: hidden; margin: 0 0 14px; }
.tfp-subsection { margin: 0 0 18px; }
.tfp-table-wrap { width: 100%; overflow-x: auto; }
.tfp-table { width: 100%; border-collapse: collapse; font-size: .88rem; }
.tfp-devices-table { table-layout: fixed; }
.tfp-devices-table th:nth-child(1) { width: 24%; }
.tfp-devices-table th:nth-child(2) { width: 15%; }
.tfp-devices-table th:nth-child(3) { width: 15%; }
.tfp-devices-table th:nth-child(4) { width: 21%; }
.tfp-devices-table th:nth-child(5) { width: 15%; }
.tfp-devices-table th:nth-child(6) { width: 10%; }
.tfp-devices-table td { padding: 10px 12px; }
.tfp-devices-table .tfp-meta { font-size: .72rem; line-height: 1.3; }
.tfp-table th { padding: 11px 14px; text-align: left; border-bottom: 1px solid var(--tfp-divider); background: rgba(128,128,128,.08); color: var(--tfp-muted); font-size: .7rem; font-weight: 700; line-height: 1.25; letter-spacing: .06em; text-transform: uppercase; }
.tfp-table td { padding: 12px 14px; border-bottom: 1px solid var(--tfp-divider); color: var(--tfp-fg); vertical-align: top; }
.tfp-table tbody tr:last-child td { border-bottom: 0; }
.tfp-table tbody tr:hover { background: rgba(128,128,128,.05); }
.tfp-cell { display: flex; flex-direction: column; gap: 3px; min-width: 0; overflow-wrap: anywhere; }
.tfp-strong { font-weight: 600; overflow-wrap: anywhere; }
.tfp-mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .82rem; overflow-wrap: anywhere; }
.tfp-muted { color: var(--tfp-muted); }
.tfp-meta { display: block; color: var(--tfp-muted); font-size: .76rem; line-height: 1.35; overflow-wrap: anywhere; }
.tfp-nowrap { white-space: nowrap; }
.tfp-badge { display: inline-flex; align-items: center; gap: 6px; padding: 3px 9px; border: 1px solid var(--tfp-divider); border-radius: 999px; background: rgba(128,128,128,.10); color: var(--tfp-fg); font-size: .78rem; font-weight: 600; line-height: 1.3; white-space: nowrap; }
.tfp-badge::before { content: ""; width: 7px; height: 7px; border-radius: 50%; background: var(--tfp-muted); flex: 0 0 auto; }
.tfp-badge.warning { border-color: color-mix(in srgb, var(--tfp-warning) 55%, transparent); background: color-mix(in srgb, var(--tfp-warning) 14%, transparent); }
.tfp-badge.warning::before { background: var(--tfp-warning); }
.tfp-badge.critical { border-color: color-mix(in srgb, var(--tfp-error) 55%, transparent); background: color-mix(in srgb, var(--tfp-error) 12%, transparent); }
.tfp-badge.critical::before { background: var(--tfp-error); }
.tfp-badge.ok { border-color: color-mix(in srgb, var(--tfp-success) 55%, transparent); background: color-mix(in srgb, var(--tfp-success) 14%, transparent); }
.tfp-badge.ok::before { background: var(--tfp-success); }
.tfp-state-cell { padding: 34px 20px !important; text-align: center !important; }
.tfp-empty { display: flex; flex-direction: column; align-items: center; gap: 6px; color: var(--tfp-muted); }
.tfp-empty-title { margin: 0; color: var(--tfp-fg); font-size: .98rem; font-weight: 600; }
.tfp-empty p { margin: 0; max-width: 50ch; line-height: 1.45; }
.tfp-chart { padding: 12px 14px 6px; }
.tfp-chart svg { display: block; width: 100%; height: auto; max-height: 220px; }
.tfp-chart-bar { fill: var(--tfp-primary); }
.tfp-chart-label { fill: var(--tfp-muted); font-size: 10px; }
.tfp-bars { list-style: none; margin: 0; padding: 12px 14px; display: flex; flex-direction: column; gap: 8px; }
.tfp-bar-row { display: grid; grid-template-columns: minmax(96px, 150px) minmax(0, 1fr) auto; align-items: center; gap: 10px; font-size: .8rem; min-width: 0; }
.tfp-bar-label { color: var(--tfp-muted); line-height: 1.3; overflow-wrap: anywhere; }
.tfp-bar-track { display: block; height: 14px; border-radius: 999px; background: rgba(128,128,128,.16); overflow: hidden; }
.tfp-bar-fill { display: block; height: 100%; min-width: 0; border-radius: 999px; background: var(--tfp-primary); transition: width .2s ease; }
.tfp-bar-count { min-width: 2ch; color: var(--tfp-fg); font-weight: 600; font-variant-numeric: tabular-nums; text-align: right; }
.tfp-alerts { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 10px; }
.tfp-alert { padding: 12px 14px; border: 1px solid var(--tfp-divider); border-radius: 8px; background: rgba(128,128,128,.06); }
.tfp-alert-head { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin: 0 0 4px; }
.tfp-alert-code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .82rem; font-weight: 600; overflow-wrap: anywhere; }
.tfp-alert-msg { margin: 0 0 4px; color: var(--tfp-fg); font-size: .9rem; line-height: 1.45; overflow-wrap: anywhere; }
.tfp-alert-meta { margin: 0; color: var(--tfp-muted); font-size: .8rem; line-height: 1.4; }
.tfp-thresholds { margin: 0 0 12px; color: var(--tfp-muted); font-size: .8rem; line-height: 1.5; overflow-wrap: anywhere; }
.tfp-sr-only { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0; }
@media (max-width: 1100px) {
  .tfp-wrap { padding: 12px 12px 40px; }
  .tfp-table thead { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0; }
  .tfp-table, .tfp-table tbody, .tfp-table tr { display: block; width: 100%; }
  .tfp-table tbody tr { padding: 12px 14px; border-bottom: 1px solid var(--tfp-divider); }
  .tfp-table tbody tr:last-child { border-bottom: 0; }
  .tfp-table td { display: flex; align-items: flex-start; justify-content: space-between; gap: 16px; padding: 6px 0; border: 0; text-align: right; }
  .tfp-table td[data-label]::before { content: attr(data-label); flex: 0 0 96px; padding-top: 2px; color: var(--tfp-muted); font-size: .68rem; font-weight: 700; letter-spacing: .06em; line-height: 1.35; text-align: left; text-transform: uppercase; }
  .tfp-cell { flex: 1 1 auto; align-items: flex-end; text-align: right; }
  .tfp-table td.tfp-state-cell { display: block; padding: 30px 12px !important; text-align: center !important; }
  .tfp-table td.tfp-state-cell::before { display: none; }
}
@media (max-width: 600px) {
  .tfp-head { margin-bottom: 16px; }
  .tfp-control-row { width: 100%; }
  .tfp-control-row .tfp-btn.primary { flex: 1 1 auto; }
  .tfp-btn { min-height: 40px; }
  .tfp-btn.small { min-height: 36px; }
  .tfp-cards { grid-template-columns: repeat(auto-fit, minmax(135px, 1fr)); }
  .tfp-bar-row { grid-template-columns: minmax(80px, 110px) minmax(0, 1fr) auto; gap: 8px; }
  .tfp-table td[data-label]::before { flex-basis: 82px; }
}
@media (prefers-reduced-motion: reduce) {
  .tfp-wrap *, .tfp-wrap *::before, .tfp-wrap *::after {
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

    const wrap = el('div', 'tfp-wrap');
    wrap.setAttribute('data-tfp-page', '1');
    view.appendChild(wrap);

    const header = el('header', 'tfp-head');
    const titleBlock = el('div', 'tfp-titleblock');
    titleBlock.appendChild(el('h1', 'tfp-title', 'Performance'));
    titleBlock.appendChild(el('p', 'tfp-sub', 'Live bandwidth, device health, codec hotspots and read-only alerts.'));
    const note = el('p', 'tfp-note');
    note.setAttribute('role', 'note');
    note.setAttribute('data-tfp-in-memory', '1');
    note.appendChild(warningIcon());
    note.appendChild(el('span', '', 'Live bandwidth, device health signals and alerts are kept in memory and reset when the server restarts.'));
    titleBlock.appendChild(note);
    header.appendChild(titleBlock);

    const controls = el('div', 'tfp-controls');
    const controlRow = el('div', 'tfp-control-row');
    const autoLabel = el('label', 'tfp-check');
    autoLabel.htmlFor = 'tfp-auto-refresh';
    const autoToggle = document.createElement('input');
    autoToggle.type = 'checkbox';
    autoToggle.id = 'tfp-auto-refresh';
    autoToggle.setAttribute('data-tfp-auto-refresh', '1');
    autoLabel.append(autoToggle, el('span', '', 'Auto-refresh'));

    const intervalLabel = el('label', 'tfp-sr-only', 'Auto-refresh interval');
    intervalLabel.htmlFor = 'tfp-auto-interval';
    const intervalSelect = el('select', 'tfp-select');
    intervalSelect.id = 'tfp-auto-interval';
    intervalSelect.setAttribute('data-tfp-auto-interval', '1');
    [['5', 'Every 5 s'], ['10', 'Every 10 s'], ['30', 'Every 30 s']].forEach(([value, label]) => {
        const option = el('option', '', label);
        option.value = value;
        if (value === '10') option.selected = true;
        intervalSelect.appendChild(option);
    });

    const refreshBtn = el('button', 'tfp-btn primary');
    refreshBtn.type = 'button';
    refreshBtn.setAttribute('data-tfp-action', 'refresh');
    refreshBtn.append(refreshIcon(), el('span', '', 'Refresh'));
    controlRow.append(autoLabel, intervalLabel, intervalSelect, refreshBtn);
    controls.appendChild(controlRow);
    const autoStatus = el('p', 'tfp-auto-status', 'Auto-refresh off');
    autoStatus.setAttribute('data-tfp-auto-status', '1');
    autoStatus.setAttribute('role', 'status');
    autoStatus.setAttribute('aria-live', 'polite');
    controls.appendChild(autoStatus);
    const updatedLine = el('p', 'tfp-updated');
    updatedLine.append(document.createTextNode('Last updated: '));
    const updatedValue = el('span', '', 'Never');
    updatedValue.setAttribute('data-tfp-updated', '1');
    updatedLine.appendChild(updatedValue);
    controls.appendChild(updatedLine);
    header.appendChild(controls);
    wrap.appendChild(header);

    const forbiddenBox = el('div', 'tfp-error');
    forbiddenBox.setAttribute('data-tfp-forbidden', '1');
    forbiddenBox.setAttribute('role', 'alert');
    forbiddenBox.hidden = true;
    wrap.appendChild(forbiddenBox);

    const signInBox = el('div', 'tfp-state-card');
    signInBox.setAttribute('data-tfp-state', 'sign-in');
    signInBox.hidden = true;
    signInBox.appendChild(el('h2', '', 'Sign in to view performance analytics'));
    signInBox.appendChild(el('p', '', 'No signed-in session was found. Sign in to the web client first.'));
    wrap.appendChild(signInBox);

    const content = el('div', 'tfp-content');
    content.setAttribute('data-tfp-content', '1');
    wrap.appendChild(content);

    const errorBoxes = {};
    function makeErrorBox(section) {
        const box = el('div', 'tfp-error');
        box.setAttribute('data-tfp-error', section);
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
        box.appendChild(el('p', 'tfp-error-text', errorMessage(err)));
        const retry = el('button', 'tfp-btn small', 'Retry');
        retry.type = 'button';
        retry.setAttribute('data-tfp-retry', section);
        retry.addEventListener('click', () => {
            if (section === 'bandwidth') loadBandwidth();
            else if (section === 'devices') loadDevices();
            else if (section === 'alerts') loadAlerts();
        });
        box.appendChild(retry);
        box.hidden = false;
    }
    function cell(label, ...nodes) {
        const td = document.createElement('td');
        td.setAttribute('data-label', label);
        const holder = el('div', 'tfp-cell');
        nodes.forEach((node) => holder.appendChild(node));
        td.appendChild(holder);
        return td;
    }
    function stateCell(colSpan, title, hint) {
        const tr = document.createElement('tr');
        const td = el('td', 'tfp-state-cell');
        td.colSpan = colSpan;
        const empty = el('div', 'tfp-empty');
        if (title) empty.appendChild(el('p', 'tfp-empty-title', title));
        if (hint) empty.appendChild(el('p', '', hint));
        td.appendChild(empty);
        tr.appendChild(td);
        return tr;
    }
    function makeTable(label, headers, bodyAttr) {
        const card = el('div', 'tfp-card');
        const wrapTable = el('div', 'tfp-table-wrap');
        const table = el('table', 'tfp-table');
        table.setAttribute('aria-label', label);
        const thead = document.createElement('thead');
        const headRow = document.createElement('tr');
        headers.forEach((heading) => {
            const th = el('th', '', heading);
            th.scope = 'col';
            headRow.appendChild(th);
        });
        thead.appendChild(headRow);
        table.appendChild(thead);
        const body = document.createElement('tbody');
        body.setAttribute(bodyAttr, '1');
        table.appendChild(body);
        wrapTable.appendChild(table);
        card.appendChild(wrapTable);
        return { card, body };
    }
    function shortId(value) {
        const text = String(value || '');
        if (text.length <= 34) return text;
        return text.slice(0, 14) + '…' + text.slice(-8);
    }
    function identityNodes(name, id) {
        const nodes = [el('span', 'tfp-strong', textOrDash(name || id))];
        if (name && id) {
            const idNode = el('span', 'tfp-meta', shortId(id));
            idNode.title = String(id);
            nodes.push(idNode);
        }
        return nodes;
    }

    // --- Bandwidth section ---
    const bandwidthSection = el('section', 'tfp-section');
    bandwidthSection.setAttribute('data-tfp-section', 'bandwidth');
    bandwidthSection.setAttribute('aria-labelledby', 'tfp-bandwidth-title');
    const bwHead = el('div', 'tfp-section-head');
    const bwTitle = el('h2', '', 'Bandwidth');
    bwTitle.id = 'tfp-bandwidth-title';
    bwHead.appendChild(bwTitle);
    bandwidthSection.appendChild(bwHead);
    bandwidthSection.appendChild(makeErrorBox('bandwidth'));
    const bwCards = el('dl', 'tfp-cards');
    const bwMetrics = {};
    [
        ['active-sessions', 'Active sessions'],
        ['combined-bitrate', 'Combined bitrate'],
        ['peak-bitrate', 'Peak combined bitrate'],
        ['window', 'Bitrate window'],
        ['idle-ttl', 'Idle TTL'],
    ].forEach(([key, label]) => {
        const card = el('div', 'tfp-metric-card');
        card.appendChild(el('dt', '', label));
        const dd = el('dd', '', '—');
        dd.setAttribute('data-tfp-metric', key);
        card.appendChild(dd);
        bwCards.appendChild(card);
        bwMetrics[key] = dd;
    });
    bandwidthSection.appendChild(bwCards);
    const bwTruncated = el('div', 'tfp-callout warning');
    bwTruncated.setAttribute('data-tfp-bandwidth-truncated', '1');
    bwTruncated.setAttribute('role', 'status');
    bwTruncated.hidden = true;
    bwTruncated.appendChild(warningIcon());
    bwTruncated.appendChild(el('span', '', 'The active session list was truncated to the server query limit.'));
    bandwidthSection.appendChild(bwTruncated);

    const bwChartSub = el('div', 'tfp-subsection');
    bwChartSub.appendChild(el('h3', '', 'Active session bitrate'));
    const bwChartCard = el('div', 'tfp-card tfp-chart');
    bwChartCard.setAttribute('data-tfp-bandwidth-chart', '1');
    bwChartSub.appendChild(bwChartCard);
    bandwidthSection.appendChild(bwChartSub);

    const bandsSub = el('div', 'tfp-subsection');
    bandsSub.appendChild(el('h3', '', 'Bitrate bands'));
    const bandsCard = el('div', 'tfp-card');
    bandsCard.setAttribute('data-tfp-bands', '1');
    bandsSub.appendChild(bandsCard);
    bandwidthSection.appendChild(bandsSub);

    const bwTable = makeTable('Active bandwidth sessions',
        ['Session', 'Device', 'Item', 'Owner', 'Bytes', 'Bitrate', 'Peak', 'Last activity'], 'data-tfp-sessions-body');
    bwTable.body.setAttribute('data-tfp-sessions-body', '1');
    bandwidthSection.appendChild(bwTable.card);
    content.appendChild(bandwidthSection);

    // --- Devices section ---
    const devicesSection = el('section', 'tfp-section');
    devicesSection.setAttribute('data-tfp-section', 'devices');
    devicesSection.setAttribute('aria-labelledby', 'tfp-devices-title');
    const devHead = el('div', 'tfp-section-head');
    const devTitle = el('h2', '', 'Devices');
    devTitle.id = 'tfp-devices-title';
    devHead.appendChild(devTitle);
    devicesSection.appendChild(devHead);
    devicesSection.appendChild(makeErrorBox('devices'));
    const devCards = el('dl', 'tfp-cards');
    const devMetrics = {};
    [
        ['total', 'Devices'],
        ['sessions', 'Sessions'],
        ['active-streams', 'Active streams'],
        ['activity', 'Activity entries'],
    ].forEach(([key, label]) => {
        const card = el('div', 'tfp-metric-card');
        card.appendChild(el('dt', '', label));
        const dd = el('dd', '', '—');
        dd.setAttribute('data-tfp-device-metric', key);
        card.appendChild(dd);
        devCards.appendChild(card);
        devMetrics[key] = dd;
    });
    devicesSection.appendChild(devCards);
    const devTruncated = el('div', 'tfp-callout warning');
    devTruncated.setAttribute('data-tfp-devices-truncated', '1');
    devTruncated.setAttribute('role', 'status');
    devTruncated.hidden = true;
    devTruncated.appendChild(warningIcon());
    devTruncated.appendChild(el('span', '', 'The device, platform, codec or hotspot list was truncated to the server query limit.'));
    devicesSection.appendChild(devTruncated);

    const devTable = makeTable('Device health',
        ['Device', 'App', 'User', 'Health', 'Activity', 'Streams'], 'data-tfp-devices-body');
    devTable.body.setAttribute('data-tfp-devices-body', '1');
    devTable.card.querySelector('table').classList.add('tfp-devices-table');
    devicesSection.appendChild(devTable.card);

    const platformSub = el('div', 'tfp-subsection');
    platformSub.appendChild(el('h3', '', 'Client platforms'));
    const platformTable = makeTable('Client platforms', ['Platform', 'Devices', 'Sessions', 'Active streams'], 'data-tfp-platforms-body');
    platformSub.appendChild(platformTable.card);
    devicesSection.appendChild(platformSub);

    const codecSub = el('div', 'tfp-subsection');
    codecSub.appendChild(el('h3', '', 'Active-stream codec matrix'));
    const codecTable = makeTable('Active-stream codec matrix', ['Video codec', 'Audio codec', 'Active streams', 'Devices', 'Items'], 'data-tfp-codecs-body');
    codecSub.appendChild(codecTable.card);
    devicesSection.appendChild(codecSub);

    const hotspotSub = el('div', 'tfp-subsection');
    hotspotSub.appendChild(el('h3', '', 'Transcode hotspots'));
    const hotspotTable = makeTable('Transcode hotspots', ['Reason', 'Target video', 'Target audio', 'Jobs'], 'data-tfp-hotspots-body');
    hotspotSub.appendChild(hotspotTable.card);
    devicesSection.appendChild(hotspotSub);
    content.appendChild(devicesSection);

    // --- Alerts section ---
    const alertsSection = el('section', 'tfp-section');
    alertsSection.setAttribute('data-tfp-section', 'alerts');
    alertsSection.setAttribute('aria-labelledby', 'tfp-alerts-title');
    const alertsHead = el('div', 'tfp-section-head');
    const alertsTitle = el('h2', '', 'Alerts');
    alertsTitle.id = 'tfp-alerts-title';
    alertsHead.appendChild(alertsTitle);
    alertsSection.appendChild(alertsHead);
    alertsSection.appendChild(makeErrorBox('alerts'));
    const thresholdsLine = el('p', 'tfp-thresholds', '');
    thresholdsLine.setAttribute('data-tfp-thresholds', '1');
    alertsSection.appendChild(thresholdsLine);
    const alertsList = el('div', 'tfp-card');
    alertsList.setAttribute('data-tfp-alerts', '1');
    alertsSection.appendChild(alertsList);
    content.appendChild(alertsSection);

    const state = {
        bandwidth: { status: 'idle', data: null, error: null },
        devices: { status: 'idle', data: null, error: null },
        alerts: { status: 'idle', data: null, error: null },
        refreshing: false,
        lastUpdated: null,
    };
    let cleaned = false;
    let autoTimer = null;
    const noToken = !sessionToken();

    function updateGlobalErrors() {
        const errs = [state.bandwidth.error, state.devices.error, state.alerts.error];
        const forbidden = errs.find((e) => e && e.status === 403);
        if (forbidden) {
            forbiddenBox.textContent = 'Access denied. Administrator access with the system:read scope is required to view performance analytics.';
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

    function renderBandwidthChart(sessions) {
        bwChartCard.textContent = '';
        if (state.bandwidth.status === 'loading' || state.bandwidth.status === 'idle') {
            bwChartCard.appendChild(el('p', 'tfp-muted', 'Loading live bandwidth...'));
            return;
        }
        if (state.bandwidth.status === 'error') {
            bwChartCard.appendChild(el('p', 'tfp-muted', 'Bandwidth chart unavailable.'));
            return;
        }
        if (!sessions || sessions.length === 0) {
            bwChartCard.appendChild(el('p', 'tfp-muted', 'No active bandwidth sessions.'));
            return;
        }
        const max = sessions.reduce((m, s) => Math.max(m, Number(s.bitrate_bps || 0)), 0);
        const svg = document.createElementNS(SVG_NS, 'svg');
        svg.setAttribute('viewBox', '0 0 600 180');
        svg.setAttribute('role', 'img');
        svg.setAttribute('aria-label', 'Active session bitrate chart');
        const title = document.createElementNS(SVG_NS, 'title');
        title.textContent = 'Current bitrate of each active session';
        svg.appendChild(title);
        const count = sessions.length;
        const gap = 10;
        const width = Math.max(12, (600 - gap * (count + 1)) / count);
        sessions.forEach((session, index) => {
            const value = Number(session.bitrate_bps || 0);
            const ratio = max > 0 ? value / max : 0;
            const h = Math.max(2, Math.round(ratio * 140));
            const x = gap + index * (width + gap);
            const y = 160 - h;
            const rect = document.createElementNS(SVG_NS, 'rect');
            rect.setAttribute('x', String(x));
            rect.setAttribute('y', String(y));
            rect.setAttribute('width', String(width));
            rect.setAttribute('height', String(h));
            rect.setAttribute('rx', '3');
            rect.setAttribute('class', 'tfp-chart-bar');
            rect.setAttribute('data-tfp-chart-index', String(index));
            const label = document.createElementNS(SVG_NS, 'title');
            label.textContent = (session.owner_name || session.device_name || session.play_session_id || 'session') + ': ' + formatBitrate(value);
            rect.appendChild(label);
            svg.appendChild(rect);
            if (count <= 12) {
                const text = document.createElementNS(SVG_NS, 'text');
                text.setAttribute('x', String(x + width / 2));
                text.setAttribute('y', '174');
                text.setAttribute('text-anchor', 'middle');
                text.setAttribute('class', 'tfp-chart-label');
                const name = String(session.item_name || session.device_name || session.play_session_id || index + 1);
                text.textContent = name.length > 12 ? name.slice(0, 11) + '.' : name;
                svg.appendChild(text);
            }
        });
        bwChartCard.appendChild(svg);
    }

    function renderBands(bands) {
        bandsCard.textContent = '';
        const list = el('ol', 'tfp-bars');
        list.setAttribute('aria-label', 'Bitrate bands');
        const max = (bands || []).reduce((m, b) => Math.max(m, Number(b.sessions || 0)), 0);
        (bands || []).forEach((band, index) => {
            const li = el('li', 'tfp-bar-row');
            li.setAttribute('data-tfp-band', band.key || String(index));
            li.setAttribute('aria-label', (band.label || band.key || 'band') + ': ' + formatNumber(band.sessions || 0) + ' sessions');
            const label = el('span', 'tfp-bar-label', band.label || band.key || 'Band');
            const track = el('span', 'tfp-bar-track');
            track.setAttribute('aria-hidden', 'true');
            const fill = el('span', 'tfp-bar-fill');
            const count = Number(band.sessions || 0);
            fill.style.width = (max > 0 ? Math.round((count / max) * 100) : 0) + '%';
            track.appendChild(fill);
            const countSpan = el('span', 'tfp-bar-count', formatNumber(count));
            countSpan.setAttribute('data-tfp-band-count', '1');
            li.append(label, track, countSpan);
            list.appendChild(li);
        });
        bandsCard.appendChild(list);
    }

    function renderBandwidth() {
        const data = state.bandwidth.status === 'ok' ? state.bandwidth.data : null;
        const pending = state.bandwidth.status === 'loading' || state.bandwidth.status === 'idle';
        bwMetrics['active-sessions'].textContent = data ? formatNumber(data.active_sessions || 0) : (pending ? 'Loading...' : '—');
        bwMetrics['combined-bitrate'].textContent = data ? formatBitrate(data.combined_bitrate_bps || 0) : (pending ? 'Loading...' : '—');
        bwMetrics['peak-bitrate'].textContent = data ? formatBitrate(data.peak_combined_bitrate_bps || 0) : (pending ? 'Loading...' : '—');
        bwMetrics.window.textContent = data ? formatNumber(data.window_seconds || 0) + ' s' : (pending ? 'Loading...' : '—');
        bwMetrics['idle-ttl'].textContent = data ? formatNumber(data.idle_ttl_seconds || 0) + ' s' : (pending ? 'Loading...' : '—');
        bwTruncated.hidden = !(data && data.truncated);
        renderBandwidthChart(data ? data.sessions : []);
        renderBands(data ? data.bitrate_bands : []);
        bwTable.body.textContent = '';
        if (pending) {
            bwTable.body.appendChild(stateCell(8, 'Loading live bandwidth...'));
            return;
        }
        if (state.bandwidth.status === 'error') {
            bwTable.body.appendChild(stateCell(8, 'Bandwidth unavailable.', 'Retry above to reload live bandwidth.'));
            return;
        }
        const sessions = Array.isArray(data && data.sessions) ? data.sessions : [];
        if (sessions.length === 0) {
            bwTable.body.appendChild(stateCell(8, 'No active sessions', 'Streams appear here while media bytes are being served.'));
            return;
        }
        sessions.forEach((session) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tfp-session', session.play_session_id || session.device_id || '');
            const sessionNodes = [el('span', 'tfp-mono tfp-strong', textOrDash(session.play_session_id))];
            sessionNodes.push(el('span', 'tfp-meta', textOrDash(session.kind || 'unknown')));
            tr.append(
                cell('Session', ...sessionNodes),
                cell('Device', ...identityNodes(session.device_name, session.device_id)),
                cell('Item', ...identityNodes(session.item_name, session.item_id)),
                cell('Owner', ...identityNodes(session.owner_name, session.owner)),
                cell('Bytes', el('span', 'tfp-nowrap', formatBytes(session.bytes || 0))),
                cell('Bitrate', el('span', 'tfp-nowrap tfp-strong', formatBitrate(session.bitrate_bps || 0))),
                cell('Peak', el('span', 'tfp-nowrap', formatBitrate(session.peak_bitrate_bps || 0))),
                cell('Last activity', timeEl(session.last_activity)),
            );
            bwTable.body.appendChild(tr);
        });
    }

    function renderDevices() {
        const data = state.devices.status === 'ok' ? state.devices.data : null;
        const pending = state.devices.status === 'loading' || state.devices.status === 'idle';
        devMetrics.total.textContent = data ? formatNumber(data.total || 0) : (pending ? 'Loading...' : '—');
        devMetrics.sessions.textContent = data && Array.isArray(data.devices) ? formatNumber(data.devices.filter((d) => d.has_session).length) : (pending ? 'Loading...' : '—');
        devMetrics['active-streams'].textContent = data && Array.isArray(data.devices) ? formatNumber(data.devices.reduce((sum, d) => sum + Number(d.active_streams || 0), 0)) : (pending ? 'Loading...' : '—');
        devMetrics.activity.textContent = data ? formatNumber(data.activity_entries || 0) : (pending ? 'Loading...' : '—');
        devTruncated.hidden = !(data && data.truncated);

        devTable.body.textContent = '';
        if (pending) devTable.body.appendChild(stateCell(6, 'Loading devices...'));
        else if (state.devices.status === 'error') devTable.body.appendChild(stateCell(6, 'Devices unavailable.', 'Retry above to reload the device roster.'));
        else {
            const devices = Array.isArray(data && data.devices) ? data.devices : [];
            if (devices.length === 0) devTable.body.appendChild(stateCell(6, 'No devices reported', 'Devices appear here after a client signs in or reports a session.'));
            else devices.forEach((device) => {
                const tr = document.createElement('tr');
                tr.setAttribute('data-tfp-device', device.device_id || '');
                const healthNodes = [el('span', 'tfp-strong', formatNumber(device.health_score || 0) + ' / 100')];
                const comps = device.health && Array.isArray(device.health.components) ? device.health.components : [];
                comps.forEach((comp) => {
                    const meta = el('span', 'tfp-meta', (comp.label || comp.key) + ' ' + formatNumber(comp.score) + '/' + formatNumber(comp.max));
                    meta.setAttribute('data-tfp-health-component', comp.key || '');
                    meta.title = comp.detail || '';
                    healthNodes.push(meta);
                });
                if (comps.length === 0) healthNodes.push(el('span', 'tfp-meta', 'No component breakdown'));
                const appNodes = [el('span', 'tfp-strong', textOrDash(device.app_name || device.client))];
                if (device.app_version) appNodes.push(el('span', 'tfp-meta', 'v' + device.app_version));
                appNodes.push(el('span', 'tfp-meta', 'Platform: ' + textOrDash(device.platform)));
                const activityNodes = [timeEl(device.last_activity)];
                activityNodes.push(el('span', 'tfp-meta', formatNumber(device.recent_activity_count || 0) + ' recent activity row(s)'));
                const streamNodes = [el('span', 'tfp-strong', formatNumber(device.active_streams || 0) + ' stream(s)')];
                if (Number(device.active_streams || 0) > 0) {
                    streamNodes.push(el('span', 'tfp-meta', formatBitrate(device.bitrate_bps || 0) + ' ' + formatBytes(device.streaming_bytes || 0)));
                }
                tr.append(
                    cell('Device', ...identityNodes(device.name, device.device_id)),
                    cell('App', ...appNodes),
                    cell('User', ...identityNodes(device.last_user_name, device.last_user_id)),
                    cell('Health', ...healthNodes),
                    cell('Activity', ...activityNodes),
                    cell('Streams', ...streamNodes),
                );
                devTable.body.appendChild(tr);
            });
        }

        platformTable.body.textContent = '';
        if (pending) platformTable.body.appendChild(stateCell(4, 'Loading client platforms...'));
        else if (state.devices.status === 'error') platformTable.body.appendChild(stateCell(4, 'Platform data unavailable.'));
        else {
            const platforms = Array.isArray(data && data.platforms) ? data.platforms : [];
            if (platforms.length === 0) platformTable.body.appendChild(stateCell(4, 'No client platforms', 'Platform counts appear with registered devices.'));
            else platforms.forEach((platform) => {
                const tr = document.createElement('tr');
                tr.setAttribute('data-tfp-platform', platform.platform || '');
                tr.append(
                    cell('Platform', el('span', 'tfp-strong', textOrDash(platform.platform))),
                    cell('Devices', el('span', 'tfp-strong', formatNumber(platform.devices || 0))),
                    cell('Sessions', el('span', 'tfp-strong', formatNumber(platform.sessions || 0))),
                    cell('Active streams', el('span', 'tfp-strong', formatNumber(platform.active_streams || 0))),
                );
                platformTable.body.appendChild(tr);
            });
        }

        codecTable.body.textContent = '';
        if (pending) codecTable.body.appendChild(stateCell(5, 'Loading codec matrix...'));
        else if (state.devices.status === 'error') codecTable.body.appendChild(stateCell(5, 'Codec matrix unavailable.'));
        else {
            const rows = Array.isArray(data && data.codec_matrix) ? data.codec_matrix : [];
            if (rows.length === 0) codecTable.body.appendChild(stateCell(5, 'No active stream codec data', 'Codec pairs appear from catalog streams of actively playing items.'));
            else rows.forEach((row, index) => {
                const tr = document.createElement('tr');
                tr.setAttribute('data-tfp-codec-row', String(index));
                tr.append(
                    cell('Video codec', el('span', 'tfp-mono', textOrDash(row.video_codec))),
                    cell('Audio codec', el('span', 'tfp-mono', textOrDash(row.audio_codec))),
                    cell('Active streams', el('span', 'tfp-strong', formatNumber(row.active_streams || 0))),
                    cell('Devices', el('span', '', formatNumber(row.devices || 0))),
                    cell('Items', el('span', '', formatNumber(row.items || 0))),
                );
                codecTable.body.appendChild(tr);
            });
        }

        hotspotTable.body.textContent = '';
        if (pending) hotspotTable.body.appendChild(stateCell(4, 'Loading transcode hotspots...'));
        else if (state.devices.status === 'error') hotspotTable.body.appendChild(stateCell(4, 'Transcode hotspots unavailable.'));
        else {
            const rows = Array.isArray(data && data.transcode_hotspots) ? data.transcode_hotspots : [];
            if (rows.length === 0) hotspotTable.body.appendChild(stateCell(4, 'No transcode hotspots', 'Hotspots appear from currently tracked or queued transcode jobs.'));
            else rows.forEach((row, index) => {
                const tr = document.createElement('tr');
                tr.setAttribute('data-tfp-hotspot', String(index));
                tr.append(
                    cell('Reason', el('span', 'tfp-mono', textOrDash(row.reason))),
                    cell('Target video', el('span', 'tfp-mono', textOrDash(row.video_codec))),
                    cell('Target audio', el('span', 'tfp-mono', textOrDash(row.audio_codec))),
                    cell('Jobs', el('span', 'tfp-strong', formatNumber(row.jobs || 0))),
                );
                hotspotTable.body.appendChild(tr);
            });
        }
    }

    function renderAlerts() {
        const data = state.alerts.status === 'ok' ? state.alerts.data : null;
        const pending = state.alerts.status === 'loading' || state.alerts.status === 'idle';
        thresholdsLine.textContent = '';
        if (data && data.thresholds) {
            const t = data.thresholds;
            thresholdsLine.textContent = 'Thresholds: max queue ' + formatNumber(t.max_queue) +
                ' | failure ratio ' + formatNumber(t.failure_ratio) +
                ' | wait p95 ' + formatNumber(t.wait_p95_ms) + ' ms' +
                ' | capacity ' + formatPercent(t.capacity_pct) +
                ' | invalid events ' + formatNumber(t.invalid_events);
        }
        alertsList.textContent = '';
        if (pending) {
            alertsList.appendChild(el('p', 'tfp-muted', 'Loading alerts...'));
            alertsList.querySelector('p').style.padding = '16px';
            return;
        }
        if (state.alerts.status === 'error') {
            alertsList.appendChild(el('p', 'tfp-muted', 'Alerts unavailable. Retry above to reload.'));
            alertsList.querySelector('p').style.padding = '16px';
            return;
        }
        const alerts = Array.isArray(data && data.alerts) ? data.alerts : [];
        if (alerts.length === 0) {
            const empty = el('div', 'tfp-empty');
            empty.style.padding = '24px 14px';
            empty.setAttribute('data-tfp-alerts-empty', '1');
            empty.appendChild(el('p', 'tfp-empty-title', 'No active alerts'));
            empty.appendChild(el('p', '', 'All configured thresholds are within limits.'));
            alertsList.appendChild(empty);
            return;
        }
        const list = el('ul', 'tfp-alerts');
        alerts.forEach((alert) => {
            const li = el('li', 'tfp-alert');
            li.setAttribute('data-tfp-alert', alert.code || '');
            const head = el('div', 'tfp-alert-head');
            head.appendChild(el('span', 'tfp-badge ' + (alert.severity === 'critical' ? 'critical' : 'warning'), textOrDash(alert.severity)));
            head.appendChild(el('span', 'tfp-alert-code', textOrDash(alert.code)));
            const msg = el('p', 'tfp-alert-msg', textOrDash(alert.message));
            const meta = el('p', 'tfp-alert-meta', 'Value ' + formatNumber(alert.value) + ' ' + textOrDash(alert.unit) +
                ' | Threshold ' + formatNumber(alert.threshold) + ' ' + textOrDash(alert.unit));
            li.append(head, msg, meta);
            list.appendChild(li);
        });
        alertsList.appendChild(list);
    }

    async function loadBandwidth() {
        state.bandwidth = { status: 'loading', data: null, error: null };
        setSectionError('bandwidth', null);
        renderBandwidth();
        try {
            const data = await apiGet('/analytics/bandwidth');
            state.bandwidth = { status: 'ok', data, error: null };
        } catch (err) {
            state.bandwidth = { status: 'error', data: null, error: err };
        }
        setSectionError('bandwidth', state.bandwidth.error);
        renderBandwidth();
        updateGlobalErrors();
    }

    async function loadDevices() {
        state.devices = { status: 'loading', data: null, error: null };
        setSectionError('devices', null);
        renderDevices();
        try {
            const data = await apiGet('/analytics/devices');
            state.devices = { status: 'ok', data, error: null };
        } catch (err) {
            state.devices = { status: 'error', data: null, error: err };
        }
        setSectionError('devices', state.devices.error);
        renderDevices();
        updateGlobalErrors();
    }

    async function loadAlerts() {
        state.alerts = { status: 'loading', data: null, error: null };
        setSectionError('alerts', null);
        renderAlerts();
        try {
            const data = await apiGet('/analytics/alerts');
            state.alerts = { status: 'ok', data, error: null };
        } catch (err) {
            state.alerts = { status: 'error', data: null, error: err };
        }
        setSectionError('alerts', state.alerts.error);
        renderAlerts();
        updateGlobalErrors();
    }

    async function refreshAll() {
        if (state.refreshing || noToken) return;
        state.refreshing = true;
        refreshBtn.disabled = true;
        wrap.setAttribute('aria-busy', 'true');
        content.setAttribute('aria-busy', 'true');
        try {
            await Promise.all([loadBandwidth(), loadDevices(), loadAlerts()]);
            state.lastUpdated = new Date();
            renderLastUpdated();
        } finally {
            state.refreshing = false;
            refreshBtn.disabled = false;
            wrap.removeAttribute('aria-busy');
            content.removeAttribute('aria-busy');
        }
    }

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
        if (!view.isConnected || hash.indexOf('configurationpage?name=tinyfin-performance') === -1) cleanup();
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
    renderBandwidth();
    renderDevices();
    renderAlerts();
    renderLastUpdated();
    refreshAll();
    return cleanup;
}

export default function TinyfinPerformancePage(view) {
    if (activeCleanup) {
        try { activeCleanup(); } catch (err) { /* ignore stale cleanup */ }
    }
    activeCleanup = buildPage(view);
}
