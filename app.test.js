const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

test('English PHP pool status uses the specific count translation', () => {
  const window = {confirm() {}, prompt() {}, alert() {}};
  const document = {documentElement: {classList: {remove() {}}}, body: {nodeType: 0},
    querySelectorAll: () => [], title: ''};
  const context = vm.createContext({window, document, localStorage: {getItem: () => null},
    Node: {TEXT_NODE: 3, ELEMENT_NODE: 1}, MutationObserver: class {observe() {}}});
  vm.runInContext(fs.readFileSync(`${__dirname}/i18n.js`, 'utf8'), context);
  assert.equal(window.t('1 dari 2 pool PHP-FPM aktif'), '1 of 2 PHP-FPM pools active');
});

test('service status distinguishes partial or unknown pools and only offers valid restarts', () => {
  const nodes = new Map();
  const document = {querySelector: (selector) => {
    if (!nodes.has(selector)) nodes.set(selector, {innerHTML: ''});
    return nodes.get(selector);
  }};
  const app = fs.readFileSync(`${__dirname}/app.js`, 'utf8');
  const code = app.slice(app.indexOf('function serviceState('), app.indexOf('function renderDashboard('));
  const context = vm.createContext({document, serviceManagement: true,
    serviceIcon: () => ['', ''], escapeHtml: String});
  vm.runInContext(code, context);
  context.renderServices([
    {name: 'PHP-FPM', state: 'degraded', detail: '1 dari 2 pool PHP-FPM aktif'},
    {name: 'MariaDB', state: 'online', detail: 'Database lokal', restart: 'mariadb'},
    {name: 'Other', state: 'unknown', detail: 'Unknown'}
  ]);
  const html = nodes.get('#service-list-large').innerHTML;
  assert.match(html, /Sebagian aktif/);
  assert.match(html, /Tidak diketahui/);
  assert.doesNotMatch(html, /data-restart-service="php"/);
  assert.match(html, /data-restart-service="mariadb"/);
});

test('DNS form is initialized without restarting a service and saves credentials', async () => {
  const elements = new Map();
  const requests = [];
  let configured = false;
  function element(selector) {
    if (!elements.has(selector)) {
      const item = {
        value: '', hidden: false, disabled: false, textContent: '', innerHTML: '',
        dataset: { title: 'Domain' }, options: [], handlers: {},
        classList: { add() {}, remove() {}, toggle() {} },
        addEventListener(name, callback) { this.handlers[name] = callback; },
        setAttribute() {}, removeAttribute() {}, replaceChildren() { this.options = []; },
        append(option) { this.options.push(option); },
        querySelector() { return element(`${selector} button`); },
        reset() {
          if (selector === '#dns-token-form') {
            element('#dns-token').value = '';
            element('#dns-password').value = '';
          }
        },
      };
      elements.set(selector, item);
    }
    return elements.get(selector);
  }
  const document = {
    querySelector: element,
    querySelectorAll: () => [],
    addEventListener() {},
    createElement: () => ({ value: '', textContent: '' }),
  };
  const window = {
    location: { hash: '#domains' },
    setInterval() {}, clearInterval() {}, setTimeout() {}, clearTimeout() {},
    confirm: () => true,
  };
  const fetch = async (url, options = {}) => {
    requests.push({ url, options });
    const data = {
      '/api/session': { username: 'admin', mfa_enabled: true, mfa_available: true, service_management: true },
      '/api/dashboard': {
        hostname: 'test', cpu_percent: 0, memory: { percent: 0, used_bytes: 0, total_bytes: 1 },
        disk: { percent: 0, used_bytes: 0, total_bytes: 1 }, sites: [], services: [], updated_at: new Date().toISOString(),
      },
      '/api/dns/status': { configured },
      '/api/dns/zones': { domains: [] },
    };
    if (url === '/api/dns/token') {
      configured = true;
      return { status: 204, ok: true };
    }
    if (!(url in data)) throw new Error(`Unexpected request: ${url}`);
    return { status: 200, ok: true, json: async () => data[url] };
  };
  const context = vm.createContext({ document, window, fetch, Headers, Intl, Date, history: { replaceState() {} } });
  vm.runInContext(fs.readFileSync(`${__dirname}/app.js`, 'utf8'), context);
  await new Promise((resolve) => setImmediate(resolve));

  assert.equal(element('#dns-token-status').textContent, 'Token DNS belum dikonfigurasi.');
  const submit = element('#dns-token-form').handlers.submit;
  assert.equal(typeof submit, 'function');
  element('#dns-token').value = 'fake-token-for-testing';
  element('#dns-password').value = 'fake-password-for-testing';
  await submit({ preventDefault() {}, currentTarget: element('#dns-token-form') });
  const request = requests.find((entry) => entry.url === '/api/dns/token');
  assert.equal(request?.options.method, 'POST');
  assert.deepEqual(JSON.parse(request.options.body), {
    token: 'fake-token-for-testing', password: 'fake-password-for-testing',
  });
  assert.equal(element('#dns-token-status').textContent, 'Token DNS sudah tersimpan. Isi formulir untuk menggantinya.');
  assert.equal(element('#dns-token').value, '');
  assert.equal(element('#dns-password').value, '');
});

