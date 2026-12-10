(function () {
  const key = 'infra-expiry.themeMode';
  const media = window.matchMedia?.('(prefers-color-scheme: dark)');
  const listeners = new Set();
  let mode = readMode();

  function valid(value) {
    return value === 'light' || value === 'dark' || value === 'auto';
  }
  function readMode() {
    try {
      const value = localStorage.getItem(key);
      return valid(value) ? value : 'auto';
    } catch {
      return 'auto';
    }
  }
  function getState() {
    return { mode, resolved: mode === 'auto' ? (media?.matches ? 'dark' : 'light') : mode };
  }
  function apply() {
    const state = getState();
    const root = document.documentElement;
    root.classList.toggle('dark', state.resolved === 'dark');
    root.dataset.themeMode = state.mode;
    root.style.colorScheme = state.resolved;
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', state.resolved === 'dark' ? '#101827' : '#f4f6fa');
    listeners.forEach(listener => listener(state));
  }
  window.infraExpiryTheme = {
    getState,
    setMode(value) {
      if (!valid(value)) return;
      mode = value;
      try { localStorage.setItem(key, mode); } catch { /* Keep the in-memory choice when browser storage is unavailable. */ }
      apply();
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  apply();
  media?.addEventListener('change', () => { if (mode === 'auto') apply(); });
  window.addEventListener('storage', event => {
    if (event.key !== key && event.key !== null) return;
    try { if (event.storageArea !== localStorage) return; } catch { return; }
    mode = readMode();
    apply();
  });
})();
