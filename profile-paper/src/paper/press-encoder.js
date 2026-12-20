// Optional cache. Lifetimes are bounded by the parent paper worker, with
// the same pending pixel budget as the inline encoder.
let encoder;
const jobs = new Map();

function disable() {
  encoder?.terminate();
  encoder = null;
  for (const resolve of jobs.values()) resolve();
  jobs.clear();
}

export async function encodePrint(source, id) {
  if (encoder === undefined) {
    try {
      encoder = new Worker(PRESS_ENCODER_FILE);
      encoder.onmessage = ({ data }) => {
        jobs.get(data.id)?.(data.blob);
        jobs.delete(data.id);
      };
      encoder.onerror = event => {
        event.preventDefault();
        disable();
      };
      encoder.onmessageerror = disable;
    } catch {
      disable();
    }
  }
  const bitmap = await createImageBitmap(source);
  if (!encoder) {
    const copy = new OffscreenCanvas(bitmap.width, bitmap.height);
    copy.getContext('bitmaprenderer').transferFromImageBitmap(bitmap);
    return copy.convertToBlob({ type: 'image/png' });
  }
  return new Promise(resolve => {
    try {
      jobs.set(id, resolve);
      encoder.postMessage({ id, bitmap }, [bitmap]);
    } catch {
      bitmap.close();
      disable();
    }
  });
}
