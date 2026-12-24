// Native API keys page (docs/17-native-api.md). Loaded by jellyfin-web's
// configuration-page mechanism as the controller of the tinyfin-keys page.
// It authenticates /v1 with the session token the web client already stored
// in localStorage (no second login) and builds plain DOM: the dashboard's MUI
// components are not available to a configuration page.

const TOKEN_KEY = 'jellyfin_credentials';
const STYLE_ID = 'tinyfin-keys-style';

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

function fmtDate(value) {
    if (!value) return '—';
    const d = new Date(value);
    if (isNaN(d.getTime())) return String(value);
    return d.toLocaleString();
}

function ensureStyle() {
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement('style');
    style.id = STYLE_ID;
    style.textContent = `
.tfk-wrap { padding: 8px 0 32px; color: inherit; }
.tfk-wrap h1 { font-size: 1.6rem; margin: 0 0 4px; }
.tfk-sub { opacity: .75; margin: 0 0 16px; }
.tfk-toolbar { display: flex; gap: 8px; align-items: center; margin-bottom: 12px; }
.tfk-btn { padding: 8px 14px; border-radius: 6px; border: 1px solid rgba(128,128,128,.5); background: transparent; color: inherit; cursor: pointer; font: inherit; }
.tfk-btn.primary { background: #14b8a6; border-color: #14b8a6; color: #052e2b; font-weight: 600; }
.tfk-btn.danger { color: #ef4444; border-color: rgba(239,68,68,.5); }
.tfk-btn:disabled { opacity: .5; cursor: default; }
.tfk-error { color: #ef4444; white-space: pre-wrap; margin: 8px 0; min-height: 1.2em; }
.tfk-table { width: 100%; border-collapse: collapse; font-size: .92rem; }
.tfk-table th, .tfk-table td { text-align: left; padding: 8px 10px; border-bottom: 1px solid rgba(128,128,128,.28); vertical-align: top; }
.tfk-table th { opacity: .75; font-weight: 600; white-space: nowrap; }
.tfk-actions { display: flex; gap: 6px; flex-wrap: wrap; }
.tfk-badge { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: .8rem; font-weight: 600; }
.tfk-badge.active { background: rgba(20,184,166,.22); color: #14b8a6; }
.tfk-badge.revoked { background: rgba(239,68,68,.2); color: #ef4444; }
.tfk-badge.expired { background: rgba(245,158,11,.2); color: #d97706; }
.tfk-dialog { border: 1px solid rgba(128,128,128,.45); border-radius: 10px; padding: 20px; background: #17191f; color: #f1f5f9; min-width: min(480px, 90vw); }
.tfk-dialog::backdrop { background: rgba(0,0,0,.55); }
.tfk-dialog h2 { margin: 0 0 12px; font-size: 1.2rem; }
.tfk-field { display: flex; flex-direction: column; gap: 4px; margin-bottom: 12px; }
.tfk-field input[type=text], .tfk-field input[type=datetime-local] { padding: 8px; border-radius: 6px; border: 1px solid rgba(128,128,128,.5); background: transparent; color: inherit; font: inherit; }
.tfk-scopes { border: 1px solid rgba(128,128,128,.35); border-radius: 6px; padding: 8px 12px; margin-bottom: 12px; max-height: 240px; overflow: auto; }
.tfk-scopes label { display: flex; gap: 8px; align-items: flex-start; padding: 4px 0; cursor: pointer; }
.tfk-scopes small { opacity: .7; display: block; }
.tfk-secret { width: 100%; box-sizing: border-box; padding: 8px; border-radius: 6px; border: 1px solid rgba(128,128,128,.5); background: rgba(0,0,0,.25); color: inherit; font-family: monospace; margin: 8px 0; }
.tfk-usage-table { width: 100%; border-collapse: collapse; font-size: .86rem; margin-top: 8px; }
.tfk-usage-table td, .tfk-usage-table th { padding: 4px 6px; border-bottom: 1px solid rgba(128,128,128,.25); text-align: left; }
.tfk-muted { opacity: .7; }
`;
    document.head.appendChild(style);
}

function dialogEl(wrap, title) {
    const dialog = document.createElement('dialog');
    dialog.className = 'tfk-dialog';
    dialog.appendChild(el('h2', '', title));
    wrap.appendChild(dialog);
    return dialog;
}

function closeDialog(dialog) {
    if (typeof dialog.close === 'function') dialog.close();
    else dialog.removeAttribute('open');
}

function showDialog(dialog) {
    if (typeof dialog.showModal === 'function') {
        try { dialog.showModal(); return; } catch (err) { /* fall through */ }
    }
    dialog.setAttribute('open', '');
}

