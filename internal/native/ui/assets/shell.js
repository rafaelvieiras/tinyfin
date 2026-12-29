// Tinyfin dashboard shell (docs/17-native-api.md). Our own MIT script injected
// into the served index.html; it never edits jellyfin-web's files. It adds the
// Tinyfin drawer group (Tinyfin → Analytics → Overview/Playback/Content/
// Storage & quality/Transcoding/Performance and Tinyfin → Advanced → API
// keys/Plugins) and the warning on the stock API
// keys page, re-applying after client-side navigation because React replaces
// routed content.

const SECTIONS = [
    {
        id: 'analytics',
        label: 'Analytics',
        icon: 'analytics',
        pages: [
            { name: 'tinyfin-analytics', label: 'Overview' },
            { name: 'tinyfin-playback', label: 'Playback' },
            { name: 'tinyfin-content', label: 'Content' },
            { name: 'tinyfin-storage', label: 'Storage & quality' },
            { name: 'tinyfin-transcoding', label: 'Transcoding' },
            { name: 'tinyfin-performance', label: 'Performance' },
        ],
    },
    {
        id: 'advanced',
        label: 'Advanced',
        icon: 'key',
        pages: [
            { name: 'tinyfin-keys', label: 'API keys' },
            { name: 'tinyfin-plugins', label: 'Plugins' },
        ],
    },
];
const KEYS_PAGE_NAME = 'tinyfin-keys';
const PAGE_HASH = '#/configurationpage?name=' + encodeURIComponent(KEYS_PAGE_NAME);
const DRAWER_FLAG = 'data-tinyfin-drawer';
const WARNING_FLAG = 'data-tinyfin-warning';
const STYLE_ID = 'tinyfin-shell-style';
const SVG_NS = 'http://www.w3.org/2000/svg';

const openGroups = { analytics: true, advanced: true };

function ensureStyle() {
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement('style');
    style.id = STYLE_ID;
    style.textContent = `
.tinyfin-drawer-section {
  --tfk-primary: var(--jf-palette-primary-main, #00a4dc);
  --tfk-fg: var(--jf-palette-text-primary, #fff);
  --tfk-muted: var(--jf-palette-text-secondary, rgba(255,255,255,.7));
  --tfk-divider: var(--jf-palette-divider, rgba(255,255,255,.12));
  list-style: none;
  margin: 0;
  padding: 4px 0 8px;
  border-bottom: 1px solid var(--tfk-divider);
}
.tinyfin-subheader {
  margin: 0;
  padding: 10px 16px 4px;
  font-size: .72rem;
  font-weight: 700;
  line-height: 1.3;
  letter-spacing: .08em;
  text-transform: uppercase;
  color: var(--tfk-primary);
}
.tinyfin-adv-item { margin: 0; padding: 0; }
.tinyfin-adv {
  display: flex;
  width: 100%;
  min-height: 44px;
  box-sizing: border-box;
  align-items: center;
  gap: 10px;
  padding: 8px 16px;
  border: 0;
  background: none;
  color: var(--tfk-fg);
  font: inherit;
  font-size: .93rem;
  font-weight: 600;
  text-align: left;
  cursor: pointer;
}
.tinyfin-adv:hover { background: rgba(128,128,128,.16); }
.tinyfin-adv:focus-visible,
.tinyfin-link:focus-visible {
  outline: 2px solid var(--tfk-primary);
  outline-offset: -2px;
}
.tinyfin-icon { flex: 0 0 auto; width: 20px; height: 20px; display: block; }
.tinyfin-chevron { margin-left: auto; width: 18px; height: 18px; opacity: .75; transition: transform .15s ease; }
.tinyfin-adv[aria-expanded="false"] .tinyfin-chevron { transform: rotate(-90deg); }
.tinyfin-sublist { list-style: none; margin: 0; padding: 0 0 4px 0; }
.tinyfin-sublist[hidden] { display: none; }
.tinyfin-link {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 44px;
  box-sizing: border-box;
  padding: 8px 16px 8px 48px;
  border-left: 3px solid transparent;
  color: var(--tfk-muted);
  font-size: .89rem;
  text-decoration: none;
}
.tinyfin-link:hover { background: rgba(128,128,128,.16); color: var(--tfk-fg); }
.tinyfin-link[aria-current="page"] {
  color: var(--tfk-fg);
  border-left-color: var(--tfk-primary);
  background: color-mix(in srgb, var(--tfk-primary) 16%, transparent);
}
.tinyfin-link-dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; opacity: .8; }

.tinyfin-warning {
  --tfk-warning: var(--jf-palette-warning-main, #ffa726);
  --tfk-fg: var(--jf-palette-text-primary, #fff);
  --tfk-link: var(--jf-palette-primary-light, #33b6e3);
  display: flex;
  align-items: flex-start;
  gap: 12px;
  margin: 0 0 16px;
  padding: 12px 14px;
  border: 1px solid rgba(255,167,38,.55);
  border-color: color-mix(in srgb, var(--tfk-warning) 55%, transparent);
  border-radius: 8px;
  background: rgba(255,167,38,.12);
  background: color-mix(in srgb, var(--tfk-warning) 12%, transparent);
  color: var(--tfk-fg);
  font-size: .9rem;
  line-height: 1.45;
}
.tinyfin-warning-icon { flex: 0 0 auto; width: 20px; height: 20px; margin-top: 1px; color: var(--tfk-warning); }
.tinyfin-warning a { color: var(--tfk-link); font-weight: 600; text-decoration: underline; text-underline-offset: 2px; }
.tinyfin-warning a:focus-visible { outline: 2px solid var(--tfk-link); outline-offset: 2px; border-radius: 2px; }
`;
    (document.head || document.documentElement).appendChild(style);
}

