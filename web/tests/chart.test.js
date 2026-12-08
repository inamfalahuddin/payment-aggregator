import { test } from 'node:test';
import assert from 'node:assert/strict';
import { niceUnit, layoutEndLabels } from '../dashboard/js/chart.js';

test('niceUnit rounds up to 1, 2 or 5 times a power of ten', () => {
  assert.equal(niceUnit(0), 0.25);
  assert.equal(niceUnit(0.7), 1);
  assert.equal(niceUnit(12.5), 20);
  assert.equal(niceUnit(113), 200);
  assert.equal(niceUnit(4), 5);
});

test('layoutEndLabels separates labels that would overlap', () => {
  const out = layoutEndLabels([{ name: 'a', y: 100 }, { name: 'b', y: 102 }, { name: 'c', y: 104 }], 12, 500);
  assert.equal(out[0].y, 100);
  assert.equal(out[1].y, 112);
  assert.equal(out[2].y, 124);
});

test('layoutEndLabels keeps the stack above the bottom of the plot', () => {
  const out = layoutEndLabels([{ name: 'a', y: 200 }, { name: 'b', y: 200 }, { name: 'c', y: 200 }], 12, 210);
  assert.ok(out.every((l) => l.y <= 210));
  assert.equal(out[2].y, 210);
  assert.equal(out[1].y, 198);
  assert.equal(out[0].y, 186);
});
