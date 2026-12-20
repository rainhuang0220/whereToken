import test from 'node:test';
import assert from 'node:assert/strict';
import { PressSheet } from '../src/scene/press-sheet.js';
import { restoreCreases, storeCreases } from '../src/scene/crease-memory.js';

const sheet = (width = 14.4, height = 16.35) => new PressSheet({ width, height });
const near = (a, b, tolerance = 1e-5) => assert.ok(Math.abs(a - b) < tolerance, `${a} != ${b}`);
const move = (paper, dx, dy, time = 200) => paper.dragDelta(.0085 * dx, .0085 * dy, time);
function settle(paper, expected) {
  paper.release();
  let commits = 0;
  for (let i = 0; i < 14 && paper.phase === 'settling'; i++) commits += Number(paper.step());
  assert.equal(paper.phase, expected);
  return commits;
}

test('the grabbed point follows a diagonal pull on its first frame at all four corners', () => {
  for (const sx of [-1, 1]) for (const sy of [-1, 1]) {
    const p = sheet();
    const x = sx * (p.width / 2 - .12), y = sy * (p.height / 2 - .13);
    assert.ok(p.grabUV(.5 + x / p.width, .5 + y / p.height, 0));
    for (const [dx, dy] of [[14, 11], [115, 90], [140, 115], [370, 305]]) {
      move(p, -sx * dx, -sy * dy, dx);
      p.step(1 / 120);
      const now = p.mapVertex(x, y);
      near(now.x, x - sx * dx / 100);
      near(now.y, y - sy * dy / 100);
      near(p.target, p.theta);
    }
  }
});

test('the bend conserves material length, curls back at the tip and keeps one continuous UV sheet', () => {
  const p = sheet();
  p.grabUV(.99, .99, 0);
  move(p, -370, -305);
  p.step();
  const { nx, ny } = p.hinge;
  const { position, normal, uv } = p.renderGeometry.attributes;
  const index = p.renderGeometry.index;
  let area = 0, maxTurn = 0, endTurn = 0;
  for (let i = 0; i < p.renderGeometry.drawRange.count; i += 3) {
    const a = index.getX(i), b = index.getX(i + 1), c = index.getX(i + 2);
    area += (uv.getX(b) - uv.getX(a)) * (uv.getY(c) - uv.getY(a))
      - (uv.getY(b) - uv.getY(a)) * (uv.getX(c) - uv.getX(a));
    for (const [j, k] of [[a, b], [b, c], [c, a]]) {
      const before = Math.hypot((uv.getX(j) - uv.getX(k)) * p.width, (uv.getY(j) - uv.getY(k)) * p.height);
      const after = Math.hypot(position.getX(j) - position.getX(k),
        position.getY(j) - position.getY(k), position.getZ(j) - position.getZ(k));
      near(after, before);
    }
  }
  near(area / 2, 1);
  for (let j = 0; j < p.activeVertices; j++) {
    const x = normal.getX(j), y = normal.getY(j), z = normal.getZ(j);
    near(Math.hypot(x, y, z), 1);
    near(x * ny - y * nx, 0);
    assert.ok(position.getZ(j) >= .0119);
    maxTurn = Math.max(maxTurn, Math.acos(z));
    if (uv.getX(j) === 1 && uv.getY(j) === 1) endTurn = Math.acos(z);
  }
  assert.ok(maxTurn > 3 && endTurn > 2.4 && endTurn < maxTurn - .3);
});

test('short pulls recover and a completed fold commits only when reopened on its original crease', () => {
  const p = sheet();
  p.grabUV(.99, .99, 0);
  move(p, -140, -115, 50);
  p.step();
  assert.ok(p.theta > 1 && p.theta < 2.06);
  assert.equal(settle(p, 'resting'), 0);
  assert.equal(p.memories.length, 0);
  assert.equal(p.restingGeometry.attributes.position.count, 4);
  p.grabUV(.99, .99, 0);
  move(p, -370, -305);
  p.step();
  const hinge = p.hinge;
  assert.equal(settle(p, 'latched'), 0);
  assert.equal(p.memories.length, 0);
  const preview = p.pendingCrease;
  const saved = storeCreases(preview, p.memories, null);
  const { start, end } = hinge;
  const cx = (start.x + end.x) / 2, cy = (start.y + end.y) / 2;
  assert.equal(p.residualHeight(cx, cy), 0);
  assert.ok(preview.residualHeight(cx, cy) < -.005);
  assert.ok(p.grabUV(1, 1, 500));
  move(p, 260, 190, 800);
  p.step();
  assert.ok(p.theta < 100 * Math.PI / 180);
  assert.equal(p.hinge, hinge);
  assert.equal(p.memories.length, 0);
  assert.equal(settle(p, 'resting'), 1);
  assert.equal(p.pendingCrease, null);
  assert.equal(p.memories, preview.memories);
  assert.equal(p.memories.length, 1);
  assert.equal(p.step(), false);
  const taller = sheet(14.4, 30);
  restoreCreases(saved, taller);
  assert.equal(taller.restingGeometry.attributes.position.count, 4);
  near(taller.residualHeight(cx, cy + (taller.height - p.height) / 2), p.residualHeight(cx, cy));
});

