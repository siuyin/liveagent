// Convert Float32 audio samples (range [-1, 1]) to Int16 PCM16.
// Values outside [-1, 1] are clamped before scaling.
export function float32ToInt16(samples) {
  const out = new Int16Array(samples.length);
  for (let i = 0; i < samples.length; i++) {
    const clamped = Math.max(-1, Math.min(1, samples[i]));
    out[i] = clamped < 0 ? clamped * 0x8000 : clamped * 0x7fff;
  }
  return out;
}
