import { test } from 'node:test';
import assert from 'node:assert/strict';
import { normalizeBase, statusView, canChange, qrUrl, DEFAULT_MOCK_URL } from '../dashboard/js/simulator.js';

test('normalizeBase keeps an http(s) origin and drops trailing slashes', () => {
  assert.equal(normalizeBase(' http://127.0.0.1:8090/ '), 'http://127.0.0.1:8090');
  assert.equal(normalizeBase('https://mock.local///'), 'https://mock.local');
});

test('normalizeBase rejects anything that is not http(s)', () => {
  assert.throws(() => normalizeBase(''), /http/);
  assert.throws(() => normalizeBase('localhost:8090'), /http/);
  assert.throws(() => normalizeBase('javascript:alert(1)'), /http/);
});

test('default mock URL is the local mock port', () => {
  assert.equal(DEFAULT_MOCK_URL, 'http://127.0.0.1:8090');
});

test('statusView maps DOKU codes to labels and badge classes', () => {
  assert.deepEqual(statusView('00'), { label: 'SUCCESS', cls: 'good' });
  assert.deepEqual(statusView('03'), { label: 'PENDING', cls: 'warning' });
  assert.deepEqual(statusView('06'), { label: 'FAILED', cls: 'critical' });
  assert.deepEqual(statusView('99'), { label: '99', cls: 'muted' });
});

test('only a pending QR can be paid or failed', () => {
  assert.equal(canChange('03'), true);
  assert.equal(canChange('00'), false);
  assert.equal(canChange('05'), false);
});

test('qrUrl encodes the partner reference into the QR path', () => {
  assert.equal(qrUrl('http://127.0.0.1:8090', 'TX 1/2'), 'http://127.0.0.1:8090/__mock/qris/TX%201%2F2/qr.png');
});
