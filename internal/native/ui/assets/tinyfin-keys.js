// Native API keys page (docs/17-native-api.md). Loaded by jellyfin-web's
// configuration-page mechanism as the controller of the tinyfin-keys page.
// It authenticates /v1 with the session token the web client already stored
// in localStorage (no second login) and builds plain DOM: the dashboard's MUI
// components are not available to a configuration page.

const TOKEN_KEY = 'jellyfin_credentials';
const STYLE_ID = 'tinyfin-keys-style';
const SVG_NS = 'http://www.w3.org/2000/svg';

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
        return (best && best.AccessToken) || '';
    } catch (err) {
        return '';
    }
}

function authHeader() {
    const token = sessionToken().replace(/"/g, '');
    return 'MediaBrowser Client="Tinyfin Page", Device="Dashboard", DeviceId="tinyfin-native-ui", Version="1", Token="' + token + '"';
}

async function api(method, path, body) {
    const headers = { Authorization: authHeader() };
    const opts = { method, headers };
    if (body !== undefined) {
        headers['Content-Type'] = 'application/json';
        opts.body = JSON.stringify(body);
    }
    const res = await fetch('/v1' + path, opts);
    const text = await res.text();
    let data = null;
    if (text) {
        try { data = JSON.parse(text); } catch (err) { data = null; }
    }
    if (!res.ok) {
        const err = new Error(problemText(data, res.status));
        err.problem = data;
        throw err;
    }
    return data;
}

function problemText(data, status) {
    if (!data) return 'Request failed (HTTP ' + status + ')';
    let text = data.detail || data.title || ('Request failed (HTTP ' + status + ')');
    if (Array.isArray(data.errors) && data.errors.length > 0) {
        text += ': ' + data.errors.map((e) => (e.field || '') + ' ' + (e.message || '')).join('; ');
    }
    return text;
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

function plusIcon() {
    return svgIcon('M11 5h2v6h6v2h-6v6h-2v-6H5v-2h6z', 'tfk-icon');
}

function warningIcon() {
    return svgIcon('M1 21h22L12 2 1 21zm12-3h-2v-2h2v2zm0-4h-2v-4h2v4z', 'tfk-icon');
}

function dateObj(value) {
    if (!value) return null;
    const d = new Date(value);
    return isNaN(d.getTime()) ? null : d;
}

function fmtDate(value) {
    const d = dateObj(value);
    if (!d) return '—';
    return d.toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' });
}

function timeEl(value) {
    const d = dateObj(value);
    if (!d) return el('span', 'tfk-muted', '—');
    const time = document.createElement('time');
    time.dateTime = d.toISOString();
    time.title = d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
    time.textContent = fmtDate(d);
    return time;
}

function ensureStyle() {
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement('style');
    style.id = STYLE_ID;
    style.textContent = `
.tfk-wrap {
  --tfk-primary: var(--jf-palette-primary-main, #00a4dc);
  --tfk-on-primary: var(--jf-palette-primary-contrastText, rgba(0,0,0,.87));
  --tfk-bg: var(--jf-palette-background-paper, #202020);
  --tfk-fg: var(--jf-palette-text-primary, #fff);
  --tfk-muted: var(--jf-palette-text-secondary, rgba(255,255,255,.7));
  --tfk-divider: var(--jf-palette-divider, rgba(255,255,255,.12));
  --tfk-error: var(--jf-palette-error-main, #c62828);
  --tfk-warning: var(--jf-palette-warning-main, #ffa726);
  --tfk-success: var(--jf-palette-success-main, #66bb6a);
  box-sizing: border-box;
  max-width: 1400px;
  padding: 14px 16px 56px;
  color: var(--tfk-fg);
  font-family: inherit;
}
.tfk-wrap *, .tfk-wrap *::before, .tfk-wrap *::after { box-sizing: border-box; }
.tfk-head { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 16px; margin: 0 0 20px; }
.tfk-titleblock { min-width: 0; }
.tfk-title { margin: 0; color: var(--tfk-fg); font-size: clamp(1.55rem, 2.2vw, 1.8rem); font-weight: 400; line-height: 1.25; letter-spacing: -.01em; }
.tfk-sub { margin: 6px 0 0; max-width: 70ch; color: var(--tfk-muted); font-size: .95rem; line-height: 1.5; }
.tfk-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  min-height: 38px; padding: 0 14px;
  border: 1px solid var(--tfk-divider); border-radius: 8px;
  background: transparent; color: var(--tfk-fg);
  font: inherit; font-size: .9rem; font-weight: 600; line-height: 1.2; white-space: nowrap;
  cursor: pointer; transition: background .15s ease, border-color .15s ease, filter .15s ease;
}
.tfk-btn:hover { background: rgba(128,128,128,.16); }
.tfk-btn:focus-visible { outline: 2px solid var(--tfk-primary); outline-offset: 2px; }
.tfk-btn:disabled { opacity: .5; cursor: not-allowed; }
.tfk-btn.primary { border-color: var(--tfk-primary); background: var(--tfk-primary); color: var(--tfk-on-primary); }
.tfk-btn.primary:hover { background: var(--tfk-primary); filter: brightness(1.08); }
.tfk-btn.danger { border-color: rgba(198,40,40,.65); border-color: color-mix(in srgb, var(--tfk-error) 65%, transparent); }
.tfk-btn.danger:hover { background: rgba(198,40,40,.14); background: color-mix(in srgb, var(--tfk-error) 14%, transparent); }
.tfk-btn.small { min-height: 32px; padding: 0 10px; border-radius: 6px; font-size: .8rem; }
.tfk-icon { flex: 0 0 auto; width: 18px; height: 18px; display: block; }
.tfk-error { display: flex; align-items: flex-start; gap: 10px; margin: 0 0 16px; padding: 12px 14px; border: 1px solid rgba(198,40,40,.55); border-color: color-mix(in srgb, var(--tfk-error) 55%, transparent); border-radius: 8px; background: rgba(198,40,40,.12); background: color-mix(in srgb, var(--tfk-error) 12%, transparent); color: var(--tfk-fg); font-size: .9rem; line-height: 1.45; white-space: pre-wrap; }
.tfk-error[hidden] { display: none; }
.tfk-card { border: 1px solid var(--tfk-divider); border-radius: 12px; background: var(--tfk-bg); overflow: hidden; }
.tfk-table-wrap { width: 100%; overflow-x: auto; }
.tfk-table { width: 100%; min-width: 900px; border-collapse: collapse; font-size: .9rem; }
.tfk-table th { padding: 11px 14px; text-align: left; border-bottom: 1px solid var(--tfk-divider); background: rgba(128,128,128,.08); color: var(--tfk-muted); font-size: .72rem; font-weight: 700; line-height: 1.25; letter-spacing: .06em; text-transform: uppercase; white-space: nowrap; }
.tfk-table td { padding: 13px 14px; border-bottom: 1px solid var(--tfk-divider); color: var(--tfk-fg); vertical-align: middle; }
.tfk-table tbody tr:last-child td { border-bottom: 0; }
.tfk-table tbody tr:hover { background: rgba(128,128,128,.05); }
.tfk-table th:last-child, .tfk-table td:last-child { text-align: right; }
.tfk-cell { min-width: 0; }
.tfk-key-name { display: block; font-weight: 600; color: var(--tfk-fg); overflow-wrap: anywhere; }
.tfk-meta { display: block; margin-top: 3px; color: var(--tfk-muted); font-size: .78rem; line-height: 1.35; overflow-wrap: anywhere; }
.tfk-strong { display: block; font-weight: 600; white-space: nowrap; }
.tfk-nowrap { white-space: nowrap; }
.tfk-chips { display: flex; flex-wrap: wrap; gap: 4px; }
.tfk-chip { display: inline-block; padding: 2px 8px; border: 1px solid var(--tfk-divider); border-radius: 999px; background: rgba(128,128,128,.12); color: var(--tfk-fg); font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .76rem; line-height: 1.4; white-space: nowrap; }
.tfk-badge { display: inline-flex; align-items: center; gap: 6px; padding: 3px 9px; border: 1px solid var(--tfk-divider); border-radius: 999px; background: rgba(128,128,128,.10); color: var(--tfk-fg); font-size: .78rem; font-weight: 600; line-height: 1.3; text-transform: capitalize; white-space: nowrap; }
.tfk-badge::before { content: ""; width: 7px; height: 7px; border-radius: 50%; background: var(--tfk-muted); flex: 0 0 auto; }
.tfk-badge.active { border-color: color-mix(in srgb, var(--tfk-success) 55%, transparent); background: color-mix(in srgb, var(--tfk-success) 14%, transparent); }
.tfk-badge.active::before { background: var(--tfk-success); }
.tfk-badge.revoked { border-color: color-mix(in srgb, var(--tfk-error) 55%, transparent); background: color-mix(in srgb, var(--tfk-error) 12%, transparent); }
.tfk-badge.revoked::before { background: var(--tfk-error); }
.tfk-badge.expired { border-color: color-mix(in srgb, var(--tfk-warning) 55%, transparent); background: color-mix(in srgb, var(--tfk-warning) 14%, transparent); }
.tfk-badge.expired::before { background: var(--tfk-warning); }
.tfk-actions { display: flex; flex-wrap: nowrap; justify-content: flex-end; gap: 6px; }
.tfk-state-cell { padding: 40px 20px !important; text-align: center !important; }
.tfk-empty { display: flex; flex-direction: column; align-items: center; gap: 6px; color: var(--tfk-muted); }
.tfk-empty-title { margin: 0; color: var(--tfk-fg); font-size: 1rem; font-weight: 600; }
.tfk-empty p { margin: 0; max-width: 48ch; line-height: 1.45; }
.tfk-muted { color: var(--tfk-muted); }
.tfk-dialog { width: min(560px, calc(100vw - 32px)); max-height: min(88vh, 820px); margin: auto; padding: 0; border: 1px solid var(--tfk-divider); border-radius: 14px; background: var(--tfk-bg); color: var(--tfk-fg); box-shadow: 0 24px 64px rgba(0,0,0,.55); overflow: hidden; }
.tfk-dialog[open] { display: flex; flex-direction: column; }
.tfk-dialog.tfk-dialog-wide { width: min(760px, calc(100vw - 32px)); }
.tfk-dialog::backdrop { background: rgba(0,0,0,.62); backdrop-filter: blur(2px); }
.tfk-dialog-head { display: flex; flex: 0 0 auto; align-items: flex-start; justify-content: space-between; gap: 12px; padding: 18px 18px 10px 22px; }
.tfk-dialog-title { margin: 0; color: var(--tfk-fg); font-size: 1.2rem; font-weight: 600; line-height: 1.35; }
.tfk-dialog-body { padding: 0 22px 20px; overflow: auto; }
.tfk-close { flex: 0 0 auto; display: grid; place-items: center; width: 36px; height: 36px; margin: -2px 0 0; padding: 0; border: 0; border-radius: 8px; background: transparent; color: var(--tfk-muted); font-size: 1.4rem; line-height: 1; cursor: pointer; }
.tfk-close:hover { background: rgba(128,128,128,.16); color: var(--tfk-fg); }
.tfk-close:focus-visible { outline: 2px solid var(--tfk-primary); outline-offset: 2px; }
.tfk-dialog-text { margin: 0; color: var(--tfk-muted); font-size: .92rem; line-height: 1.5; overflow-wrap: anywhere; }
.tfk-form { display: flex; flex-direction: column; gap: 16px; }
.tfk-field { display: flex; flex-direction: column; gap: 6px; margin: 0; min-width: 0; }
.tfk-label { color: var(--tfk-fg); font-size: .86rem; font-weight: 600; }
.tfk-hint { margin: 0; color: var(--tfk-muted); font-size: .8rem; line-height: 1.4; }
.tfk-input { width: 100%; min-height: 40px; padding: 8px 10px; border: 1px solid var(--tfk-divider); border-radius: 8px; background: rgba(128,128,128,.08); color: var(--tfk-fg); font: inherit; font-size: .92rem; }
.tfk-input::placeholder { color: var(--tfk-muted); opacity: .75; }
.tfk-input:focus { outline: none; border-color: var(--tfk-primary); box-shadow: 0 0 0 3px color-mix(in srgb, var(--tfk-primary) 24%, transparent); }
.tfk-fieldset { min-width: 0; margin: 0; padding: 0; border: 0; }
.tfk-fieldset legend { padding: 0; margin-bottom: 4px; color: var(--tfk-fg); font-size: .86rem; font-weight: 600; }
.tfk-scopes { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 8px; max-height: 260px; margin-top: 8px; padding: 2px; overflow: auto; }
.tfk-scope-option { display: flex; align-items: flex-start; gap: 10px; padding: 10px 12px; border: 1px solid var(--tfk-divider); border-radius: 8px; background: rgba(128,128,128,.06); cursor: pointer; }
.tfk-scope-option:hover { border-color: color-mix(in srgb, var(--tfk-primary) 50%, var(--tfk-divider)); }
.tfk-scope-option:has(input:checked) { border-color: var(--tfk-primary); background: color-mix(in srgb, var(--tfk-primary) 12%, transparent); }
.tfk-scope-option input { position: relative; flex: 0 0 auto; width: 18px; height: 18px; margin: 1px 0 0; padding: 0; border: 2px solid var(--tfk-muted); border-radius: 4px; background: transparent; cursor: pointer; -webkit-appearance: none; appearance: none; }
.tfk-scope-option input:checked { border-color: var(--tfk-primary); background: var(--tfk-primary); }
.tfk-scope-option input:checked::after { content: ""; position: absolute; top: 1px; left: 5px; width: 4px; height: 9px; border: solid var(--tfk-on-primary); border-width: 0 2px 2px 0; transform: rotate(45deg); }
.tfk-scope-option input:focus-visible { outline: 2px solid var(--tfk-primary); outline-offset: 2px; }
.tfk-scope-text { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.tfk-scope-name { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .82rem; font-weight: 600; overflow-wrap: anywhere; }
.tfk-scope-desc { color: var(--tfk-muted); font-size: .78rem; line-height: 1.35; }
.tfk-callout { display: flex; align-items: flex-start; gap: 10px; margin: 0 0 14px; padding: 12px 13px; border: 1px solid var(--tfk-divider); border-radius: 8px; background: rgba(128,128,128,.08); color: var(--tfk-fg); font-size: .88rem; line-height: 1.45; }
.tfk-callout .tfk-icon { flex: 0 0 auto; margin-top: 1px; color: var(--tfk-warning); }
.tfk-callout.warning { border-color: color-mix(in srgb, var(--tfk-warning) 55%, transparent); background: color-mix(in srgb, var(--tfk-warning) 12%, transparent); }
.tfk-secret { width: 100%; padding: 10px 12px; border: 1px solid var(--tfk-divider); border-radius: 8px; background: rgba(0,0,0,.28); color: var(--tfk-fg); font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .85rem; letter-spacing: .01em; }
.tfk-secret:focus { outline: none; border-color: var(--tfk-primary); box-shadow: 0 0 0 3px color-mix(in srgb, var(--tfk-primary) 24%, transparent); }
.tfk-dialog-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; align-items: center; gap: 8px; margin-top: 18px; }
.tfk-copied { margin-right: auto; color: var(--tfk-muted); font-size: .82rem; }
.tfk-stats { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; margin: 0 0 16px; }
.tfk-stat { min-width: 0; padding: 10px 12px; border: 1px solid var(--tfk-divider); border-radius: 8px; background: rgba(128,128,128,.06); }
.tfk-stat-label { color: var(--tfk-muted); font-size: .7rem; font-weight: 700; letter-spacing: .06em; text-transform: uppercase; }
.tfk-stat-value { margin-top: 3px; color: var(--tfk-fg); font-size: .9rem; overflow-wrap: anywhere; }
.tfk-usage-scroll { width: 100%; overflow-x: auto; border: 1px solid var(--tfk-divider); border-radius: 8px; }
.tfk-usage-table { width: 100%; min-width: 640px; border-collapse: collapse; font-size: .8rem; }
.tfk-usage-table th, .tfk-usage-table td { padding: 8px 10px; text-align: left; border-bottom: 1px solid var(--tfk-divider); vertical-align: top; }
.tfk-usage-table thead th { background: rgba(128,128,128,.08); color: var(--tfk-muted); font-size: .68rem; font-weight: 700; letter-spacing: .06em; text-transform: uppercase; white-space: nowrap; }
.tfk-usage-table tbody tr:last-child td { border-bottom: 0; }
.tfk-http { display: inline-block; min-width: 38px; padding: 1px 6px; border: 1px solid var(--tfk-divider); border-radius: 4px; font-weight: 600; font-variant-numeric: tabular-nums; text-align: center; }
.tfk-http.ok { border-color: color-mix(in srgb, var(--tfk-success) 55%, transparent); background: color-mix(in srgb, var(--tfk-success) 12%, transparent); }
.tfk-http.denied { border-color: color-mix(in srgb, var(--tfk-error) 55%, transparent); background: color-mix(in srgb, var(--tfk-error) 12%, transparent); }
.tfk-mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; overflow-wrap: anywhere; }
@media (max-width: 1100px) {
  .tfk-wrap { padding: 12px 12px 40px; }
  .tfk-table { min-width: 0; }
  .tfk-table thead { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0; }
  .tfk-table, .tfk-table tbody, .tfk-table tr { display: block; width: 100%; }
  .tfk-table tbody tr { padding: 12px 14px; border-bottom: 1px solid var(--tfk-divider); }
  .tfk-table tbody tr:last-child { border-bottom: 0; }
  .tfk-table td { display: flex; align-items: flex-start; justify-content: space-between; gap: 16px; padding: 6px 0; border: 0; text-align: right; }
  .tfk-table th:last-child, .tfk-table td:last-child { text-align: right; }
  .tfk-table td[data-label]::before { content: attr(data-label); flex: 0 0 92px; padding-top: 2px; color: var(--tfk-muted); font-size: .7rem; font-weight: 700; letter-spacing: .06em; line-height: 1.35; text-align: left; text-transform: uppercase; }
  .tfk-cell { display: flex; flex: 1 1 auto; flex-direction: column; align-items: flex-end; gap: 3px; min-width: 0; }
  .tfk-chips { justify-content: flex-end; }
  .tfk-actions { flex-wrap: wrap; justify-content: flex-end; }
  .tfk-table td.tfk-state-cell { display: block; padding: 32px 12px !important; text-align: center !important; }
  .tfk-table td.tfk-state-cell::before { display: none; }
}
@media (max-width: 600px) {
  .tfk-head { margin-bottom: 16px; }
  .tfk-btn.primary.tfk-create-btn { width: 100%; }
  .tfk-btn.small, .tfk-btn { min-height: 40px; }
  .tfk-stats { grid-template-columns: 1fr; }
  .tfk-dialog-head { padding: 16px 14px 8px 16px; }
  .tfk-dialog-body { padding: 0 16px 16px; }
  .tfk-scopes { grid-template-columns: 1fr; max-height: 220px; }
}
`;
    (document.head || document.documentElement).appendChild(style);
}

function closeDialog(dialog) {
    if (dialog.open && typeof dialog.close === 'function') dialog.close();
    else dialog.removeAttribute('open');
}

function showDialog(dialog) {
    if (typeof dialog.showModal === 'function') {
        try { dialog.showModal(); return; } catch (err) { /* fall through */ }
    }
    dialog.setAttribute('open', '');
}

function makeDialog(wrap, title, titleId) {
    const dialog = el('dialog', 'tfk-dialog');
    dialog.setAttribute('aria-labelledby', titleId);
    const head = el('div', 'tfk-dialog-head');
    const heading = el('h2', 'tfk-dialog-title', title);
    heading.id = titleId;
    const close = el('button', 'tfk-close', '\u00d7');
    close.type = 'button';
    close.setAttribute('aria-label', 'Dismiss');
    close.addEventListener('click', () => closeDialog(dialog));
    head.append(heading, close);
    const body = el('div', 'tfk-dialog-body');
    dialog.append(head, body);
    wrap.appendChild(dialog);
    return { dialog, body };
}

function buildPage(view) {
    ensureStyle();
    view.textContent = '';

    const wrap = el('div', 'tfk-wrap');
    view.appendChild(wrap);

    const header = el('header', 'tfk-head');
    const titleBlock = el('div', 'tfk-titleblock');
    titleBlock.appendChild(el('h1', 'tfk-title', 'API keys'));
    titleBlock.appendChild(el('p', 'tfk-sub', 'Scoped, expiring credentials for integrations. Each secret is shown only once.'));
    const createBtn = el('button', 'tfk-btn primary tfk-create-btn');
    createBtn.type = 'button';
    createBtn.disabled = true;
    createBtn.setAttribute('data-tfk-action', 'create');
    const createLabel = el('span', '', 'Create key');
    createBtn.append(plusIcon(), createLabel);
    header.append(titleBlock, createBtn);
    wrap.appendChild(header);

    const errorBox = el('div', 'tfk-error');
    errorBox.setAttribute('role', 'alert');
    errorBox.setAttribute('aria-live', 'assertive');
    errorBox.hidden = true;
    wrap.appendChild(errorBox);

    const card = el('section', 'tfk-card');
    card.setAttribute('aria-label', 'Native API keys');
    const tableWrap = el('div', 'tfk-table-wrap');
    const table = el('table', 'tfk-table');
    table.setAttribute('aria-label', 'Native API keys');
    const thead = document.createElement('thead');
    const headRow = document.createElement('tr');
    ['Key', 'Scopes', 'Lifetime', 'Usage', 'Status', 'Actions'].forEach((label) => {
        const th = el('th', '', label);
        th.scope = 'col';
        headRow.appendChild(th);
    });
    thead.appendChild(headRow);
    table.appendChild(thead);
    const tbody = document.createElement('tbody');
    table.appendChild(tbody);
    tableWrap.appendChild(table);
    card.appendChild(tableWrap);
    wrap.appendChild(card);

    let grantable = [];
    let scopeInfo = {};
    let ownerNames = {};

    function setError(text) {
        errorBox.textContent = text || '';
        errorBox.hidden = !text;
    }

    function setCreateError(text) {
        createError.textContent = text || '';
        createError.hidden = !text;
    }

    function stateRow(text) {
        const tr = document.createElement('tr');
        const td = el('td', 'tfk-state-cell');
        td.colSpan = 6;
        td.appendChild(el('p', 'tfk-muted', text));
        tr.appendChild(td);
        tbody.appendChild(tr);
    }

    function ownerLabel(ownerId) {
        if (!ownerId) return '—';
        return ownerNames[ownerId] || (ownerId.length > 12 ? ownerId.slice(0, 8) + '…' : ownerId);
    }

    function cell(label, ...nodes) {
        const td = document.createElement('td');
        td.setAttribute('data-label', label);
        const holder = el('div', 'tfk-cell');
        nodes.forEach((node) => holder.appendChild(node));
        td.appendChild(holder);
        return td;
    }

    const createDialogParts = makeDialog(wrap, 'Create API key', 'tfk-create-title');
    const createDialog = createDialogParts.dialog;
    const createBody = createDialogParts.body;
    const createForm = el('form', 'tfk-form');
    createForm.noValidate = true;

    const nameField = el('div', 'tfk-field');
    const nameLabel = el('label', 'tfk-label', 'Name');
    nameLabel.htmlFor = 'tfk-name-input';
    const nameInput = el('input', 'tfk-input');
    nameInput.id = 'tfk-name-input';
    nameInput.type = 'text';
    nameInput.maxLength = 120;
    nameInput.autocomplete = 'off';
    nameInput.placeholder = 'arr-stack';
    nameInput.setAttribute('data-tfk-field', 'name');
    nameInput.setAttribute('aria-describedby', 'tfk-name-hint');
    const nameHint = el('p', 'tfk-hint', 'A recognizable label for the integration.');
    nameHint.id = 'tfk-name-hint';
    nameField.append(nameLabel, nameInput, nameHint);
    createForm.appendChild(nameField);

    const scopesFieldset = el('fieldset', 'tfk-fieldset');
    const scopesLegend = el('legend', '', 'Scopes');
    scopesLegend.id = 'tfk-scopes-legend';
    const scopesHint = el('p', 'tfk-hint', 'Grant only what the integration needs. A key can never exceed its owner.');
    scopesHint.id = 'tfk-scopes-hint';
    const scopesBox = el('div', 'tfk-scopes');
    scopesBox.setAttribute('data-tfk-field', 'scopes');
    scopesBox.setAttribute('role', 'group');
    scopesBox.setAttribute('aria-labelledby', 'tfk-scopes-legend');
    scopesBox.setAttribute('aria-describedby', 'tfk-scopes-hint');
    scopesFieldset.append(scopesLegend, scopesHint, scopesBox);
    createForm.appendChild(scopesFieldset);

    const expiryField = el('div', 'tfk-field');
    const expiryLabel = el('label', 'tfk-label', 'Expires at (optional)');
    expiryLabel.htmlFor = 'tfk-expiry-input';
    const expiryInput = el('input', 'tfk-input');
    expiryInput.id = 'tfk-expiry-input';
    expiryInput.type = 'datetime-local';
    expiryInput.setAttribute('data-tfk-field', 'expires');
    expiryInput.setAttribute('aria-describedby', 'tfk-expiry-hint');
    const expiryHint = el('p', 'tfk-hint', 'Defaults to 90 days and cannot exceed 365 days.');
    expiryHint.id = 'tfk-expiry-hint';
    expiryField.append(expiryLabel, expiryInput, expiryHint);
    createForm.appendChild(expiryField);

    const createError = el('div', 'tfk-error');
    createError.setAttribute('role', 'alert');
    createError.hidden = true;
    createForm.appendChild(createError);

    const createActions = el('div', 'tfk-dialog-actions');
    const cancelCreate = el('button', 'tfk-btn', 'Cancel');
    cancelCreate.type = 'button';
    const submitCreate = el('button', 'tfk-btn primary', 'Create');
    submitCreate.type = 'submit';
    submitCreate.setAttribute('data-tfk-action', 'submit-create');
    createActions.append(cancelCreate, submitCreate);
    createForm.appendChild(createActions);
    createBody.appendChild(createForm);

    const secretParts = makeDialog(wrap, 'Copy this secret now', 'tfk-secret-title');
    const secretDialog = secretParts.dialog;
    const secretBody = secretParts.body;
    const secretCallout = el('div', 'tfk-callout warning');
    secretCallout.appendChild(warningIcon());
    secretCallout.appendChild(el('span', '', 'This secret is shown once. Store it now; it cannot be shown again.'));
    secretBody.appendChild(secretCallout);
    const secretField = el('div', 'tfk-field');
    const secretLabel = el('label', 'tfk-label', 'Secret');
    secretLabel.htmlFor = 'tfk-secret-input';
    const secretInput = el('input', 'tfk-secret');
    secretInput.id = 'tfk-secret-input';
    secretInput.type = 'text';
    secretInput.readOnly = true;
    secretInput.spellcheck = false;
    secretInput.setAttribute('data-tfk-field', 'secret');
    secretField.append(secretLabel, secretInput);
    secretBody.appendChild(secretField);
    const secretActions = el('div', 'tfk-dialog-actions');
    const copyStatus = el('span', 'tfk-copied');
    copyStatus.setAttribute('role', 'status');
    copyStatus.setAttribute('aria-live', 'polite');
    const copyBtn = el('button', 'tfk-btn primary', 'Copy');
    copyBtn.type = 'button';
    copyBtn.setAttribute('data-tfk-action', 'copy-secret');
    const doneBtn = el('button', 'tfk-btn', 'Close');
    doneBtn.type = 'button';
    secretActions.append(copyStatus, copyBtn, doneBtn);
    secretBody.appendChild(secretActions);
    secretDialog.addEventListener('close', () => {
        secretInput.value = '';
        copyBtn.textContent = 'Copy';
        copyStatus.textContent = '';
    });

    const usageParts = makeDialog(wrap, 'Key usage', 'tfk-usage-title');
    const usageDialog = usageParts.dialog;
    usageDialog.classList.add('tfk-dialog-wide');
    const usageBody = usageParts.body;

    function renderScopes() {
        scopesBox.textContent = '';
        if (!grantable.length) {
            scopesBox.appendChild(el('p', 'tfk-muted', 'This account cannot grant any scope.'));
            return;
        }
        grantable.forEach((name) => {
            const label = el('label', 'tfk-scope-option');
            const cb = document.createElement('input');
            cb.type = 'checkbox';
            cb.value = name;
            cb.setAttribute('data-tfk-scope', name);
            const text = el('span', 'tfk-scope-text');
            text.appendChild(el('span', 'tfk-scope-name', name));
            const info = scopeInfo[name];
            if (info && info.description) text.appendChild(el('span', 'tfk-scope-desc', info.description));
            label.append(cb, text);
            scopesBox.appendChild(label);
        });
    }

    function renderRows(items) {
        tbody.textContent = '';
        if (!items.length) {
            const tr = document.createElement('tr');
            const td = el('td', 'tfk-state-cell');
            td.colSpan = 6;
            const empty = el('div', 'tfk-empty');
            empty.appendChild(el('p', 'tfk-empty-title', 'No native keys yet'));
            empty.appendChild(el('p', '', 'Create a scoped key to connect an integration. Its secret is shown once.'));
            td.appendChild(empty);
            tr.appendChild(td);
            tbody.appendChild(tr);
            return;
        }
        items.forEach((item) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tfk-key', item.id);
            tr.setAttribute('data-tfk-status', item.status || '');

            const keyName = el('span', 'tfk-key-name', item.name);
            const ownerMeta = el('span', 'tfk-meta');
            ownerMeta.append(document.createTextNode('Owner: '));
            const ownerSpan = el('span', '', ownerLabel(item.owner));
            ownerSpan.title = item.owner || '';
            ownerMeta.appendChild(ownerSpan);

            const chips = el('div', 'tfk-chips');
            const itemScopes = item.scopes || [];
            if (itemScopes.length) itemScopes.forEach((scope) => chips.appendChild(el('span', 'tfk-chip', scope)));
            else chips.appendChild(el('span', 'tfk-muted', 'No scopes'));

            const expires = el('span', 'tfk-nowrap');
            expires.append(document.createTextNode('Expires '));
            expires.appendChild(timeEl(item.expires_at));
            const createdMeta = el('span', 'tfk-meta');
            createdMeta.append(document.createTextNode('Created '));
            createdMeta.appendChild(timeEl(item.created_at));
            const lifetimeNodes = [expires, createdMeta];
            if (item.revoked_at) {
                const revokedMeta = el('span', 'tfk-meta');
                revokedMeta.append(document.createTextNode('Revoked '));
                revokedMeta.appendChild(timeEl(item.revoked_at));
                lifetimeNodes.push(revokedMeta);
            }

            const count = item.use_count || 0;
            const uses = el('span', 'tfk-strong', count === 1 ? '1 use' : count + ' uses');
            const usageMeta = el('span', 'tfk-meta');
            if (item.last_used_at) {
                usageMeta.append(document.createTextNode('Last used '));
                usageMeta.appendChild(timeEl(item.last_used_at));
            } else {
                usageMeta.textContent = 'Never used';
            }

            const status = el('span', 'tfk-badge ' + (item.status || ''));
            status.textContent = item.status || 'unknown';

            const actionBox = el('div', 'tfk-actions');
            const usageBtn = el('button', 'tfk-btn small', 'Usage');
            usageBtn.type = 'button';
            usageBtn.setAttribute('data-tfk-action', 'usage');
            usageBtn.addEventListener('click', () => showUsage(item));
            const rotateBtn = el('button', 'tfk-btn small', 'Rotate');
            rotateBtn.type = 'button';
            rotateBtn.setAttribute('data-tfk-action', 'rotate');
            rotateBtn.addEventListener('click', () => rotateKey(item));
            const revokeBtn = el('button', 'tfk-btn small danger', 'Revoke');
            revokeBtn.type = 'button';
            revokeBtn.setAttribute('data-tfk-action', 'revoke');
            revokeBtn.addEventListener('click', () => revokeKey(item));
            actionBox.append(usageBtn, rotateBtn, revokeBtn);

            tr.append(
                cell('Key', keyName, ownerMeta),
                cell('Scopes', chips),
                cell('Lifetime', ...lifetimeNodes),
                cell('Usage', uses, usageMeta),
                cell('Status', status),
                cell('Actions', actionBox),
            );
            tbody.appendChild(tr);
        });
    }

    async function refresh() {
        const list = await api('GET', '/keys?limit=200');
        renderRows(list.items || []);
    }

    function showSecret(token) {
        secretInput.value = token;
        copyBtn.textContent = 'Copy';
        copyStatus.textContent = '';
        showDialog(secretDialog);
        secretInput.focus();
        secretInput.select();
    }

    async function rotateKey(item) {
        try {
            setError('');
            const rotated = await api('POST', '/keys/' + encodeURIComponent(item.id) + '/rotate');
            try { await refresh(); } catch (err) { setError(err.message); }
            showSecret(rotated.token);
        } catch (err) {
            setError(err.message);
        }
    }

    function askConfirm(title, message, confirmLabel) {
        return new Promise((resolve) => {
            const parts = makeDialog(wrap, title, 'tfk-confirm-title');
            const dialog = parts.dialog;
            const body = parts.body;
            body.appendChild(el('p', 'tfk-dialog-text', message));
            const actions = el('div', 'tfk-dialog-actions');
            const cancel = el('button', 'tfk-btn', 'Cancel');
            cancel.type = 'button';
            const confirm = el('button', 'tfk-btn danger', confirmLabel);
            confirm.type = 'button';
            confirm.setAttribute('data-tfk-action', 'confirm-revoke');
            actions.append(cancel, confirm);
            body.appendChild(actions);
            let settled = false;
            const done = (value) => {
                if (settled) return;
                settled = true;
                closeDialog(dialog);
                dialog.remove();
                resolve(value);
            };
            cancel.addEventListener('click', () => done(false));
            confirm.addEventListener('click', () => done(true));
            dialog.addEventListener('cancel', (ev) => {
                ev.preventDefault();
                done(false);
            });
            dialog.addEventListener('close', () => {
                if (settled) return;
                settled = true;
                dialog.remove();
                resolve(false);
            });
            showDialog(dialog);
            cancel.focus();
        });
    }

    async function revokeKey(item) {
        const confirmed = await askConfirm(
            'Revoke API key?',
            'Revoke "' + item.name + '"? Integrations using this key stop working immediately. This cannot be undone.',
            'Revoke key',
        );
        if (!confirmed) return;
        try {
            setError('');
            await api('DELETE', '/keys/' + encodeURIComponent(item.id));
            await refresh();
        } catch (err) {
            setError(err.message);
        }
    }

    async function showUsage(item) {
        usageBody.textContent = '';
        usageBody.appendChild(el('p', 'tfk-dialog-text', 'Loading usage…'));
        showDialog(usageDialog);
        try {
            const usage = await api('GET', '/keys/' + encodeURIComponent(item.id) + '/usage');
            usageBody.textContent = '';

            const stats = el('div', 'tfk-stats');
            const stat = (label, value) => {
                const box = el('div', 'tfk-stat');
                box.appendChild(el('div', 'tfk-stat-label', label));
                box.appendChild(el('div', 'tfk-stat-value', value));
                return box;
            };
            stats.append(
                stat('Uses', String(usage.use_count || 0)),
                stat('Last used', fmtDate(usage.last_used_at)),
                stat('Last IP', usage.last_ip || '—'),
            );
            usageBody.appendChild(stats);

            const entries = usage.entries || [];
            if (!entries.length) {
                usageBody.appendChild(el('p', 'tfk-dialog-text', 'No recorded uses or denials yet.'));
            } else {
                const scroll = el('div', 'tfk-usage-scroll');
                const tbl = el('table', 'tfk-usage-table');
                tbl.setAttribute('aria-label', 'Recent key activity');
                const head = document.createElement('thead');
                const hr = document.createElement('tr');
                ['Time', 'Method', 'Path', 'Status', 'Reason', 'IP'].forEach((h) => {
                    const th = el('th', '', h);
                    th.scope = 'col';
                    hr.appendChild(th);
                });
                head.appendChild(hr);
                tbl.appendChild(head);
                const body = document.createElement('tbody');
                entries.forEach((entry) => {
                    const row = document.createElement('tr');
                    const time = document.createElement('td');
                    time.appendChild(timeEl(entry.at));
                    row.appendChild(time);
                    row.appendChild(el('td', 'tfk-mono', entry.method || ''));
                    row.appendChild(el('td', 'tfk-mono', entry.path || ''));
                    const statusTd = document.createElement('td');
                    const code = el('span', 'tfk-http ' + ((entry.status || 0) < 400 ? 'ok' : 'denied'), String(entry.status || ''));
                    statusTd.appendChild(code);
                    row.appendChild(statusTd);
                    row.appendChild(el('td', '', entry.reason || '—'));
                    row.appendChild(el('td', 'tfk-mono', entry.ip || '—'));
                    body.appendChild(row);
                });
                tbl.appendChild(body);
                scroll.appendChild(tbl);
                usageBody.appendChild(scroll);
            }
        } catch (err) {
            usageBody.textContent = '';
            const box = el('div', 'tfk-error', err.message);
            usageBody.appendChild(box);
        }
    }

    createBtn.addEventListener('click', () => {
        setCreateError('');
        nameInput.value = '';
        expiryInput.value = '';
        renderScopes();
        showDialog(createDialog);
        nameInput.focus();
    });
    cancelCreate.addEventListener('click', () => closeDialog(createDialog));
    createForm.addEventListener('submit', async (ev) => {
        ev.preventDefault();
        setCreateError('');
        const name = nameInput.value.trim();
        if (!name) {
            setCreateError('Enter a name for the key.');
            nameInput.focus();
            return;
        }
        const scopes = Array.from(scopesBox.querySelectorAll('input[type=checkbox]:checked')).map((cb) => cb.value);
        const body = { name, scopes };
        if (expiryInput.value) {
            const d = new Date(expiryInput.value);
            if (isNaN(d.getTime())) {
                setCreateError('Expires at is not a valid date.');
                return;
            }
            body.expires_at = d.toISOString();
        }
        submitCreate.disabled = true;
        createDialog.setAttribute('aria-busy', 'true');
        try {
            const created = await api('POST', '/keys', body);
            closeDialog(createDialog);
            try { await refresh(); } catch (err) { setError(err.message); }
            showSecret(created.token);
        } catch (err) {
            setCreateError(err.message);
        } finally {
            submitCreate.disabled = false;
            createDialog.removeAttribute('aria-busy');
        }
    });

    copyBtn.addEventListener('click', async () => {
        const value = secretInput.value;
        try {
            if (navigator.clipboard && navigator.clipboard.writeText) {
                await navigator.clipboard.writeText(value);
            } else {
                secretInput.focus();
                secretInput.select();
                document.execCommand('copy');
            }
            copyBtn.textContent = 'Copied';
            copyStatus.textContent = 'Secret copied to the clipboard.';
            window.setTimeout(() => { copyBtn.textContent = 'Copy'; }, 1500);
        } catch (err) {
            secretInput.focus();
            secretInput.select();
            copyStatus.textContent = 'Copy failed. Select the secret and copy it manually.';
        }
    });
    doneBtn.addEventListener('click', () => closeDialog(secretDialog));

    stateRow('Loading keys…');
    (async () => {
        if (!sessionToken()) {
            setError('No signed-in session was found. Sign in to the web client first.');
            tbody.textContent = '';
            stateRow('Sign in to the web client to manage API keys.');
            return;
        }
        wrap.setAttribute('aria-busy', 'true');
        tableWrap.setAttribute('aria-busy', 'true');
        try {
            const [meta, me] = await Promise.all([api('GET', '/meta'), api('GET', '/me')]);
            (meta.scopes || []).forEach((scope) => {
                if (scope && scope.name) scopeInfo[scope.name] = scope;
            });
            grantable = meta.grantable || [];
            if (me && me.owner) ownerNames[me.owner.id] = me.owner.name;
            createBtn.disabled = false;
            await refresh();
        } catch (err) {
            setError(err.message);
            tbody.textContent = '';
            stateRow('Could not load API keys.');
        } finally {
            wrap.removeAttribute('aria-busy');
            tableWrap.removeAttribute('aria-busy');
        }
    })();
}

export default function TinyfinKeysPage(view) {
    buildPage(view);
}
