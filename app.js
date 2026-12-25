const LOCALE = (typeof window !== 'undefined' && window.NUSA_LOCALE) || 'id-ID';
const loginScreen = document.querySelector('#login-screen');
const appShell = document.querySelector('#app-shell');
const loginForm = document.querySelector('#login-form');
const loginError = document.querySelector('#login-error');
const passwordForm = document.querySelector('#password-form');
const passwordError = document.querySelector('#password-error');
const mfaSetupForm = document.querySelector('#mfa-setup-form');
const mfaConfirmForm = document.querySelector('#mfa-confirm-form');
const mfaError = document.querySelector('#mfa-error');
const siteSearch = document.querySelector('#site-search');
const pageViews = [...document.querySelectorAll('.page-view')];
const toast = document.querySelector('#toast');
let toastTimer;
let dashboard;
let dashboardTimer;
let serviceManagement = false;
let ownerSession = true;
let dnsRecords = [];
let editingDNSRecord = null;
let dnsLoadSequence = 0;

function icon(name) {
  return `<svg class="icon" aria-hidden="true"><use href="#i-${name}"/></svg>`;
}

function escapeHtml(value) {
  return String(value).replace(/[&<>"']/g, (character) => ({
    '&': '&amp;',
    '<': '&lt;',
    '>': '&gt;',
    '"': '&quot;',
    "'": '&#39;',
  })[character]);
}

function showLogin(message = '') {
  window.clearInterval(dashboardTimer);
  dashboardTimer = undefined;
  appShell.hidden = true;
  loginScreen.hidden = false;
  loginError.textContent = message;
  loginError.hidden = !message;
  mfaSetupForm.reset();
  mfaConfirmForm.reset();
  mfaConfirmForm.hidden = true;
  document.querySelector('#mfa-secret').textContent = '';
  document.querySelector('#mfa-qr').removeAttribute('src');
  mfaError.hidden = true;
  document.querySelector('#dns-token-form').reset();
  document.querySelector('#dns-records').replaceChildren();
  document.querySelector('#dns-manager').hidden = true;
  dnsRecords = [];
  dnsLoadSequence += 1;
}

function updateSession(session) {
  serviceManagement = session.service_management && session.mfa_enabled;
  ownerSession = session.role !== 'member';
  document.querySelector('#settings-username').textContent = session.username;
  document.querySelector('#mfa-status').textContent = session.mfa_enabled
    ? 'Aktif' : session.mfa_available ? 'Belum dikonfigurasi' : 'Belum tersedia';
  document.querySelector('#mfa-setup-panel').hidden = !session.mfa_available || session.mfa_enabled;
  document.querySelector('#tls-renew').disabled = !serviceManagement;
  document.querySelector('#backup-start').disabled = true;
  window.nusaHosting?.onSession(session);
}

function showPanel() {
  loginScreen.hidden = true;
  appShell.hidden = false;
}

async function api(path, options = {}) {
  const headers = new Headers(options.headers || {});
  if (options.body) headers.set('Content-Type', 'application/json');
  const response = await fetch(path, {
    ...options,
    headers,
    credentials: 'same-origin',
    cache: 'no-store',
  });
  if (response.status === 204) return null;
  let result;
  try {
    result = await response.json();
  } catch {
    throw new Error('Balasan dari VPS tidak valid.');
  }
  if (response.status === 401 && !['/api/login', '/api/mfa/setup', '/api/mfa/confirm', '/api/dns/token'].includes(path)) {
    showLogin('Sesi berakhir. Silakan masuk kembali.');
  }
  if (!response.ok) throw new Error(result.error || 'Permintaan ke VPS gagal.');
  return result;
}

function showToast(message) {
  toast.textContent = message;
  toast.classList.add('show');
  window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => toast.classList.remove('show'), 3200);
}

