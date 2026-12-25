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
    root.classList.add('i18n-pending');
    setTimeout(() => root.classList.remove('i18n-pending'), 2000);
  }
})();
