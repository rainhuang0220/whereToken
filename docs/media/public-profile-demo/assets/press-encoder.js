// OffscreenCanvas PNG compression can monopolize a worker for hundreds
// of milliseconds on a Retina page. Keep it off the animation worker.
self.onmessage = async ({ data: { id, bitmap } }) => {
  try {
    const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
    canvas.getContext('bitmaprenderer').transferFromImageBitmap(bitmap);
    const blob = await canvas.convertToBlob({ type: 'image/png' });
    self.postMessage({ id, blob });
  } catch {
    bitmap.close();
    self.postMessage({ id });
  }
};
