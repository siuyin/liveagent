import { test } from 'node:test';
import assert from 'node:assert/strict';
import { float32ToInt16 } from './pcm-convert.js';

test('float32ToInt16 converts silence to zeros', () => {
  const out = float32ToInt16(new Float32Array([0, 0, 0]));
  assert.deepEqual([...out], [0, 0, 0]);
});

test('float32ToInt16 maps 1.0 to max int16', () => {
  const out = float32ToInt16(new Float32Array([1]));
  assert.equal(out[0], 0x7fff);
});

test('float32ToInt16 maps -1.0 to min int16', () => {
  const out = float32ToInt16(new Float32Array([-1]));
  assert.equal(out[0], -0x8000);
});

test('float32ToInt16 clamps values above 1.0', () => {
  const out = float32ToInt16(new Float32Array([1.5, 2, 10]));
  for (let i = 0; i < out.length; i++) {
    assert.equal(out[i], 0x7fff);
  }
});

test('float32ToInt16 clamps values below -1.0', () => {
  const out = float32ToInt16(new Float32Array([-1.5, -2, -10]));
  for (let i = 0; i < out.length; i++) {
    assert.equal(out[i], -0x8000);
  }
});

test('float32ToInt16 handles empty input', () => {
  const out = float32ToInt16(new Float32Array(0));
  assert.equal(out.length, 0);
});

test('float32ToInt16 preserves sign and approximate magnitude', () => {
  const samples = new Float32Array([0.5, -0.5, 0.25, -0.25, 0, 1, -1]);
  const out = float32ToInt16(samples);
  // Int16Array assignment truncates toward zero, so 0.5*0x7fff=16383.5 -> 16383
  assert.equal(out[0], Math.trunc(0.5 * 0x7fff));
  assert.equal(out[1], Math.trunc(-0.5 * 0x8000));
  assert.equal(out[2], Math.trunc(0.25 * 0x7fff));
  assert.equal(out[3], Math.trunc(-0.25 * 0x8000));
  assert.equal(out[4], 0);
  assert.equal(out[5], 0x7fff);
  assert.equal(out[6], -0x8000);
});