function navigate(page) {
  const target = document.querySelector(`#page-${page}`);
  if (!target) return;
  pageViews.forEach((view) => view.classList.toggle('active', view === target));
  const hub = target.dataset.hub || page;
  document.querySelectorAll('.side-nav .nav-link[data-page]').forEach((link) => {
    const active = link.dataset.page === hub;
    link.classList.toggle('active', active);
    if (active) link.setAttribute('aria-current', 'page');
    else link.removeAttribute('aria-current');
  });
  const hubView = target.dataset.hub ? document.querySelector(`#page-${target.dataset.hub}`) : null;
  const crumb = document.querySelector('#breadcrumb-group');
  crumb.textContent = hubView?.dataset.title || 'NusaPanel';
  if (target.dataset.hub) crumb.dataset.page = target.dataset.hub;
  else delete crumb.dataset.page;
  document.querySelector('#breadcrumb-current').textContent = target.dataset.title;
  if (window.location.hash !== `#${page}`) history.replaceState(null, '', `#${page}`);
  if (page === 'domains') refreshDNS();
  if (page === 'ssl' && ownerSession) refreshTLS();
  if (page === 'restore' && ownerSession) refreshBackup();
  window.nusaHosting?.onNavigate(page);
}

function humanBytes(value) {
  if (!Number.isFinite(value) || value < 0) return '—';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let size = value;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit += 1;
  }
  return `${size.toLocaleString(LOCALE, { maximumFractionDigits: 1 })} ${units[unit]}`;
}

function formatUptime(seconds) {
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days) return `${days} hari ${hours} jam`;
  if (hours) return `${hours} jam ${minutes} menit`;
  return `${minutes} menit`;
}

function renderUsage(name, usage) {
  const percent = Math.max(0, Math.min(100, usage.percent));
  document.querySelector(`#${name}-value`).innerHTML = `${percent.toFixed(1)}<small>%</small>`;
  const progress = document.querySelector(`#${name}-progress`);
  progress.value = percent;
  progress.textContent = `${percent.toFixed(1)}%`;
  document.querySelector(`#${name}-detail`).textContent =
    `${humanBytes(usage.used_bytes)} dari ${humanBytes(usage.total_bytes)}`;
}

function renderSiteRows(sites) {
  if (!sites.length) {
    return '<tr><td class="empty-row" colspan="3">Belum ada website yang terdaftar pada VPS ini.</td></tr>';
  }
  return sites.map((site, index) => {
    const domain = escapeHtml(site.domain);
    const php = escapeHtml(site.php);
    const state = site.status === 'online' ? 'Aktif' : 'Tidak aktif';
    const color = ['blue', 'pink', 'greenish', 'orangeish'][index % 4];
    return `<tr>
      <td><div class="site-cell"><span class="site-favicon ${color}">${escapeHtml(domain.charAt(0).toUpperCase())}</span><span><strong>${domain}</strong><small>http${dashboard.services.some((service) => service.name === 'HTTPS' && service.state === 'online') ? 's' : ''}://${domain}</small></span></div></td>
      <td>${php}</td>
      <td><span class="status-pill ${site.status === 'online' ? '' : 'state-offline'}">${state}</span></td>
    </tr>`;
  }).join('');
}

function serviceIcon(name) {
  if (name.includes('PHP')) return ['php-logo', 'php'];
  if (name.includes('MariaDB')) return ['db-logo', '▦'];
  if (name.includes('HTTPS')) return ['ssl-logo', '◇'];
  return ['engine-logo', 'N'];
}

function serviceState(state) {
  if (state === 'online') return ['Aktif', ''];
  if (state === 'configured') return ['Dikonfigurasi', 'state-configured'];
  if (state === 'not_configured') return ['Belum dikonfigurasi', 'state-offline'];
  return ['Tidak aktif', 'state-offline'];
}

function renderServices(services) {
  const rows = (withActions) => services.map((service) => {
    const [iconClass, icon] = serviceIcon(service.name);
    const [label, stateClass] = serviceState(service.state);
    return `<div class="service-row">
      <span class="service-logo ${iconClass}">${icon}</span>
      <span class="service-name"><strong>${escapeHtml(service.name)}</strong><small>${escapeHtml(service.detail)}</small></span>
      <span class="service-state ${stateClass}"><i></i>${label}</span>
      ${withActions && serviceManagement && ['PHP-FPM', 'MariaDB'].includes(service.name)
    ? `<button class="button button-secondary" type="button" data-restart-service="${service.name === 'PHP-FPM' ? 'php' : 'mariadb'}">Mulai ulang</button>` : ''}
    </div>`;
  }).join('');
  document.querySelector('#dashboard-services').innerHTML = rows(false);
  document.querySelector('#service-list-large').innerHTML = rows(true);
}

