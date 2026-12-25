'use strict';

// Loaded synchronously in <head> so saved theme, color scheme, sidebar and
// language apply before the first paint (no flash on reload).
(function () {
  const root = document.documentElement;
  const read = (key) => { try { return localStorage.getItem(key); } catch (_) { return null; } };

  const theme = read('nusa-theme') || (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
  root.classList.toggle('dark', theme === 'dark');

  const scheme = read('nusa-scheme');
  if (['evergreen', 'ocean', 'cloud', 'violet', 'slate'].includes(scheme)) root.dataset.scheme = scheme;

  if (read('nusa-sidebar') === 'collapsed') root.classList.add('sidebar-collapsed');

  const lang = read('nusa-lang') === 'id' ? 'id' : 'en';
  root.lang = lang;
  if (lang === 'en') {
    // Markup is Indonesian; keep it hidden until i18n.js has translated it.
    // i18n.js (deferred) reveals the page once translation is done. Deferred
    // scripts run before DOMContentLoaded, so if the class is still present
    // here, translation failed: switch to Indonesian openly instead of showing
    // Indonesian text under an "EN" toggle.
    root.classList.add('i18n-pending');
    document.addEventListener('DOMContentLoaded', () => {
      if (!root.classList.contains('i18n-pending')) return;
      root.lang = 'id';
      window.NUSA_LANG = 'id';
      document.querySelectorAll('[data-lang-set]').forEach((button) => {
        const active = button.dataset.langSet === 'id';
        button.classList.toggle('active', active);
        button.setAttribute('aria-pressed', String(active));
        button.addEventListener('click', () => {
          if (active) return;
          try { localStorage.setItem('nusa-lang', button.dataset.langSet); } catch (_) { /* ignore */ }
          window.location.reload();
        });
      });
      root.classList.remove('i18n-pending');
    });
  }
})();
