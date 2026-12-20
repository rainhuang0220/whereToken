// Only the patch of incident light moves. The paper, ink and hit regions
// stay in document coordinates. No per-frame layout read or GPU readback.
export function mountPressLight() {
  const layer = document.createElement('div');
  layer.id = 'wt-press-light';
  layer.setAttribute('aria-hidden', 'true');
  document.body.prepend(layer);
  const events = new AbortController();
  const options = { passive: true, signal: events.signal };
  const off = () => { layer.style.opacity = '0'; };
  function move(event) {
    if (event.pointerType === 'touch' || event.buttons) return off();
    layer.style.transform = 'translate3d(' + event.clientX + 'px,' + event.clientY + 'px,0)';
    layer.style.opacity = '1';
  }
  document.addEventListener('pointermove', move, options);
  document.addEventListener('pointerleave', off, options);
  document.addEventListener('pointerdown', off, options);
  window.addEventListener('blur', off, options);
  return () => {
    events.abort();
    layer.remove();
  };
}
