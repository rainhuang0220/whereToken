import { Box3, Sphere } from 'three';
import { PaperFoldSheet } from './paper-foldsheet.js';
import { clipHinge, creaseAnchor, CSS_PIXELS_PER_UNIT } from './crease-memory.js';

const clamp = (x, lo, hi) => Math.max(lo, Math.min(x, hi));
const smooth = x => x * x * (3 - 2 * x);
const BASE_Z = .012;
// The controller sends .0085 per CSS pixel. The camera uses .01.
const DRAG_GAIN = .85;
const BEND_STEPS = 24;
const CURL_STEPS = 14;

// A smooth turn through the hinge, then a reverse turn near the unrestrained
// edge of the flap. The newspaper rolls broadly until pressed nearly shut.
function shape(angle, reach, edge) {
  const close = smooth(clamp((angle - 1.6) / 1.54, 0, 1));
  const half = Math.min(.60 * reach, (.66 - .57 * close) * (edge ? 1.55 : 1));
  const length = Math.min(.90 * (reach - half), edge ? 1.8 : 1.15);
  const curl = .47 * Math.min(1, angle / 1.8);
  return { half, length, curl };
}

// Each material interval ds advances by (cos(phi),sin(phi))*ds. Its
// shortening in the orthographic view is ds*(1-cos(phi)). Use the very
// same quadrature for picking the hinge and building the projected mesh.
function turn(length, from, to, steps, emit, limit = length) {
  const step = length / steps;
  let shortening = 0;
  for (let i = 1; i <= steps; i++) {
    const ds = Math.min(step, limit - (i - 1) * step);
    if (ds <= 0) break;
    const phi = from + (to - from) * smooth((i - .5) / steps);
    const dx = ds * (1 - Math.cos(phi));
    shortening += dx;
    if (emit) emit(ds, dx, ds * Math.sin(phi), from + (to - from) * smooth(i / steps));
  }
  return shortening;
}

// Trace either the whole profile into a mesh or just the distance lost
// along the normal up to a point grabbed on an already folded sheet.
function trace(hinge, angle, q, emit) {
  const { reach, inset, depth, kind } = hinge;
  const { half, length, curl } = shape(angle, reach, kind === 'edge');
  const free = Math.max(0, depth - inset - half);
  const straight = Math.max(0, free - length);
  let loss = turn(2 * half, 0, angle, BEND_STEPS, emit, q + half);
  loss += turn(straight, angle, angle, 1, emit, q - half);
  loss += turn(Math.min(length, free), angle, angle - curl, CURL_STEPS, emit, q - half - straight);
  return loss + Math.max(0, q - half - free) * (1 - Math.cos(free ? angle - curl : angle));
}

export class PressSheet extends PaperFoldSheet {
  constructor(options) {
    super(options);
    this.creaseLimit = Infinity;
  }

  // An explicit unfold (including Escape) confirms a fully closed fold.
  // Cancellation, layout invalidation and constructor resets discard it.
  reset({ unfold = false, clearMemories = false } = {}) {
    const commit = unfold && !clearMemories && !!this.pendingCrease;
    if (commit) this.memories = this.pendingCrease.memories;
    this.pendingCrease = null;
    super.reset({ clearMemories });
    return commit;
  }

  // The worker evaluates inherited restVertex() only on visible crease
  // patches. Recording a scar should leave the backing plane at four points.
  refreshRestingGeometry() {
    if (this.restingGeometry.attributes.position.getZ(0) === 0)
      this.restingGeometry.translate(0, 0, BASE_Z);
  }

