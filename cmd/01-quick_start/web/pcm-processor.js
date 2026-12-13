import { float32ToInt16 } from './pcm-convert.js';

class PCMProcessor extends AudioWorkletProcessor {
  process(inputs) {
    const channelData = inputs[0]?.[0];
    if (!channelData) {
      return true;
    }

    const pcm16 = float32ToInt16(channelData);
    this.port.postMessage(pcm16.buffer, [pcm16.buffer]);
    return true;
  }
}

registerProcessor('pcm-processor', PCMProcessor);