test('backup request shows acceptance rather than claiming success', async () => {
  const elements = new Map();
  const requests = [];
  let backupState = 'inactive';
  function element(selector) {
    if (!elements.has(selector)) {
      elements.set(selector, {
        hidden: false, disabled: false, textContent: '', innerHTML: '', value: '',
        dataset: { title: 'Backup & pemulihan' }, handlers: {},
        classList: { add() {}, remove() {}, toggle() {} },
        addEventListener(name, callback) { this.handlers[name] = callback; },
        setAttribute() {}, removeAttribute() {}, reset() {}, replaceChildren() {},
      });
    }
    return elements.get(selector);
  }
  const document = { querySelector: element, querySelectorAll: () => [], addEventListener() {} };
  const window = {
    location: { hash: '#restore' },
    setInterval() {}, clearInterval() {}, setTimeout() {}, clearTimeout() {},
    confirm: () => true,
  };
  const fetch = async (url, options = {}) => {
    requests.push({ url, options });
    if (url === '/api/backup' && options.method === 'POST') {
      return { status: 202, ok: true, json: async () => ({ status: 'requested' }) };
    }
    const data = {
      '/api/session': { username: 'admin', mfa_enabled: true, mfa_available: true, service_management: true },
      '/api/backup': { active_state: backupState, result: 'success', last_exit: 'earlier' },
      '/api/dashboard': {
        hostname: 'test', cpu_percent: 0, memory: { percent: 0, used_bytes: 0, total_bytes: 1 },
        disk: { percent: 0, used_bytes: 0, total_bytes: 1 }, sites: [], services: [], updated_at: new Date().toISOString(),
      },
    };
    if (!(url in data)) throw new Error(`Unexpected request: ${url}`);
    return { status: 200, ok: true, json: async () => data[url] };
  };
  const context = vm.createContext({ document, window, fetch, Headers, Intl, Date, history: { replaceState() {} } });
  vm.runInContext(fs.readFileSync(`${__dirname}/app.js`, 'utf8'), context);
  await new Promise((resolve) => setImmediate(resolve));

  const button = element('#backup-start');
  assert.equal(button.disabled, false);
  await button.handlers.click({ currentTarget: button });
  assert.equal(requests.filter((entry) => entry.url === '/api/backup' && entry.options.method === 'POST').length, 1);
  assert.match(element('#backup-status').textContent, /Permintaan dikirim/);
  assert.equal(button.disabled, true);
  backupState = 'activating';
  await vm.runInContext('refreshBackup()', context);
  assert.match(element('#backup-status').textContent, /activating/);
  assert.doesNotMatch(element('#backup-status').textContent, /success/);
  assert.equal(button.disabled, true);
});