function renderDashboard(data) {
  dashboard = data;
  if (!data.memory) {
    document.querySelector('#metric-websites').innerHTML = `${String(data.sites.length).padStart(2, '0')} <small>website</small>`;
    if (!window.nusaHosting?.state.sites.length) document.querySelector('#website-count').textContent = String(data.sites.length);
    document.querySelector('#dashboard-sites').innerHTML = renderSiteRows(data.sites.slice(0, 4));
    renderSites();
    return;
  }
  const cpu = Math.max(0, Math.min(100, data.cpu_percent));
  document.querySelector('#cpu-value').innerHTML = `${cpu.toFixed(1)}<small>%</small>`;
  document.querySelector('#cpu-progress').value = cpu;
  document.querySelector('#cpu-progress').textContent = `${cpu.toFixed(1)}%`;
  document.querySelector('#cpu-detail').textContent = 'Penggunaan CPU saat ini';
  renderUsage('memory', data.memory);
  renderUsage('disk', data.disk);
  document.querySelector('#metric-websites').innerHTML = `${String(data.sites.length).padStart(2, '0')} <small>website</small>`;
  if (!window.nusaHosting?.state.sites.length) document.querySelector('#website-count').textContent = String(data.sites.length);
  document.querySelector('#website-health').textContent = 'Dibaca dari konfigurasi server';
  document.querySelector('#dashboard-sites').innerHTML = renderSiteRows(data.sites.slice(0, 4));
  renderSites();
  renderServices(data.services);
  document.querySelector('#hostname-value').textContent = data.hostname;
  document.querySelector('#settings-hostname').textContent = data.hostname;
  document.querySelector('#sidebar-hostname').textContent = data.hostname;
  const ip = document.querySelector('#sidebar-ip');
  ip.textContent = data.server_ip || '—';
  ip.hidden = !data.server_ip;
  if (data.uptime_seconds) document.querySelector('#sidebar-uptime').textContent = `Aktif ${formatUptime(data.uptime_seconds)}`;
  document.querySelectorAll('.footer-hostname').forEach((item) => { item.textContent = data.hostname; });
  document.querySelector('#settings-os').textContent = 'Ubuntu · Linux';
  document.querySelector('#server-date').textContent = new Intl.DateTimeFormat(LOCALE, {
    weekday: 'long',
    day: 'numeric',
    month: 'long',
    year: 'numeric',
  }).format(new Date(data.updated_at)).toUpperCase();
}

function renderSites() {
  const query = (siteSearch?.value || '').trim().toLowerCase();
  const sites = dashboard.sites.filter((site) => site.domain.toLowerCase().includes(query));
  document.querySelector('#all-sites').innerHTML = renderSiteRows(sites);
  document.querySelector('#website-subtitle').textContent =
    `${dashboard.sites.length} website terdaftar pada server`;
}

async function refreshDashboard() {
  try {
    renderDashboard(await api('/api/dashboard'));
  } catch (error) {
    if (!loginScreen.hidden) return;
    showToast(error.message);
  }
}

loginForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = new FormData(loginForm);
  loginError.hidden = true;
  const button = loginForm.querySelector('button[type="submit"]');
  button.disabled = true;
  try {
    const session = await api('/api/login', {
      method: 'POST',
      body: JSON.stringify({
        username: String(form.get('username')),
        password: String(form.get('password')),
        mfa_code: String(form.get('mfa_code')),
      }),
    });
    updateSession(session);
    loginForm.reset();
    showPanel();
    navigate(window.location.hash.slice(1) || 'dashboard');
    await refreshDashboard();
    dashboardTimer = window.setInterval(refreshDashboard, 30_000);
  } catch (error) {
    loginError.textContent = error.message;
    loginError.hidden = false;
  } finally {
    button.disabled = false;
  }
});

mfaSetupForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  mfaError.hidden = true;
  const button = mfaSetupForm.querySelector('button[type="submit"]');
  button.disabled = true;
  try {
    const result = await api('/api/mfa/setup', {
      method: 'POST',
      body: JSON.stringify({ password: document.querySelector('#mfa-password').value }),
    });
    mfaSetupForm.reset();
    document.querySelector('#mfa-secret').textContent = result.secret;
    document.querySelector('#mfa-qr').src = `data:image/png;base64,${result.qr_png}`;
    mfaConfirmForm.hidden = false;
  } catch (error) {
    mfaError.textContent = error.message;
    mfaError.hidden = false;
  } finally {
    button.disabled = false;
  }
});

mfaConfirmForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  mfaError.hidden = true;
  const button = mfaConfirmForm.querySelector('button[type="submit"]');
  button.disabled = true;
  try {
    await api('/api/mfa/confirm', {
      method: 'POST',
      body: JSON.stringify({ code: document.querySelector('#mfa-confirm-code').value }),
    });
    showLogin('Autentikasi dua faktor aktif. Tunggu kode berikutnya lalu masuk kembali.');
  } catch (error) {
    mfaError.textContent = error.message;
    mfaError.hidden = false;
  } finally {
    button.disabled = false;
  }
});

passwordForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  const currentPassword = document.querySelector('#current-password');
  const newPassword = document.querySelector('#new-password');
  passwordError.hidden = true;
  try {
    await api('/api/password', {
      method: 'POST',
      body: JSON.stringify({
        current_password: currentPassword.value,
        new_password: newPassword.value,
      }),
    });
    passwordForm.reset();
    showLogin('Kata sandi diperbarui. Masuk kembali dengan kata sandi baru.');
  } catch (error) {
    passwordError.textContent = error.message;
    passwordError.hidden = false;
  }
});

document.querySelector('#logout-button').addEventListener('click', async () => {
  try {
    await api('/api/logout', { method: 'POST', body: '{}' });
  } catch (error) {
    showToast(error.message);
  } finally {
    showLogin('Anda sudah keluar.');
  }
});

document.querySelector('#refresh-button').addEventListener('click', () => {
  refreshDashboard();
  refreshBackup();
});
document.querySelector('#service-list-large').addEventListener('click', async (event) => {
  const button = event.target.closest('[data-restart-service]');
  if (!button) return;
  const name = button.dataset.restartService === 'php' ? 'PHP-FPM' : 'MariaDB';
  if (!window.confirm(`Mulai ulang ${name}? Website dapat terganggu sebentar.`)) return;
  button.disabled = true;
  try {
    await api('/api/services/restart', {
      method: 'POST',
      body: JSON.stringify({ service: button.dataset.restartService }),
    });
    showToast(`${name} berhasil dimulai ulang.`);
    await refreshDashboard();
  } catch (error) {
    showToast(error.message);
  } finally {
    button.disabled = false;
  }
});

async function refreshBackup() {
  const status = document.querySelector('#backup-status');
  const button = document.querySelector('#backup-start');
  button.disabled = true;
  try {
    const data = await api('/api/backup');
    const finished = ['inactive', 'failed'].includes(data.active_state);
    status.textContent = finished
      ? `Layanan: ${data.active_state}; hasil terakhir: ${data.last_exit ? data.result : 'belum tersedia'}${data.last_exit ? ` (${data.last_exit})` : ''}.`
      : `Layanan: ${data.active_state}. Perbarui status setelah proses selesai.`;
    button.disabled = !serviceManagement || !finished;
  } catch (error) {
    status.textContent = 'Status backup tidak dapat dibaca.';
    showToast(error.message);
  }
}

document.querySelector('#backup-start').addEventListener('click', async (event) => {
  if (!window.confirm('Jalankan backup dan terapkan retensi sekarang?')) return;
  const button = event.currentTarget;
  button.disabled = true;
  try {
    await api('/api/backup', { method: 'POST', body: '{}' });
    document.querySelector('#backup-status').textContent = 'Permintaan dikirim. Perbarui status untuk memeriksa hasil.';
    showToast('Permintaan backup dikirim.');
  } catch (error) {
    showToast(error.message);
    await refreshBackup();
  }
});

function resetDNSRecordForm() {
  editingDNSRecord = null;
  document.querySelector('#dns-record-form').reset();
  document.querySelector('#dns-record-title').textContent = 'Tambahkan record';
  document.querySelector('#dns-record-cancel').hidden = true;
}

