// Only foreground interactions schedule work. A trailing timeout records the
// last interaction in a burst; it never becomes a periodic keep-alive.
export function startSessionActivity(doc: Document, renew: (signal: AbortSignal) => Promise<unknown>) {
  const controller = new AbortController();
  const events = ['pointerdown', 'keydown', 'input', 'wheel', 'touchstart'];
  const interval = 60000;
  let stopped = false, running = false, pending = false;
  let lastSent = -Infinity;
  let timer: ReturnType<typeof setTimeout> | undefined;

  function schedule() {
    if (stopped || running || !pending || timer !== undefined || doc.visibilityState !== 'visible') return;
    const delay = Math.max(0, lastSent + interval - Date.now());
    if (delay > 0) {
      timer = setTimeout(() => { timer = undefined; send(); }, delay);
    } else send();
  }
  function send() {
    if (stopped || !pending || doc.visibilityState !== 'visible') return;
    pending = false;
    running = true;
    lastSent = Date.now();
    void Promise.resolve().then(() => { if (!stopped) return renew(controller.signal); }).catch(() => {
      // The API handles expired authentication. Network errors wait for another
      // interaction; renewal alone should not produce popups or a retry loop.
    }).finally(() => { running = false; schedule(); });
  }
  function activity(event?: Event) {
    if (stopped || doc.visibilityState !== 'visible' || (event && !event.isTrusted)) return;
    pending = true;
    schedule();
  }
  function visibility() {
    if (doc.visibilityState !== 'visible') {
      clearTimeout(timer);
      timer = undefined;
      pending = false;
    }
  }
  const options = { capture: true, passive: true };
  for (const event of events) doc.addEventListener(event, activity, options);
  doc.addEventListener('visibilitychange', visibility);
  activity(); // Opening a foreground authenticated page is one explicit use.
  return () => {
    stopped = true;
    controller.abort();
    pending = false;
    clearTimeout(timer);
    for (const event of events) doc.removeEventListener(event, activity, options);
    doc.removeEventListener('visibilitychange', visibility);
  };
}
