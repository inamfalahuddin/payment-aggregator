// Theme choice (system, light, dark) shared by the login page and the dashboard.
// Loaded as a classic script in <head> so the theme is set before the first paint.
(() => {
  const KEY = 'pa-theme';
  const root = document.documentElement;

  function stored() {
    try {
      const theme = localStorage.getItem(KEY);
      return theme === 'light' || theme === 'dark' ? theme : 'system';
    } catch {
      return 'system'; // storage blocked by the browser
    }
  }

  function apply(theme) {
    if (theme === 'system') root.removeAttribute('data-theme');
    else root.setAttribute('data-theme', theme);
  }

  apply(stored());

  document.addEventListener('DOMContentLoaded', () => {
    const select = document.getElementById('theme');
    if (!select) return;
    select.value = stored();
    select.addEventListener('change', () => {
      apply(select.value);
      try {
        localStorage.setItem(KEY, select.value);
      } catch {
        // Not saved: the choice lasts until the page is closed.
      }
    });
  });
})();