  computeHinge(grab, dx, dy) {
    const { sx, sy, x, y, u, v } = grab;
    const edge = grab.type !== 'corner';
    const across = sx ? this.width : this.height;
    let nx = sx, ny = sy;
    if (!edge) {
      // A nearly horizontal corner pull must still produce a dog-ear.
      const ix = Math.max(0, -sx * dx), iy = Math.max(0, -sy * dy);
      const bias = Math.max(.001, .16 * Math.hypot(ix, iy));
      const a = Math.max(ix, bias), b = Math.max(iy, bias);
      const norm = Math.hypot(a, b);
      nx *= a / norm;
      ny *= b / norm;
    }
    const travel = Math.max(0, -(dx * nx + dy * ny) / DRAG_GAIN);
    if (!travel) return super.computeHinge(grab, 0, 0);
    const angle = Math.min(this.maxFoldAngle, edge
      ? this.maxFoldAngle * Math.cbrt(travel / across)
      : 1.385 * Math.sqrt(travel) + .09 * travel);
    const loss = 1 - Math.cos(angle);
    if (loss < 1e-8) return super.computeHinge(grab, 0, 0);
    const reach = travel / loss;
    const { half, length, curl } = shape(angle, reach, edge);
    const bend = turn(2 * half, 0, angle, BEND_STEPS);
    const tip = turn(length, angle, angle - curl, CURL_STEPS);
    const straight = Math.max(0, (travel - bend - tip) / loss);
    // Follow the grabbed fibre, even when the pointer starts inside the rim.
    const inset = (x - (u - .5) * this.width) * nx + (y - (v - .5) * this.height) * ny;
    const span = Math.abs(nx) * this.width + Math.abs(ny) * this.height;
    const depth = Math.min(span / 2, inset + half + straight + length);
    const origin = { x, y };
    const cut = clipHinge(this.rectangle, nx, ny, depth, origin);
    const anchor = creaseAnchor(origin, this.width, this.height, sx, sy);
    return { ...cut, origin, anchor, nx, ny, depth, kind: edge ? 'edge' : 'corner',
      fullSpan: true, span: cut.length, alongShift: 0, angle, reach, inset };
  }

  grabUV(u, v, now) {
    if (!super.grabUV(u, v, now)) return false;
    this.pull = 0;
    if (this.dragReferenceAngle > 0) {
      const x = (u - .5) * this.width, y = (v - .5) * this.height;
      this.reopenQ = this.q({ x, y });
      this.reopenDistance = trace(this.hinge, this.dragReferenceAngle, this.reopenQ);
    } else {
      this.pendingCrease = null;
    }
    return true;
  }

  dragDelta(dx, dy, now) {
    const peak = this.peakTarget;
    if (!super.dragDelta(dx, dy, now)) return false;
    const { nx, ny, angle } = this.hinge;
    this.pull = -(dx * nx + dy * ny) / DRAG_GAIN;
    if (this.dragReferenceAngle > 0) {
      // Invert the actual curved profile at the grabbed fibre. The same
      // material crease stays fixed as its radius widens during opening.
      const distance = this.reopenDistance + this.pull;
      let lo = 0, hi = this.maxFoldAngle;
      for (let i = 0; i < 14 && distance > 0; i++) {
        const mid = (lo + hi) / 2;
        if (trace(this.hinge, mid, this.reopenQ) < distance) lo = mid;
        else hi = mid;
      }
      this.target = distance <= 0 ? 0 : (lo + hi) / 2;
    } else {
      this.target = angle ?? 0;
    }
    this.peakTarget = Math.max(peak, this.target);
    return true;
  }

  // Project the remaining turn into CSS pixels, so a small dog-ear and a
  // half-sheet both hand over to native print at subpixel displacement.
  get opacity() {
    if (!this.hinge) return 0;
    const shift = this.hinge.depth * CSS_PIXELS_PER_UNIT * (1 - Math.cos(this.theta));
    return smooth(clamp((shift - .35) / 4, 0, 1));
  }

  // A true return value signals one new committed crease to the worker.
  step(dt = 1 / 60) {
    if (this.phase === 'dragging') {
      this.theta = this.target;
    } else if (this.phase === 'settling') {
      // Use a finite, distance-dependent release. A fully opened or closed
      // gesture finishes on the next frame, with no spring tail to wait for.
      const turn = this.target - this.lastReleaseAngle;
      const duration = .215 * Math.sqrt(Math.abs(turn) / Math.PI);
      this.elapsed += clamp(dt, 1 / 240, .1);
      if (this.elapsed >= duration) {
        if (this.transition === 'recover') return this.reset({ unfold: true });
        this.theta = this.target;
        this.phase = 'latched';
      } else {
        this.theta = this.lastReleaseAngle + turn * smooth(this.elapsed / duration);
        if (this.transition === 'recover' && !this.opacity) return this.reset({ unfold: true });
      }
    } else return false;
    this.peakAngle = Math.max(this.peakAngle, this.theta);
    this.drawFolded();
    if (this.phase === 'latched' && !this.pendingCrease) {
      // Precompute light against the future crease list while the flap
      // hides it. The worker can use the same restVertex and storage APIs.
      const preview = Object.create(this);
      preview.memories = this.memories.slice();
      preview.recordMemory(true);
      this.pendingCrease = preview;
    }
    return false;
  }