async function loadDNSRecords() {
  const domain = document.querySelector('#dns-zone-select').value;
  const sequence = ++dnsLoadSequence;
  dnsRecords = [];
  resetDNSRecordForm();
  const table = document.querySelector('#dns-records');
  table.innerHTML = '<tr><td class="empty-row" colspan="6">Memuat record DNS…</td></tr>';
  if (!domain) {
    table.innerHTML = '<tr><td class="empty-row" colspan="6">Belum ada zona DigitalOcean.</td></tr>';
    return;
  }
  try {
    const response = await api(`/api/dns/records?domain=${encodeURIComponent(domain)}`);
    if (sequence !== dnsLoadSequence) return;
    dnsRecords = response.records;
    table.innerHTML = dnsRecords.length ? dnsRecords.map((record) => {
      const editable = ['A', 'AAAA', 'CNAME', 'MX', 'TXT'].includes(record.type)
        && Number.isSafeInteger(record.id) && record.id > 0;
      return `<tr><td>${escapeHtml(record.type)}</td><td>${escapeHtml(record.name)}</td><td>${escapeHtml(record.data)}</td><td>${escapeHtml(record.ttl)}</td><td>${escapeHtml(record.priority ?? '—')}</td><td>${editable
    ? `<button class="button button-secondary" type="button" data-dns-edit="${record.id}">Edit</button> <button class="button button-secondary" type="button" data-dns-delete="${record.id}">Hapus</button>` : '—'}</td></tr>`;
    }).join('') : '<tr><td class="empty-row" colspan="6">Belum ada record DNS.</td></tr>';
  } catch (error) {
    if (sequence !== dnsLoadSequence) return;
    table.innerHTML = '<tr><td class="empty-row" colspan="6">Record DNS tidak dapat dimuat.</td></tr>';
    showToast(error.message);
  }
}

function setDNSBadge(kind, text) {
  const badge = document.querySelector('#dns-conn-badge');
  badge.className = `badge badge-${kind} dns-conn`;
  badge.textContent = text;
}

async function refreshDNS() {
  const sequence = ++dnsLoadSequence;
  const status = document.querySelector('#dns-token-status');
  try {
    const state = await api('/api/dns/status');
    if (sequence !== dnsLoadSequence) return;
    status.textContent = state.configured ? 'Token DNS sudah tersimpan. Isi formulir untuk menggantinya.' : 'Token DNS belum dikonfigurasi.';
    document.querySelector('#dns-manager').hidden = !state.configured;
    document.querySelector('#dns-token-summary').textContent = state.configured ? 'Token tersimpan. Buka untuk mengganti token.' : 'Belum terhubung. Isi token untuk mulai.';
    if (state.configured) setDNSBadge('muted', 'Memeriksa koneksi…');
    else setDNSBadge('warn', 'Belum terhubung');
    if (!state.configured) {
      document.querySelector('#dns-token-details').open = true;
      return;
    }
    const response = await api('/api/dns/zones');
    if (sequence !== dnsLoadSequence) return;
    const select = document.querySelector('#dns-zone-select');
    const previous = select.value;
    select.replaceChildren();
    response.domains.forEach((zone) => {
      const option = document.createElement('option');
      option.value = zone.name;
      option.textContent = zone.name;
      select.append(option);
    });
    if (response.domains.some((zone) => zone.name === previous)) select.value = previous;
    setDNSBadge('ok', `● Terhubung ke DigitalOcean · ${response.domains.length} zona`);
    await loadDNSRecords();
  } catch (error) {
    if (sequence !== dnsLoadSequence) return;
    status.textContent = 'Konfigurasi DNS tidak dapat diperiksa.';
    setDNSBadge('danger', 'Gagal terhubung ke DigitalOcean');
    document.querySelector('#dns-manager').hidden = true;
    showToast(error.message);
  }
}

document.querySelector('#dns-refresh').addEventListener('click', refreshDNS);
document.querySelector('#dns-zone-select').addEventListener('change', loadDNSRecords);
document.querySelector('#dns-record-cancel').addEventListener('click', resetDNSRecordForm);
document.querySelector('#dns-token-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const button = form.querySelector('button[type="submit"]');
  button.disabled = true;
  try {
    await api('/api/dns/token', { method: 'POST', body: JSON.stringify({
      token: document.querySelector('#dns-token').value,
      password: document.querySelector('#dns-password').value,
    }) });
    showToast('Token DNS tersimpan.');
    await refreshDNS();
  } catch (error) {
    showToast(error.message);
  } finally {
    form.reset();
    button.disabled = false;
  }
});

