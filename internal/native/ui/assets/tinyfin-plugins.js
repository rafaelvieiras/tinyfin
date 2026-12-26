// Plugins page (docs/21-plugin-manager.md). Loaded by jellyfin-web's
// configuration-page mechanism as the controller of tinyfin-plugins. It
// authenticates /v1 with the session token stored in localStorage and builds
// plain DOM with the same design tokens as the other native pages.

const TOKEN_KEY = 'jellyfin_credentials';
const STYLE_ID = 'tinyfin-plugins-style';
const SVG_NS = 'http://www.w3.org/2000/svg';
const MAX_UPLOAD_NOTE = 'Up to 256 MiB.';

const CATEGORIES = [
    { value: '', key: 'plugins.category.all', fallback: 'All' },
    { value: 'Administration', key: 'HeaderAdmin', fallback: 'Administration' },
    { value: 'General', key: 'General', fallback: 'General' },
    { value: 'Anime', key: 'Anime', fallback: 'Anime' },
    { value: 'Books', key: 'Books', fallback: 'Books' },
    { value: 'LiveTV', key: 'LiveTV', fallback: 'Live TV' },
    { value: 'MoviesAndShows', key: 'MoviesAndShows', fallback: 'Movies and Shows' },
    { value: 'Music', key: 'TabMusic', fallback: 'Music' },
    { value: 'Subtitles', key: 'Subtitles', fallback: 'Subtitles' },
    { value: 'Other', key: 'Other', fallback: 'Other' },
];

const STATUS_FILTERS = [
    { value: 'all', key: 'plugins.filter.all', fallback: 'All' },
    { value: 'available', key: 'LabelAvailable', fallback: 'Available' },
    { value: 'installed', key: 'LabelInstalled', fallback: 'Installed' },
];

const STRINGS = {
    en: {
        'plugins.title': 'Plugins',
        'plugins.subtitle': 'Plugins registered on this server.',
        'plugins.manageRepositories': 'Manage repositories',
        'plugins.upload': 'Upload plugin',
        'plugins.search': 'Search',
        'plugins.refresh': 'Refresh',
        'plugins.loading': 'Loading plugins…',
        'plugins.loadingDetail': 'Loading plugin details…',
        'plugins.noPlugins': 'No plugins available',
        'plugins.noPluginsHint': 'Add a repository or upload a plugin to get started.',
        'plugins.noResults': 'No matching plugins',
        'plugins.viewAll': 'View all plugins',
        'plugins.back': 'Back to plugins',
        'plugins.settings': 'Settings',
        'plugins.restart': 'Restart plugin',
        'plugins.uninstall': 'Uninstall',
        'plugins.install': 'Install',
        'plugins.installed': 'Installed',
        'plugins.enable': 'Enable plugin',
        'plugins.revisionHistory': 'Revision history',
        'plugins.noChangelog': 'No changelog available.',
        'plugins.status': 'Status',
        'plugins.version': 'Version',
        'plugins.developer': 'Developer',
        'plugins.repository': 'Repository',
        'plugins.technical': 'Technical details',
        'plugins.mode': 'Mode',
        'plugins.source': 'Source',
        'plugins.executable': 'Executable',
        'plugins.protocol': 'Protocol',
        'plugins.restarts': 'Restarts',
        'plugins.startedAt': 'Started at',
        'plugins.installedAt': 'Installed at',
        'plugins.lastError': 'Last error',
        'plugins.couldNotLoad': 'Could not load plugins',
        'plugins.couldNotLoadRepos': 'Some repositories could not be loaded',
        'plugins.signIn': 'No signed-in session was found. Sign in to the web client first.',
        'plugins.signInTitle': 'Sign in to view plugins',
        'plugins.signInHint': 'Sign in to the web client to see the server plugin registry.',
        'plugins.unknown': 'Unknown',
        'plugins.bundled': 'Bundled',
        'plugins.uploaded': 'Uploaded',
        'plugins.active': 'Active',
        'plugins.malfunctioned': 'Malfunctioned',
        'plugins.disabled': 'Disabled',
        'plugins.notSupported': 'Not supported',
        'plugins.available': 'Available',
        'plugins.restartTitle': 'Restart plugin?',
        'plugins.restartText': 'Restart "{name}"? Metadata lookups in flight fail while the subprocess is replaced.',
        'plugins.restartDone': 'Restarted {name}.',
        'plugins.cancel': 'Cancel',
        'plugins.confirmRestart': 'Restart plugin',
        'plugins.installTitle': 'Install plugin?',
        'plugins.installText': 'Install "{name}" version {version} from {repository}? Tinyfin downloads and runs this executable. Only install plugins from repositories you trust.',
        'plugins.installDone': 'Installed {name}.',
        'plugins.installSource': 'Source: {url}',
        'plugins.uninstallTitle': 'Uninstall plugin?',
        'plugins.uninstallText': 'Uninstall "{name}"? Its files and stored configuration are removed and cannot be recovered.',
        'plugins.uninstallDone': 'Uninstalled {name}.',
        'plugins.confirmUninstall': 'Uninstall',
        'plugins.enabledDone': 'Updated {name}.',
        'plugins.configTitle': 'TMDB settings',
        'plugins.configIntro': 'The API key is stored write-only in SQLite and never returned by the API. A stored key overrides the command-line flag/environment fallback.',
        'plugins.configSource': 'Source: {source}',
        'plugins.configSourceDatabase': 'database',
        'plugins.configSourceEnvironment': 'flag or environment',
        'plugins.configSourceNone': 'not configured',
        'plugins.apiKey': 'API key',
        'plugins.apiKeyPlaceholder': 'Leave blank to keep the existing key',
        'plugins.apiKeyNewPlaceholder': 'Enter your TMDB API key',
        'plugins.apiKeyRequired': 'Enter an API key',
        'plugins.baseUrl': 'Base URL (optional)',
        'plugins.save': 'Save settings',
        'plugins.removeKey': 'Remove stored key',
        'plugins.removeKeyDone': 'Removed stored TMDB configuration.',
        'plugins.configDone': 'Saved TMDB settings.',
        'plugins.chapterConfigTitle': 'Chapter Segments Provider settings',
        'plugins.chapterConfigIntro': 'Regular expressions are matched case-insensitively against chapter titles in the order Intro, Commercial, Preview, Recap, Outro; the first match wins. Leave a field empty to disable that pattern.',
        'plugins.chapterIntro': 'Intro pattern',
        'plugins.chapterCommercial': 'Commercial pattern',
        'plugins.chapterPreview': 'Preview pattern',
        'plugins.chapterRecap': 'Recap pattern',
        'plugins.chapterOutro': 'Outro pattern',
        'plugins.chapterConfigDone': 'Saved Chapter Segments settings.',
        'plugins.chapterRestore': 'Restore defaults',
        'plugins.chapterRestoreConfirm': 'Remove the stored chapter patterns and restore the shipped defaults?',
        'plugins.chapterRestoreDone': 'Chapter Segments defaults restored.',
        'plugins.repositoriesTitle': 'Repositories',
        'plugins.repositoriesIntro': 'Repositories are JSON manifests of plugin packages. Only add sources you trust.',
        'plugins.repoName': 'Repository name',
        'plugins.repoUrl': 'Manifest URL',
        'plugins.addRepository': 'Add repository',
        'plugins.noRepositories': 'No repositories configured.',
        'plugins.saveRepositories': 'Save repositories',
        'plugins.repositoriesDone': 'Saved repositories.',
        'plugins.uploadTitle': 'Upload plugin',
        'plugins.uploadIntro': 'Upload a Tinyfin plugin executable and its metadata. The file is stored under the server data directory and started as a subprocess.',
        'plugins.uploadId': 'Plugin id',
        'plugins.uploadName': 'Display name',
        'plugins.uploadVersion': 'Version',
        'plugins.uploadDeveloper': 'Developer',
        'plugins.uploadDescription': 'Description',
        'plugins.uploadChangelog': 'Changelog',
        'plugins.uploadImage': 'Image URL (optional)',
        'plugins.uploadFile': 'Plugin executable',
        'plugins.uploadSubmit': 'Upload and install',
        'plugins.uploadDone': 'Uploaded {name}.',
        'plugins.category': 'Category',
        'plugins.configured': 'Configured',
        'plugins.notConfigured': 'Not configured',
        'plugins.removeStoredKeyConfirm': 'Remove the stored TMDB API key and fall back to the flag or environment?',
        'plugins.disabledNote': 'This plugin is disabled.',
        'plugins.disabledNoteConfigurable': 'This plugin is disabled. Use Settings to configure the metadata provider.',
        'plugins.installNote': 'Tinyfin downloads and runs the plugin executable. Only install plugins from repositories you trust.',
        'plugins.requestFailed': 'Request failed (HTTP {status})',
        'plugins.remove': 'Remove',
        'plugins.repoRequired': 'Name and URL are required.',
        'plugins.fileRequired': 'Choose a plugin executable.',
    },
    'pt-br': {
        'plugins.title': 'Plugins',
        'plugins.subtitle': 'Plugins registrados neste servidor.',
        'plugins.manageRepositories': 'Gerenciar repositórios',
        'plugins.upload': 'Enviar plugin',
        'plugins.search': 'Buscar',
        'plugins.refresh': 'Atualizar',
        'plugins.loading': 'Carregando plugins…',
        'plugins.loadingDetail': 'Carregando detalhes do plugin…',
        'plugins.noPlugins': 'Nenhum plugin disponível',
        'plugins.noPluginsHint': 'Adicione um repositório ou envie um plugin para começar.',
        'plugins.noResults': 'Nenhum plugin encontrado',
        'plugins.viewAll': 'Ver todos os plugins',
        'plugins.back': 'Voltar aos plugins',
        'plugins.settings': 'Configurações',
        'plugins.restart': 'Reiniciar plugin',
        'plugins.uninstall': 'Desinstalar',
        'plugins.install': 'Instalar',
        'plugins.installed': 'Instalado',
        'plugins.enable': 'Ativar plugin',
        'plugins.revisionHistory': 'Histórico de versões',
        'plugins.noChangelog': 'Sem changelog disponível.',
        'plugins.status': 'Status',
        'plugins.version': 'Versão',
        'plugins.developer': 'Desenvolvedor',
        'plugins.repository': 'Repositório',
        'plugins.technical': 'Detalhes técnicos',
        'plugins.mode': 'Modo',
        'plugins.source': 'Origem',
        'plugins.executable': 'Executável',
        'plugins.protocol': 'Protocolo',
        'plugins.restarts': 'Reinícios',
        'plugins.startedAt': 'Iniciado em',
        'plugins.installedAt': 'Instalado em',
        'plugins.lastError': 'Último erro',
        'plugins.couldNotLoad': 'Não foi possível carregar os plugins',
        'plugins.couldNotLoadRepos': 'Alguns repositórios não puderam ser carregados',
        'plugins.signIn': 'Nenhuma sessão ativa encontrada. Entre no cliente web primeiro.',
        'plugins.signInTitle': 'Entre para ver os plugins',
        'plugins.signInHint': 'Entre no cliente web para ver o registro de plugins do servidor.',
        'plugins.unknown': 'Desconhecido',
        'plugins.bundled': 'Embutido',
        'plugins.uploaded': 'Enviado',
        'plugins.active': 'Ativo',
        'plugins.malfunctioned': 'Com falha',
        'plugins.disabled': 'Desativado',
        'plugins.notSupported': 'Não suportado',
        'plugins.available': 'Disponível',
        'plugins.restartTitle': 'Reiniciar plugin?',
        'plugins.restartText': 'Reiniciar "{name}"? Consultas de metadados em andamento falham enquanto o subprocesso é substituído.',
        'plugins.restartDone': '{name} reiniciado.',
        'plugins.cancel': 'Cancelar',
        'plugins.confirmRestart': 'Reiniciar plugin',
        'plugins.installTitle': 'Instalar plugin?',
        'plugins.installText': 'Instalar "{name}" versão {version} de {repository}? O Tinyfin baixa e executa este executável. Instale plugins apenas de repositórios confiáveis.',
        'plugins.installDone': '{name} instalado.',
        'plugins.installSource': 'Origem: {url}',
        'plugins.uninstallTitle': 'Desinstalar plugin?',
        'plugins.uninstallText': 'Desinstalar "{name}"? Os arquivos e a configuração armazenada são removidos e não podem ser recuperados.',
        'plugins.uninstallDone': '{name} desinstalado.',
        'plugins.confirmUninstall': 'Desinstalar',
        'plugins.enabledDone': '{name} atualizado.',
        'plugins.configTitle': 'Configurações do TMDB',
        'plugins.configIntro': 'A chave de API é gravada write-only no SQLite e nunca é devolvida pela API. Uma chave armazenada substitui o fallback de flag/ambiente.',
        'plugins.configSource': 'Origem: {source}',
        'plugins.configSourceDatabase': 'banco de dados',
        'plugins.configSourceEnvironment': 'flag ou ambiente',
        'plugins.configSourceNone': 'não configurado',
        'plugins.apiKey': 'Chave de API',
        'plugins.apiKeyPlaceholder': 'Deixe em branco para manter a chave atual',
        'plugins.apiKeyNewPlaceholder': 'Informe sua chave de API do TMDB',
        'plugins.apiKeyRequired': 'Informe uma chave de API',
        'plugins.baseUrl': 'URL base (opcional)',
        'plugins.save': 'Salvar configurações',
        'plugins.removeKey': 'Remover chave armazenada',
        'plugins.removeKeyDone': 'Configuração do TMDB removida.',
        'plugins.configDone': 'Configurações do TMDB salvas.',
        'plugins.chapterConfigTitle': 'Configurações do Chapter Segments Provider',
        'plugins.chapterConfigIntro': 'As expressões regulares são comparadas sem diferenciar maiúsculas de minúsculas com os títulos dos capítulos na ordem Intro, Commercial, Preview, Recap, Outro; o primeiro resultado vence. Deixe um campo vazio para desativar o padrão.',
        'plugins.chapterIntro': 'Padrão de Intro',
        'plugins.chapterCommercial': 'Padrão de Commercial',
        'plugins.chapterPreview': 'Padrão de Preview',
        'plugins.chapterRecap': 'Padrão de Recap',
        'plugins.chapterOutro': 'Padrão de Outro',
        'plugins.chapterConfigDone': 'Configurações do Chapter Segments Provider salvas.',
        'plugins.chapterRestore': 'Restaurar padrões',
        'plugins.chapterRestoreConfirm': 'Remover os padrões de capítulos armazenados e restaurar os padrões originais?',
        'plugins.chapterRestoreDone': 'Padrões do Chapter Segments Provider restaurados.',
        'plugins.repositoriesTitle': 'Repositórios',
        'plugins.repositoriesIntro': 'Repositórios são manifestos JSON de pacotes de plugins. Adicione apenas fontes confiáveis.',
        'plugins.repoName': 'Nome do repositório',
        'plugins.repoUrl': 'URL do manifesto',
        'plugins.addRepository': 'Adicionar repositório',
        'plugins.noRepositories': 'Nenhum repositório configurado.',
        'plugins.saveRepositories': 'Salvar repositórios',
        'plugins.repositoriesDone': 'Repositórios salvos.',
        'plugins.uploadTitle': 'Enviar plugin',
        'plugins.uploadIntro': 'Envie um executável de plugin Tinyfin e seus metadados. O arquivo é gravado no diretório de dados do servidor e iniciado como subprocesso.',
        'plugins.uploadId': 'Id do plugin',
        'plugins.uploadName': 'Nome de exibição',
        'plugins.uploadVersion': 'Versão',
        'plugins.uploadDeveloper': 'Desenvolvedor',
        'plugins.uploadDescription': 'Descrição',
        'plugins.uploadChangelog': 'Changelog',
        'plugins.uploadImage': 'URL da imagem (opcional)',
        'plugins.uploadFile': 'Executável do plugin',
        'plugins.uploadSubmit': 'Enviar e instalar',
        'plugins.uploadDone': '{name} enviado.',
        'plugins.category': 'Categoria',
        'plugins.configured': 'Configurado',
        'plugins.notConfigured': 'Não configurado',
        'plugins.removeStoredKeyConfirm': 'Remover a chave de API do TMDB armazenada e voltar ao fallback de flag/ambiente?',
        'plugins.disabledNote': 'Este plugin está desativado.',
        'plugins.disabledNoteConfigurable': 'Este plugin está desativado. Use Configurações para configurar o provedor de metadados.',
        'plugins.installNote': 'O Tinyfin baixa e executa o executável do plugin. Instale plugins apenas de repositórios confiáveis.',
        'plugins.requestFailed': 'Falha na requisição (HTTP {status})',
        'plugins.remove': 'Remover',
        'plugins.repoRequired': 'Nome e URL são obrigatórios.',
        'plugins.fileRequired': 'Escolha um executável de plugin.',
    },
};