function buildPage(view) {
    ensureStyle();
    view.textContent = '';
    const wrap = el('div', 'tfk-wrap');
    view.appendChild(wrap);

    wrap.appendChild(el('h1', '', 'API keys'));
    wrap.appendChild(el('p', 'tfk-sub', 'Scoped, expiring API keys for integrations. The secrets are shown once.'));
    const toolbar = el('div', 'tfk-toolbar');
    const createBtn = el('button', 'tfk-btn primary', 'Create key');
    createBtn.type = 'button';
    createBtn.setAttribute('data-tfk-action', 'create');
    toolbar.appendChild(createBtn);
    wrap.appendChild(toolbar);
    const errorBox = el('div', 'tfk-error');
    errorBox.setAttribute('role', 'alert');
    wrap.appendChild(errorBox);

    const table = el('table', 'tfk-table');
    const thead = document.createElement('thead');
    const headRow = document.createElement('tr');
    ['Name', 'Owner', 'Scopes', 'Created', 'Expires', 'Last used', 'Uses', 'Status', 'Actions'].forEach((h) => headRow.appendChild(el('th', '', h)));
    thead.appendChild(headRow);
    table.appendChild(thead);
    const tbody = document.createElement('tbody');
    table.appendChild(tbody);
    wrap.appendChild(table);

    let grantable = [];

    const createDialog = dialogEl(wrap, 'Create API key');
    const nameField = el('label', 'tfk-field', 'Name');
    const nameInput = document.createElement('input');
    nameInput.type = 'text';
    nameInput.setAttribute('data-tfk-field', 'name');
    nameInput.placeholder = 'arr-stack';
    nameField.appendChild(nameInput);
    createDialog.appendChild(nameField);
    const scopesBox = el('div', 'tfk-scopes');
    scopesBox.setAttribute('data-tfk-field', 'scopes');
    createDialog.appendChild(scopesBox);
    const expiryField = el('label', 'tfk-field', 'Expires at (optional; default 90 days)');
    const expiryInput = document.createElement('input');
    expiryInput.type = 'datetime-local';
    expiryInput.setAttribute('data-tfk-field', 'expires');
    expiryField.appendChild(expiryInput);
    createDialog.appendChild(expiryField);
    const createError = el('div', 'tfk-error');
    createDialog.appendChild(createError);
    const createActions = el('div', 'tfk-toolbar');
    const submitCreate = el('button', 'tfk-btn primary', 'Create');
    submitCreate.type = 'button';
    submitCreate.setAttribute('data-tfk-action', 'submit-create');
    const cancelCreate = el('button', 'tfk-btn', 'Cancel');
    cancelCreate.type = 'button';
    createActions.append(submitCreate, cancelCreate);
    createDialog.appendChild(createActions);

    const secretDialog = dialogEl(wrap, 'Copy this secret now');
    secretDialog.appendChild(el('p', '', 'This secret is shown once. Store it now; it cannot be shown again.'));
    const secretInput = document.createElement('input');
    secretInput.type = 'text';
    secretInput.readOnly = true;
    secretInput.className = 'tfk-secret';
    secretInput.setAttribute('data-tfk-field', 'secret');
    secretDialog.appendChild(secretInput);
    const secretActions = el('div', 'tfk-toolbar');
    const copyBtn = el('button', 'tfk-btn primary', 'Copy');
    copyBtn.type = 'button';
    copyBtn.setAttribute('data-tfk-action', 'copy-secret');
    const doneBtn = el('button', 'tfk-btn', 'Close');
    doneBtn.type = 'button';
    secretActions.append(copyBtn, doneBtn);
    secretDialog.appendChild(secretActions);

    const usageDialog = dialogEl(wrap, 'Key usage');
    const usageBody = el('div', '');
    usageDialog.appendChild(usageBody);
    const usageActions = el('div', 'tfk-toolbar');
    const usageClose = el('button', 'tfk-btn', 'Close');
    usageClose.type = 'button';
    usageActions.appendChild(usageClose);
    usageDialog.appendChild(usageActions);

    function showSecret(token) {
        secretInput.value = token;
        showDialog(secretDialog);
        secretInput.focus();
        secretInput.select();
    }

    function renderScopes() {
        scopesBox.textContent = '';
        if (!grantable.length) {
            scopesBox.appendChild(el('div', 'tfk-muted', 'This account cannot grant any scope.'));
            return;
        }
        grantable.forEach((name) => {
            const label = document.createElement('label');
            const cb = document.createElement('input');
            cb.type = 'checkbox';
            cb.value = name;
            cb.setAttribute('data-tfk-scope', name);
            const text = el('span', '', name);
            label.append(cb, text);
            scopesBox.appendChild(label);
        });
    }

    function renderRows(items) {
        tbody.textContent = '';
        if (!items.length) {
            const tr = document.createElement('tr');
            const td = el('td', 'tfk-muted', 'No native keys yet.');
            td.colSpan = 9;
            tr.appendChild(td);
            tbody.appendChild(tr);
            return;
        }
        items.forEach((item) => {
            const tr = document.createElement('tr');
            tr.setAttribute('data-tfk-key', item.id);
            tr.appendChild(el('td', '', item.name));
            tr.appendChild(el('td', '', item.owner));
            tr.appendChild(el('td', '', (item.scopes || []).join(', ')));
            tr.appendChild(el('td', '', fmtDate(item.created_at)));
            tr.appendChild(el('td', '', fmtDate(item.expires_at)));
            tr.appendChild(el('td', '', fmtDate(item.last_used_at)));
            tr.appendChild(el('td', '', String(item.use_count || 0)));
            const st = el('td', '');
            st.appendChild(el('span', 'tfk-badge ' + item.status, item.status));
            tr.appendChild(st);
            const actions = el('td', '');
            const box = el('div', 'tfk-actions');
            const rotate = el('button', 'tfk-btn', 'Rotate');
            rotate.type = 'button';
            rotate.setAttribute('data-tfk-action', 'rotate');
            rotate.addEventListener('click', () => rotateKey(item));
            const revoke = el('button', 'tfk-btn danger', 'Revoke');
            revoke.type = 'button';
            revoke.setAttribute('data-tfk-action', 'revoke');
            revoke.addEventListener('click', () => revokeKey(item));
            const usage = el('button', 'tfk-btn', 'Usage');
            usage.type = 'button';
            usage.setAttribute('data-tfk-action', 'usage');
            usage.addEventListener('click', () => showUsage(item));
            box.append(rotate, revoke, usage);
            actions.appendChild(box);
            tr.appendChild(actions);
            tbody.appendChild(tr);
        });
    }

    async function refresh() {
        errorBox.textContent = '';
        const list = await api('GET', '/keys?limit=200');
        renderRows(list.items || []);
    }

    async function rotateKey(item) {
        try {
            errorBox.textContent = '';
            const rotated = await api('POST', '/keys/' + encodeURIComponent(item.id) + '/rotate');
            await refresh();
            showSecret(rotated.token);
        } catch (err) {
            errorBox.textContent = err.message;
        }
    }

    async function revokeKey(item) {
        if (typeof window.confirm === 'function' && !window.confirm('Revoke key "' + item.name + '"? Integrations using it stop working immediately.')) return;
        try {
            errorBox.textContent = '';
            await api('DELETE', '/keys/' + encodeURIComponent(item.id));
            await refresh();
        } catch (err) {
            errorBox.textContent = err.message;
        }
    }

    async function showUsage(item) {
        try {
            usageBody.textContent = '';
            const usage = await api('GET', '/keys/' + encodeURIComponent(item.id) + '/usage');
            usageBody.appendChild(el('p', '', 'Uses: ' + usage.use_count + ' · Last used: ' + fmtDate(usage.last_used_at) + ' · Last IP: ' + (usage.last_ip || '—')));
            const tbl = el('table', 'tfk-usage-table');
            const head = document.createElement('tr');
            ['At', 'Method', 'Path', 'Status', 'Reason', 'IP'].forEach((h) => head.appendChild(el('th', '', h)));
            tbl.appendChild(head);
            (usage.entries || []).forEach((entry) => {
                const tr = document.createElement('tr');
                [fmtDate(entry.at), entry.method, entry.path, String(entry.status), entry.reason || '', entry.ip || ''].forEach((v) => tr.appendChild(el('td', '', v)));
                tbl.appendChild(tr);
            });
            usageBody.appendChild(tbl);
            if (!(usage.entries || []).length) usageBody.appendChild(el('p', 'tfk-muted', 'No recorded uses or denials yet.'));
            showDialog(usageDialog);
        } catch (err) {
            errorBox.textContent = err.message;
        }
    }

    createBtn.addEventListener('click', () => {
        createError.textContent = '';
        nameInput.value = '';
        expiryInput.value = '';
        renderScopes();
        showDialog(createDialog);
        nameInput.focus();
    });
    cancelCreate.addEventListener('click', () => closeDialog(createDialog));
    submitCreate.addEventListener('click', async () => {
        createError.textContent = '';
        const scopes = Array.from(scopesBox.querySelectorAll('input[type=checkbox]:checked')).map((cb) => cb.value);
        const body = { name: nameInput.value, scopes };
        if (expiryInput.value) {
            const d = new Date(expiryInput.value);
            if (isNaN(d.getTime())) {
                createError.textContent = 'Expires at is not a valid date.';
                return;
            }
            body.expires_at = d.toISOString();
        }
        try {
            const created = await api('POST', '/keys', body);
            closeDialog(createDialog);
            await refresh();
            showSecret(created.token);
        } catch (err) {
            createError.textContent = err.message;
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
            window.setTimeout(() => { copyBtn.textContent = 'Copy'; }, 1500);
        } catch (err) {
            secretInput.focus();
            secretInput.select();
        }
    });
    doneBtn.addEventListener('click', () => closeDialog(secretDialog));
    usageClose.addEventListener('click', () => closeDialog(usageDialog));

    (async () => {
        try {
            if (!sessionToken()) {
                errorBox.textContent = 'No signed-in session was found. Sign in to the web client first.';
                return;
            }
            const meta = await api('GET', '/meta');
            grantable = meta.grantable || [];
            await refresh();
        } catch (err) {
            errorBox.textContent = err.message;
        }
    })();
}

export default function TinyfinKeysPage(view) {
    buildPage(view);
}