document.querySelector('#dns-zone-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const name = document.querySelector('#dns-new-zone').value.trim().toLowerCase();
  if (!window.confirm(`Buat zona DNS DigitalOcean untuk ${name}? Nameserver registrar tidak akan diubah.`)) return;
  const button = form.querySelector('button[type="submit"]');
  button.disabled = true;
  try {
    await api('/api/dns/zones', { method: 'POST', body: JSON.stringify({ name }) });
    form.reset();
    showToast('Zona DNS berhasil dibuat.');
    await refreshDNS();
    const select = document.querySelector('#dns-zone-select');
    if ([...select.options].some((option) => option.value === name)) {
      select.value = name;
      await loadDNSRecords();
    }
  } catch (error) {
    showToast(error.message);
  } finally {
    button.disabled = false;
  }
});

document.querySelector('#dns-zone-delete').addEventListener('click', async (event) => {
  const name = document.querySelector('#dns-zone-select').value;
  if (!name) {
    showToast('Pilih zona DNS terlebih dahulu.');
    return;
  }
  const confirmName = window.prompt(`Hapus zona ${name} beserta SEMUA record DNS-nya dari DigitalOcean?\nWebsite dan email yang memakai DNS ini akan berhenti bisa diakses bila nameserver domain masih mengarah ke DigitalOcean.\n\nKetik ulang nama domain untuk konfirmasi:`);
  if (confirmName === null) return;
  if (confirmName.trim().toLowerCase() !== name) {
    showToast('Nama domain tidak cocok. Zona tidak dihapus.');
    return;
  }
  const button = event.currentTarget;
  button.disabled = true;
  try {
    await api('/api/dns/zones', { method: 'DELETE', body: JSON.stringify({ name, confirm: name }) });
    showToast(`Zona ${name} dihapus.`);
    await refreshDNS();
  } catch (error) {
    showToast(error.message);
  } finally {
    button.disabled = false;
  }
});

document.querySelector('#dns-record-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const domain = document.querySelector('#dns-zone-select').value;
  if (!domain) {
    showToast('Pilih zona DNS terlebih dahulu.');
    return;
  }
  const type = document.querySelector('#dns-record-type').value;
  const input = {
    domain,
    type,
    name: document.querySelector('#dns-record-name').value.trim(),
    data: document.querySelector('#dns-record-data').value,
    ttl: Number(document.querySelector('#dns-record-ttl').value),
  };
  if (type === 'MX') {
    const priority = document.querySelector('#dns-record-priority').value;
    if (priority === '') {
      showToast('Prioritas MX wajib diisi.');
      return;
    }
    input.priority = Number(priority);
  }
  if (editingDNSRecord !== null) input.id = editingDNSRecord;
  if (!window.confirm(`${editingDNSRecord === null ? 'Tambahkan' : 'Ubah'} record DNS ${type} di ${domain}?`)) return;
  const button = form.querySelector('button[type="submit"]');
  button.disabled = true;
  try {
    await api('/api/dns/records', { method: editingDNSRecord === null ? 'POST' : 'PATCH', body: JSON.stringify(input) });
    showToast('Record DNS berhasil disimpan.');
    await loadDNSRecords();
  } catch (error) {
    showToast(error.message);
  } finally {
    button.disabled = false;
  }
});

