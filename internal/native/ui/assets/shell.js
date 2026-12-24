// Tinyfin dashboard shell (docs/17-native-api.md). Our own MIT script injected
// into the served index.html; it never edits jellyfin-web's files. It adds the
// Tinyfin drawer group and the warning on the stock API keys page, re-applying
// after client-side navigation because React replaces routed content.

const PAGE_NAME = 'tinyfin-keys';
const PAGE_HASH = '#/configurationpage?name=' + encodeURIComponent(PAGE_NAME);
const DRAWER_FLAG = 'data-tinyfin-drawer';
const WARNING_FLAG = 'data-tinyfin-warning';
const STYLE_ID = 'tinyfin-shell-style';

function ensureStyle() {
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement('style');
    style.id = STYLE_ID;
    style.textContent = `
.tinyfin-drawer-section { border-top: 1px solid rgba(128,128,128,.32); margin-top: 4px; padding-top: 4px; }
.tinyfin-subheader { color: #14b8a6 !important; font-weight: 700 !important; }
.tinyfin-adv { display: flex; align-items: center; gap: 8px; padding: 8px 16px; font-weight: 600; cursor: pointer; user-select: none; }
.tinyfin-adv:hover { background: rgba(20,184,166,.12); }
.tinyfin-sublist { padding-left: 1rem; }
.tinyfin-link { display: flex; align-items: center; gap: 8px; padding: 8px 16px 8px 32px; color: inherit; text-decoration: none; }
.tinyfin-link:hover { background: rgba(20,184,166,.12); }
.tinyfin-warning { margin: 0 0 16px; padding: 12px 16px; border-radius: 8px; background: rgba(245,158,11,.16); border: 1px solid rgba(245,158,11,.55); color: inherit; line-height: 1.4; }
.tinyfin-warning a { color: #14b8a6; font-weight: 600; text-decoration: underline; }
`;
    if (document.head) document.head.appendChild(style);
}

function makeIcon() {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('width', '20');
    svg.setAttribute('height', '20');
    svg.setAttribute('aria-hidden', 'true');
    svg.style.fill = '#14b8a6';
    const path = document.createElementNS(ns, 'path');
    // A small key glyph drawn for this project.
    path.setAttribute('d', 'M14.5 3a6.5 6.5 0 0 0-6.3 8.1L3 16.3V21h4.7l1.2-1.2v-2.1h2.1l1.5-1.5A6.5 6.5 0 1 0 14.5 3zm2.2 6.5a1.8 1.8 0 1 1 0-3.6 1.8 1.8 0 0 1 0 3.6z');
    svg.appendChild(path);
    return svg;
}

function makeDrawerSection() {
    const section = document.createElement('ul');
    section.className = 'MuiList-root tinyfin-drawer-section';
    section.setAttribute(DRAWER_FLAG, '1');
    section.setAttribute('aria-labelledby', 'tinyfin-subheader');

    const heading = document.createElement('div');
    heading.className = 'MuiListSubheader-root tinyfin-subheader';
    heading.id = 'tinyfin-subheader';
    heading.textContent = 'Tinyfin';
    section.appendChild(heading);

    const advItem = document.createElement('li');
    advItem.className = 'MuiListItem-root';
    advItem.style.listStyle = 'none';
    const adv = document.createElement('div');
    adv.className = 'tinyfin-adv';
    adv.setAttribute('role', 'button');
    adv.setAttribute('tabindex', '0');
    adv.setAttribute('aria-expanded', 'true');
    adv.appendChild(makeIcon());
    const advText = document.createElement('span');
    advText.textContent = 'Advanced';
    adv.appendChild(advText);
    advItem.appendChild(adv);
    section.appendChild(advItem);

    const subList = document.createElement('ul');
    subList.className = 'MuiList-root tinyfin-sublist';
    const linkItem = document.createElement('li');
    linkItem.className = 'MuiListItem-root';
    linkItem.style.listStyle = 'none';
    const link = document.createElement('a');
    link.className = 'tinyfin-link';
    link.href = PAGE_HASH;
    link.textContent = 'API keys';
    link.setAttribute('data-tinyfin-page', PAGE_NAME);
    linkItem.appendChild(link);
    subList.appendChild(linkItem);
    section.appendChild(subList);

    let open = true;
    const apply = () => {
        subList.style.display = open ? 'block' : 'none';
        adv.setAttribute('aria-expanded', String(open));
    };
    const toggle = () => { open = !open; apply(); };
    adv.addEventListener('click', toggle);
    adv.addEventListener('keydown', (ev) => {
        if (ev.key === 'Enter' || ev.key === ' ') {
            ev.preventDefault();
            toggle();
        }
    });
    apply();
    return section;
}

function ensureDrawer() {
    const drawer = document.querySelector('nav.MuiDrawer-paper') || document.querySelector('.MuiDrawer-paper');
    if (!drawer) return;
    if (drawer.querySelector('[' + DRAWER_FLAG + ']')) return;
    const firstList = drawer.querySelector('ul.MuiList-root');
    const section = makeDrawerSection();
    if (firstList && firstList.parentElement === drawer) {
        drawer.insertBefore(section, firstList);
    } else {
        drawer.insertBefore(section, drawer.firstChild);
    }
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
    box.setAttribute('role', 'alert');
    const before = document.createElement('span');
    before.textContent = 'These API keys are full administrator credentials with no scope and no expiry. Use ';
    const link = document.createElement('a');
    link.href = PAGE_HASH;
    link.textContent = 'Tinyfin → Advanced → API keys';
    const after = document.createElement('span');
    after.textContent = ' instead.';
    box.append(before, link, after);
    content.insertBefore(box, content.firstChild);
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
