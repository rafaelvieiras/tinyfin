// Analytics page (docs/24-telemetry-analytics.md, docs/17-native-api.md).
// Loaded by jellyfin-web's configuration-page mechanism as the controller of
// tinyfin-analytics. Read-only: it reads the session token the web client
// already stored in localStorage and queries the admin /v1 analytics and
// transcode routes with the MediaBrowser Authorization header. Plain DOM and
// CSS with the Jellyfin theme variables; no chart library.

const TOKEN_KEY = 'jellyfin_credentials';
const STYLE_ID = 'tinyfin-analytics-style';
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
.tfa-bar-label { min-width: 0; color: var(--tfa-muted); line-height: 1.3; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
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


function ensureExtraStyle() {
    if (document.getElementById('tinyfin-analytics-extra-style')) return;
    const style = document.createElement('style');
    style.id = 'tinyfin-analytics-extra-style';
    style.textContent = `
.tfa-filters { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 10px 14px; margin: 0 0 14px; }
.tfa-field { display: flex; flex-direction: column; gap: 4px; min-width: 0; color: var(--tfa-muted); font-size: .7rem; font-weight: 700; letter-spacing: .05em; line-height: 1.3; text-transform: uppercase; }
.tfa-field .tfa-select { min-width: 132px; }
.tfa-toolbar { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.tfa-warnings { list-style: none; margin: 0 0 14px; padding: 0; display: flex; flex-direction: column; gap: 8px; }
.tfa-warnings[hidden] { display: none; }
.tfa-warning-item { margin: 0; }
.tfa-warning-code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .72rem; color: var(--tfa-muted); }
.tfa-chart { padding: 12px 14px 10px; border: 1px solid var(--tfa-divider); border-radius: 10px; background: rgba(128,128,128,.04); min-width: 0; }
.tfa-chart + .tfa-chart { margin-top: 12px; }
.tfa-chart svg { display: block; width: 100%; height: auto; }
.tfa-chart-empty { margin: 0; padding: 26px 12px; text-align: center; color: var(--tfa-muted); font-size: .86rem; line-height: 1.5; }
.tfa-chart-grid { stroke: var(--tfa-divider); stroke-width: 1; }
.tfa-chart-axis-text { fill: var(--tfa-muted); font-size: 10px; }
.tfa-chart-bar { fill: var(--tfa-primary); }
.tfa-chart-bar:hover { fill: color-mix(in srgb, var(--tfa-primary) 80%, #fff); }
.tfa-extremes { display: grid; grid-template-columns: repeat(auto-fit, minmax(175px, 1fr)); gap: 10px; margin: 0 0 14px; padding: 0; }
.tfa-extreme { min-width: 0; padding: 10px 12px; border: 1px solid var(--tfa-divider); border-radius: 8px; background: rgba(128,128,128,.05); }
.tfa-extreme dt { margin: 0; color: var(--tfa-muted); font-size: .66rem; font-weight: 700; letter-spacing: .06em; text-transform: uppercase; }
.tfa-extreme dd { margin: 4px 0 0; color: var(--tfa-fg); font-size: .86rem; line-height: 1.4; overflow-wrap: anywhere; }
.tfa-extreme-name { display: block; font-weight: 600; }
.tfa-extreme-meta { display: block; color: var(--tfa-muted); font-size: .75rem; }
.tfa-inline-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin: 0 0 10px; }
.tfa-section-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.tfa-card-pad { padding: 12px 14px; }
.tfa-card-pad > h3 { margin: 0 0 10px; }
.tfa-subsection-title { margin: 16px 0 8px; color: var(--tfa-fg); font-size: .96rem; font-weight: 600; }
.tfa-export-note { color: var(--tfa-muted); font-size: .78rem; line-height: 1.4; }
.tfa-content-grid { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
@media (min-width: 900px) {
  .tfa-content-grid { grid-template-columns: minmax(0, .9fr) minmax(0, 1.1fr); align-items: start; }
}
@media (max-width: 600px) {
  .tfa-field { flex: 1 1 140px; }
  .tfa-field .tfa-select { width: 100%; min-width: 0; }
  .tfa-toolbar { width: 100%; }
  .tfa-toolbar .tfa-btn.primary { flex: 1 1 auto; }
  .tfa-extremes { grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); }
  .tfa-chart { padding: 10px 8px 8px; }
}
.tfa-insights-grid { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
@media (min-width: 900px) {
  .tfa-insights-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); align-items: start; }
}
.tfa-treemap { display: block; width: 100%; height: auto; }
.tfa-treemap-block { fill: var(--tfa-primary); stroke: var(--tfa-bg); stroke-width: 1; }
.tfa-treemap-block:hover { filter: brightness(1.15); }
.tfa-treemap-label { fill: var(--tfa-fg); font-size: 10px; font-weight: 600; pointer-events: none; paint-order: stroke; stroke: rgba(0,0,0,.55); stroke-width: 2px; stroke-linejoin: round; }
.tfa-treemap-size { fill: var(--tfa-fg); font-size: 9px; pointer-events: none; paint-order: stroke; stroke: rgba(0,0,0,.55); stroke-width: 2px; stroke-linejoin: round; }
.tfa-scatter { display: block; width: 100%; height: auto; }
.tfa-scatter-grid { stroke: var(--tfa-divider); stroke-width: 1; stroke-dasharray: 3 3; }
.tfa-scatter-point { fill: var(--tfa-primary); fill-opacity: .78; stroke: var(--tfa-bg); stroke-width: 1; }
.tfa-scatter-point:hover { fill-opacity: 1; }
.tfa-growth-chart, .tfa-quality-chart { display: block; width: 100%; height: auto; }
.tfa-insights-chart { min-width: 0; }
.tfa-insights-chart h4 { margin: 0 0 6px; color: var(--tfa-fg); font-size: .86rem; font-weight: 600; }
.tfa-chart + .tfa-insights-grid, .tfa-chart + .tfa-card, .tfa-insights-grid + .tfa-card { margin-top: 12px; }
.tfa-audio-card { min-width: 0; padding: 12px 14px; border: 1px solid var(--tfa-divider); border-radius: 10px; background: rgba(128,128,128,.04); }
.tfa-audio-card h4 { margin: 0 0 8px; color: var(--tfa-fg); font-size: .86rem; font-weight: 600; }
.tfa-insight-note { margin: 6px 0 0; color: var(--tfa-muted); font-size: .78rem; line-height: 1.45; overflow-wrap: anywhere; }
.tfa-quality-missing-bar { fill: rgba(128,128,128,.22); stroke: var(--tfa-muted); stroke-width: 1; stroke-dasharray: 4 3; }
.tfa-quality-seg { stroke: var(--tfa-bg); stroke-width: 1; }
.tfa-q-tone-0 { fill: #00a4dc; } .tfa-swatch-0 { background: #00a4dc; }
.tfa-q-tone-1 { fill: #ffa726; } .tfa-swatch-1 { background: #ffa726; }
.tfa-q-tone-2 { fill: #66bb6a; } .tfa-swatch-2 { background: #66bb6a; }
.tfa-q-tone-3 { fill: #ab47bc; } .tfa-swatch-3 { background: #ab47bc; }
.tfa-q-tone-4 { fill: #ef5350; } .tfa-swatch-4 { background: #ef5350; }
.tfa-q-tone-5 { fill: #26a69a; } .tfa-swatch-5 { background: #26a69a; }
.tfa-q-tone-6 { fill: #d4e157; } .tfa-swatch-6 { background: #d4e157; }
.tfa-q-tone-7 { fill: #8d6e63; } .tfa-swatch-7 { background: #8d6e63; }
.tfa-legend { list-style: none; display: flex; flex-wrap: wrap; gap: 6px 12px; margin: 8px 0 0; padding: 0; color: var(--tfa-muted); font-size: .76rem; }
.tfa-legend li { display: inline-flex; align-items: center; gap: 5px; min-width: 0; overflow-wrap: anywhere; }
.tfa-legend-swatch { display: inline-block; width: 10px; height: 10px; flex: 0 0 auto; border-radius: 2px; }
`;
    (document.head || document.documentElement).appendChild(style);
}

function formatBytes(value) {
    if (value === undefined || value === null || value === '') return '—';
    const n = Number(value);
    if (!isFinite(n)) return String(value);
    if (n < 1024) return formatNumber(n) + ' B';
    const units = ['KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
    let v = n / 1024;
    let i = 0;
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i += 1; }
    return (Math.round(v * 10) / 10) + ' ' + units[i];
}

function formatDuration(seconds) {
    if (seconds === undefined || seconds === null || seconds === '') return '—';
    const total = Math.max(0, Math.round(Number(seconds)));
    if (!isFinite(total)) return '—';
    if (total < 60) return total + ' s';
    if (total < 3600) return Math.floor(total / 60) + ' min';
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    return h + ' h' + (m ? ' ' + m + ' min' : '');
}

function formatDateOnly(value) {
    const d = dateObj(value);
    if (!d) return '—';
    return d.toLocaleDateString(undefined, { dateStyle: 'medium' });
}

function csvEscape(value) {
    let s = value === undefined || value === null ? '' : String(value);
    if (/^[=+\-@]/.test(s)) s = "'" + s;
    if (/[",\r\n]/.test(s)) s = '"' + s.replace(/"/g, '""') + '"';
    return s;
}

function downloadCsv(filename, rows) {
    const text = rows.map((row) => row.map(csvEscape).join(',')).join('\r\n') + '\r\n';
    const blob = new Blob([text], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    a.style.display = 'none';
    document.body.appendChild(a);
    a.click();
    a.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function truncateInsightLabel(value, maxChars) {
    const text = String(value === undefined || value === null ? '' : value);
    const limit = Math.max(1, Math.floor(maxChars));
    if (text.length <= limit) return text;
    if (limit <= 1) return '…';
    return text.slice(0, limit - 1) + '…';
}

function formatSignedBytes(value) {
    const n = Number(value);
    if (!isFinite(n)) return '—';
    const sign = n > 0 ? '+' : (n < 0 ? '-' : '');
    return sign + formatBytes(Math.abs(n));
}

function formatInsightBuckets(list) {
    if (!Array.isArray(list) || list.length === 0) return '—';
    return list.map((bucket) => textOrDash(bucket.value) + ' (' + formatNumber(bucket.items) + ')').join(', ');
}

function layoutTreemap(items, x, y, w, h, out) {
    if (!items.length) return;
    if (items.length === 1) {
        out.push({ item: items[0], x, y, w, h });
        return;
    }
    const weightOf = (item) => Math.max(1, Number(item.size_bytes || 0));
    const total = items.reduce((sum, item) => sum + weightOf(item), 0);
    let split = 1;
    let acc = 0;
    for (let i = 0; i < items.length - 1; i += 1) {
        acc += weightOf(items[i]);
        split = i + 1;
        if (acc >= total / 2) break;
    }
    const first = items.slice(0, split);
    const rest = items.slice(split);
    const firstTotal = first.reduce((sum, item) => sum + weightOf(item), 0);
    const frac = total > 0 ? firstTotal / total : split / items.length;
    if (w >= h) {
        const w1 = Math.max(1, w * frac);
        layoutTreemap(first, x, y, w1, h, out);
        layoutTreemap(rest, x + w1, y, Math.max(1, w - w1), h, out);
    } else {
        const h1 = Math.max(1, h * frac);
        layoutTreemap(first, x, y, w, h1, out);
        layoutTreemap(rest, x, y + h1, w, Math.max(1, h - h1), out);
    }
}

function renderTreemapSvg(host, items, kind) {
    host.textContent = '';
    if (!Array.isArray(items) || items.length === 0) {
        const empty = el('p', 'tfa-chart-empty', kind === 'movies' ? 'No movies in scope for this library.' : 'No series with episodes in scope for this library.');
        empty.setAttribute('data-tfa-insights-empty', kind);
        host.appendChild(empty);
        return;
    }
    const NS = SVG_NS;
    const W = 720, H = 240;
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);
    svg.setAttribute('role', 'img');
    svg.setAttribute('aria-label', kind === 'movies' ? 'Movie storage treemap' : 'Series storage treemap');
    svg.setAttribute('class', 'tfa-treemap');
    svg.setAttribute('data-tfa-treemap', kind);
    const title = document.createElementNS(NS, 'title');
    title.textContent = svg.getAttribute('aria-label');
    svg.appendChild(title);
    const rects = [];
    layoutTreemap(items.slice(), 0, 0, W, H, rects);
    rects.forEach((entry, index) => {
        const item = entry.item;
        const r = document.createElementNS(NS, 'rect');
        r.setAttribute('x', entry.x.toFixed(2));
        r.setAttribute('y', entry.y.toFixed(2));
        r.setAttribute('width', Math.max(0.5, entry.w - 1).toFixed(2));
        r.setAttribute('height', Math.max(0.5, entry.h - 1).toFixed(2));
        r.setAttribute('rx', '2');
        r.setAttribute('class', 'tfa-treemap-block');
        r.setAttribute('fill-opacity', String(Math.max(0.38, 0.95 - (index % 10) * 0.055)));
        if (kind === 'movies') r.setAttribute('data-tfa-movie-block', item.id || '');
        else r.setAttribute('data-tfa-series-block', item.id || '');
        const tip = document.createElementNS(NS, 'title');
        let tipText = textOrDash(item.name) + ' · ' + formatBytes(item.size_bytes);
        if (kind === 'movies') {
            tipText += ' · ' + textOrDash(item.resolution) + ' · ' + textOrDash(item.video_codec);
            if (item.library_name) tipText += ' · ' + item.library_name;
            if (item.watched) tipText += ' · Watched';
        } else {
            tipText += ' · ' + formatNumber(item.episode_count) + ' episode(s) · ' + formatNumber(item.season_count) + ' season(s)';
            if (item.community_rating !== null && item.community_rating !== undefined) tipText += ' · rating ' + formatNumber(item.community_rating);
            if (item.watched) tipText += ' · Watched';
        }
        tip.textContent = tipText;
        r.appendChild(tip);
        svg.appendChild(r);
        if (entry.w >= 40 && entry.h >= 16) {
            const label = document.createElementNS(NS, 'text');
            label.setAttribute('x', (entry.x + 4).toFixed(2));
            label.setAttribute('y', (entry.y + 12).toFixed(2));
            label.setAttribute('class', 'tfa-treemap-label');
            label.textContent = truncateInsightLabel(textOrDash(item.name), entry.w / 6.5);
            svg.appendChild(label);
            if (entry.h >= 30 && entry.w >= 54) {
                const size = document.createElementNS(NS, 'text');
                size.setAttribute('x', (entry.x + 4).toFixed(2));
                size.setAttribute('y', (entry.y + 24).toFixed(2));
                size.setAttribute('class', 'tfa-treemap-size');
                size.textContent = truncateInsightLabel(formatBytes(item.size_bytes), entry.w / 6);
                svg.appendChild(size);
            }
        }
    });
    host.appendChild(svg);
}

function renderRatingScatterSvg(host, result) {
    host.textContent = '';
    const points = Array.isArray(result && result.items) ? result.items : [];
    if (points.length === 0) {
        const empty = el('p', 'tfa-chart-empty', 'No rated movies in scope for this library.');
        empty.setAttribute('data-tfa-insights-empty', 'ratings');
        host.appendChild(empty);
        return;
    }
    const NS = SVG_NS;
    const W = 720, H = 300, padL = 46, padR = 14, padT = 14, padB = 42;
    const plotW = W - padL - padR, plotH = H - padT - padB;
    const ratings = points.map((p) => Number(p.community_rating || 0)).filter((v) => isFinite(v));
    const maxRating = Math.max(10, Math.ceil(Math.max(1, ...ratings)));
    const years = points.map((p) => Number(p.production_year)).filter((v) => isFinite(v) && v > 0);
    const currentYear = new Date().getFullYear();
    let minYear = years.length ? Math.min(...years) : currentYear - 10;
    let maxYear = years.length ? Math.max(...years) : currentYear;
    if (minYear === maxYear) { minYear -= 1; maxYear += 1; }
    const maxSize = Math.max(1, ...points.map((p) => Math.max(0, Number(p.size_bytes || 0))));
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);
    svg.setAttribute('role', 'img');
    svg.setAttribute('aria-label', 'Movie rating scatter plot by production year');
    svg.setAttribute('class', 'tfa-scatter');
    svg.setAttribute('data-tfa-scatter', 'ratings');
    const svgTitle = document.createElementNS(NS, 'title');
    svgTitle.textContent = svg.getAttribute('aria-label');
    svg.appendChild(svgTitle);
    for (let i = 0; i <= 4; i += 1) {
        const val = (maxRating * i) / 4;
        const y = padT + plotH - (val / maxRating) * plotH;
        const line = document.createElementNS(NS, 'line');
        line.setAttribute('x1', String(padL));
        line.setAttribute('x2', String(W - padR));
        line.setAttribute('y1', String(y));
        line.setAttribute('y2', String(y));
        line.setAttribute('class', 'tfa-scatter-grid');
        svg.appendChild(line);
        const label = document.createElementNS(NS, 'text');
        label.setAttribute('x', String(padL - 6));
        label.setAttribute('y', String(y + 3));
        label.setAttribute('text-anchor', 'end');
        label.setAttribute('class', 'tfa-chart-axis-text');
        label.textContent = formatNumber(Math.round(val * 10) / 10);
        svg.appendChild(label);
    }
    for (let i = 0; i <= 4; i += 1) {
        const year = Math.round(minYear + ((maxYear - minYear) * i) / 4);
        const x = padL + (plotW * i) / 4;
        const line = document.createElementNS(NS, 'line');
        line.setAttribute('x1', String(x));
        line.setAttribute('x2', String(x));
        line.setAttribute('y1', String(padT));
        line.setAttribute('y2', String(padT + plotH));
        line.setAttribute('class', 'tfa-scatter-grid');
        svg.appendChild(line);
        const label = document.createElementNS(NS, 'text');
        label.setAttribute('x', String(x));
        label.setAttribute('y', String(H - 14));
        label.setAttribute('text-anchor', 'middle');
        label.setAttribute('class', 'tfa-chart-axis-text');
        label.textContent = String(year);
        svg.appendChild(label);
    }
    const yTitle = document.createElementNS(NS, 'text');
    yTitle.setAttribute('x', '10');
    yTitle.setAttribute('y', String(padT + 10));
    yTitle.setAttribute('class', 'tfa-chart-axis-text');
    yTitle.textContent = 'Rating';
    svg.appendChild(yTitle);
    const xTitle = document.createElementNS(NS, 'text');
    xTitle.setAttribute('x', String(W - padR));
    xTitle.setAttribute('y', String(H - 2));
    xTitle.setAttribute('text-anchor', 'end');
    xTitle.setAttribute('class', 'tfa-chart-axis-text');
    xTitle.textContent = 'Year';
    svg.appendChild(xTitle);
    points.forEach((point) => {
        const rating = Number(point.community_rating || 0);
        const year = Number(point.production_year);
        const hasYear = isFinite(year) && year > 0;
        const plotYear = hasYear ? year : minYear;
        const cx = padL + ((plotYear - minYear) / (maxYear - minYear)) * plotW;
        const cy = padT + plotH - (Math.max(0, Math.min(rating, maxRating)) / maxRating) * plotH;
        const r = 3 + 5 * Math.sqrt(Math.max(0, Number(point.size_bytes || 0)) / maxSize);
        const circle = document.createElementNS(NS, 'circle');
        circle.setAttribute('cx', cx.toFixed(2));
        circle.setAttribute('cy', cy.toFixed(2));
        circle.setAttribute('r', r.toFixed(2));
        circle.setAttribute('class', 'tfa-scatter-point');
        circle.setAttribute('data-tfa-rating-point', point.id || '');
        const tip = document.createElementNS(NS, 'title');
        tip.textContent = textOrDash(point.name) + ' · rating ' + formatNumber(rating) +
            ' · year ' + (hasYear ? String(year) : 'unknown') +
            ' · runtime ' + formatDuration(point.runtime_seconds) +
            ' · ' + formatBytes(point.size_bytes);
        circle.appendChild(tip);
        svg.appendChild(circle);
    });
    host.appendChild(svg);
}

function renderGrowthChartSvg(host, days) {
    host.textContent = '';
    if (!Array.isArray(days) || days.length === 0) {
        host.appendChild(el('p', 'tfa-chart-empty', 'No daily snapshots recorded in this window.'));
        return;
    }
    const NS = SVG_NS;
    const W = 720, H = 210, padL = 64, padR = 14, padT = 16, padB = 34;
    const plotW = W - padL - padR, plotH = H - padT - padB;
    const maxVal = Math.max(1, ...days.map((d) => Number(d.total_bytes || 0)));
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);
    svg.setAttribute('role', 'img');
    svg.setAttribute('aria-label', 'Total storage bytes per snapshot day');
    svg.setAttribute('class', 'tfa-growth-chart');
    svg.setAttribute('data-tfa-growth-chart', '1');
    const svgTitle = document.createElementNS(NS, 'title');
    svgTitle.textContent = svg.getAttribute('aria-label');
    svg.appendChild(svgTitle);
    for (let i = 0; i <= 2; i += 1) {
        const val = maxVal * (1 - i / 2);
        const y = padT + (plotH * i) / 2;
        const line = document.createElementNS(NS, 'line');
        line.setAttribute('x1', String(padL));
        line.setAttribute('x2', String(W - padR));
        line.setAttribute('y1', String(y));
        line.setAttribute('y2', String(y));
        line.setAttribute('class', 'tfa-chart-grid');
        svg.appendChild(line);
        const label = document.createElementNS(NS, 'text');
        label.setAttribute('x', String(padL - 6));
        label.setAttribute('y', String(y + 3));
        label.setAttribute('text-anchor', 'end');
        label.setAttribute('class', 'tfa-chart-axis-text');
        label.textContent = formatBytes(val);
        svg.appendChild(label);
    }
    const step = plotW / days.length;
    const barW = Math.max(3, Math.min(step * 0.62, 42));
    days.forEach((day, index) => {
        const value = Number(day.total_bytes || 0);
        const h = Math.max(0, (value / maxVal) * plotH);
        const x = padL + index * step + (step - barW) / 2;
        const y = padT + plotH - h;
        const rect = document.createElementNS(NS, 'rect');
        rect.setAttribute('x', x.toFixed(2));
        rect.setAttribute('y', y.toFixed(2));
        rect.setAttribute('width', barW.toFixed(2));
        rect.setAttribute('height', Math.max(0, h).toFixed(2));
        rect.setAttribute('rx', '2');
        rect.setAttribute('class', 'tfa-chart-bar');
        rect.setAttribute('data-tfa-growth-bar', day.date || '');
        const tip = document.createElementNS(NS, 'title');
        tip.textContent = textOrDash(day.date) + ': ' + formatBytes(value) + ' · ' + formatNumber(day.items || 0) + ' item(s) · ' + formatNumber(day.watched_items || 0) + ' watched';
        rect.appendChild(tip);
        svg.appendChild(rect);
    });
    const labelEvery = days.length <= 8 ? 1 : Math.ceil(days.length / 6);
    days.forEach((day, index) => {
        if (index % labelEvery !== 0 && index !== days.length - 1) return;
        const t = document.createElementNS(NS, 'text');
        t.setAttribute('x', String(padL + index * step + step / 2));
        t.setAttribute('y', String(H - 12));
        t.setAttribute('text-anchor', 'middle');
        t.setAttribute('class', 'tfa-chart-axis-text');
        t.textContent = String(day.date || '').slice(5);
        svg.appendChild(t);
    });
    host.appendChild(svg);
}

function renderQualityProfileChart(host, days, field, dimension) {
    host.textContent = '';
    if (!Array.isArray(days) || days.length === 0) {
        host.appendChild(el('p', 'tfa-chart-empty', 'No snapshot profile history yet.'));
        return;
    }
    const NS = SVG_NS;
    const W = 720, H = 200, padL = 42, padR = 12, padT = 14, padB = 34;
    const plotW = W - padL - padR, plotH = H - padT - padB;
    const maxTotal = Math.max(1, ...days.map((day) => {
        const list = Array.isArray(day[field]) ? day[field] : [];
        return list.reduce((sum, bucket) => sum + Number(bucket.items || 0), 0);
    }));
    const valueTotals = new Map();
    days.forEach((day) => {
        (Array.isArray(day[field]) ? day[field] : []).forEach((bucket) => {
            valueTotals.set(bucket.value, (valueTotals.get(bucket.value) || 0) + Number(bucket.items || 0));
        });
    });
    const ranked = Array.from(valueTotals.entries())
        .sort((a, b) => b[1] - a[1] || String(a[0]).localeCompare(String(b[0])))
        .slice(0, 8)
        .map((entry) => entry[0]);
    const toneFor = (value) => {
        const idx = ranked.indexOf(value);
        return idx >= 0 ? (idx % 8) : 7;
    };
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);
    svg.setAttribute('role', 'img');
    svg.setAttribute('aria-label', dimension === 'resolution' ? 'Resolution profile per snapshot day' : 'Video codec profile per snapshot day');
    svg.setAttribute('class', 'tfa-quality-chart');
    svg.setAttribute('data-tfa-quality-chart-svg', dimension);
    const svgTitle = document.createElementNS(NS, 'title');
    svgTitle.textContent = svg.getAttribute('aria-label');
    svg.appendChild(svgTitle);
    for (let i = 0; i <= 2; i += 1) {
        const y = padT + (plotH * i) / 2;
        const line = document.createElementNS(NS, 'line');
        line.setAttribute('x1', String(padL));
        line.setAttribute('x2', String(W - padR));
        line.setAttribute('y1', String(y));
        line.setAttribute('y2', String(y));
        line.setAttribute('class', 'tfa-chart-grid');
        svg.appendChild(line);
        const label = document.createElementNS(NS, 'text');
        label.setAttribute('x', String(padL - 6));
        label.setAttribute('y', String(y + 3));
        label.setAttribute('text-anchor', 'end');
        label.setAttribute('class', 'tfa-chart-axis-text');
        label.textContent = formatNumber(Math.round(maxTotal * (1 - i / 2)));
        svg.appendChild(label);
    }
    const step = plotW / days.length;
    const barW = Math.max(4, Math.min(step * 0.62, 40));
    days.forEach((day, index) => {
        const list = Array.isArray(day[field]) ? day[field] : [];
        const total = list.reduce((sum, bucket) => sum + Number(bucket.items || 0), 0);
        const x = padL + index * step + (step - barW) / 2;
        const baseline = padT + plotH;
        if (day.profile_missing || total <= 0) {
            const missingH = Math.max(8, plotH * 0.16);
            const rect = document.createElementNS(NS, 'rect');
            rect.setAttribute('x', x.toFixed(2));
            rect.setAttribute('y', (baseline - missingH).toFixed(2));
            rect.setAttribute('width', barW.toFixed(2));
            rect.setAttribute('height', missingH.toFixed(2));
            rect.setAttribute('rx', '2');
            rect.setAttribute('class', 'tfa-quality-missing-bar');
            rect.setAttribute('data-tfa-quality-missing-bar', day.date || '');
            const tip = document.createElementNS(NS, 'title');
            tip.textContent = textOrDash(day.date) + ': ' + (day.profile_missing ? 'profile not recorded' : 'no profile values');
            rect.appendChild(tip);
            svg.appendChild(rect);
            const label = document.createElementNS(NS, 'text');
            label.setAttribute('x', (x + barW / 2).toFixed(2));
            label.setAttribute('y', (baseline - missingH - 4).toFixed(2));
            label.setAttribute('text-anchor', 'middle');
            label.setAttribute('class', 'tfa-chart-axis-text');
            label.textContent = day.profile_missing ? 'missing' : 'none';
            svg.appendChild(label);
        } else {
            let acc = 0;
            list.forEach((bucket) => {
                const value = Number(bucket.items || 0);
                if (value <= 0) return;
                const h = (value / maxTotal) * plotH;
                const y = baseline - ((acc + value) / maxTotal) * plotH;
                acc += value;
                const rect = document.createElementNS(NS, 'rect');
                rect.setAttribute('x', x.toFixed(2));
                rect.setAttribute('y', y.toFixed(2));
                rect.setAttribute('width', barW.toFixed(2));
                rect.setAttribute('height', Math.max(0.5, h).toFixed(2));
                rect.setAttribute('class', 'tfa-quality-seg tfa-q-tone-' + toneFor(bucket.value));
                rect.setAttribute('data-tfa-quality-seg', dimension + ':' + (day.date || '') + ':' + (bucket.value || ''));
                const tip = document.createElementNS(NS, 'title');
                tip.textContent = textOrDash(day.date) + ' · ' + textOrDash(bucket.value) + ': ' + formatNumber(value) + ' item(s)';
                rect.appendChild(tip);
                svg.appendChild(rect);
            });
        }
    });
    const labelEvery = days.length <= 8 ? 1 : Math.ceil(days.length / 6);
    days.forEach((day, index) => {
        if (index % labelEvery !== 0 && index !== days.length - 1) return;
        const t = document.createElementNS(NS, 'text');
        t.setAttribute('x', String(padL + index * step + step / 2));
        t.setAttribute('y', String(H - 12));
        t.setAttribute('text-anchor', 'middle');
        t.setAttribute('class', 'tfa-chart-axis-text');
        t.textContent = String(day.date || '').slice(5);
        svg.appendChild(t);
    });
    host.appendChild(svg);
    if (ranked.length > 0) {
        const legend = el('ul', 'tfa-legend');
        legend.setAttribute('aria-label', 'Profile legend');
        ranked.forEach((value) => {
            const li = document.createElement('li');
            const swatch = el('span', 'tfa-legend-swatch tfa-swatch-' + toneFor(value));
            swatch.setAttribute('aria-hidden', 'true');
            li.append(swatch, el('span', '', value));
            legend.appendChild(li);
        });
        host.appendChild(legend);
    }
}

function buildPage(view) {
    ensureStyle();
    ensureExtraStyle();
    view.textContent = '';

    const wrap = el('div', 'tfa-wrap');
    wrap.setAttribute('data-tfa-page', '1');
    view.appendChild(wrap);

    const header = el('header', 'tfa-head');
    const titleBlock = el('div', 'tfa-titleblock');
    titleBlock.appendChild(el('h1', 'tfa-title', 'Analytics'));
    titleBlock.appendChild(el('p', 'tfa-sub', 'Read-only catalog, storage and playback activity overview.'));
    const note = el('p', 'tfa-note');
    note.setAttribute('role', 'note');
    note.setAttribute('data-tfa-in-memory', '1');
    note.appendChild(warningIcon());
    note.appendChild(el('span', '', 'Live telemetry is kept in memory and resets when the server restarts; playback history, catalog and activity figures come from the local database.'));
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

    const filterBar = el('div', 'tfa-filters');
    function makeField(labelText, select, dataAttr) {
        const label = el('label', 'tfa-field');
        label.appendChild(el('span', '', labelText));
        select.setAttribute('data-tfa-' + dataAttr, '1');
        label.appendChild(select);
        return label;
    }
    const rangeSelect = el('select', 'tfa-select');
    [['24h', 'Last 24 hours'], ['7d', 'Last 7 days'], ['30d', 'Last 30 days'], ['90d', 'Last 90 days']].forEach(([value, text]) => {
        const option = el('option', '', text);
        option.value = value;
        rangeSelect.appendChild(option);
    });
    const librarySelect = el('select', 'tfa-select');
    const allOption = el('option', '', 'All libraries');
    allOption.value = '';
    librarySelect.appendChild(allOption);
    filterBar.append(
        makeField('Range', rangeSelect, 'range'),
        makeField('Library', librarySelect, 'library'),
    );
    content.appendChild(filterBar);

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
        if (!err) { box.hidden = true; return; }
        box.appendChild(el('p', 'tfa-error-text', errorMessage(err)));
        const retry = el('button', 'tfa-btn small', 'Retry');
        retry.type = 'button';
        retry.setAttribute('data-tfa-retry', section);
        retry.addEventListener('click', () => {
            if (section === 'overview') loadOverview();
            else if (section === 'content') loadContent();
            else if (section === 'insights') loadInsights();
            else if (section === 'storage') loadStorage();
            else if (section === 'stale') loadStale(true);
            else if (section === 'activity') loadActivity(true);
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
    function metricCard(container, label, key, attr) {
        const card = el('div', 'tfa-metric-card');
        card.appendChild(el('dt', '', label));
        const dd = el('dd', '', '—');
        dd.setAttribute('data-tfa-' + attr, key);
        card.appendChild(dd);
        container.appendChild(card);
        return dd;
    }

    // Overview section
    const overviewSection = el('section', 'tfa-section');
    overviewSection.setAttribute('data-tfa-section', 'overview');
    overviewSection.setAttribute('aria-labelledby', 'tfa-overview-title');
    const overviewHead = el('div', 'tfa-section-head');
    const overviewTitle = el('h2', '', 'Overview');
    overviewTitle.id = 'tfa-overview-title';
    overviewHead.appendChild(overviewTitle);
    overviewSection.appendChild(overviewHead);
    overviewSection.appendChild(makeErrorBox('overview'));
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
    content.appendChild(overviewSection);

    // Playback activity history section
    const activitySection = el('section', 'tfa-section');
    activitySection.setAttribute('data-tfa-section', 'activity');
    activitySection.setAttribute('aria-labelledby', 'tfa-activity-history-title');
    const activityHead = el('div', 'tfa-section-head');
    const activityHistoryTitle = el('h2', '', 'Playback history');
    activityHistoryTitle.id = 'tfa-activity-history-title';
    activityHead.appendChild(activityHistoryTitle);
    const exportActivityBtn = el('button', 'tfa-btn small', 'Export CSV');
    exportActivityBtn.type = 'button';
    exportActivityBtn.setAttribute('data-tfa-export', 'activity');
    activityHead.appendChild(exportActivityBtn);
    activitySection.appendChild(activityHead);
    activitySection.appendChild(makeErrorBox('activity'));
    activitySection.appendChild(el('p', 'tfa-sub', 'Persisted play sessions from the local database for the selected range.'));
    const activitySummary = el('p', 'tfa-sub', '');
    activitySummary.setAttribute('data-tfa-activity-summary', '1');
    activitySection.appendChild(activitySummary);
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
    activitySection.appendChild(activityCard);
    content.appendChild(activitySection);

    // Content section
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
    contentSection.appendChild(makeErrorBox('content'));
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
    const extremesList = el('dl', 'tfa-extremes');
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
    content.appendChild(contentSection);

    // Content insights section (D30, DIV-68)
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
    insightsSection.appendChild(makeErrorBox('insights'));
    insightsSection.appendChild(el('p', 'tfa-sub', 'Treemaps, rating spread and snapshot-backed growth and quality trends for the selected library. Snapshot sections use a 90-day window; a trend requires at least two daily snapshots.'));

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

    const growthSub = el('div', 'tfa-subsection');
    growthSub.appendChild(makeInsightsHead('Storage growth trend', 'growth'));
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
    growthSub.appendChild(growthChartCard);
    const growthTable = insightsTable(['Date', 'Items', 'Total storage', 'Watched', 'Libraries'], 'Snapshot growth by day', 'growth-body');
    growthSub.appendChild(growthTable.card);
    const insightsGrowthBody = growthTable.body;
    insightsSection.appendChild(growthSub);

    const qualitySub = el('div', 'tfa-subsection');
    qualitySub.appendChild(makeInsightsHead('Quality evolution', 'quality'));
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
    qualitySub.appendChild(qualityChartCard);
    qualitySub.appendChild(el('p', 'tfa-insight-note', 'Days marked "Profile not recorded" are snapshot rows written before profile capture or without stored profile data.'));
    const qualityTable = insightsTable(['Date', 'Profile', 'Resolution profile', 'Video codec profile'], 'Snapshot quality profile by day', 'quality-body');
    qualitySub.appendChild(qualityTable.card);
    const insightsQualityBody = qualityTable.body;
    insightsSection.appendChild(qualitySub);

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
    content.appendChild(insightsSection);

    // Storage section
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
    storageSection.appendChild(makeErrorBox('storage'));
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
    content.appendChild(storageSection);

    // Stale section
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
    staleSection.appendChild(makeErrorBox('stale'));
    const staleSummary = el('p', 'tfa-sub', '');
    staleSummary.setAttribute('data-tfa-stale-total', '1');
    staleSummary.textContent = 'Never played by any user, or last played before the selected period.';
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
    staleFoot.append(staleMoreBtn, staleStatus);
    staleCard.appendChild(staleFoot);
    staleSection.appendChild(staleCard);
    content.appendChild(staleSection);

    const state = {
        range: '24h', library: '', mediaType: 'all', dimension: 'resolution', staleDays: '30',
        overview: { status: 'idle', data: null, error: null },
        content: { status: 'idle', data: null, error: null },
        insights: { status: 'idle', data: null, error: null },
        storage: { status: 'idle', data: null, error: null },
        stale: { status: 'idle', data: null, items: [], total: 0, offset: 0, error: null, loadingMore: false },
        activity: { status: 'idle', data: null, items: [], buckets: [], total: 0, offset: 0, error: null, loadingMore: false },
        refreshing: false,
        lastUpdated: null,
    };
    let staleSeq = 0;
    let activitySeq = 0;
    let cleaned = false;
    let autoTimer = null;
    const noToken = !sessionToken();

    function updateGlobalErrors() {
        const errs = [state.overview.error, state.content.error, state.insights.error, state.storage.error, state.stale.error, state.activity.error];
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
        if (!state.lastUpdated) { updatedValue.textContent = 'Never'; return; }
        const time = document.createElement('time');
        time.dateTime = state.lastUpdated.toISOString();
        time.textContent = state.lastUpdated.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
        updatedValue.appendChild(time);
    }
    function pick(value, pending, formatter) {
        if (value !== undefined && value !== null) return formatter ? formatter(value) : formatNumber(value);
        return pending ? 'Loading…' : '—';
    }
    function emptyState(title, hint) {
        const box = el('div', 'tfa-empty');
        if (title) box.appendChild(el('p', 'tfa-empty-title', title));
        if (hint) box.appendChild(el('p', '', hint));
        return box;
    }
    function renderColumnChart(host, points, options) {
        host.textContent = '';
        const any = points.some((p) => Number(p.value || 0) > 0);
        if (!points.length || !any) {
            const empty = el('p', 'tfa-chart-empty', options.emptyTitle || 'No data recorded yet.');
            host.appendChild(empty);
            return;
        }
        const NS = 'http://www.w3.org/2000/svg';
        const W = 720, H = 200, padL = 44, padR = 12, padT = 16, padB = 38;
        const plotW = W - padL - padR;
        const plotH = H - padT - padB;
        const rawMax = Math.max(1, ...points.map((p) => Number(p.value || 0)));
        const maxVal = Math.max(4, Math.ceil(rawMax / 4) * 4);
        const svg = document.createElementNS(NS, 'svg');
        svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);
        svg.setAttribute('role', 'img');
        svg.setAttribute('aria-label', options.ariaLabel || 'Bar chart');
        const title = document.createElementNS(NS, 'title');
        title.textContent = options.ariaLabel || 'Bar chart';
        svg.appendChild(title);
        for (let g = 0; g <= 4; g += 1) {
            const y = padT + (plotH * g) / 4;
            const line = document.createElementNS(NS, 'line');
            line.setAttribute('x1', String(padL));
            line.setAttribute('x2', String(W - padR));
            line.setAttribute('y1', String(y));
            line.setAttribute('y2', String(y));
            line.setAttribute('class', 'tfa-chart-grid');
            svg.appendChild(line);
            const label = document.createElementNS(NS, 'text');
            label.setAttribute('x', String(padL - 6));
            label.setAttribute('y', String(y + 3));
            label.setAttribute('text-anchor', 'end');
            label.setAttribute('class', 'tfa-chart-axis-text');
            label.textContent = formatNumber(Math.round(maxVal * (1 - g / 4)));
            svg.appendChild(label);
        }
        const step = plotW / points.length;
        const barW = Math.max(2, Math.min(step * 0.66, 36));
        points.forEach((p, index) => {
            const value = Number(p.value || 0);
            const h = (value / maxVal) * plotH;
            const x = padL + index * step + (step - barW) / 2;
            const y = padT + plotH - h;
            const rect = document.createElementNS(NS, 'rect');
            rect.setAttribute('x', String(x));
            rect.setAttribute('y', String(y));
            rect.setAttribute('width', String(barW));
            rect.setAttribute('height', String(Math.max(0, h)));
            rect.setAttribute('rx', '2');
            rect.setAttribute('class', 'tfa-chart-bar');
            rect.setAttribute('data-tfa-chart-index', String(index));
            const tip = document.createElementNS(NS, 'title');
            tip.textContent = p.title || (p.label + ': ' + formatNumber(value));
            rect.appendChild(tip);
            svg.appendChild(rect);
        });
        const labelEvery = points.length <= 12 ? 1 : Math.ceil(points.length / 6);
        points.forEach((p, index) => {
            if (index % labelEvery !== 0 && index !== points.length - 1) return;
            const t = document.createElementNS(NS, 'text');
            t.setAttribute('x', String(padL + index * step + step / 2));
            t.setAttribute('y', String(H - 12));
            t.setAttribute('text-anchor', 'middle');
            t.setAttribute('class', 'tfa-chart-axis-text');
            t.textContent = p.label;
            svg.appendChild(t);
        });
        host.appendChild(svg);
    }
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
            body.appendChild(el('span', 'tfa-warning-code', ' ' + textOrDash(w.code)));
            body.appendChild(el('p', '', textOrDash(w.message)));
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
            dd.appendChild(el('span', 'tfa-extreme-name', textOrDash(item.name || item.id)));
            const parts = [textOrDash(item.type), textOrDash(item.library_name)];
            if (key === 'largest' || key === 'smallest') parts.push(formatBytes(item.size_bytes));
            else if (key === 'longest' || key === 'shortest') parts.push(formatDuration(item.runtime_seconds));
            else parts.push(formatDateOnly(item.date_created));
            dd.appendChild(el('span', 'tfa-extreme-meta', parts.filter((p) => p && p !== '—').join(' · ')));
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
                        cell('Name', el('span', 'tfa-strong', textOrDash(item.name)), el('span', 'tfa-meta', item.id || '')),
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
                        cell('Name', el('span', 'tfa-strong', textOrDash(item.name)), el('span', 'tfa-meta', item.id || '')),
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
                        cell('Name', el('span', 'tfa-strong', textOrDash(item.name)), el('span', 'tfa-meta', item.id || '')),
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

        // Growth trend from daily snapshots.
        const win = data && data.snapshot_window ? data.snapshot_window : {};
        if (pending) {
            insightsGrowthCoverage.textContent = 'Loading snapshot growth trend…';
            insightsGrowthInsufficient.hidden = true;
            insightsGrowthHost.textContent = '';
            insightsGrowthHost.appendChild(el('p', 'tfa-chart-empty', 'Loading snapshot history…'));
            insightsGrowthEstimate.textContent = '';
            insightsGrowthBody.textContent = '';
            insightsGrowthBody.appendChild(stateCell(5, 'Loading snapshot growth…'));
        } else if (!data) {
            insightsGrowthCoverage.textContent = 'Snapshot growth unavailable.';
            insightsGrowthInsufficient.hidden = true;
            insightsGrowthHost.textContent = '';
            insightsGrowthHost.appendChild(el('p', 'tfa-chart-empty', 'No snapshot data available.'));
            insightsGrowthEstimate.textContent = '';
            insightsGrowthBody.textContent = '';
            insightsGrowthBody.appendChild(stateCell(5, 'Snapshot growth unavailable.'));
        } else {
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
            } else {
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
        }

        // Quality evolution from snapshot profiles.
        if (pending) {
            insightsQualityCoverage.textContent = 'Loading snapshot quality profiles…';
            insightsQualityResolutionHost.textContent = '';
            insightsQualityResolutionHost.appendChild(el('p', 'tfa-chart-empty', 'Loading profile history…'));
            insightsQualityCodecHost.textContent = '';
            insightsQualityCodecHost.appendChild(el('p', 'tfa-chart-empty', 'Loading profile history…'));
            insightsQualityBody.textContent = '';
            insightsQualityBody.appendChild(stateCell(4, 'Loading quality evolution…'));
        } else if (!data) {
            insightsQualityCoverage.textContent = 'Snapshot quality profiles unavailable.';
            insightsQualityResolutionHost.textContent = '';
            insightsQualityResolutionHost.appendChild(el('p', 'tfa-chart-empty', 'No profile history available.'));
            insightsQualityCodecHost.textContent = '';
            insightsQualityCodecHost.appendChild(el('p', 'tfa-chart-empty', 'No profile history available.'));
            insightsQualityBody.textContent = '';
            insightsQualityBody.appendChild(stateCell(4, 'Quality evolution unavailable.'));
        } else {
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
            } else {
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
                        cell('Resolution', resolutionNode),
                        cell('Video codec', codecNode),
                    );
                    insightsQualityBody.appendChild(tr);
                });
            }
        }

        // Audio coverage panel.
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
    function renderExtreme(container, item, pending) {
        container.textContent = '';
        if (pending) { container.textContent = 'Loading…'; return; }
        if (!item) { container.textContent = '—'; return; }
        container.appendChild(el('span', 'tfa-extreme-name', textOrDash(item.name || item.id)));
        container.appendChild(el('span', 'tfa-extreme-meta', [textOrDash(item.type), textOrDash(item.library_name), formatBytes(item.size_bytes)].filter((p) => p && p !== '—').join(' · ')));
    }
    function renderStorage() {
        const data = state.storage.status === 'ok' ? state.storage.data : null;
        const pending = state.storage.status === 'loading' || state.storage.status === 'idle';
        storageMetrics.libraries.textContent = pick(data && Array.isArray(data.libraries) ? data.libraries.length : undefined, pending);
        storageMetrics.items.textContent = pick(data && data.items, pending);
        storageMetrics['total-bytes'].textContent = pick(data && data.total_bytes, pending, formatBytes);
        renderExtreme(storageLargestDd, data && data.largest, pending);
        renderExtreme(storageSmallestDd, data && data.smallest, pending);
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
            const name = el('span', 'tfa-strong', textOrDash(item.name));
            tr.append(
                cell('Item', name, el('span', 'tfa-meta', item.id || '')),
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
    function renderActivity() {
        const activity = state.activity;
        activityBody.textContent = '';
        activityMoreBtn.hidden = true;
        activityMoreBtn.disabled = activity.loadingMore;
        activityMoreBtn.textContent = activity.loadingMore ? 'Loading…' : 'Load more';
        activityStatus.textContent = '';
        if (activity.status === 'loading' || activity.status === 'idle') {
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
        const plays = activity.buckets.reduce((sum, b) => sum + Number(b.plays || 0), 0);
        const completed = activity.buckets.reduce((sum, b) => sum + Number(b.completed || 0), 0);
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
            const itemName = el('span', 'tfa-strong', textOrDash(item.item_name || item.item_id));
            const method = el('span', 'tfa-badge', textOrDash(item.play_method));
            const position = el('span', 'tfa-nowrap', formatDuration(item.position_seconds));
            const duration = el('span', 'tfa-nowrap', formatDuration(item.duration_seconds));
            const completedBadge = el('span', 'tfa-badge' + (item.completed ? ' ok' : ''), item.completed ? 'Yes' : 'No');
            tr.append(
                started,
                cell('Owner', ...ownerNodes),
                cell('Device', device),
                cell('Item', itemName),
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

    function syncLibraryOptions() {
        const data = state.storage.status === 'ok' ? state.storage.data : null;
        const libs = data && Array.isArray(data.libraries) ? data.libraries : [];
        const current = state.library;
        librarySelect.textContent = '';
        const all = el('option', '', 'All libraries');
        all.value = '';
        librarySelect.appendChild(all);
        libs.forEach((lib) => {
            const option = el('option', '', textOrDash(lib.name));
            option.value = lib.id || '';
            librarySelect.appendChild(option);
        });
        librarySelect.value = current;
        if (librarySelect.value !== current) {
            librarySelect.value = '';
            state.library = '';
        }
    }
    async function loadOverview() {
        state.overview = { status: 'loading', data: null, error: null };
        setSectionError('overview', null);
        renderOverview();
        try {
            const params = new URLSearchParams();
            params.set('range', state.range);
            if (state.library) params.set('library', state.library);
            const data = await apiGet('/analytics/overview?' + params.toString());
            state.overview = { status: 'ok', data, error: null };
        } catch (err) {
            state.overview = { status: 'error', data: null, error: err };
        }
        setSectionError('overview', state.overview.error);
        renderOverview();
        updateGlobalErrors();
    }
    async function loadContent() {
        state.content = { status: 'loading', data: null, error: null };
        setSectionError('content', null);
        renderContent();
        try {
            const params = new URLSearchParams();
            params.set('media_type', state.mediaType);
            params.set('limit', '10');
            if (state.library) params.set('library', state.library);
            const data = await apiGet('/analytics/content?' + params.toString());
            state.content = { status: 'ok', data, error: null };
        } catch (err) {
            state.content = { status: 'error', data: null, error: err };
        }
        setSectionError('content', state.content.error);
        renderContent();
        updateGlobalErrors();
    }
    async function loadInsights() {
        state.insights = { status: 'loading', data: null, error: null };
        setSectionError('insights', null);
        renderInsights();
        try {
            const params = new URLSearchParams();
            params.set('limit', '20');
            params.set('days', '90');
            if (state.library) params.set('library', state.library);
            const data = await apiGet('/analytics/content-insights?' + params.toString());
            state.insights = { status: 'ok', data, error: null };
        } catch (err) {
            state.insights = { status: 'error', data: null, error: err };
        }
        setSectionError('insights', state.insights.error);
        renderInsights();
        updateGlobalErrors();
    }
    async function loadStorage() {
        state.storage = { status: 'loading', data: null, error: null };
        setSectionError('storage', null);
        renderStorage();
        try {
            const data = await apiGet('/analytics/storage');
            state.storage = { status: 'ok', data, error: null };
        } catch (err) {
            state.storage = { status: 'error', data: null, error: err };
        }
        syncLibraryOptions();
        setSectionError('storage', state.storage.error);
        renderStorage();
        updateGlobalErrors();
    }
    async function loadStale(reset) {
        const seq = ++staleSeq;
        if (reset) {
            state.stale = { status: 'loading', data: null, items: [], total: 0, offset: 0, error: null, loadingMore: false };
            setSectionError('stale', null);
        } else {
            state.stale.loadingMore = true;
            state.stale.error = null;
            setSectionError('stale', null);
        }
        renderStale();
        try {
            const params = new URLSearchParams();
            params.set('days', state.staleDays);
            params.set('limit', '50');
            params.set('offset', String(reset ? 0 : state.stale.items.length));
            if (state.library) params.set('library', state.library);
            const data = await apiGet('/analytics/stale?' + params.toString());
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
        setSectionError('stale', state.stale.error);
        renderStale();
        updateGlobalErrors();
    }
    async function loadActivity(reset) {
        const seq = ++activitySeq;
        if (reset) {
            state.activity = { status: 'loading', data: null, items: [], buckets: [], total: 0, offset: 0, error: null, loadingMore: false };
            setSectionError('activity', null);
        } else {
            state.activity.loadingMore = true;
            state.activity.error = null;
            setSectionError('activity', null);
        }
        renderActivity();
        try {
            const params = new URLSearchParams();
            params.set('range', state.range);
            params.set('limit', '25');
            params.set('offset', String(reset ? 0 : state.activity.offset));
            if (state.library) params.set('library', state.library);
            const data = await apiGet('/analytics/activity?' + params.toString());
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
        setSectionError('activity', state.activity.error);
        renderActivity();
        updateGlobalErrors();
    }

    async function refreshAll() {
        if (state.refreshing || noToken) return;
        state.refreshing = true;
        refreshBtn.disabled = true;
        wrap.setAttribute('aria-busy', 'true');
        content.setAttribute('aria-busy', 'true');
        try {
            await Promise.all([loadOverview(), loadContent(), loadInsights(), loadStorage(), loadStale(true), loadActivity(true)]);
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
        if (autoTimer !== null) { window.clearInterval(autoTimer); autoTimer = null; }
    }
    function scheduleTimer() {
        stopTimer();
        if (cleaned || noToken || !autoToggle.checked || document.hidden) return;
        const seconds = Math.max(5, Number(intervalSelect.value) || 10);
        autoTimer = window.setInterval(() => {
            if (!view.isConnected) { cleanup(); return; }
            if (!document.hidden && !state.refreshing) refreshAll();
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
    function onVisibility() { if (document.hidden) stopTimer(); else scheduleTimer(); }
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
    rangeSelect.addEventListener('change', () => { state.range = rangeSelect.value; loadOverview(); loadActivity(true); });
    librarySelect.addEventListener('change', () => {
        state.library = librarySelect.value;
        loadOverview();
        loadContent();
        loadInsights();
        loadStale(true);
        loadActivity(true);
    });
    contentMediaSelect.addEventListener('change', () => { state.mediaType = contentMediaSelect.value; loadContent(); });
    dimensionSelect.addEventListener('change', () => { state.dimension = dimensionSelect.value; renderContent(); });
    staleDaysSelect.addEventListener('change', () => { state.staleDays = staleDaysSelect.value; loadStale(true); });
    staleMoreBtn.addEventListener('click', () => {
        if (state.stale.loadingMore || state.stale.items.length >= state.stale.total) return;
        loadStale(false);
    });
    activityMoreBtn.addEventListener('click', () => {
        if (state.activity.loadingMore || state.activity.items.length >= state.activity.total) return;
        loadActivity(false);
    });
    exportContentBtn.addEventListener('click', () => {
        const data = state.content.status === 'ok' ? state.content.data : null;
        if (!data) return;
        const rows = [['dimension', 'value', 'items', 'bytes']];
        Object.keys(data.distributions || {}).forEach((dim) => {
            (data.distributions[dim] || []).forEach((row) => rows.push([dim, row.value, row.items, row.bytes]));
        });
        downloadCsv('tinyfin-content.csv', rows);
    });
    exportStorageBtn.addEventListener('click', () => {
        const data = state.storage.status === 'ok' ? state.storage.data : null;
        if (!data) return;
        const rows = [['library', 'collection_type', 'items', 'movies', 'series', 'episodes', 'audio', 'watched_items', 'total_bytes']];
        (data.libraries || []).forEach((lib) => rows.push([lib.name, lib.collection_type, lib.items, lib.movies, lib.series, lib.episodes, lib.audio, lib.watched_items, lib.total_bytes]));
        downloadCsv('tinyfin-storage.csv', rows);
    });
    exportStaleBtn.addEventListener('click', () => {
        const rows = [['id', 'name', 'type', 'library_name', 'size_bytes', 'last_played_at', 'never_played']];
        (state.stale.items || []).forEach((item) => rows.push([item.id, item.name, item.type, item.library_name, item.size_bytes, item.last_played_at || '', item.never_played]));
        downloadCsv('tinyfin-stale.csv', rows);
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
    function insightsData() {
        return state.insights.status === 'ok' ? state.insights.data : null;
    }
    insightsExports.movies.addEventListener('click', () => {
        const data = insightsData();
        if (!data) return;
        const rows = [['id', 'name', 'library_name', 'size_bytes', 'resolution', 'video_codec', 'watched']];
        ((data.movies && data.movies.items) || []).forEach((item) => rows.push([item.id, item.name, item.library_name, item.size_bytes, item.resolution, item.video_codec, item.watched]));
        downloadCsv('tinyfin-insights-movies.csv', rows);
    });
    insightsExports.series.addEventListener('click', () => {
        const data = insightsData();
        if (!data) return;
        const rows = [['id', 'name', 'library_name', 'size_bytes', 'episode_count', 'season_count', 'community_rating', 'watched']];
        ((data.series && data.series.items) || []).forEach((item) => rows.push([item.id, item.name, item.library_name, item.size_bytes, item.episode_count, item.season_count, item.community_rating, item.watched]));
        downloadCsv('tinyfin-insights-series.csv', rows);
    });
    insightsExports.ratings.addEventListener('click', () => {
        const data = insightsData();
        if (!data) return;
        const rows = [['id', 'name', 'community_rating', 'production_year', 'runtime_seconds', 'size_bytes']];
        ((data.rating_scatter && data.rating_scatter.items) || []).forEach((item) => rows.push([item.id, item.name, item.community_rating, item.production_year, item.runtime_seconds, item.size_bytes]));
        downloadCsv('tinyfin-insights-ratings.csv', rows);
    });
    insightsExports.growth.addEventListener('click', () => {
        const data = insightsData();
        if (!data) return;
        const rows = [['date', 'total_bytes', 'items', 'watched_items', 'libraries']];
        ((data.growth && data.growth.days) || []).forEach((day) => rows.push([day.date, day.total_bytes, day.items, day.watched_items, day.libraries]));
        downloadCsv('tinyfin-insights-growth.csv', rows);
    });
    insightsExports.quality.addEventListener('click', () => {
        const data = insightsData();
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
    insightsExports.audio.addEventListener('click', () => {
        const data = insightsData();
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
    renderContent();
    renderInsights();
    renderStorage();
    renderStale();
    renderActivity();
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