function svgIcon(pathD, className) {
    const svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('width', '20');
    svg.setAttribute('height', '20');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('focusable', 'false');
    svg.setAttribute('class', className);
    const path = document.createElementNS(SVG_NS, 'path');
    path.setAttribute('d', pathD);
    path.setAttribute('fill', 'currentColor');
    svg.appendChild(path);
    return svg;
}

function keyIcon() {
    return svgIcon('M14.5 3a6.5 6.5 0 0 0-6.3 8.1L3 16.3V21h4.7l1.2-1.2v-2.1h2.1l1.5-1.5A6.5 6.5 0 1 0 14.5 3zm2.2 6.5a1.8 1.8 0 1 1 0-3.6 1.8 1.8 0 0 1 0 3.6z', 'tinyfin-icon');
}

function chartIcon() {
    return svgIcon('M4 19h16v2H2V3h2v16zm4-2H6V9h2v8zm4 0h-2V5h2v12zm4 0h-2v-5h2v5zm4 0h-2V8h2v9z', 'tinyfin-icon');
}

function groupIcon(kind) {
    return kind === 'analytics' ? chartIcon() : keyIcon();
}

function chevronIcon() {
    return svgIcon('M7.4 8.6 12 13.2l4.6-4.6L18 10l-6 6-6-6z', 'tinyfin-chevron');
}

function warningIcon() {
    return svgIcon('M1 21h22L12 2 1 21zm12-3h-2v-2h2v2zm0-4h-2v-4h2v4z', 'tinyfin-warning-icon');
}

function makeDrawerSection() {
    const section = document.createElement('ul');
    section.className = 'MuiList-root tinyfin-drawer-section';
    section.setAttribute(DRAWER_FLAG, '1');
    section.setAttribute('aria-labelledby', 'tinyfin-subheader');

    const heading = document.createElement('li');
    heading.className = 'MuiListSubheader-root tinyfin-subheader';
    heading.id = 'tinyfin-subheader';
    heading.textContent = 'Tinyfin';
    section.appendChild(heading);

    SECTIONS.forEach((group) => {
        const groupItem = document.createElement('li');
        groupItem.className = 'tinyfin-adv-item';
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'tinyfin-adv';
        button.setAttribute('data-tinyfin-group', group.id);
        button.setAttribute('aria-expanded', String(Boolean(openGroups[group.id])));
        button.setAttribute('aria-controls', 'tinyfin-submenu-' + group.id);
        button.appendChild(groupIcon(group.icon));
        button.appendChild(el('span', '', group.label));
        button.appendChild(chevronIcon());
        groupItem.appendChild(button);
        section.appendChild(groupItem);

        const subItem = document.createElement('li');
        const subList = document.createElement('ul');
        subList.className = 'tinyfin-sublist';
        subList.id = 'tinyfin-submenu-' + group.id;
        subList.hidden = !openGroups[group.id];
        group.pages.forEach((page) => {
            const linkItem = document.createElement('li');
            const link = document.createElement('a');
            link.className = 'tinyfin-link';
            link.href = '#/configurationpage?name=' + encodeURIComponent(page.name);
            link.setAttribute('data-tinyfin-page', page.name);
            const dot = document.createElement('span');
            dot.className = 'tinyfin-link-dot';
            dot.setAttribute('aria-hidden', 'true');
            const label = document.createElement('span');
            label.textContent = page.label;
            link.append(dot, label);
            linkItem.appendChild(link);
            subList.appendChild(linkItem);
        });
        subItem.appendChild(subList);
        section.appendChild(subItem);

        button.addEventListener('click', () => {
            openGroups[group.id] = !openGroups[group.id];
            button.setAttribute('aria-expanded', String(openGroups[group.id]));
            subList.hidden = !openGroups[group.id];
        });
    });
    return section;
}

