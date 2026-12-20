// Work at scan resolution. Its opposite edges were blended at bake time.
// Wrapped central differences preserve the direction across every seam.
// Reuse the measured relief for specular variation and formation in the
// shader, so changing colour no longer repaints a full albedo texture.
export function pressStock(scan) {
  const { width, height } = scan;
  const roughness = new OffscreenCanvas(width, height);
  const ctx = roughness.getContext('2d', { willReadFrequently: true });
  ctx.drawImage(scan, 0, 0);
  const h = ctx.getImageData(0, 0, width, height).data;
  const normal = new OffscreenCanvas(width, height);
  const out = normal.getContext('2d');
  const image = out.createImageData(width, height);
  const data = image.data;
  const row = width * 4;
  for (let y = 0; y < height; ++y) {
    const above = y ? -row : h.length - row;
    const below = y + 1 < height ? row : row - h.length;
    for (let x = 0, i = row * y; x < width; ++x, i += 4) {
      const dx = (h[i + (x ? -4 : row-4)] - h[i + (x+1 < width ? 4 : 4-row)]) / 164;
      const dy = (h[i + above] - h[i + below]) / 164;
      const z = 127.5 / Math.sqrt(1 + dx*dx + dy*dy);
      data[i] = 127.5 + dx*z;
      data[i+1] = 127.5 + dy*z;
      data[i+2] = 127.5 + z;
      data[i+3] = 255;
    }
  }
  out.putImageData(image, 0, 0);
  return { normal, roughness, width: 560, height: 560 * height / width };
}

export function paperTint(rgb) {
  const canvas = new OffscreenCanvas(1, 1);
  const ctx = canvas.getContext('2d');
  ctx.fillStyle = 'rgb(' + rgb.join(',') + ')';
  ctx.fillRect(0, 0, 1, 1);
  return canvas;
}