test('an edge pull rolls across the full page and folds in half on either side', () => {
  for (const sx of [-1, 1]) for (const width of [8, 14.4, 25.6]) {
    const p = sheet(width, 67);
    const u = sx === 1 ? .998 : .002;
    for (const fraction of [.59, .61, 1]) {
      assert.ok(p.grabUV(u, .45, 0));
      move(p, -sx * width * 100 * fraction, 27);
      p.step();
      assert.ok(p.activeVertices < 200);
      near(p.hinge.length, p.height);
      near(p.hinge.ny, 0);
      if (fraction === 1) {
        near(p.hinge.depth, width / 2);
        near(p.bentArea, .5);
      } else {
        const x = (u - .5) * width;
        near(p.mapVertex(x, 0).x, x - sx * width * fraction);
      }
      const previous = p.memories.length;
      assert.equal(settle(p, fraction < .6 ? 'resting' : 'latched'), 0);
      assert.equal(p.memories.length, previous);
      if (p.phase === 'latched') {
        const x = (u - .5) * width;
        const start = p.mapVertex(x, 0).x;
        assert.ok(p.grabUV(u, .5, 500));
        for (let i = 1; i <= 6; i++) {
          const delta = (x - start) * i / 10;
          move(p, delta * 100, 0, 500 + i * 30);
          p.step();
          near(p.mapVertex(x, 0).x, start + delta, .002);
        }
        move(p, sx * width * 66, 0, 800);
        p.step();
        assert.equal(settle(p, 'resting'), 1);
        assert.equal(p.memories.length, previous + 1);
      }
      assert.equal(p.restingGeometry.attributes.position.count, 4);
    }
  }
});

test('reversing the drag before the next animation tick cannot latch a stale turn', () => {
  const p = sheet();
  p.grabUV(.99, .99, 0);
  move(p, -370, -305);
  p.step();
  move(p, 0, 0, 220);
  settle(p, 'resting');
  assert.equal(p.renderGeometry, p.restingGeometry);
  assert.equal(p.memories.length, 0);
});

test('a fast partial flick, an interrupted latch and a cancelled return leave no record', () => {
  const p = sheet();
  p.grabUV(.99, .99, 0);
  move(p, -185, -150, 16);
  p.step();
  assert.ok(p.theta > 2.06 && p.speedFiltered > 3);
  assert.equal(settle(p, 'resting'), 0);
  p.grabUV(.99, .99, 0);
  move(p, -226, -226);
  p.release();
  p.step(1 / 120);
  assert.equal(p.transition, 'latch');
  assert.equal(p.phase, 'settling');
  assert.equal(p.pendingCrease, null);
  assert.equal(p.reset({ unfold: true }), false);
  p.grabUV(.99, .99, 0);
  move(p, -370, -305);
  settle(p, 'latched');
  p.grabUV(1, 1, 500);
  move(p, 260, 190, 800);
  p.release();
  assert.equal(p.step(), false);
  assert.equal(p.transition, 'recover');
  assert.equal(p.phase, 'settling');
  assert.equal(p.reset(), false);
  assert.equal(p.pendingCrease, null);
  assert.equal(p.memories.length, 0);
});

test('an incomplete reopen reuses the pending crease until an explicit unfold commits it once', () => {
  const p = sheet();
  p.grabUV(.99, .99, 0);
  move(p, -370, -305);
  settle(p, 'latched');
  const preview = p.pendingCrease;
  p.grabUV(1, 1, 500);
  move(p, 35, 30, 800);
  assert.equal(settle(p, 'latched'), 0);
  assert.equal(p.pendingCrease, preview);
  assert.equal(p.memories.length, 0);
  assert.equal(p.reset({ unfold: true }), true);
  assert.equal(p.reset({ unfold: true }), false);
  assert.equal(p.memories, preview.memories);
  assert.equal(p.memories.length, 1);
  assert.equal(p.memories[0].times, 1);
});

test('the last visible return frame hands off to the crease without a blank frame or spring tail', () => {
  for (const hz of [30, 60, 120]) {
    const p = sheet();
    p.grabUV(.99, .99, 0);
    move(p, -370, -305);
    settle(p, 'latched');
    p.grabUV(1, 1, 500);
    move(p, 260, 190, 800);
    p.step(1 / hz);
    p.release();
    let opacity = 1;
    for (let frame = 0; frame <= Math.ceil(.16 * hz); frame++) {
      const committed = p.step(1 / hz);
      if (committed) break;
      assert.ok(p.opacity > 0 && p.opacity <= opacity);
      assert.equal(p.memories.length, 0);
      opacity = p.opacity;
    }
    assert.equal(p.phase, 'resting');
    assert.equal(p.opacity, 0);
    assert.equal(p.memories.length, 1);
  }
});

test('a dozen distinct folds retain the first mark until deliberately cleared', () => {
  const p = sheet(24, 24);
  let first, saved;
  for (let i = 0; i < 12; i++) {
    p.grabUV(.99, .99, 0);
    move(p, -340 - i * 45, -340 - i * 45);
    settle(p, 'latched');
    saved = storeCreases(p.pendingCrease, p.memories, saved);
    assert.equal(p.reset({ unfold: true }), true);
    first ??= p.memories[0];
    assert.equal(p.memories[0], first);
    assert.equal(p.memories.length, i + 1);
  }
  const resized = sheet(20, 22);
  restoreCreases(saved, resized);
  assert.equal(resized.memories.length, 12);
  assert.equal(resized.memories[0].record, first.record);
  p.reset({ clearMemories: true });
  assert.equal(p.memories.length, 0);
});