  release() {
    if (this.phase !== 'dragging') return;
    // A final event can arrive between frames. Use its constrained angle
    // instead of latching an earlier, deeper turn on the previous frame.
    this.lastReleaseAngle = this.theta = this.target;
    const across = this.fold.sx ? this.width : this.height;
    const deep = this.hinge.kind === 'corner' ? this.theta >= 2.70 : this.pull >= .6 * across;
    const latch = this.dragReferenceAngle > 0 ? this.theta > Math.PI / 2 : deep;
    this.transition = latch ? 'latch' : 'recover';
    this.phase = 'settling';
    this.velocity = this.elapsed = 0;
    this.target = latch ? this.maxFoldAngle : 0;
  }

  // Sample only across the bend. Extruding each sample along the tangent
  // of the crease makes a developable surface with a constant vertex budget.
  section() {
    const { reach, depth, kind } = this.hinge;
    const { half } = shape(this.theta, reach, kind === 'edge');
    this.bandWidth = 2 * half;
    const strip = [{ q: -half, shift: 0, z: BASE_Z, angle: 0 }];
    const extend = (ds, dx, dz, angle) => {
      const p = strip.at(-1);
      strip.push({ q: p.q + ds, shift: p.shift - dx, z: p.z + dz, angle });
    };
    trace(this.hinge, this.theta, depth, extend);
    return strip;
  }

  mapVertex(x, y) {
    if (!this.hinge || this.theta < 1e-6) return { x, y, z: BASE_Z, normalAngle: 0 };
    const q = this.q({ x, y });
    const strip = this.strip;
    let lo = 0, hi = strip.length;
    while (lo + 1 < hi) {
      const i = (lo + hi) >> 1;
      if (strip[i].q <= q) lo = i;
      else hi = i;
    }
    const a = strip[lo], b = strip[hi];
    const t = b ? Math.max(0, (q - a.q) / (b.q - a.q)) : 0;
    const ds = q - a.q;
    const shift = a.shift + (b ? t * (b.shift - a.shift) : ds * (Math.cos(a.angle) - 1));
    const z = a.z + (b ? t * (b.z - a.z) : ds * Math.sin(a.angle));
    const normalAngle = b ? a.angle + t * (b.angle - a.angle) : a.angle;
    return { x: x + shift * this.hinge.nx, y: y + shift * this.hinge.ny, z, normalAngle };
  }

  drawFolded() {
    if (!this.hinge || this.theta < 1e-6) {
      this.activeVertices = this.bentArea = 0;
      this.renderGeometry = this.restingGeometry;
      return;
    }
    this.strip = this.section();
    const { nx, ny } = this.hinge;
    const geo = this.foldedGeometry;
    const { position, normal, uv } = geo.attributes;
    // The inherited attribute buffers reserve 7,000 vertices. Build picking
    // bounds only from the active strip and ignore unused data from old turns.
    geo.boundingBox ??= new Box3();
    geo.boundingSphere ??= new Sphere();
    geo.boundingBox.makeEmpty();
    let vertices = 0, count = 0;
    const append = polygon => {
      if (polygon.length < 3) return;
      const first = vertices;
      for (const { x, y } of polygon) {
        const p = this.mapVertex(x, y);
        const s = Math.sin(p.normalAngle);
        geo.boundingBox.expandByPoint(p);
        position.setXYZ(vertices, p.x, p.y, p.z);
        normal.setXYZ(vertices, -s * nx, -s * ny, Math.cos(p.normalAngle));
        uv.setXY(vertices, x / this.width + .5, y / this.height + .5);
        if (vertices >= first + 2) {
          this.indices[count++] = first;
          this.indices[count++] = vertices - 1;
          this.indices[count++] = vertices;
        }
        vertices++;
      }
    };
    this.fixedVertices = 0;
    let remainder = this.rectangle;
    for (const { q } of this.strip) {
      append(this.clip(remainder, q, false));
      if (!this.fixedVertices) {
        this.fixedVertices = vertices;
        this.fixedIndices = count;
      }
      remainder = this.clip(remainder, q, true);
    }
    append(remainder);
    const flap = this.clip(this.rectangle, 0, true);
    const area = flap.reduce((sum, a, i) => {
      const b = flap[(i + 1) % flap.length];
      return sum + a.x * b.y - a.y * b.x;
    }, 0);
    this.bentArea = Math.abs(area) / (2 * this.width * this.height);
    this.activeVertices = vertices;
    geo.setDrawRange(0, count);
    for (const attribute of [geo.index, ...Object.values(geo.attributes)]) {
      attribute.clearUpdateRanges();
      attribute.addUpdateRange(0, attribute === geo.index ? count : vertices * attribute.itemSize);
      attribute.needsUpdate = true;
    }
    geo.boundingBox.getBoundingSphere(geo.boundingSphere);
    this.renderGeometry = geo;
  }
}