function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
}

function placeSection(drawer, section) {
    const lists = Array.from(drawer.children).filter((n) => n.tagName === 'UL');
    const firstNav = lists.find((ul) => ul !== section && ul.classList.contains('MuiList-subheader'));
    if (firstNav) {
        drawer.insertBefore(section, firstNav);
        return;
    }
    const branding = lists.find((ul) => ul !== section);
    if (branding) {
        if (branding.nextSibling) drawer.insertBefore(section, branding.nextSibling);
        else drawer.appendChild(section);
        return;
    }
    drawer.insertBefore(section, drawer.firstChild);
}

function syncActive(section) {
    const query = (window.location.hash || '').split('?')[1] || '';
    const params = new URLSearchParams(query);
    const current = params.get('name');
    let activeGroup = '';
    section.querySelectorAll('[data-tinyfin-page]').forEach((link) => {
        if (link.getAttribute('data-tinyfin-page') === current) {
            link.setAttribute('aria-current', 'page');
            const list = link.closest('.tinyfin-sublist');
            if (list && list.id.indexOf('tinyfin-submenu-') === 0) activeGroup = list.id.slice('tinyfin-submenu-'.length);
        } else link.removeAttribute('aria-current');
    });
    if (activeGroup && !openGroups[activeGroup]) {
        openGroups[activeGroup] = true;
        const button = section.querySelector('[data-tinyfin-group="' + activeGroup + '"]');
        const list = document.getElementById('tinyfin-submenu-' + activeGroup);
        if (button) button.setAttribute('aria-expanded', 'true');
        if (list) list.hidden = false;
    }
}

function ensureDrawer() {
    const drawer = document.querySelector('nav.MuiDrawer-paper') || document.querySelector('.MuiDrawer-paper');
    if (!drawer) return;
    let section = drawer.querySelector('[' + DRAWER_FLAG + ']');
    if (!section) {
        section = makeDrawerSection();
        placeSection(drawer, section);
    }
    syncActive(section);
}

function ensureWarning() {
    const hash = window.location.hash || '';
    if (!hash.startsWith('#/dashboard/keys')) {
        document.querySelectorAll('[' + WARNING_FLAG + ']').forEach((n) => n.remove());
        return;
    }
    if (document.querySelector('[' + WARNING_FLAG + ']')) return;
    const content = document.querySelector('.content-primary') || document.querySelector('main');
    if (!content) return;

    const box = document.createElement('div');
    box.className = 'tinyfin-warning';
    box.setAttribute(WARNING_FLAG, '1');
    box.setAttribute('role', 'note');
    box.appendChild(warningIcon());
    const text = document.createElement('div');
    const before = document.createElement('span');
    before.textContent = 'These API keys are full administrator credentials with no scope and no expiry. Use ';
    const link = document.createElement('a');
    link.href = PAGE_HASH;
    link.textContent = 'Tinyfin → Advanced → API keys';
    const after = document.createElement('span');
    after.textContent = ' instead.';
    text.append(before, link, after);
    box.appendChild(text);

    let anchor = content.firstElementChild;
    const table = content.querySelector('table');
    if (table) {
        let node = table;
        while (node && node.parentElement && node.parentElement !== content) node = node.parentElement;
        if (node && node.parentElement === content) anchor = node;
    }
    if (anchor) content.insertBefore(box, anchor);
    else content.appendChild(box);
}

function ensureAll() {
    ensureStyle();
    ensureDrawer();
    ensureWarning();
}

let scheduled = false;
function schedule() {
    if (scheduled) return;
    scheduled = true;
    const run = () => {
        scheduled = false;
        try {
            ensureAll();
        } catch (err) {
            console.warn('[tinyfin shell]', err);
        }
    };
    if (typeof window.requestAnimationFrame === 'function') window.requestAnimationFrame(run);
    else window.setTimeout(run, 0);
}

window.addEventListener('hashchange', schedule);
window.addEventListener('popstate', schedule);
if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', schedule, { once: true });
} else {
    schedule();
}
const observer = new MutationObserver(schedule);
observer.observe(document.documentElement, { childList: true, subtree: true });
