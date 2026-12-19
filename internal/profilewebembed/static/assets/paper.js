// The CSS paper is usable immediately. Only fine, motion-enabled desktops
// request the worker-backed physical sheet.
(() => {
  const root = document.documentElement;
  const fine = matchMedia('(pointer:fine)');
  const reduced = matchMedia('(prefers-reduced-motion:reduce)');
  const small = matchMedia('(max-width:700px)');
  let requested = false;
  function load() {
    if (requested || !root.dataset.profileSnapshot || root.dataset.activityPalette !== 'newsprint' ||
      !fine.matches || reduced.matches || small.matches) return;
    requested = true;
    const script = document.createElement('script');
    script.src = './assets/paper-3d.js?v=cab11ec5f7dd649c74c2536ee4c767b9db9b4fe3b1c84188e24dc9b9e24d3d43';
    document.head.append(script);
  }
  new MutationObserver(load).observe(root, { attributes: true, attributeFilter: ['data-activity-palette', 'data-profile-snapshot'] });
  for (const query of [fine, reduced, small]) query.addEventListener('change', load);
  load();
})();