document.querySelector('#dns-records').addEventListener('click', async (event) => {
  const edit = event.target.closest('[data-dns-edit]');
  const remove = event.target.closest('[data-dns-delete]');
  if (!edit && !remove) return;
  const id = Number((edit || remove).dataset[edit ? 'dnsEdit' : 'dnsDelete']);
  const record = dnsRecords.find((item) => item.id === id);
  const domain = document.querySelector('#dns-zone-select').value;
  if (!record || !domain) {
    showToast('Record DNS tidak ditemukan. Perbarui daftar.');
    return;
  }
  if (edit) {
    editingDNSRecord = id;
    document.querySelector('#dns-record-type').value = record.type;
    document.querySelector('#dns-record-name').value = record.name;
    document.querySelector('#dns-record-data').value = record.data;
    document.querySelector('#dns-record-ttl').value = record.ttl;
    document.querySelector('#dns-record-priority').value = record.priority ?? '';
    document.querySelector('#dns-record-title').textContent = 'Edit record';
    document.querySelector('#dns-record-cancel').hidden = false;
    document.querySelector('#dns-record-form').scrollIntoView({ behavior: 'smooth' });
    return;
  }
  if (!window.confirm(`Hapus record ${record.type} ${record.name} dari ${domain}?`)) return;
  remove.disabled = true;
  try {
    await api('/api/dns/records', { method: 'DELETE', body: JSON.stringify({ domain, id }) });
    showToast('Record DNS berhasil dihapus.');
    await loadDNSRecords();
  } catch (error) {
    showToast(error.message);
  } finally {
    remove.disabled = false;
  }
});
async function refreshTLS() {
  if (!ownerSession) {
    window.nusaHosting?.onNavigate('ssl');
    return;
  }
  const table = document.querySelector('#tls-certificates');
  const status = document.querySelector('#tls-renew-status');
  try {
    const data = await api('/api/tls');
    table.innerHTML = data.certificates.length ? data.certificates.map((cert) => {
      const expiry = new Date(cert.not_after);
      const starts = new Date(cert.not_before);
      if (!Number.isFinite(expiry.getTime()) || !Number.isFinite(starts.getTime())) throw new Error('Tanggal sertifikat tidak valid.');
      const remaining = expiry.getTime() - Date.now();
      const label = remaining <= 0 ? 'Kedaluwarsa' : starts.getTime() > Date.now() ? 'Belum berlaku' : remaining <= 21 * 86400 * 1000 ? 'Segera kedaluwarsa' : 'Berlaku';
      return `<tr><td>${escapeHtml(cert.domains.join(', ') || 'Tidak ada nama DNS')}</td><td>${escapeHtml(expiry.toLocaleString(LOCALE))}</td><td>${label}</td></tr>`;
    }).join('') : '<tr><td class="empty-row" colspan="3">Belum ada sertifikat yang dikonfigurasi.</td></tr>';
    status.textContent = `Certbot: ${data.certbot.active_state}; hasil terakhir: ${data.certbot.last_exit ? data.certbot.result : 'belum tersedia'}${data.certbot.last_exit ? ` (${data.certbot.last_exit})` : ''}.`;
  } catch (error) {
    table.innerHTML = '<tr><td class="empty-row" colspan="3">Sertifikat tidak dapat dibaca.</td></tr>';
    status.textContent = 'Status perpanjangan tidak dapat dibaca.';
    showToast(error.message);
  }
}

document.querySelector('#tls-refresh').addEventListener('click', refreshTLS);
document.querySelector('#tls-renew').addEventListener('click', async (event) => {
  if (!window.confirm('Periksa dan perpanjang sertifikat yang jatuh tempo? Website atau panel dapat terputus sesaat.')) return;
  const button = event.currentTarget;
  button.disabled = true;
  try {
    await api('/api/tls/renew', { method: 'POST', body: '{}' });
    document.querySelector('#tls-renew-status').textContent = 'Permintaan dikirim. Perbarui status untuk melihat hasil layanan.';
    showToast('Permintaan pemeriksaan sertifikat dikirim.');
  } catch (error) {
    showToast(error.message);
  } finally {
    button.disabled = !serviceManagement;
  }
});

siteSearch?.addEventListener('input', renderSites);
document.addEventListener('click', (event) => {
  const pageLink = event.target.closest('[data-page]');
  if (!pageLink) return;
  event.preventDefault();
  navigate(pageLink.dataset.page);
  if (pageLink.dataset.intent === 'create') window.nusaHosting?.openCreate();
  else if (pageLink.dataset.intent) document.dispatchEvent(new CustomEvent('nusa:intent', { detail: pageLink.dataset.intent }));
});

async function initialize() {
  try {
    const session = await api('/api/session');
    updateSession(session);
    showPanel();
    navigate(window.location.hash.slice(1) || 'dashboard');
    await refreshDashboard();
    dashboardTimer = window.setInterval(refreshDashboard, 30_000);
  } catch (error) {
    showLogin(error.message === 'Failed to fetch'
      ? 'Panel tidak dapat terhubung ke VPS. Pastikan Anda membuka alamat HTTPS panel.'
      : '');
  }
}

initialize();
