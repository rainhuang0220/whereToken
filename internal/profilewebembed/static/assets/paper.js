// The CSS paper is usable immediately. Only fine, motion-enabled desktops
// request the worker-backed physical sheet.
(() => {
  const root = document.documentElement;
  const fine = matchMedia('(pointer:fine)');
  const reduced = matchMedia('(prefers-reduced-motion:reduce)');
  const small = matchMedia('(max-width:480px)');
  // Both sizes use one impression. Tile the scan across wide rows so the
  // numbers at the far edge get the same grain as the labels on the left.
  function inkEdges() {
    const enabled = root.dataset.paper === 'press' && root.dataset.activityPalette === 'newsprint';
    const plate = document.getElementById('wt-press-plate');
    if (!enabled) {
      plate?.remove();
    } else if (!plate) {
      // Keep the grain outside the transparent ink capture. html2canvas
      // turns a body pseudo-element into real content before onclone runs.
      // Keep fine strokes connected by reducing displacement, without
      // compositing an undistorted copy of the glyph over the impression.
      document.body.insertAdjacentHTML('beforeend', `<div id="wt-press-plate" aria-hidden="true">
        <svg width="0" height="0"><defs>
          <filter id="wt-absorption" color-interpolation-filters="sRGB">
            <feImage href="./assets/newsprint-height.jpg" preserveAspectRatio="none" width="280" height="175" result="pulp"/>
            <feDisplacementMap in="SourceGraphic" in2="pulp" scale=".94" xChannelSelector="R" yChannelSelector="G"/>
            <feGaussianBlur stdDeviation=".19"/>
          </filter>
          <filter id="wt-type" color-interpolation-filters="sRGB">
            <feImage href="./assets/newsprint-height.jpg" preserveAspectRatio="none" width="280" height="175"/>
            <feTile result="pulp"/>
            <feDisplacementMap in="SourceGraphic" in2="pulp" scale=".80" xChannelSelector="R" yChannelSelector="G"/>
            <feGaussianBlur stdDeviation=".19"/>
          </filter>
        </defs></svg></div>`);
    }
  }
  let requested = false;
  let cancelPending;
  function load() {
    // The palette is absent until the owner or visitor has selected one.
    // The controller still gates capture on a validated snapshot.
    inkEdges();
    if (root.dataset.activityPalette !== 'newsprint' || !fine.matches || reduced.matches || small.matches) {
      cancelPending?.();
      return;
    }
    if (requested) return;
    requested = true;
    const script = document.createElement('script');
    script.src = './assets/paper-3d.js?v=c0f8ef57a3f0c86a0c5fe6761586e0e2d30ee0a2b6b0b5f63d4d05ee2fd4028d';
    // Load both bundles in the same round trip. The controller claims the
    // worker synchronously during evaluation, or we release it on load/error.
    const discard = () => {
      cancelPending = null;
      script.paperWorker?.terminate();
      delete script.paperWorker;
      delete script.paperScans;
    };
    if (globalThis.Worker && globalThis.OffscreenCanvas) {
      try {
        script.paperWorker = new Worker('./assets/paper-worker.js?v=0ae1d1ff736c6f9fa2cebd4847dec7f10a527f70bc2dbf624d07bf5a8360a8db');
        script.paperWorker.onerror = discard;
        cancelPending = script.onload = script.onerror = discard;
        // Join the CSS/SVG requests while they are still in flight. After a
        // hard reload even same-document image lookups may bypass cache.
        if (root.dataset.paper === 'press') {
          script.paperScans = ['newsprint-height.jpg', 'newsprint-press.png'].map(name => {
            const image = new Image();
            image.src = './assets/' + name;
            return image;
          });
        }
      } catch (_) { /* The controller handles unavailable workers. */ }
    }
    document.head.append(script);
  }
  new MutationObserver(load).observe(root, { attributes: true, attributeFilter: ['data-activity-palette', 'data-profile-snapshot'] });
  for (const query of [fine, reduced, small]) query.addEventListener('change', load);
  load();
})();
