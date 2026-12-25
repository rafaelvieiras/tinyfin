// Metadata plugins page (docs/19-plugins-registry.md). Loaded by
// jellyfin-web's configuration-page mechanism as the controller of the
// tinyfin-plugins page. It authenticates /v1 with the session token the web
// client already stored in localStorage (no second login) and builds plain
// DOM: the dashboard's MUI components are not available to a configuration
// page.

const TOKEN_KEY = 'jellyfin_credentials';
const STYLE_ID = 'tinyfin-plugins-style';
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

async function api(method, path) {
    const res = await fetch('/v1' + path, {
        method,
        headers: { Authorization: authHeader() },
    });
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

function pluginIcon() {
    return svgIcon('M20.5 11H19V7a2 2 0 0 0-2-2h-4V3.5a2.5 2.5 0 0 0-5 0V5H4a2 2 0 0 0-2 2v3.8h1.5a2.7 2.7 0 0 1 0 5.4H2V20a2 2 0 0 0 2 2h3.8v-1.5a2.7 2.7 0 0 1 5.4 0V22H17a2 2 0 0 0 2-2v-4h1.5a2.5 2.5 0 0 0 0-5z', 'tfp-icon');
}

function refreshIcon() {
    return svgIcon('M17.65 6.35A7.95 7.95 0 0 0 12 4a8 8 0 1 0 7.73 10h-2.08A6 6 0 1 1 12 6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z', 'tfp-icon');
}

function warningIcon() {
    return svgIcon('M1 21h22L12 2 1 21zm12-3h-2v-2h2v2zm0-4h-2v-4h2v4z', 'tfp-warning-icon');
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

function timeNode(value) {
    const d = dateObj(value);
    if (!d) return el('span', 'tfp-muted', '—');
    const time = document.createElement('time');
    time.dateTime = d.toISOString();
    time.title = d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
    time.textContent = fmtDate(value);
    return time;
}

function stateLabel(status) {
    switch (status) {
    case 'ready': return 'Ready';
    case 'failed': return 'Failed';
    case 'disabled': return 'Disabled';
    default: return status ? String(status) : 'Unknown';
    }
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
  max-width: 1240px;
  padding: 14px 16px 56px;
  color: var(--tfp-fg);
  font-family: inherit;
}
.tfp-wrap *, .tfp-wrap *::before, .tfp-wrap *::after { box-sizing: border-box; }
.tfp-head { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 16px; margin: 0 0 20px; }
.tfp-titleblock { min-width: 0; }
.tfp-title { margin: 0; color: var(--tfp-fg); font-size: clamp(1.55rem, 2.2vw, 1.8rem); font-weight: 400; line-height: 1.25; letter-spacing: -.01em; }
.tfp-sub { margin: 6px 0 0; max-width: 76ch; color: var(--tfp-muted); font-size: .95rem; line-height: 1.5; }
.tfp-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  min-height: 40px; padding: 0 14px;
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
.tfp-icon { flex: 0 0 auto; width: 18px; height: 18px; display: block; }
.tfp-error {
  display: flex; align-items: flex-start; gap: 10px;
  margin: 0 0 16px; padding: 12px 14px;
  border: 1px solid rgba(198,40,40,.55); border-color: color-mix(in srgb, var(--tfp-error) 55%, transparent);
  border-radius: 8px; background: rgba(198,40,40,.12); background: color-mix(in srgb, var(--tfp-error) 12%, transparent);
  color: var(--tfp-fg); font-size: .9rem; line-height: 1.45; white-space: pre-wrap; overflow-wrap: anywhere;
}
.tfp-error[hidden] { display: none; }
.tfp-notice {
  display: flex; align-items: flex-start; gap: 10px;
  margin: 0 0 16px; padding: 12px 14px;
  border: 1px solid rgba(102,187,106,.55); border-color: color-mix(in srgb, var(--tfp-success) 55%, transparent);
  border-radius: 8px; background: rgba(102,187,106,.12); background: color-mix(in srgb, var(--tfp-success) 12%, transparent);
  color: var(--tfp-fg); font-size: .9rem; line-height: 1.45;
}
.tfp-notice[hidden] { display: none; }
.tfp-list { display: flex; flex-direction: column; gap: 16px; }
.tfp-card { border: 1px solid var(--tfp-divider); border-radius: 12px; background: var(--tfp-bg); overflow: hidden; }
.tfp-card-head { display: flex; align-items: flex-start; gap: 14px; padding: 18px 20px 10px; }
.tfp-card-icon { flex: 0 0 auto; display: grid; place-items: center; width: 42px; height: 42px; border-radius: 10px; color: var(--tfp-primary); background: color-mix(in srgb, var(--tfp-primary) 14%, transparent); }
.tfp-card-icon .tfp-icon { width: 22px; height: 22px; }
.tfp-titles { flex: 1 1 auto; min-width: 0; }
.tfp-name-row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.tfp-name { margin: 0; color: var(--tfp-fg); font-size: 1.12rem; font-weight: 600; line-height: 1.35; overflow-wrap: anywhere; }
.tfp-chip { display: inline-block; padding: 2px 8px; border: 1px solid var(--tfp-divider); border-radius: 999px; background: rgba(128,128,128,.12); color: var(--tfp-muted); font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .74rem; line-height: 1.4; white-space: nowrap; }
.tfp-badge { display: inline-flex; align-items: center; gap: 6px; padding: 3px 9px; border: 1px solid var(--tfp-divider); border-radius: 999px; background: rgba(128,128,128,.10); color: var(--tfp-fg); font-size: .78rem; font-weight: 600; line-height: 1.3; white-space: nowrap; }
.tfp-badge::before { content: ""; width: 7px; height: 7px; border-radius: 50%; background: var(--tfp-muted); flex: 0 0 auto; }
.tfp-badge.ready { border-color: color-mix(in srgb, var(--tfp-success) 55%, transparent); background: color-mix(in srgb, var(--tfp-success) 14%, transparent); }
.tfp-badge.ready::before { background: var(--tfp-success); }
.tfp-badge.failed { border-color: color-mix(in srgb, var(--tfp-error) 55%, transparent); background: color-mix(in srgb, var(--tfp-error) 12%, transparent); }
.tfp-badge.failed::before { background: var(--tfp-error); }
.tfp-badge.disabled { border-color: color-mix(in srgb, var(--tfp-muted) 55%, transparent); background: color-mix(in srgb, var(--tfp-muted) 10%, transparent); }
.tfp-badge.disabled::before { background: var(--tfp-muted); }
.tfp-desc { margin: 8px 0 0; max-width: 80ch; color: var(--tfp-muted); font-size: .92rem; line-height: 1.5; }
.tfp-card-body { padding: 4px 20px 18px; }
.tfp-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px 24px; margin: 0; }
.tfp-detail { min-width: 0; }
.tfp-detail dt { color: var(--tfp-muted); font-size: .7rem; font-weight: 700; letter-spacing: .06em; line-height: 1.3; text-transform: uppercase; }
.tfp-detail dd { margin: 4px 0 0; color: var(--tfp-fg); font-size: .9rem; line-height: 1.45; overflow-wrap: anywhere; }
.tfp-mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .84rem; }
.tfp-muted { color: var(--tfp-muted); }
.tfp-callout {
  display: flex; align-items: flex-start; gap: 10px;
  margin: 12px 0 0; padding: 12px 13px;
  border: 1px solid var(--tfp-divider); border-radius: 8px;
  background: rgba(128,128,128,.08); color: var(--tfp-fg);
  font-size: .88rem; line-height: 1.5; overflow-wrap: anywhere;
}
.tfp-callout .tfp-warning-icon { flex: 0 0 auto; width: 20px; height: 20px; margin-top: 1px; color: var(--tfp-warning); }
.tfp-error-box {
  display: flex; align-items: flex-start; gap: 10px;
  margin: 12px 0 0; padding: 12px 13px;
  border: 1px solid rgba(198,40,40,.55); border-color: color-mix(in srgb, var(--tfp-error) 55%, transparent);
  border-radius: 8px; background: rgba(198,40,40,.12); background: color-mix(in srgb, var(--tfp-error) 12%, transparent);
  color: var(--tfp-fg); font-size: .88rem; line-height: 1.45;
}
.tfp-error-box .tfp-warning-icon { flex: 0 0 auto; width: 20px; height: 20px; margin-top: 1px; color: var(--tfp-error); }
.tfp-error-label { display: block; font-weight: 600; margin-bottom: 2px; }
.tfp-error-detail { display: block; white-space: pre-wrap; overflow-wrap: anywhere; color: var(--tfp-muted); font-size: .84rem; }
.tfp-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; padding: 12px 20px; border-top: 1px solid var(--tfp-divider); background: rgba(128,128,128,.04); }
.tfp-state { display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 38px 20px; border: 1px solid var(--tfp-divider); border-radius: 12px; background: var(--tfp-bg); color: var(--tfp-muted); text-align: center; }
.tfp-state-title { margin: 0; color: var(--tfp-fg); font-size: 1rem; font-weight: 600; }
.tfp-state p { margin: 0; max-width: 56ch; line-height: 1.45; }
.tfp-dialog { width: min(520px, calc(100vw - 32px)); max-height: min(88vh, 760px); margin: auto; padding: 0; border: 1px solid var(--tfp-divider); border-radius: 14px; background: var(--tfp-bg); color: var(--tfp-fg); box-shadow: 0 24px 64px rgba(0,0,0,.55); overflow: hidden; }
.tfp-dialog[open] { display: flex; flex-direction: column; }
.tfp-dialog::backdrop { background: rgba(0,0,0,.62); backdrop-filter: blur(2px); }
.tfp-dialog-head { display: flex; flex: 0 0 auto; align-items: flex-start; justify-content: space-between; gap: 12px; padding: 18px 18px 10px 22px; }
.tfp-dialog-title { margin: 0; color: var(--tfp-fg); font-size: 1.2rem; font-weight: 600; line-height: 1.35; }
.tfp-dialog-body { padding: 0 22px 20px; overflow: auto; }
.tfp-close { flex: 0 0 auto; display: grid; place-items: center; width: 40px; height: 40px; margin: -4px -2px 0 0; padding: 0; border: 0; border-radius: 8px; background: transparent; color: var(--tfp-muted); font-size: 1.4rem; line-height: 1; cursor: pointer; }
.tfp-close:hover { background: rgba(128,128,128,.16); color: var(--tfp-fg); }
.tfp-close:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-dialog-text { margin: 0; color: var(--tfp-muted); font-size: .92rem; line-height: 1.55; overflow-wrap: anywhere; }
.tfp-dialog-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; align-items: center; gap: 8px; margin-top: 18px; }
@media (max-width: 700px) {
  .tfp-wrap { padding: 12px 12px 40px; }
  .tfp-head { align-items: stretch; }
  .tfp-head > .tfp-btn { width: 100%; min-height: 44px; }
  .tfp-card-head { padding: 16px 14px 8px; gap: 12px; }
  .tfp-card-body { padding: 4px 14px 16px; }
  .tfp-grid { grid-template-columns: 1fr; gap: 10px; }
  .tfp-actions { padding: 12px 14px; }
  .tfp-actions .tfp-btn { width: 100%; min-height: 44px; }
  .tfp-btn { min-height: 44px; }
  .tfp-state { padding: 30px 14px; }
}
`;
    (document.head || document.documentElement).appendChild(style);
}

function makeDialog(container, title, titleId) {
    const dialog = el('dialog', 'tfp-dialog');
    const head = el('div', 'tfp-dialog-head');
    const heading = el('h2', 'tfp-dialog-title', title);
    heading.id = titleId;
    const close = el('button', 'tfp-close', '\u00d7');
    close.type = 'button';
    close.setAttribute('aria-label', 'Close dialog');
    head.append(heading, close);
    const body = el('div', 'tfp-dialog-body');
    dialog.append(head, body);
    container.appendChild(dialog);
    close.addEventListener('click', () => closeDialog(dialog));
    return { dialog, body, close };
}

function showDialog(dialog) {
    if (typeof dialog.showModal === 'function') {
        try { dialog.showModal(); return; } catch (err) { /* fall through */ }
    }
    dialog.setAttribute('open', '');
}

function closeDialog(dialog) {
    if (typeof dialog.close === 'function' && dialog.open) dialog.close();
    else dialog.removeAttribute('open');
}

function buildPage(view) {
    view.textContent = '';
    ensureStyle();

    const wrap = el('div', 'tfp-wrap');
    view.appendChild(wrap);

    const head = el('div', 'tfp-head');
    const titleBlock = el('div', 'tfp-titleblock');
    const heading = el('h1', 'tfp-title', 'Plugins');
    heading.id = 'tfp-title';
    const sub = el('p', 'tfp-sub', 'Metadata providers registered by this server. Subprocess plugins run in their own process and restart on failure.');
    titleBlock.append(heading, sub);
    const refreshBtn = el('button', 'tfp-btn primary');
    refreshBtn.type = 'button';
    refreshBtn.setAttribute('data-tfp-action', 'refresh');
    refreshBtn.append(refreshIcon(), el('span', '', 'Refresh'));
    head.append(titleBlock, refreshBtn);
    wrap.appendChild(head);

    const errorBox = el('div', 'tfp-error');
    errorBox.setAttribute('role', 'alert');
    errorBox.hidden = true;
    wrap.appendChild(errorBox);

    const notice = el('div', 'tfp-notice');
    notice.setAttribute('role', 'status');
    notice.setAttribute('aria-live', 'polite');
    notice.hidden = true;
    wrap.appendChild(notice);

    const list = el('div', 'tfp-list');
    wrap.appendChild(list);

    let items = [];
    let busy = false;

    function setError(text) {
        errorBox.textContent = text || '';
        errorBox.hidden = !text;
    }

    function setNotice(text) {
        notice.textContent = text || '';
        notice.hidden = !text;
    }

    function setBusy(value) {
        busy = value;
        refreshBtn.disabled = value;
        wrap.setAttribute('aria-busy', String(value));
    }

    function renderState(titleText, message) {
        list.textContent = '';
        const box = el('div', 'tfp-state');
        box.setAttribute('role', 'status');
        box.appendChild(el('p', 'tfp-state-title', titleText));
        if (message) box.appendChild(el('p', '', message));
        list.appendChild(box);
    }

    function detail(label, value, mono) {
        const row = el('div', 'tfp-detail');
        row.appendChild(el('dt', '', label));
        const dd = document.createElement('dd');
        if (value instanceof Node) dd.appendChild(value);
        else dd.textContent = value === undefined || value === null || value === '' ? '—' : String(value);
        if (mono) dd.classList.add('tfp-mono');
        row.appendChild(dd);
        return row;
    }

    function renderCard(item) {
        const card = el('article', 'tfp-card');
        card.setAttribute('data-tfp-plugin', item.id || '');
        const status = item.status || 'unknown';
        const mode = item.mode || '';
        const cardHead = el('div', 'tfp-card-head');
        const icon = el('div', 'tfp-card-icon');
        icon.appendChild(pluginIcon());
        const titles = el('div', 'tfp-titles');
        const nameRow = el('div', 'tfp-name-row');
        const name = el('h2', 'tfp-name', item.display_name || item.name || item.id || 'Plugin');
        const badge = el('span', 'tfp-badge ' + status, stateLabel(status));
        badge.setAttribute('data-tfp-status', status);
        nameRow.append(name, badge);
        if (item.id) nameRow.appendChild(el('span', 'tfp-chip', item.id));
        if (item.kind) nameRow.appendChild(el('span', 'tfp-chip', item.kind));
        titles.appendChild(nameRow);
        if (item.description) titles.appendChild(el('p', 'tfp-desc', item.description));
        cardHead.append(icon, titles);
        card.appendChild(cardHead);

        const body = el('div', 'tfp-card-body');
        if (status === 'disabled') {
            const callout = el('div', 'tfp-callout');
            callout.appendChild(warningIcon());
            const text = el('span', '', 'Metadata enrichment is off. Start Tinyfin with TINYFIN_METADATA_PLUGIN (-metadata-plugin) and TINYFIN_TMDB_API_KEY (-tmdb-api-key) to enable the bundled TMDB plugin.');
            callout.appendChild(text);
            body.appendChild(callout);
        }
        if (status === 'failed' && item.last_error) {
            const box = el('div', 'tfp-error-box');
            box.setAttribute('role', 'alert');
            box.appendChild(warningIcon());
            const text = el('div');
            text.appendChild(el('span', 'tfp-error-label', 'Last error'));
            text.appendChild(el('span', 'tfp-error-detail', item.last_error));
            box.appendChild(text);
            body.appendChild(box);
        }
        const grid = document.createElement('dl');
        grid.className = 'tfp-grid';
        grid.append(
            detail('Mode', mode || '—'),
            detail('Source', item.source || '—'),
            detail('Version', item.version || (mode === 'in-process' ? 'Built in' : '—')),
            detail('Protocol', item.protocol ? String(item.protocol) : '—'),
            detail('Executable', item.executable || (mode === 'in-process' ? 'In-process' : (mode === 'disabled' ? 'Not configured' : '—')), true),
            detail('Restarts', String(item.restarts || 0)),
            detail('Started at', timeNode(item.started_at)),
        );
        body.appendChild(grid);
        card.appendChild(body);

        if (item.restartable) {
            const actions = el('div', 'tfp-actions');
            const restart = el('button', 'tfp-btn');
            restart.type = 'button';
            restart.setAttribute('data-tfp-action', 'restart');
            restart.textContent = 'Restart plugin';
            restart.addEventListener('click', () => restartPlugin(item));
            actions.appendChild(restart);
            card.appendChild(actions);
        }
        return card;
    }

    function renderList() {
        list.textContent = '';
        if (!items.length) {
            renderState('No plugins registered', 'This server has no metadata plugin entries to show.');
            return;
        }
        items.forEach((item) => list.appendChild(renderCard(item)));
    }

    function askRestart(item) {
        return new Promise((resolve) => {
            const parts = makeDialog(wrap, 'Restart plugin?', 'tfp-confirm-title');
            const dialog = parts.dialog;
            const body = parts.body;
            const label = item.display_name || item.name || item.id || 'this plugin';
            body.appendChild(el('p', 'tfp-dialog-text',
                'Restart "' + label + '"? Metadata lookups in flight fail while the subprocess is replaced.'));
            const actions = el('div', 'tfp-dialog-actions');
            const cancel = el('button', 'tfp-btn', 'Cancel');
            cancel.type = 'button';
            const confirm = el('button', 'tfp-btn primary', 'Restart plugin');
            confirm.type = 'button';
            confirm.setAttribute('data-tfp-action', 'confirm-restart');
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
            parts.close.addEventListener('click', () => done(false));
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

    async function restartPlugin(item) {
        if (busy) return;
        const confirmed = await askRestart(item);
        if (!confirmed) return;
        setError('');
        setNotice('');
        setBusy(true);
        try {
            const updated = await api('POST', '/plugins/' + encodeURIComponent(item.id) + '/restart');
            items = items.map((entry) => (entry.id === item.id ? updated : entry));
            renderList();
            setNotice('Restarted ' + (updated.display_name || item.display_name || item.id) + '.');
        } catch (err) {
            setBusy(false);
            await refresh({ silent: true });
            setError('Restart failed: ' + err.message);
        } finally {
            setBusy(false);
        }
    }

    async function refresh(options) {
        if (busy) return;
        const silent = Boolean(options && options.silent);
        if (!sessionToken()) {
            setError('No signed-in session was found. Sign in to the web client first.');
            renderState('Sign in to view plugins', 'Sign in to the web client to see the server plugin registry.');
            return;
        }
        if (!silent) {
            setNotice('');
            if (!items.length) renderState('Loading plugins…', '');
        }
        setBusy(true);
        try {
            const data = await api('GET', '/plugins');
            items = Array.isArray(data && data.items) ? data.items : [];
            setError('');
            renderList();
        } catch (err) {
            setError(err.message);
            if (!silent) {
                items = [];
                renderState('Could not load plugins', 'Check the server connection and try again.');
            }
        } finally {
            setBusy(false);
        }
    }

    refreshBtn.addEventListener('click', () => refresh());

    if (!sessionToken()) {
        setError('No signed-in session was found. Sign in to the web client first.');
        renderState('Sign in to view plugins', 'Sign in to the web client to see the server plugin registry.');
        return;
    }
    refresh();
}

export default function TinyfinPluginsPage(view) {
    buildPage(view);
}
