// Shared helpers, styles and page chrome for the Tinyfin Analytics pages
// (docs/24-telemetry-analytics.md, docs/17-native-api.md). Served by the
// native UI asset handler under /web/tinyfin/ (and /tinyfin/) and imported
// dynamically by the Overview, Playback, Content and Storage & quality page
// controllers. Plain DOM and CSS with the Jellyfin theme variables; no chart
// library and no external dependency.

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
  .tfa-extremes { grid-template-columns: minmax(0, 1fr); }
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
.tfa-art {
  flex: 0 0 auto; display: inline-flex; align-items: center; justify-content: center;
  width: 48px; height: 72px; border: 1px solid var(--tfa-divider); border-radius: 6px;
  overflow: hidden; background: rgba(128,128,128,.14); color: var(--tfa-muted);
  font-size: .92rem; font-weight: 700; line-height: 1; user-select: none;
}
.tfa-art.tfa-art-audio { width: 48px; height: 48px; }
.tfa-art img { display: block; width: 100%; height: 100%; object-fit: cover; }
.tfa-art[data-tfa-art-state="loading"] { background: rgba(128,128,128,.18); }
.tfa-art-placeholder {
  display: flex; align-items: center; justify-content: center;
  width: 100%; height: 100%; color: var(--tfa-muted); font-size: .92rem; font-weight: 700;
  background-image: linear-gradient(135deg, rgba(128,128,128,.12), rgba(128,128,128,.22));
}
.tfa-name-row { display: flex; align-items: center; gap: 10px; min-width: 0; }
.tfa-name-row .tfa-cell { min-width: 0; }
.tfa-table td[data-label="Type"] .tfa-cell,
.tfa-table td[data-label="Resolution"] .tfa-cell,
.tfa-table td[data-label="Codec"] .tfa-cell,
.tfa-table td[data-label="Episodes"] .tfa-cell,
.tfa-table td[data-label="Seasons"] .tfa-cell,
.tfa-table td[data-label="Rating"] .tfa-cell,
.tfa-table td[data-label="Year"] .tfa-cell,
.tfa-table td[data-label="Watched"] .tfa-cell { white-space: nowrap; overflow-wrap: normal; }
.tfa-extreme-head { display: flex; align-items: center; gap: 10px; min-width: 0; }
.tfa-extreme-head .tfa-art { margin: 0; }
.tfa-extreme-text { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.tfa-glance-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); gap: 12px; margin: 0; padding: 0; list-style: none; }
.tfa-glance-item { min-width: 0; }
.tfa-glance-link {
  display: flex; flex-direction: column; gap: 6px; min-height: 100%;
  padding: 14px 15px; border: 1px solid var(--tfa-divider); border-radius: 10px;
  background: rgba(128,128,128,.05); color: var(--tfa-fg); text-decoration: none;
  transition: background .15s ease, border-color .15s ease;
}
.tfa-glance-link:hover { background: rgba(128,128,128,.14); border-color: color-mix(in srgb, var(--tfa-primary) 55%, transparent); }
.tfa-glance-link:focus-visible { outline: 2px solid var(--tfa-primary); outline-offset: 2px; }
.tfa-glance-title { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin: 0; color: var(--tfa-fg); font-size: .96rem; font-weight: 600; line-height: 1.3; }
.tfa-glance-arrow { color: var(--tfa-primary); font-weight: 700; }
.tfa-glance-value { margin: 0; color: var(--tfa-muted); font-size: .84rem; line-height: 1.45; overflow-wrap: anywhere; }
.tfa-audio-items { list-style: none; margin: 12px 0 0; padding: 0; display: grid; grid-template-columns: minmax(0, 1fr); gap: 8px; }
.tfa-audio-items:empty { display: none; }
@media (min-width: 900px) {
  .tfa-audio-items { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .tfa-extremes.tfa-extremes-wide { grid-template-columns: repeat(3, minmax(0, 1fr)); }
}
.tfa-audio-item {
  display: flex; align-items: center; gap: 10px; min-width: 0;
  padding: 8px 10px; border: 1px solid var(--tfa-divider); border-radius: 8px; background: rgba(128,128,128,.04);
}
.tfa-audio-item-text { display: flex; flex-direction: column; gap: 2px; min-width: 0; flex: 1 1 auto; }
.tfa-audio-item-name { font-weight: 600; overflow-wrap: anywhere; }
.tfa-audio-item-meta { color: var(--tfa-muted); font-size: .76rem; line-height: 1.35; overflow-wrap: anywhere; }
.tfa-audio-item-side { display: flex; flex-direction: column; align-items: flex-end; gap: 3px; flex: 0 0 auto; text-align: right; }
@media (max-width: 600px) {
  .tfa-glance-grid { grid-template-columns: minmax(0, 1fr); }
  .tfa-name-row { align-items: flex-start; }
  .tfa-audio-item { align-items: flex-start; }
}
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

function metricCard(container, label, key, attr) {
    const card = el('div', 'tfa-metric-card');
    card.appendChild(el('dt', '', label));
    const dd = el('dd', '', '—');
    dd.setAttribute('data-tfa-' + attr, key);
    card.appendChild(dd);
    container.appendChild(card);
    return dd;
}

function stateCell(colSpan, title, hint) {
    const tr = document.createElement('tr');
    const td = el('td', 'tfa-state-cell');
    td.colSpan = colSpan;
    const empty = emptyState(title, hint);
    td.appendChild(empty);
    tr.appendChild(td);
    return tr;
}

function cell(label, ...nodes) {
    const td = document.createElement('td');
    td.setAttribute('data-label', label);
    const holder = el('div', 'tfa-cell');
    nodes.forEach((node) => holder.appendChild(node));
    td.appendChild(holder);
    return td;
}

function emptyState(title, hint) {
    const box = el('div', 'tfa-empty');
    if (title) box.appendChild(el('p', 'tfa-empty-title', title));
    if (hint) box.appendChild(el('p', '', hint));
    return box;
}

function selectField(labelText, dataAttr, pairs, initialValue) {
    const label = el('label', 'tfa-field');
    label.appendChild(el('span', '', labelText));
    const select = el('select', 'tfa-select');
    select.setAttribute('data-tfa-' + dataAttr, '1');
    (pairs || []).forEach(([value, text]) => {
        const option = el('option', '', text);
        option.value = value;
        if (initialValue !== undefined && value === initialValue) option.selected = true;
        select.appendChild(option);
    });
    label.appendChild(select);
    return { label, select };
}

function artKindFor(item) {
    if (item && item.type === 'Audio') return 'audio';
    return 'poster';
}

function artworkUrl(item, kind) {
    if (!item) return '';
    const tag = item.primary_image_tag ? String(item.primary_image_tag) : '';
    const owner = item.primary_image_item_id ? String(item.primary_image_item_id) : '';
    const itemID = owner || String(item.id || item.item_id || '');
    if (!tag || !itemID) return '';
    const box = kind === 'audio' ? 96 : 144;
    const itemPath = '/Items/' + encodeURIComponent(itemID) + '/Images/Primary?tag=' + encodeURIComponent(tag) +
        '&fillWidth=96&fillHeight=' + box + '&quality=85';
    try {
        return new URL(itemPath, import.meta.url).href;
    } catch (err) {
        return itemPath;
    }
}

function artworkInitial(item) {
    const raw = String((item && (item.name || item.item_name || item.album || item.id || item.item_id)) || '');
    const match = raw.match(/[A-Za-z0-9]/);
    return match ? match[0].toUpperCase() : '?';
}

function artworkPlaceholder(item) {
    return el('span', 'tfa-art-placeholder', artworkInitial(item));
}

function artworkNode(item, kind) {
    const artKind = kind || artKindFor(item);
    const art = el('span', 'tfa-art' + (artKind === 'audio' ? ' tfa-art-audio' : ''));
    art.setAttribute('data-tfa-art', artKind);
    art.setAttribute('aria-hidden', 'true');
    const url = artworkUrl(item, artKind);
    if (!url) {
        art.setAttribute('data-tfa-art-state', 'missing');
        art.appendChild(artworkPlaceholder(item));
        return art;
    }
    art.setAttribute('data-tfa-art-state', 'loading');
    const img = document.createElement('img');
    img.alt = '';
    img.setAttribute('loading', 'lazy');
    img.setAttribute('decoding', 'async');
    img.width = 48;
    img.height = artKind === 'audio' ? 48 : 72;
    img.addEventListener('load', () => {
        if (img.parentNode === art) art.setAttribute('data-tfa-art-state', 'loaded');
    });
    img.addEventListener('error', () => {
        art.setAttribute('data-tfa-art-state', 'error');
        art.textContent = '';
        art.appendChild(artworkPlaceholder(item));
    });
    img.src = url;
    art.appendChild(img);
    return art;
}

function nameWithArt(item, kind, primaryText, ...secondary) {
    const row = el('div', 'tfa-name-row');
    row.appendChild(artworkNode(item, kind));
    const text = el('div', 'tfa-cell');
    text.appendChild(el('span', 'tfa-strong', textOrDash(primaryText)));
    secondary.forEach((node) => {
        if (node === undefined || node === null) return;
        if (typeof node === 'string') text.appendChild(el('span', 'tfa-meta', node));
        else text.appendChild(node);
    });
    row.appendChild(text);
    return row;
}

function createAnalyticsPage(view, options) {
    const opts = options || {};
    ensureStyle();
    ensureExtraStyle();
    if (activeCleanup) {
        try { activeCleanup(); } catch (err) { /* ignore stale cleanup */ }
        activeCleanup = null;
    }
    view.textContent = '';

    const wrap = el('div', 'tfa-wrap');
    wrap.setAttribute('data-tfa-page', '1');
    view.appendChild(wrap);

    const header = el('header', 'tfa-head');
    const titleBlock = el('div', 'tfa-titleblock');
    titleBlock.appendChild(el('h1', 'tfa-title', opts.title || 'Analytics'));
    if (opts.subtitle) titleBlock.appendChild(el('p', 'tfa-sub', opts.subtitle));
    const note = el('p', 'tfa-note');
    note.setAttribute('role', 'note');
    note.setAttribute('data-tfa-in-memory', '1');
    note.appendChild(warningIcon());
    note.appendChild(el('span', '', opts.note || 'Live telemetry is kept in memory and resets when the server restarts; playback history, catalog and activity figures come from the local database.'));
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
    content.appendChild(filterBar);
    let rangeSelect = null;
    if (opts.showRange !== false) {
        const rangeField = selectField('Range', 'range', [
            ['24h', 'Last 24 hours'], ['7d', 'Last 7 days'], ['30d', 'Last 30 days'], ['90d', 'Last 90 days'],
        ], '24h');
        rangeSelect = rangeField.select;
        filterBar.appendChild(rangeField.label);
    }
    let librarySelect = null;
    if (opts.showLibrary !== false) {
        const libraryField = selectField('Library', 'library', [['', 'All libraries']], '');
        librarySelect = libraryField.select;
        filterBar.appendChild(libraryField.label);
    }

    const errorBoxes = new Map();
    const rangeListeners = [];
    const libraryListeners = [];
    let cleaned = false;
    let autoTimer = null;
    let refreshing = false;
    let lastUpdated = null;
    let loadAllFn = null;
    const noToken = !sessionToken();

    function makeErrorBox(section, retryFn) {
        const box = el('div', 'tfa-error');
        box.setAttribute('data-tfa-error', section);
        box.setAttribute('role', 'alert');
        box.hidden = true;
        errorBoxes.set(section, { box, retry: retryFn });
        return box;
    }
    function setError(section, err) {
        const entry = errorBoxes.get(section);
        if (!entry) return;
        const { box, retry } = entry;
        box.textContent = '';
        if (!err) { box.hidden = true; return; }
        box.appendChild(el('p', 'tfa-error-text', errorMessage(err)));
        const retryBtn = el('button', 'tfa-btn small', 'Retry');
        retryBtn.type = 'button';
        retryBtn.setAttribute('data-tfa-retry', section);
        retryBtn.addEventListener('click', () => { if (typeof retry === 'function') retry(); });
        box.appendChild(retryBtn);
        box.hidden = false;
    }
    function setForbidden(errs) {
        const forbidden = (errs || []).find((err) => err && err.status === 403);
        if (forbidden) {
            forbiddenBox.textContent = 'Access denied. Administrator access with the system:read scope is required to view analytics.';
            forbiddenBox.hidden = false;
        } else {
            forbiddenBox.textContent = '';
            forbiddenBox.hidden = true;
        }
    }
    function setLibraryOptions(libs) {
        if (!librarySelect) return;
        const current = librarySelect.value;
        librarySelect.textContent = '';
        const all = el('option', '', 'All libraries');
        all.value = '';
        librarySelect.appendChild(all);
        (Array.isArray(libs) ? libs : []).forEach((lib) => {
            const option = el('option', '', textOrDash(lib.name));
            option.value = lib.id || '';
            librarySelect.appendChild(option);
        });
        librarySelect.value = current;
        if (librarySelect.value !== current) {
            librarySelect.value = '';
            libraryListeners.forEach((fn) => { try { fn(''); } catch (err) { console.warn('[tinyfin analytics]', err); } });
        }
    }
    function libraryValue() { return librarySelect ? librarySelect.value : ''; }
    function rangeValue() { return rangeSelect ? rangeSelect.value : ''; }
    function onRangeChange(fn) { if (typeof fn === 'function') rangeListeners.push(fn); }
    function onLibraryChange(fn) { if (typeof fn === 'function') libraryListeners.push(fn); }
    function renderLastUpdated() {
        updatedValue.textContent = '';
        if (!lastUpdated) { updatedValue.textContent = 'Never'; return; }
        const time = document.createElement('time');
        time.dateTime = lastUpdated.toISOString();
        time.textContent = lastUpdated.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
        updatedValue.appendChild(time);
    }
    async function runRefresh(fn) {
        if (refreshing || noToken) return;
        refreshing = true;
        refreshBtn.disabled = true;
        wrap.setAttribute('aria-busy', 'true');
        content.setAttribute('aria-busy', 'true');
        try {
            await fn();
            lastUpdated = new Date();
            renderLastUpdated();
        } catch (err) {
            console.error('tinyfin-analytics: refresh failed', err);
        } finally {
            refreshing = false;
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
            if (!document.hidden && !refreshing && loadAllFn) runRefresh(loadAllFn);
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
        if (!view.isConnected || hash.indexOf('configurationpage?name=' + (opts.pageName || '')) === -1) cleanup();
    }
    function cleanup() {
        if (cleaned) return;
        cleaned = true;
        stopTimer();
        document.removeEventListener('visibilitychange', onVisibility);
        window.removeEventListener('hashchange', onHashChange);
        if (activeCleanup === cleanup) activeCleanup = null;
    }
    function onViewShow() {
        if (!cleaned) return;
        const hash = window.location.hash || '';
        if (hash.indexOf('configurationpage?name=' + (opts.pageName || '')) === -1) return;
        if (activeCleanup && activeCleanup !== cleanup) {
            try { activeCleanup(); } catch (err) { /* ignore stale cleanup */ }
        }
        cleaned = false;
        document.addEventListener('visibilitychange', onVisibility);
        window.addEventListener('hashchange', onHashChange);
        activeCleanup = cleanup;
        updateAutoUi();
        if (loadAllFn) runRefresh(loadAllFn);
    }
    function onViewDestroy() {
        cleanup();
        view.removeEventListener('viewshow', onViewShow);
        view.removeEventListener('viewdestroy', onViewDestroy);
    }
    function start(fn, initialRender) {
        loadAllFn = fn;
        autoToggle.addEventListener('change', updateAutoUi);
        intervalSelect.addEventListener('change', updateAutoUi);
        document.addEventListener('visibilitychange', onVisibility);
        window.addEventListener('hashchange', onHashChange);
        view.addEventListener('viewshow', onViewShow);
        view.addEventListener('viewdestroy', onViewDestroy);
        activeCleanup = cleanup;
        if (noToken) {
            content.hidden = true;
            signInBox.hidden = false;
            refreshBtn.disabled = true;
            autoToggle.disabled = true;
            intervalSelect.disabled = true;
            autoStatus.textContent = 'Auto-refresh off';
            renderLastUpdated();
            return cleanup;
        }
        updateAutoUi();
        renderLastUpdated();
        if (typeof initialRender === 'function') initialRender();
        runRefresh(fn);
        return cleanup;
    }

    if (rangeSelect) {
        rangeSelect.addEventListener('change', () => {
            rangeListeners.forEach((fn) => { try { fn(rangeSelect.value); } catch (err) { console.warn('[tinyfin analytics]', err); } });
        });
    }
    if (librarySelect) {
        librarySelect.addEventListener('change', () => {
            libraryListeners.forEach((fn) => { try { fn(librarySelect.value); } catch (err) { console.warn('[tinyfin analytics]', err); } });
        });
    }
    refreshBtn.addEventListener('click', () => { if (loadAllFn) runRefresh(loadAllFn); });

    return {
        wrap, content, filterBar, rangeSelect, librarySelect, noToken,
        makeErrorBox, setError, setForbidden, setLibraryOptions,
        libraryValue, rangeValue, onRangeChange, onLibraryChange, start,
    };
}

export {
    el, svgIcon, warningIcon, refreshIcon, sessionToken, apiGet, ApiError,
    formatNumber, formatBytes, formatDuration, formatSignedBytes, formatDateOnly,
    formatInsightBuckets, textOrDash, timeEl, downloadCsv,
    renderColumnChart, renderTreemapSvg, renderRatingScatterSvg, renderGrowthChartSvg,
    renderQualityProfileChart, truncateInsightLabel,
    metricCard, stateCell, cell, emptyState, selectField,
    artKindFor, artworkUrl, artworkNode, nameWithArt,
    createAnalyticsPage,
};