function currentLocale() {
    const lang = (document.documentElement && document.documentElement.lang) || navigator.language || 'en';
    return String(lang).toLowerCase();
}

function t(key, fallback, vars) {
    if (window.globalize && typeof window.globalize.translate === 'function') {
        const translated = window.globalize.translate(key);
        if (translated && translated !== key) return formatText(translated, vars);
    }
    const lang = currentLocale();
    const dict = STRINGS[lang] || STRINGS[lang.split('-')[0]] || STRINGS.en;
    const text = (Object.prototype.hasOwnProperty.call(dict, key) ? dict[key] : undefined)
        ?? (Object.prototype.hasOwnProperty.call(STRINGS.en, key) ? STRINGS.en[key] : undefined)
        ?? fallback ?? key;
    return formatText(text, vars);
}

function formatText(text, vars) {
    if (!vars) return text;
    return String(text).replace(/\{(\w+)\}/g, (m, name) => {
        return Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : m;
    });
}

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

async function apiForm(path, formData) {
    const res = await fetch('/v1' + path, {
        method: 'POST',
        headers: { Authorization: authHeader() },
        body: formData,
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
    if (!data) return t('plugins.requestFailed', 'Request failed (HTTP {status})', { status });
    let text = data.detail || data.title || t('plugins.requestFailed', 'Request failed (HTTP {status})', { status });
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

function searchIcon() {
    return svgIcon('M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z', 'tfp-icon');
}

function warningIcon() {
    return svgIcon('M1 21h22L12 2 1 21zm12-3h-2v-2h2v2zm0-4h-2v-4h2v4z', 'tfp-warning-icon');
}

function settingsIcon() {
    return svgIcon('M19.43 12.98c.04-.32.07-.64.07-.98s-.03-.66-.07-.98l2.11-1.65c.19-.15.24-.42.12-.64l-2-3.46a.5.5 0 0 0-.61-.22l-2.49 1a7.3 7.3 0 0 0-1.69-.98l-.38-2.65A.5.5 0 0 0 14 2h-4a.5.5 0 0 0-.49.42l-.38 2.65c-.61.25-1.17.59-1.69.98l-2.49-1a.5.5 0 0 0-.61.22l-2 3.46c-.13.22-.07.49.12.64l2.11 1.65c-.04.32-.07.65-.07.98s.03.66.07.98l-2.11 1.65c-.19.15-.24.42-.12.64l2 3.46c.13.22.4.3.61.22l2.49-1c.52.4 1.08.73 1.69.98l.38 2.65c.03.24.24.42.49.42h4c.25 0 .46-.18.49-.42l.38-2.65c.61-.25 1.17-.59 1.69-.98l2.49 1c.22.09.48 0 .61-.22l2-3.46c.12-.22.07-.49-.12-.64l-2.11-1.65zM12 15.5A3.5 3.5 0 1 1 12 8a3.5 3.5 0 0 1 0 7.5z', 'tfp-icon');
}

function uploadIcon() {
    return svgIcon('M9 16h6v-6h4l-7-7-7 7h4zm-4 2h14v2H5z', 'tfp-icon');
}

function repoIcon() {
    return svgIcon('M4 4h16v6H4zm0 10h16v6H4z', 'tfp-icon');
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

function fmtDateOnly(value) {
    const d = dateObj(value);
    if (!d) return '';
    return d.toLocaleDateString(undefined, { dateStyle: 'medium' });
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

function statusLabel(item) {
    const status = item.status || 'unknown';
    if (status === 'ready') return t('plugins.active', 'Active');
    if (status === 'failed') {
        const last = String(item.last_error || '').toLowerCase();
        if (last.includes('protocol') || last.includes('incompatible')) return t('plugins.notSupported', 'Not supported');
        return t('plugins.malfunctioned', 'Malfunctioned');
    }
    if (status === 'disabled') return t('plugins.disabled', 'Disabled');
    if (status === 'available') return t('plugins.available', 'Available');
    return status ? String(status) : t('plugins.unknown', 'Unknown');
}

function statusClass(item) {
    const status = item.status || 'unknown';
    if (status === 'ready') return 'active';
    if (status === 'failed') return 'failed';
    if (status === 'disabled') return 'disabled';
    if (status === 'available') return 'available';
    return '';
}

function categoryClass(category) {
    const map = {
        Administration: 'cat-admin',
        General: 'cat-general',
        Anime: 'cat-anime',
        Books: 'cat-books',
        LiveTV: 'cat-live',
        MoviesAndShows: 'cat-movies',
        Music: 'cat-music',
        Subtitles: 'cat-subs',
        Other: 'cat-other',
    };
    return map[category] || 'cat-other';
}

function categoryLabel(category) {
    const found = CATEGORIES.find((c) => c.value === category);
    return found ? t(found.key, found.fallback) : t('Other', 'Other');
}

function pluginName(item) {
    return item.display_name || item.name || item.id || 'Plugin';
}

function repositoryLabel(item) {
    const repo = item.repository || '';
    if (repo) return repo;
    if (item.source === 'bundled' || item.source === 'built-in') return t('plugins.bundled', 'Bundled');
    return t('plugins.unknown', 'Unknown');
}

function imageNode(item, className) {
    const box = el('div', className + ' ' + categoryClass(item.category || ''));
    if (item.image_url) {
        const img = document.createElement('img');
        img.src = item.image_url;
        img.alt = '';
        img.loading = 'lazy';
        img.addEventListener('error', () => {
            box.textContent = '';
            box.appendChild(pluginIcon());
        });
        box.appendChild(img);
    } else {
        box.appendChild(pluginIcon());
    }
    return box;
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
  max-width: 1400px;
  padding: 14px 16px 56px;
  color: var(--tfp-fg);
  font-family: inherit;
}
.tfp-wrap *, .tfp-wrap *::before, .tfp-wrap *::after { box-sizing: border-box; }
.tfp-wrap [hidden] { display: none !important; }
.tfp-head { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 16px; margin: 0 0 16px; }
.tfp-titleblock { min-width: 0; }
.tfp-title { margin: 0; color: var(--tfp-fg); font-size: clamp(1.55rem, 2.2vw, 1.8rem); font-weight: 400; line-height: 1.25; letter-spacing: -.01em; }
.tfp-sub { margin: 6px 0 0; max-width: 76ch; color: var(--tfp-muted); font-size: .95rem; line-height: 1.5; }
.tfp-head-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.tfp-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  min-height: 40px; padding: 0 14px;
  border: 1px solid var(--tfp-divider); border-radius: 8px;
  background: transparent; color: var(--tfp-fg);
  font: inherit; font-size: .86rem; font-weight: 600; line-height: 1.2; white-space: nowrap;
  cursor: pointer; transition: background .15s ease, border-color .15s ease, filter .15s ease;
}
.tfp-btn:hover { background: rgba(128,128,128,.16); }
.tfp-btn:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-btn:disabled { opacity: .5; cursor: not-allowed; }
.tfp-btn.primary { border-color: var(--tfp-primary); background: var(--tfp-primary); color: var(--tfp-on-primary); }
.tfp-btn.primary:hover { background: var(--tfp-primary); filter: brightness(1.08); }
.tfp-btn.danger { border-color: rgba(198,40,40,.65); border-color: color-mix(in srgb, var(--tfp-error) 65%, transparent); }
.tfp-btn.danger:hover { background: rgba(198,40,40,.14); background: color-mix(in srgb, var(--tfp-error) 14%, transparent); }
.tfp-btn.small { min-height: 32px; padding: 0 10px; border-radius: 6px; font-size: .78rem; }
.tfp-icon { flex: 0 0 auto; width: 18px; height: 18px; display: block; }
.tfp-error, .tfp-warning-box, .tfp-notice {
  display: flex; align-items: flex-start; gap: 10px;
  margin: 0 0 16px; padding: 12px 14px;
  border: 1px solid var(--tfp-divider); border-radius: 8px;
  color: var(--tfp-fg); font-size: .9rem; line-height: 1.45;
  white-space: pre-wrap; overflow-wrap: anywhere;
}
.tfp-error { border-color: rgba(198,40,40,.55); border-color: color-mix(in srgb, var(--tfp-error) 55%, transparent); background: rgba(198,40,40,.12); background: color-mix(in srgb, var(--tfp-error) 12%, transparent); }
.tfp-warning-box { border-color: rgba(255,167,38,.55); border-color: color-mix(in srgb, var(--tfp-warning) 55%, transparent); background: rgba(255,167,38,.10); background: color-mix(in srgb, var(--tfp-warning) 10%, transparent); }
.tfp-notice { border-color: rgba(102,187,106,.55); border-color: color-mix(in srgb, var(--tfp-success) 55%, transparent); background: rgba(102,187,106,.12); background: color-mix(in srgb, var(--tfp-success) 12%, transparent); }
.tfp-error[hidden], .tfp-notice[hidden], .tfp-warning-box[hidden] { display: none; }
.tfp-warning-icon { flex: 0 0 auto; width: 20px; height: 20px; margin-top: 1px; color: var(--tfp-warning); }
.tfp-toolbar { margin: 0 0 16px; }
.tfp-toolbar[hidden] { display: none; }
.tfp-search-row { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; margin: 0 0 10px; }
.tfp-search { position: relative; flex: 1 1 240px; max-width: 420px; }
.tfp-search .tfp-icon { position: absolute; left: 12px; top: 50%; transform: translateY(-50%); color: var(--tfp-muted); pointer-events: none; }
.tfp-input {
  width: 100%; min-height: 40px; box-sizing: border-box; padding: 0 12px;
  border: 1px solid var(--tfp-divider); border-radius: 8px;
  background: transparent; color: var(--tfp-fg); font: inherit; font-size: .9rem;
}
.tfp-search .tfp-input { padding-left: 38px; }
.tfp-input:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-input::placeholder { color: var(--tfp-muted); }
.tfp-chip-row { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin: 0 0 8px; }
.tfp-chip-row[hidden] { display: none; }
.tfp-chip-btn {
  min-height: 32px; padding: 0 12px; border: 1px solid var(--tfp-divider); border-radius: 999px;
  background: transparent; color: var(--tfp-muted); font: inherit; font-size: .82rem; cursor: pointer;
}
.tfp-chip-btn:hover { background: rgba(128,128,128,.14); color: var(--tfp-fg); }
.tfp-chip-btn:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-chip-btn[aria-pressed="true"] { border-color: var(--tfp-primary); background: color-mix(in srgb, var(--tfp-primary) 18%, transparent); color: var(--tfp-fg); }
.tfp-divider { width: 1px; height: 22px; background: var(--tfp-divider); margin: 0 2px; }
.tfp-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(230px, 1fr)); gap: 16px; }
.tfp-card { border: 1px solid var(--tfp-divider); border-radius: 10px; background: var(--tfp-bg); overflow: hidden; display: flex; flex-direction: column; min-height: 230px; }
.tfp-card-btn { display: flex; flex-direction: column; flex: 1; width: 100%; padding: 0; border: 0; background: transparent; color: inherit; text-align: left; cursor: pointer; font: inherit; }
.tfp-card-btn:hover .tfp-card-title { text-decoration: underline; }
.tfp-card-btn:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: -2px; }
.tfp-card-media { flex: 1 1 auto; min-height: 138px; display: grid; place-items: center; background: linear-gradient(135deg, #1f4b5f, #15303d); color: rgba(255,255,255,.88); }
.tfp-detail-image { background: linear-gradient(135deg, #1f4b5f, #15303d); color: rgba(255,255,255,.88); }
.tfp-card-media .tfp-icon { width: 64px; height: 64px; opacity: .92; }
.tfp-card-media img { width: 100%; height: 100%; max-height: 190px; object-fit: contain; display: block; padding: 16px; }
.tfp-card-media.cat-admin, .tfp-detail-image.cat-admin { background: linear-gradient(135deg, #4a3f6b, #2a2148); }
.tfp-card-media.cat-general, .tfp-detail-image.cat-general { background: linear-gradient(135deg, #2b5b70, #16323f); }
.tfp-card-media.cat-anime, .tfp-detail-image.cat-anime { background: linear-gradient(135deg, #7a3f70, #3b1e38); }
.tfp-card-media.cat-books, .tfp-detail-image.cat-books { background: linear-gradient(135deg, #6b5430, #3a2c17); }
.tfp-card-media.cat-live, .tfp-detail-image.cat-live { background: linear-gradient(135deg, #365e44, #1d3226); }
.tfp-card-media.cat-movies, .tfp-detail-image.cat-movies { background: linear-gradient(135deg, #294f7a, #162a42); }
.tfp-card-media.cat-music, .tfp-detail-image.cat-music { background: linear-gradient(135deg, #6b3a4b, #381d28); }
.tfp-card-media.cat-subs, .tfp-detail-image.cat-subs { background: linear-gradient(135deg, #515d2e, #2a3018); }
.tfp-card-media.cat-other, .tfp-detail-image.cat-other { background: linear-gradient(135deg, #3c4660, #202739); }
.tfp-card-body { padding: 12px 14px 14px; min-height: 68px; display: flex; flex-direction: column; gap: 4px; }
.tfp-card-title { font-size: .98rem; font-weight: 600; line-height: 1.3; color: var(--tfp-fg); overflow: hidden; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; }
.tfp-card-sub { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; color: var(--tfp-muted); font-size: .8rem; line-height: 1.3; }
.tfp-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--tfp-muted); flex: 0 0 auto; }
.tfp-dot.active { background: var(--tfp-success); }
.tfp-dot.failed { background: var(--tfp-error); }
.tfp-dot.disabled { background: var(--tfp-muted); }
.tfp-dot.available { background: var(--tfp-primary); }
.tfp-state { display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 48px 20px; border: 1px solid var(--tfp-divider); border-radius: 12px; background: var(--tfp-bg); color: var(--tfp-muted); text-align: center; }
.tfp-state-title { margin: 0; color: var(--tfp-fg); font-size: 1.05rem; font-weight: 600; }
.tfp-state p { margin: 0; max-width: 56ch; line-height: 1.45; }
.tfp-spinner { width: 28px; height: 28px; border: 3px solid var(--tfp-divider); border-top-color: var(--tfp-primary); border-radius: 50%; animation: tfp-spin .8s linear infinite; }
@keyframes tfp-spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) { .tfp-spinner { animation: none; } }
.tfp-banner { display: flex; align-items: flex-start; gap: 10px; padding: 10px 12px; border-radius: 8px; font-size: .88rem; line-height: 1.45; }
.tfp-banner.info { border: 1px solid color-mix(in srgb, var(--tfp-primary) 45%, transparent); background: color-mix(in srgb, var(--tfp-primary) 10%, transparent); color: var(--tfp-fg); }
.tfp-banner.warning { border: 1px solid color-mix(in srgb, var(--tfp-warning) 55%, transparent); background: color-mix(in srgb, var(--tfp-warning) 10%, transparent); color: var(--tfp-fg); }
.tfp-banner .tfp-warning-icon { color: var(--tfp-warning); }
.tfp-detail-head { display: flex; align-items: center; gap: 10px; margin: 0 0 16px; flex-wrap: wrap; }
.tfp-detail-grid { display: grid; grid-template-columns: minmax(0, 2fr) minmax(280px, 1fr); gap: 24px; align-items: start; }
.tfp-detail-main { min-width: 0; }
.tfp-detail-hero { display: flex; gap: 16px; align-items: flex-start; margin: 0 0 14px; }
.tfp-detail-image { flex: 0 0 auto; width: 132px; height: 132px; border-radius: 12px; overflow: hidden; display: grid; place-items: center; }
.tfp-detail-image .tfp-icon { width: 68px; height: 68px; }
.tfp-detail-image img { width: 100%; height: 100%; object-fit: contain; padding: 14px; }
.tfp-detail-name { margin: 0; font-size: clamp(1.35rem, 2vw, 1.65rem); font-weight: 500; line-height: 1.25; }
.tfp-detail-desc { margin: 8px 0 0; max-width: 80ch; color: var(--tfp-muted); font-size: .95rem; line-height: 1.55; white-space: pre-wrap; overflow-wrap: anywhere; }
.tfp-section-title { margin: 22px 0 10px; font-size: 1.05rem; font-weight: 600; }
.tfp-rev { border: 1px solid var(--tfp-divider); border-radius: 8px; margin: 0 0 8px; background: var(--tfp-bg); overflow: hidden; }
.tfp-rev summary { display: flex; align-items: center; gap: 10px; padding: 12px 14px; cursor: pointer; font-weight: 600; list-style: none; }
.tfp-rev summary::-webkit-details-marker { display: none; }
.tfp-rev summary::after { content: "+"; margin-left: auto; color: var(--tfp-muted); font-weight: 400; }
.tfp-rev[open] summary::after { content: "−"; }
.tfp-rev summary:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: -2px; }
.tfp-rev-version { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .86rem; }
.tfp-rev-date { color: var(--tfp-muted); font-size: .8rem; font-weight: 400; }
.tfp-rev-body { padding: 0 14px 14px; border-top: 1px solid var(--tfp-divider); }
.tfp-rev-changelog { margin: 12px 0; white-space: pre-wrap; overflow-wrap: anywhere; color: var(--tfp-muted); font-size: .88rem; line-height: 1.5; font-family: inherit; }
.tfp-side { border: 1px solid var(--tfp-divider); border-radius: 10px; padding: 16px; background: var(--tfp-bg); display: flex; flex-direction: column; gap: 14px; }
.tfp-side-actions { display: flex; flex-direction: column; gap: 10px; }
.tfp-side-actions .tfp-btn { width: 100%; }
.tfp-switch { display: flex; align-items: center; gap: 10px; min-height: 40px; cursor: pointer; font-size: .9rem; font-weight: 600; }
.tfp-switch input { width: 18px; height: 18px; accent-color: var(--tfp-primary); cursor: pointer; }
.tfp-switch input:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-details-table { width: 100%; border-collapse: collapse; font-size: .88rem; }
.tfp-details-table th, .tfp-details-table td { padding: 9px 0; border-bottom: 1px solid var(--tfp-divider); text-align: left; vertical-align: top; overflow-wrap: anywhere; }
.tfp-details-table tr:last-child th, .tfp-details-table tr:last-child td { border-bottom: 0; }
.tfp-details-table th { width: 42%; color: var(--tfp-muted); font-weight: 500; }
.tfp-details-table td { color: var(--tfp-fg); }
.tfp-tech { margin: 16px 0 0; border: 1px solid var(--tfp-divider); border-radius: 8px; padding: 0 14px; }
.tfp-tech summary { padding: 12px 0; cursor: pointer; font-weight: 600; }
.tfp-tech summary:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-tech-body { padding: 0 0 14px; }
.tfp-tech-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px 24px; margin: 0; }
.tfp-detail { min-width: 0; }
.tfp-detail dt { color: var(--tfp-muted); font-size: .7rem; font-weight: 700; letter-spacing: .06em; line-height: 1.3; text-transform: uppercase; }
.tfp-detail dd { margin: 4px 0 0; color: var(--tfp-fg); font-size: .86rem; line-height: 1.45; overflow-wrap: anywhere; }
.tfp-mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .82rem; }
.tfp-muted { color: var(--tfp-muted); }
.tfp-error-box { display: flex; align-items: flex-start; gap: 10px; margin: 12px 0 0; padding: 12px 13px; border: 1px solid color-mix(in srgb, var(--tfp-error) 55%, transparent); border-radius: 8px; background: color-mix(in srgb, var(--tfp-error) 12%, transparent); color: var(--tfp-fg); font-size: .88rem; line-height: 1.45; }
.tfp-error-box .tfp-warning-icon { color: var(--tfp-error); }
.tfp-error-label { display: block; font-weight: 600; margin-bottom: 2px; }
.tfp-error-detail { display: block; white-space: pre-wrap; overflow-wrap: anywhere; color: var(--tfp-muted); font-size: .84rem; }
.tfp-dialog { width: min(560px, calc(100vw - 32px)); max-height: min(88vh, 820px); margin: auto; padding: 0; border: 1px solid var(--tfp-divider); border-radius: 14px; background: var(--tfp-bg); color: var(--tfp-fg); box-shadow: 0 24px 64px rgba(0,0,0,.55); overflow: hidden; }
.tfp-dialog.wide { width: min(720px, calc(100vw - 32px)); }
.tfp-dialog[open] { display: flex; flex-direction: column; }
.tfp-dialog::backdrop { background: rgba(0,0,0,.62); backdrop-filter: blur(2px); }
.tfp-dialog-head { display: flex; flex: 0 0 auto; align-items: flex-start; justify-content: space-between; gap: 12px; padding: 18px 18px 10px 22px; }
.tfp-dialog-title { margin: 0; color: var(--tfp-fg); font-size: 1.2rem; font-weight: 600; line-height: 1.35; }
.tfp-dialog-body { padding: 0 22px 20px; overflow: auto; }
.tfp-close { flex: 0 0 auto; display: grid; place-items: center; width: 40px; height: 40px; margin: -4px -2px 0 0; padding: 0; border: 0; border-radius: 8px; background: transparent; color: var(--tfp-muted); font-size: 1.4rem; line-height: 1; cursor: pointer; }
.tfp-close:hover { background: rgba(128,128,128,.16); color: var(--tfp-fg); }
.tfp-close:focus-visible { outline: 2px solid var(--tfp-primary); outline-offset: 2px; }
.tfp-dialog-text { margin: 0 0 16px; color: var(--tfp-muted); font-size: .92rem; line-height: 1.55; overflow-wrap: anywhere; }
.tfp-dialog-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; align-items: center; gap: 8px; margin-top: 18px; }
.tfp-form { display: flex; flex-direction: column; gap: 12px; }
.tfp-field { display: flex; flex-direction: column; gap: 5px; }
.tfp-field label { color: var(--tfp-fg); font-size: .82rem; font-weight: 600; }
.tfp-field .tfp-hint { color: var(--tfp-muted); font-size: .78rem; line-height: 1.4; }
.tfp-field select.tfp-input, .tfp-field textarea.tfp-input { padding: 8px 12px; }
.tfp-field textarea.tfp-input { min-height: 86px; resize: vertical; }
.tfp-field input[type="file"].tfp-input { padding: 8px 12px; }
.tfp-form-error { color: #fff; padding: 10px 12px; border-radius: 8px; background: color-mix(in srgb, var(--tfp-error) 22%, transparent); border: 1px solid color-mix(in srgb, var(--tfp-error) 55%, transparent); font-size: .86rem; white-space: pre-wrap; overflow-wrap: anywhere; }
.tfp-repo-list { list-style: none; margin: 0 0 16px; padding: 0; display: flex; flex-direction: column; gap: 8px; }
.tfp-repo-item { display: flex; align-items: flex-start; gap: 10px; padding: 10px 12px; border: 1px solid var(--tfp-divider); border-radius: 8px; }
.tfp-repo-info { flex: 1; min-width: 0; }
.tfp-repo-name { display: block; font-weight: 600; overflow-wrap: anywhere; }
.tfp-repo-url { display: block; color: var(--tfp-muted); font-size: .78rem; overflow-wrap: anywhere; }
@media (max-width: 900px) {
  .tfp-detail-grid { grid-template-columns: 1fr; }
  .tfp-side { order: -1; }
}
@media (max-width: 700px) {
  .tfp-wrap { padding: 12px 12px 40px; }
  .tfp-head { align-items: stretch; }
  .tfp-head-actions { width: 100%; }
  .tfp-head-actions .tfp-btn { flex: 1 1 auto; min-height: 44px; }
  .tfp-grid { grid-template-columns: 1fr; gap: 12px; }
  .tfp-btn { min-height: 44px; }
  .tfp-chip-btn { min-height: 40px; }
  .tfp-input { min-height: 44px; }
  .tfp-detail-hero { flex-direction: column; }
  .tfp-detail-image { width: 100%; height: 150px; }
  .tfp-tech-grid { grid-template-columns: 1fr; }
  .tfp-dialog-actions .tfp-btn { flex: 1 1 auto; }
}
`;
    (document.head || document.documentElement).appendChild(style);
}

function makeDialog(container, title, extraClass) {
    const dialog = el('dialog', 'tfp-dialog' + (extraClass ? ' ' + extraClass : ''));
    const head = el('div', 'tfp-dialog-head');
    const heading = el('h2', 'tfp-dialog-title', title);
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

let wrap = null;
let contentEl = null;
let errorBox = null;
let noticeBox = null;
let catalogWarnBox = null;
let toolbarEl = null;
let searchInput = null;
let refreshBtn = null;
let manageBtn = null;
let uploadBtn = null;
let statusChips = [];
let categoryChips = [];

const state = {
    items: [],
    catalog: { items: [], errors: [] },
    catalogError: '',
    loading: false,
    busy: false,
    error: '',
    notice: '',
    query: '',
    statusFilter: 'all',
    category: '',
    view: 'list',
    detailId: null,
    signIn: false,
};

function setError(text) {
    state.error = text || '';
    if (errorBox) {
        errorBox.textContent = state.error;
        errorBox.hidden = !state.error;
    }
}

function setNotice(text) {
    state.notice = text || '';
    if (noticeBox) {
        noticeBox.textContent = state.notice;
        noticeBox.hidden = !state.notice;
    }
}

function openModal(title, className) {
    const parts = makeDialog(wrap, title, className);
    const cleanup = () => {
        if (parts.dialog.isConnected) parts.dialog.remove();
    };
    parts.dialog.addEventListener('close', cleanup);
    parts.dialog.addEventListener('cancel', (ev) => {
        ev.preventDefault();
        closeDialog(parts.dialog);
    });
    showDialog(parts.dialog);
    return parts;
}

function confirmModal(title, message, confirmLabel, danger) {
    return new Promise((resolve) => {
        const parts = openModal(title);
        parts.body.appendChild(el('p', 'tfp-dialog-text', message));
        const actions = el('div', 'tfp-dialog-actions');
        const cancel = el('button', 'tfp-btn', t('plugins.cancel', 'Cancel'));
        cancel.type = 'button';
        const confirm = el('button', 'tfp-btn ' + (danger ? 'danger' : 'primary'), confirmLabel);
        confirm.type = 'button';
        actions.append(cancel, confirm);
        parts.body.appendChild(actions);
        let settled = false;
        const done = (value) => {
            if (settled) return;
            settled = true;
            closeDialog(parts.dialog);
            resolve(value);
        };
        cancel.addEventListener('click', () => done(false));
        confirm.addEventListener('click', () => done(true));
        parts.dialog.addEventListener('close', () => done(false));
        cancel.focus();
    });
}

function field(labelText, input, hint) {
    const box = el('div', 'tfp-field');
    const id = 'tfp-' + Math.random().toString(36).slice(2);
    input.id = id;
    const label = el('label', '', labelText);
    label.htmlFor = id;
    box.appendChild(label);
    box.appendChild(input);
    if (hint) box.appendChild(el('span', 'tfp-hint', hint));
    return box;
}

function button(label, className, onClick) {
    const b = el('button', 'tfp-btn' + (className ? ' ' + className : ''), label);
    b.type = 'button';
    if (onClick) b.addEventListener('click', onClick);
    return b;
}

function errorBoxNode(role) {
    return el('div', 'tfp-error');
}

function renderStateBox(titleText, message, actionLabel, onAction) {
    const box = el('div', 'tfp-state');
    box.setAttribute('role', 'status');
    box.appendChild(el('p', 'tfp-state-title', titleText));
    if (message) box.appendChild(el('p', '', message));
    if (actionLabel && onAction) box.appendChild(button(actionLabel, '', onAction));
    return box;
}

function listEntries() {
    const installedMap = new Map(state.items.map((p) => [p.id, p]));
    const catalogMap = new Map(state.catalog.items.map((p) => [p.id, p]));
    const out = [];
    state.items.forEach((p) => {
        const c = catalogMap.get(p.id) || null;
        out.push({
            kind: 'installed',
            id: p.id,
            name: pluginName(p),
            developer: p.developer || (c && c.developer) || '',
            description: p.description || (c && c.description) || '',
            category: p.category || (c && c.category) || 'Other',
            image_url: p.image_url || (c && c.image_url) || '',
            repository: p.repository || (c && c.repository) || '',
            status: p.status || 'unknown',
            version: p.version || (c && c.versions && c.versions[0] && c.versions[0].version) || '',
            item: p,
            catalog: c,
        });
    });
    state.catalog.items.forEach((c) => {
        if (installedMap.has(c.id)) return;
        out.push({
            kind: 'available',
            id: c.id,
            name: c.name || c.id,
            developer: c.developer || '',
            description: c.description || '',
            category: c.category || 'Other',
            image_url: c.image_url || '',
            repository: c.repository || '',
            status: 'available',
            version: (c.versions && c.versions[0] && c.versions[0].version) || '',
            item: null,
            catalog: c,
        });
    });
    out.sort((a, b) => String(a.name || '').localeCompare(String(b.name || '')));
    return out;
}

function filterEntries(entries) {
    const q = state.query.trim().toLowerCase();
    return entries.filter((entry) => {
        if (state.statusFilter === 'installed' && entry.kind !== 'installed') return false;
        if (state.statusFilter === 'available' && entry.kind !== 'available') return false;
        if (state.category) {
            const cat = entry.category || 'Other';
            if (state.category === 'Other') {
                if (CATEGORIES.some((c) => c.value && c.value !== 'Other' && c.value === cat)) return false;
            } else if (cat !== state.category) {
                return false;
            }
        }
        if (q) {
            const hay = [entry.name, entry.id, entry.developer, entry.description, entry.repository]
                .filter(Boolean).join(' ').toLowerCase();
            if (!hay.includes(q)) return false;
        }
        return true;
    });
}

function renderCard(entry) {
    const card = el('article', 'tfp-card');
    card.setAttribute('data-tfp-plugin', entry.id);
    card.setAttribute('data-tfp-status', entry.status);
    const open = document.createElement('button');
    open.type = 'button';
    open.className = 'tfp-card-btn';
    open.setAttribute('data-tfp-open', entry.id);
    open.setAttribute('aria-label', entry.name + ' — ' + statusLabel({ status: entry.status, last_error: entry.item && entry.item.last_error }));
    open.appendChild(imageNode(entry, 'tfp-card-media'));
    const body = el('div', 'tfp-card-body');
    body.appendChild(el('span', 'tfp-card-title', entry.name));
    const sub = el('span', 'tfp-card-sub');
    const dot = el('span', 'tfp-dot ' + statusClass({ status: entry.status }));
    dot.setAttribute('aria-hidden', 'true');
    sub.appendChild(dot);
    const versionText = entry.version ? entry.version + ' ' : '';
    const lastError = entry.item && entry.item.last_error;
    sub.appendChild(el('span', '', versionText + statusLabel({ status: entry.status, last_error: lastError })));
    body.appendChild(sub);
    open.appendChild(body);
    open.addEventListener('click', () => openDetail(entry.id));
    card.appendChild(open);
    return card;
}

function renderList() {
    contentEl.textContent = '';
    const all = listEntries();
    if (!all.length) {
        contentEl.appendChild(renderStateBox(
            t('plugins.noPlugins', 'No plugins available'),
            t('plugins.noPluginsHint', 'Add a repository or upload a plugin to get started.'),
        ));
        return;
    }
    const filtered = filterEntries(all);
    if (!filtered.length) {
        const box = renderStateBox(t('plugins.noResults', 'No matching plugins'), '', t('plugins.viewAll', 'View all plugins'), () => {
            state.query = '';
            state.statusFilter = 'all';
            state.category = '';
            if (searchInput) searchInput.value = '';
            renderAll();
        });
        contentEl.appendChild(box);
        return;
    }
    const grid = el('div', 'tfp-grid');
    filtered.forEach((entry) => grid.appendChild(renderCard(entry)));
    contentEl.appendChild(grid);
}

function entriesByID(id) {
    return listEntries().find((entry) => entry.id === id) || null;
}

function renderToolbar() {
    if (!toolbarEl) return;
    toolbarEl.hidden = state.view !== 'list';
    statusChips.forEach(({ el: chip, value }) => {
        chip.setAttribute('aria-pressed', String(state.statusFilter === value));
    });
    categoryChips.forEach(({ el: chip, value }) => {
        chip.setAttribute('aria-pressed', String(state.category === value));
    });
}

function renderHeaderState() {
    const busy = state.busy || state.loading;
    if (refreshBtn) refreshBtn.disabled = busy;
    if (manageBtn) manageBtn.disabled = busy;
    if (uploadBtn) uploadBtn.disabled = busy;
    wrap.setAttribute('aria-busy', String(busy));
}

function renderAll() {
    if (!wrap) return;
    renderHeaderState();
    renderToolbar();
    if (catalogWarnBox) {
        const errors = (state.catalog.errors || []).concat(state.catalogError ? [{ message: state.catalogError }] : []);
        if (errors.length && state.view === 'list' && !state.signIn) {
            catalogWarnBox.hidden = false;
            catalogWarnBox.textContent = t('plugins.couldNotLoadRepos', 'Some repositories could not be loaded') + ': '
                + errors.map((e) => (e.repository ? e.repository + ': ' : '') + (e.message || '')).join('; ');
        } else {
            catalogWarnBox.hidden = true;
        }
    }
    if (state.signIn) {
        contentEl.textContent = '';
        contentEl.appendChild(renderStateBox(
            t('plugins.signInTitle', 'Sign in to view plugins'),
            t('plugins.signInHint', 'Sign in to the web client to see the server plugin registry.'),
        ));
        return;
    }
    if (state.loading && !state.items.length && !state.catalog.items.length) {
        contentEl.textContent = '';
        const box = el('div', 'tfp-state');
        box.setAttribute('role', 'status');
        const spinner = el('div', 'tfp-spinner');
        spinner.setAttribute('aria-hidden', 'true');
        box.append(spinner, el('p', '', t('plugins.loading', 'Loading plugins…')));
        contentEl.appendChild(box);
        return;
    }
    if (state.error && !state.items.length && !state.catalog.items.length) {
        contentEl.textContent = '';
        return;
    }
    if (state.view === 'detail') {
        renderDetail();
        return;
    }
    renderList();
}

function renderDetail() {
    contentEl.textContent = '';
    const entry = entriesByID(state.detailId);
    if (!entry) {
        if (state.busy) {
            const box = el('div', 'tfp-state');
            box.setAttribute('role', 'status');
            const spinner = el('div', 'tfp-spinner');
            spinner.setAttribute('aria-hidden', 'true');
            box.append(spinner, el('p', '', t('plugins.loadingDetail', 'Loading plugin details…')));
            contentEl.appendChild(box);
            return;
        }
        contentEl.appendChild(renderStateBox(t('plugins.noResults', 'No matching plugins'), '', t('plugins.back', 'Back to plugins'), backToList));
        return;
    }
    const item = entry.item;
    const head = el('div', 'tfp-detail-head');
    const back = button(t('plugins.back', 'Back to plugins'), '', backToList);
    back.setAttribute('data-tfp-action', 'back');
    head.appendChild(back);
    contentEl.appendChild(head);

    const grid = el('div', 'tfp-detail-grid');
    const main = el('div', 'tfp-detail-main');
    const hero = el('div', 'tfp-detail-hero');
    hero.appendChild(imageNode(entry, 'tfp-detail-image'));
    const heroText = el('div', 'tfp-detail-main');
    heroText.appendChild(el('h2', 'tfp-detail-name', entry.name));
    if (entry.description) heroText.appendChild(el('p', 'tfp-detail-desc', entry.description));
    hero.appendChild(heroText);
    main.appendChild(hero);
    if (entry.item && entry.item.status === 'disabled') {
        const note = el('div', 'tfp-banner warning');
        note.appendChild(warningIcon());
        note.appendChild(el('span', '', entry.item.configurable
            ? t('plugins.disabledNoteConfigurable', 'This plugin is disabled. Use Settings to configure the metadata provider.')
            : t('plugins.disabledNote', 'This plugin is disabled.')));
        main.appendChild(note);
    }

    const versions = (entry.catalog && entry.catalog.versions) || [];
    const revisions = versions.length ? versions.slice() : (entry.item && entry.item.changelog
        ? [{ version: entry.version || entry.item.version, changelog: entry.item.changelog, timestamp: entry.item.started_at, source_url: '', checksum: '' }]
        : []);
    if (revisions.length) {
        main.appendChild(el('h3', 'tfp-section-title', t('plugins.revisionHistory', 'Revision history')));
        revisions.forEach((rev) => main.appendChild(renderRevision(entry, rev)));
    }

    if (entry.item && entry.item.last_error) {
        const box = el('div', 'tfp-error-box');
        box.setAttribute('role', 'alert');
        box.appendChild(warningIcon());
        const text = el('div');
        text.appendChild(el('span', 'tfp-error-label', t('plugins.lastError', 'Last error')));
        text.appendChild(el('span', 'tfp-error-detail', entry.item.last_error));
        box.appendChild(text);
        main.appendChild(box);
    }

    const side = el('div', 'tfp-side');
    const status = entry.item ? entry.item.status : 'available';
    const table = document.createElement('table');
    table.className = 'tfp-details-table';
    table.setAttribute('aria-label', t('plugins.technical', 'Technical details'));
    const tbody = document.createElement('tbody');
    const detailRow = (label, value) => {
        const tr = document.createElement('tr');
        const th = document.createElement('th');
        th.scope = 'row';
        th.textContent = label;
        const td = document.createElement('td');
        if (value instanceof Node) td.appendChild(value);
        else td.textContent = value || '—';
        tr.append(th, td);
        tbody.appendChild(tr);
    };
    detailRow(t('plugins.status', 'Status'), statusLabel({ status, last_error: entry.item && entry.item.last_error }));
    detailRow(t('plugins.version', 'Version'), entry.version || '—');
    detailRow(t('plugins.developer', 'Developer'), entry.developer || t('plugins.unknown', 'Unknown'));
    detailRow(t('plugins.repository', 'Repository'), repositoryLabel({ repository: entry.repository, source: entry.item && entry.item.source }));
    table.appendChild(tbody);
    side.appendChild(table);

    const actions = el('div', 'tfp-side-actions');
    if (entry.kind === 'available') {
        const alert = el('div', 'tfp-banner info');
        alert.textContent = t('plugins.installNote', 'Tinyfin downloads and runs the plugin executable. Only install plugins from repositories you trust.');
        actions.appendChild(alert);
        const latest = revisions.length ? revisions[0] : null;
        const installBtn = button(t('plugins.install', 'Install') + (latest ? ' ' + latest.version : ''), 'primary', () => installEntry(entry, latest));
        installBtn.disabled = state.busy;
        installBtn.setAttribute('data-tfp-action', 'install');
        actions.appendChild(installBtn);
    } else if (item) {
        if (item.configurable) {
            const settings = button(t('plugins.settings', 'Settings'), '', () => openConfigDialog(item));
            settings.setAttribute('data-tfp-action', 'settings');
            settings.prepend(settingsIcon());
            actions.appendChild(settings);
        }
        if (item.toggleable) {
            const label = el('label', 'tfp-switch');
            const checkbox = document.createElement('input');
            checkbox.type = 'checkbox';
            checkbox.checked = Boolean(item.enabled);
            checkbox.disabled = state.busy;
            checkbox.setAttribute('data-tfp-action', 'toggle');
            checkbox.addEventListener('change', () => togglePlugin(item, checkbox.checked));
            label.append(checkbox, el('span', '', t('plugins.enable', 'Enable plugin')));
            actions.appendChild(label);
        }
        if (item.restartable && status !== 'disabled') {
            const restart = button(t('plugins.restart', 'Restart plugin'), '', () => restartPlugin(item));
            restart.disabled = state.busy;
            restart.setAttribute('data-tfp-action', 'restart');
            actions.appendChild(restart);
        }
        if (item.can_uninstall) {
            const uninstall = button(t('plugins.uninstall', 'Uninstall'), 'danger', () => uninstallPlugin(item));
            uninstall.disabled = state.busy;
            uninstall.setAttribute('data-tfp-action', 'uninstall');
            actions.appendChild(uninstall);
        }
    }
    side.appendChild(actions);
    if (entry.item) {
        const tech = document.createElement('details');
        tech.className = 'tfp-tech';
        const summary = document.createElement('summary');
        summary.textContent = t('plugins.technical', 'Technical details');
        const techBody = el('div', 'tfp-tech-body');
        const techGrid = document.createElement('dl');
        techGrid.className = 'tfp-tech-grid';
        const detail = (label, value, mono) => {
            const box = el('div', 'tfp-detail');
            box.appendChild(el('dt', '', label));
            const dd = document.createElement('dd');
            if (value instanceof Node) dd.appendChild(value);
            else dd.textContent = value === undefined || value === null || value === '' ? '—' : String(value);
            if (mono) dd.classList.add('tfp-mono');
            box.appendChild(dd);
            techGrid.appendChild(box);
        };
        detail(t('plugins.mode', 'Mode'), item.mode || '—');
        detail(t('plugins.source', 'Source'), item.source || '—');
        detail(t('plugins.executable', 'Executable'), item.executable || '—', true);
        detail(t('plugins.protocol', 'Protocol'), item.protocol ? String(item.protocol) : '—');
        detail(t('plugins.restarts', 'Restarts'), String(item.restarts || 0));
        detail(t('plugins.startedAt', 'Started at'), timeNode(item.started_at));
        detail(t('plugins.installedAt', 'Installed at'), timeNode(item.installed_at));
        techBody.appendChild(techGrid);
        tech.append(summary, techBody);
        side.appendChild(tech);
    }
    grid.append(main, side);
    contentEl.appendChild(grid);
}

function renderRevision(entry, rev) {
    const details = document.createElement('details');
    details.className = 'tfp-rev';
    const summary = document.createElement('summary');
    summary.appendChild(el('span', 'tfp-rev-version', rev.version || '—'));
    if (rev.timestamp) summary.appendChild(el('span', 'tfp-rev-date', fmtDateOnly(rev.timestamp)));
    details.appendChild(summary);
    const body = el('div', 'tfp-rev-body');
    const pre = document.createElement('pre');
    pre.className = 'tfp-rev-changelog';
    pre.textContent = rev.changelog || t('plugins.noChangelog', 'No changelog available.');
    body.appendChild(pre);
    const isInstalled = entry.item && entry.version && rev.version === entry.version;
    const isBundled = entry.item && entry.item.source && (entry.item.source === 'bundled' || entry.item.source === 'built-in');
    if (isInstalled) {
        const b = button(t('plugins.installed', 'Installed'), '', null);
        b.disabled = true;
        body.appendChild(b);
    } else if (entry.kind === 'available' || (entry.item && entry.item.can_uninstall)) {
        const b = button(t('plugins.install', 'Install') + ' ' + (rev.version || ''), '', () => installEntry(entry, rev));
        b.disabled = state.busy || isBundled;
        b.setAttribute('data-tfp-action', 'install-version');
        body.appendChild(b);
    }
    details.appendChild(body);
    return details;
}

async function loadData(silent) {
    if (!sessionToken()) {
        state.signIn = true;
        state.loading = false;
        renderAll();
        return;
    }
    state.signIn = false;
    if (!silent) {
        state.loading = true;
        renderAll();
    }
    const [pRes, cRes] = await Promise.allSettled([
        api('GET', '/plugins'),
        api('GET', '/plugins/catalog'),
    ]);
    if (pRes.status === 'fulfilled') {
        state.items = Array.isArray(pRes.value && pRes.value.items) ? pRes.value.items : [];
        if (pRes.value && Array.isArray(pRes.value.items)) {
            // A previous error is cleared only when the main registry load works.
            if (!silent) state.error = '';
        }
    } else {
        state.items = [];
        setError((pRes.reason && pRes.reason.message) || t('plugins.couldNotLoad', 'Could not load plugins'));
    }
    if (cRes.status === 'fulfilled') {
        const val = cRes.value || {};
        state.catalog = {
            items: Array.isArray(val.items) ? val.items : [],
            errors: Array.isArray(val.errors) ? val.errors : [],
        };
        state.catalogError = '';
    } else {
        state.catalog = { items: [], errors: [] };
        state.catalogError = (cRes.reason && cRes.reason.message) || t('plugins.couldNotLoadRepos', 'Some repositories could not be loaded');
    }
    state.loading = false;
}

async function refreshAll() {
    if (state.busy) return;
    state.busy = true;
    setError('');
    setNotice('');
    try {
        await loadData(false);
    } finally {
        state.busy = false;
        renderAll();
    }
}

function openDetail(id) {
    state.view = 'detail';
    state.detailId = id;
    setError('');
    renderAll();
}

function backToList() {
    state.view = 'list';
    state.detailId = null;
    renderAll();
}

async function installEntry(entry, rev) {
    const version = (rev && rev.version) || entry.version || '';
    const repo = entry.repository || (entry.catalog && entry.catalog.repository) || t('plugins.unknown', 'Unknown');
    const sourceURL = (rev && rev.source_url) || '';
    let message = t('plugins.installText',
        'Install "{name}" version {version} from {repository}? Tinyfin downloads and runs this executable. Only install plugins from repositories you trust.',
        { name: entry.name, version: version || '—', repository: repo });
    if (sourceURL) message += '\n\n' + t('plugins.installSource', 'Source: {url}', { url: sourceURL });
    const confirmed = await confirmModal(t('plugins.installTitle', 'Install plugin?'), message, t('plugins.install', 'Install'), false);
    if (!confirmed) return;
    if (state.busy) return;
    state.busy = true;
    setError('');
    setNotice('');
    renderAll();
    try {
        await api('POST', '/plugins/packages/' + encodeURIComponent(entry.id) + '/install', {
            version,
            repository_url: (entry.catalog && entry.catalog.repository_url) || '',
        });
        await loadData(true);
        state.view = 'detail';
        state.detailId = entry.id;
        setNotice(t('plugins.installDone', 'Installed {name}.', { name: entry.name }));
    } catch (err) {
        setError(err.message);
        await loadData(true);
    } finally {
        state.busy = false;
        renderAll();
    }
}

async function restartPlugin(item) {
    const name = pluginName(item);
    const confirmed = await confirmModal(
        t('plugins.restartTitle', 'Restart plugin?'),
        t('plugins.restartText', 'Restart "{name}"? Metadata lookups in flight fail while the subprocess is replaced.', { name }),
        t('plugins.confirmRestart', 'Restart plugin'),
        false,
    );
    if (!confirmed || state.busy) return;
    state.busy = true;
    setError('');
    setNotice('');
    renderAll();
    try {
        const updated = await api('POST', '/plugins/' + encodeURIComponent(item.id) + '/restart');
        state.items = state.items.map((p) => (p.id === item.id ? updated : p));
        await loadData(true);
        setNotice(t('plugins.restartDone', 'Restarted {name}.', { name }));
    } catch (err) {
        setError(err.message);
        await loadData(true);
    } finally {
        state.busy = false;
        renderAll();
    }
}

async function togglePlugin(item, enabled) {
    if (state.busy) return;
    state.busy = true;
    setError('');
    setNotice('');
    renderAll();
    try {
        const updated = await api('PATCH', '/plugins/' + encodeURIComponent(item.id), { enabled });
        state.items = state.items.map((p) => (p.id === item.id ? updated : p));
        await loadData(true);
        setNotice(t('plugins.enabledDone', 'Updated {name}.', { name: pluginName(item) }));
    } catch (err) {
        setError(err.message);
        await loadData(true);
    } finally {
        state.busy = false;
        renderAll();
    }
}

async function uninstallPlugin(item) {
    const name = pluginName(item);
    const confirmed = await confirmModal(
        t('plugins.uninstallTitle', 'Uninstall plugin?'),
        t('plugins.uninstallText', 'Uninstall "{name}"? Its files and stored configuration are removed and cannot be recovered.', { name }),
        t('plugins.confirmUninstall', 'Uninstall'),
        true,
    );
    if (!confirmed || state.busy) return;
    state.busy = true;
    setError('');
    setNotice('');
    renderAll();
    try {
        await api('DELETE', '/plugins/' + encodeURIComponent(item.id));
        await loadData(true);
        state.view = 'list';
        state.detailId = null;
        setNotice(t('plugins.uninstallDone', 'Uninstalled {name}.', { name }));
    } catch (err) {
        setError(err.message);
        await loadData(true);
    } finally {
        state.busy = false;
        renderAll();
    }
}

function configSourceLabel(source) {
    if (source === 'database') return t('plugins.configSourceDatabase', 'database');
    if (source === 'environment') return t('plugins.configSourceEnvironment', 'flag or environment');
    return t('plugins.configSourceNone', 'not configured');
}

function openConfigDialog(item) {
    if (item.id === 'chapter-segments') {
        openChapterConfigDialog(item);
        return;
    }
    const parts = openModal(t('plugins.configTitle', 'TMDB settings'));
    parts.body.appendChild(el('p', 'tfp-dialog-text', t('plugins.loading', 'Loading plugins…')));
    (async () => {
        let cfg;
        try {
            cfg = await api('GET', '/plugins/' + encodeURIComponent(item.id) + '/config');
        } catch (err) {
            parts.body.textContent = '';
            parts.body.appendChild(el('p', 'tfp-form-error', err.message));
            return;
        }
        parts.body.textContent = '';
        parts.body.appendChild(el('p', 'tfp-dialog-text', t('plugins.configIntro',
            'The API key is stored write-only in SQLite and never returned by the API. A stored key overrides the command-line flag/environment fallback.')));
        const sourceLine = el('p', 'tfp-dialog-text', t('plugins.configSource', 'Source: {source}', { source: configSourceLabel(cfg.source) }));
        parts.body.appendChild(sourceLine);
        const form = el('form', 'tfp-form');
        const baseInput = document.createElement('input');
        baseInput.type = 'url';
        baseInput.className = 'tfp-input';
        baseInput.placeholder = 'https://api.themoviedb.org/3';
        baseInput.value = cfg.base_url || '';
        const hasStored = cfg.source === 'database';
        const keyInput = document.createElement('input');
        keyInput.type = 'password';
        keyInput.className = 'tfp-input';
        keyInput.autocomplete = 'new-password';
        keyInput.placeholder = hasStored
            ? t('plugins.apiKeyPlaceholder', 'Leave blank to keep the existing key')
            : t('plugins.apiKeyNewPlaceholder', 'Enter your TMDB API key');
        form.append(
            field(t('plugins.baseUrl', 'Base URL (optional)'), baseInput),
            field(t('plugins.apiKey', 'API key'), keyInput),
        );
        const formError = el('div', 'tfp-form-error');
        formError.hidden = true;
        form.appendChild(formError);
        const actions = el('div', 'tfp-dialog-actions');
        const cancel = button(t('plugins.cancel', 'Cancel'), '', () => closeDialog(parts.dialog));
        const remove = button(t('plugins.removeKey', 'Remove stored key'), 'danger', async () => {
            const confirmed = await confirmModal(
                t('plugins.removeKey', 'Remove stored key'),
                t('plugins.removeStoredKeyConfirm', 'Remove the stored TMDB API key and fall back to the flag or environment?'),
                t('plugins.removeKey', 'Remove stored key'),
                true,
            );
            if (!confirmed) return;
            try {
                await api('DELETE', '/plugins/' + encodeURIComponent(item.id) + '/config');
                closeDialog(parts.dialog);
                await loadData(true);
                setNotice(t('plugins.removeKeyDone', 'Removed stored TMDB configuration.'));
            } catch (err) {
                formError.textContent = err.message;
                formError.hidden = false;
            }
            renderAll();
        });
        remove.hidden = !hasStored;
        const save = document.createElement('button');
        save.type = 'submit';
        save.className = 'tfp-btn primary';
        save.textContent = t('plugins.save', 'Save settings');
        actions.append(remove, cancel, save);
        form.appendChild(actions);
        form.addEventListener('submit', async (ev) => {
            ev.preventDefault();
            formError.hidden = true;
            const apiKey = keyInput.value.trim();
            if (!apiKey && !hasStored) {
                formError.textContent = t('plugins.apiKeyRequired', 'Enter an API key');
                formError.hidden = false;
                keyInput.focus();
                return;
            }
            const body = { base_url: baseInput.value.trim() };
            if (apiKey) body.api_key = apiKey;
            save.disabled = true;
            try {
                await api('PUT', '/plugins/' + encodeURIComponent(item.id) + '/config', body);
                closeDialog(parts.dialog);
                await loadData(true);
                setNotice(t('plugins.configDone', 'Saved TMDB settings.'));
            } catch (err) {
                formError.textContent = err.message;
                formError.hidden = false;
            } finally {
                save.disabled = false;
            }
            renderAll();
        });
        parts.body.appendChild(form);
        (cfg.api_key_set ? baseInput : keyInput).focus();
    })();
}

function openChapterConfigDialog(item) {
    const parts = openModal(t('plugins.chapterConfigTitle', 'Chapter Segments Provider settings'));
    parts.body.appendChild(el('p', 'tfp-dialog-text', t('plugins.loading', 'Loading plugins…')));
    (async () => {
        let cfg;
        try {
            cfg = await api('GET', '/plugins/' + encodeURIComponent(item.id) + '/config');
        } catch (err) {
            parts.body.textContent = '';
            parts.body.appendChild(el('p', 'tfp-form-error', err.message));
            return;
        }
        parts.body.textContent = '';
        parts.body.appendChild(el('p', 'tfp-dialog-text', t('plugins.chapterConfigIntro',
            'Regular expressions are matched case-insensitively against chapter titles in the order Intro, Commercial, Preview, Recap, Outro; the first match wins. Leave a field empty to disable that pattern.')));
        const form = el('form', 'tfp-form');
        const inputs = {};
        const addField = (key, labelKey, fallback) => {
            const input = document.createElement('input');
            input.type = 'text';
            input.className = 'tfp-input';
            input.spellcheck = false;
            input.autocomplete = 'off';
            input.value = cfg[key] || '';
            inputs[key] = input;
            form.appendChild(field(t(labelKey, fallback), input));
        };
        addField('intro', 'plugins.chapterIntro', 'Intro pattern');
        addField('commercial', 'plugins.chapterCommercial', 'Commercial pattern');
        addField('preview', 'plugins.chapterPreview', 'Preview pattern');
        addField('recap', 'plugins.chapterRecap', 'Recap pattern');
        addField('outro', 'plugins.chapterOutro', 'Outro pattern');
        const formError = el('div', 'tfp-form-error');
        formError.hidden = true;
        form.appendChild(formError);
        const actions = el('div', 'tfp-dialog-actions');
        const cancel = button(t('plugins.cancel', 'Cancel'), '', () => closeDialog(parts.dialog));
        const restore = button(t('plugins.chapterRestore', 'Restore defaults'), 'danger', async () => {
            const confirmed = await confirmModal(
                t('plugins.chapterRestore', 'Restore defaults'),
                t('plugins.chapterRestoreConfirm', 'Remove the stored chapter patterns and restore the shipped defaults?'),
                t('plugins.chapterRestore', 'Restore defaults'),
                true,
            );
            if (!confirmed) return;
            try {
                await api('DELETE', '/plugins/' + encodeURIComponent(item.id) + '/config');
                closeDialog(parts.dialog);
                await loadData(true);
                setNotice(t('plugins.chapterRestoreDone', 'Chapter Segments defaults restored.'));
            } catch (err) {
                formError.textContent = err.message;
                formError.hidden = false;
            }
            renderAll();
        });
        restore.hidden = !cfg.configured;
        const save = document.createElement('button');
        save.type = 'submit';
        save.className = 'tfp-btn primary';
        save.textContent = t('plugins.save', 'Save settings');
        actions.append(restore, cancel, save);
        form.appendChild(actions);
        form.addEventListener('submit', async (ev) => {
            ev.preventDefault();
            formError.hidden = true;
            const body = {};
            for (const key of Object.keys(inputs)) body[key] = inputs[key].value;
            save.disabled = true;
            try {
                await api('PUT', '/plugins/' + encodeURIComponent(item.id) + '/config', body);
                closeDialog(parts.dialog);
                await loadData(true);
                setNotice(t('plugins.chapterConfigDone', 'Saved Chapter Segments settings.'));
            } catch (err) {
                formError.textContent = err.message;
                formError.hidden = false;
            } finally {
                save.disabled = false;
            }
            renderAll();
        });
        parts.body.appendChild(form);
        inputs.intro.focus();
    })();
}

function openRepositoriesDialog() {
    const parts = openModal(t('plugins.repositoriesTitle', 'Repositories'), 'wide');
    parts.body.appendChild(el('p', 'tfp-dialog-text', t('plugins.repositoriesIntro',
        'Repositories are JSON manifests of plugin packages. Only add sources you trust.')));
    const loading = el('p', 'tfp-dialog-text', t('plugins.loading', 'Loading plugins…'));
    parts.body.appendChild(loading);
    (async () => {
        let repos = [];
        try {
            const data = await api('GET', '/plugins/repositories');
            repos = Array.isArray(data && data.items) ? data.items.slice() : [];
        } catch (err) {
            loading.textContent = err.message;
            return;
        }
        parts.body.textContent = '';
        parts.body.appendChild(el('p', 'tfp-dialog-text', t('plugins.repositoriesIntro',
            'Repositories are JSON manifests of plugin packages. Only add sources you trust.')));
        const list = el('ul', 'tfp-repo-list');
        const formError = el('div', 'tfp-form-error');
        formError.hidden = true;
        const renderRepos = () => {
            list.textContent = '';
            if (!repos.length) {
                const empty = el('li', 'tfp-muted', t('plugins.noRepositories', 'No repositories configured.'));
                list.appendChild(empty);
                return;
            }
            repos.forEach((repo, index) => {
                const li = el('li', 'tfp-repo-item');
                const info = el('div', 'tfp-repo-info');
                info.append(el('span', 'tfp-repo-name', repo.name), el('span', 'tfp-repo-url', repo.url));
                const remove = button(t('plugins.remove', 'Remove'), 'danger small', () => {
                    repos.splice(index, 1);
                    renderRepos();
                });
                li.append(info, remove);
                list.appendChild(li);
            });
        };
        renderRepos();
        parts.body.appendChild(list);
        const form = el('form', 'tfp-form');
        const nameInput = document.createElement('input');
        nameInput.type = 'text';
        nameInput.className = 'tfp-input';
        const urlInput = document.createElement('input');
        urlInput.type = 'url';
        urlInput.className = 'tfp-input';
        urlInput.placeholder = 'https://example.invalid/manifest.json';
        const addRow = el('div', 'tfp-dialog-actions');
        addRow.style.marginTop = '0';
        const addBtn = button(t('plugins.addRepository', 'Add repository'), '', () => {
            formError.hidden = true;
            const name = nameInput.value.trim();
            const url = urlInput.value.trim();
            if (!name || !url) {
                formError.textContent = t('plugins.repoRequired', 'Name and URL are required.');
                formError.hidden = false;
                return;
            }
            repos.push({ name, url });
            nameInput.value = '';
            urlInput.value = '';
            renderRepos();
        });
        addRow.appendChild(addBtn);
        form.append(field(t('plugins.repoName', 'Repository name'), nameInput),
            field(t('plugins.repoUrl', 'Manifest URL'), urlInput), addRow);
        const actions = el('div', 'tfp-dialog-actions');
        const cancel = button(t('plugins.cancel', 'Cancel'), '', () => closeDialog(parts.dialog));
        const save = document.createElement('button');
        save.type = 'submit';
        save.className = 'tfp-btn primary';
        save.textContent = t('plugins.saveRepositories', 'Save repositories');
        actions.append(cancel, save);
        form.append(formError, actions);
        form.addEventListener('submit', async (ev) => {
            ev.preventDefault();
            formError.hidden = true;
            save.disabled = true;
            try {
                await api('PUT', '/plugins/repositories', { items: repos });
                closeDialog(parts.dialog);
                await loadData(true);
                setNotice(t('plugins.repositoriesDone', 'Saved repositories.'));
            } catch (err) {
                formError.textContent = err.message;
                formError.hidden = false;
            } finally {
                save.disabled = false;
            }
            renderAll();
        });
        parts.body.appendChild(form);
        nameInput.focus();
    })();
}

function openUploadDialog() {
    const parts = openModal(t('plugins.uploadTitle', 'Upload plugin'), 'wide');
    parts.body.appendChild(el('p', 'tfp-dialog-text', t('plugins.uploadIntro',
        'Upload a Tinyfin plugin executable and its metadata. The file is stored under the server data directory and started as a subprocess.')));
    const form = el('form', 'tfp-form');
    const idInput = document.createElement('input');
    idInput.type = 'text';
    idInput.className = 'tfp-input';
    idInput.required = true;
    idInput.placeholder = 'example-metadata';
    const nameInput = document.createElement('input');
    nameInput.type = 'text';
    nameInput.className = 'tfp-input';
    nameInput.required = true;
    const versionInput = document.createElement('input');
    versionInput.type = 'text';
    versionInput.className = 'tfp-input';
    versionInput.required = true;
    versionInput.placeholder = '1.0.0';
    const developerInput = document.createElement('input');
    developerInput.type = 'text';
    developerInput.className = 'tfp-input';
    const categoryInput = document.createElement('select');
    categoryInput.className = 'tfp-input';
    CATEGORIES.filter((c) => c.value).forEach((c) => {
        const opt = document.createElement('option');
        opt.value = c.value;
        opt.textContent = t(c.key, c.fallback);
        categoryInput.appendChild(opt);
    });
    categoryInput.value = 'MoviesAndShows';
    const descriptionInput = document.createElement('textarea');
    descriptionInput.className = 'tfp-input';
    const changelogInput = document.createElement('textarea');
    changelogInput.className = 'tfp-input';
    const imageInput = document.createElement('input');
    imageInput.type = 'url';
    imageInput.className = 'tfp-input';
    const fileInput = document.createElement('input');
    fileInput.type = 'file';
    fileInput.className = 'tfp-input';
    fileInput.required = true;
    const formError = el('div', 'tfp-form-error');
    formError.hidden = true;
    form.append(
        field(t('plugins.uploadId', 'Plugin id'), idInput),
        field(t('plugins.uploadName', 'Display name'), nameInput),
        field(t('plugins.uploadVersion', 'Version'), versionInput),
        field(t('plugins.uploadDeveloper', 'Developer'), developerInput),
        field(t('plugins.category', 'Category'), categoryInput),
        field(t('plugins.uploadDescription', 'Description'), descriptionInput),
        field(t('plugins.uploadChangelog', 'Changelog'), changelogInput),
        field(t('plugins.uploadImage', 'Image URL (optional)'), imageInput),
        field(t('plugins.uploadFile', 'Plugin executable'), fileInput, MAX_UPLOAD_NOTE),
        formError,
    );
    const actions = el('div', 'tfp-dialog-actions');
    const cancel = button(t('plugins.cancel', 'Cancel'), '', () => closeDialog(parts.dialog));
    const save = document.createElement('button');
    save.type = 'submit';
    save.className = 'tfp-btn primary';
    save.textContent = t('plugins.uploadSubmit', 'Upload and install');
    actions.append(cancel, save);
    form.appendChild(actions);
    form.addEventListener('submit', async (ev) => {
        ev.preventDefault();
        formError.hidden = true;
        if (!fileInput.files || !fileInput.files[0]) {
            formError.textContent = t('plugins.fileRequired', 'Choose a plugin executable.');
            formError.hidden = false;
            return;
        }
        save.disabled = true;
        const data = new FormData();
        data.append('id', idInput.value.trim());
        data.append('name', nameInput.value.trim());
        data.append('version', versionInput.value.trim());
        data.append('developer', developerInput.value.trim());
        data.append('category', categoryInput.value);
        data.append('description', descriptionInput.value.trim());
        data.append('changelog', changelogInput.value.trim());
        data.append('image_url', imageInput.value.trim());
        data.append('file', fileInput.files[0], fileInput.files[0].name);
        try {
            const installed = await apiForm('/plugins/upload', data);
            closeDialog(parts.dialog);
            await loadData(true);
            state.view = 'detail';
            state.detailId = installed.id;
            setNotice(t('plugins.uploadDone', 'Uploaded {name}.', { name: pluginName(installed) }));
        } catch (err) {
            formError.textContent = err.message;
            formError.hidden = false;
        } finally {
            save.disabled = false;
        }
        renderAll();
    });
    parts.body.appendChild(form);
    idInput.focus();
}

function buildPage(view) {
    view.textContent = '';
    ensureStyle();
    state.items = [];
    state.catalog = { items: [], errors: [] };
    state.catalogError = '';
    state.loading = false;
    state.busy = false;
    state.error = '';
    state.notice = '';
    state.query = '';
    state.statusFilter = 'all';
    state.category = '';
    state.view = 'list';
    state.detailId = null;
    state.signIn = !sessionToken();

    wrap = el('div', 'tfp-wrap');
    view.appendChild(wrap);

    const head = el('div', 'tfp-head');
    const titleBlock = el('div', 'tfp-titleblock');
    const heading = el('h1', 'tfp-title', t('plugins.title', 'Plugins'));
    heading.id = 'tfp-title';
    titleBlock.append(heading, el('p', 'tfp-sub', t('plugins.subtitle', 'Plugins registered on this server.')));
    const headActions = el('div', 'tfp-head-actions');

    manageBtn = button(t('plugins.manageRepositories', 'Manage repositories'), '', openRepositoriesDialog);
    manageBtn.setAttribute('data-tfp-action', 'repositories');
    manageBtn.prepend(repoIcon());
    uploadBtn = button(t('plugins.upload', 'Upload plugin'), '', openUploadDialog);
    uploadBtn.setAttribute('data-tfp-action', 'upload');
    uploadBtn.prepend(uploadIcon());
    refreshBtn = button(t('plugins.refresh', 'Refresh'), '', () => refreshAll());
    refreshBtn.setAttribute('data-tfp-action', 'refresh');
    refreshBtn.prepend(refreshIcon());
    headActions.append(manageBtn, uploadBtn, refreshBtn);
    head.append(titleBlock, headActions);
    wrap.appendChild(head);

    errorBox = el('div', 'tfp-error');
    errorBox.setAttribute('role', 'alert');
    errorBox.hidden = true;
    wrap.appendChild(errorBox);

    noticeBox = el('div', 'tfp-notice');
    noticeBox.setAttribute('role', 'status');
    noticeBox.setAttribute('aria-live', 'polite');
    noticeBox.hidden = true;
    wrap.appendChild(noticeBox);

    catalogWarnBox = el('div', 'tfp-warning-box');
    catalogWarnBox.setAttribute('role', 'status');
    catalogWarnBox.hidden = true;
    wrap.appendChild(catalogWarnBox);

    toolbarEl = el('div', 'tfp-toolbar');
    const searchRow = el('div', 'tfp-search-row');
    const searchBox = el('div', 'tfp-search');
    searchInput = document.createElement('input');
    searchInput.type = 'search';
    searchInput.className = 'tfp-input';
    searchInput.setAttribute('aria-label', t('plugins.search', 'Search'));
    searchInput.placeholder = t('plugins.search', 'Search');
    searchInput.addEventListener('input', () => {
        state.query = searchInput.value;
        renderAll();
    });
    searchBox.append(searchIcon(), searchInput);
    searchRow.appendChild(searchBox);
    toolbarEl.appendChild(searchRow);

    const statusRow = el('div', 'tfp-chip-row');
    statusRow.setAttribute('role', 'group');
    statusRow.setAttribute('aria-label', t('plugins.status', 'Status'));
    statusChips = STATUS_FILTERS.map((filter) => {
        const chip = el('button', 'tfp-chip-btn', t(filter.key, filter.fallback));
        chip.type = 'button';
        chip.setAttribute('data-tfp-status-filter', filter.value);
        chip.addEventListener('click', () => {
            state.statusFilter = filter.value;
            renderAll();
        });
        statusRow.appendChild(chip);
        return { el: chip, value: filter.value };
    });
    toolbarEl.appendChild(statusRow);

    const categoryRow = el('div', 'tfp-chip-row');
    categoryRow.setAttribute('role', 'group');
    categoryRow.setAttribute('aria-label', t('plugins.category', 'Category'));
    categoryChips = CATEGORIES.map((cat) => {
        const chip = el('button', 'tfp-chip-btn', t(cat.key, cat.fallback));
        chip.type = 'button';
        chip.setAttribute('data-tfp-category', cat.value || 'all');
        chip.addEventListener('click', () => {
            state.category = cat.value;
            renderAll();
        });
        categoryRow.appendChild(chip);
        return { el: chip, value: cat.value };
    });
    toolbarEl.appendChild(categoryRow);
    wrap.appendChild(toolbarEl);

    contentEl = el('div', 'tfp-content');
    wrap.appendChild(contentEl);

    refreshAll();
}

export default function TinyfinPluginsPage(view) {
    buildPage(view);
}
