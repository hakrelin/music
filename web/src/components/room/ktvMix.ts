// One WebRTC track per singer. The local file never leaves the device as a file.
export class KtvMix {
  readonly ctx = new AudioContext({ latencyHint: 'interactive' });
  readonly output = this.ctx.createMediaStreamDestination();
  readonly voice = this.ctx.createGain();
  readonly accompaniment = this.ctx.createGain();
  readonly wet = this.ctx.createGain();
  readonly monitor = this.ctx.createGain();
  readonly meter = this.ctx.createAnalyser();
  readonly audio = new Audio();
  private input?: MediaStream;
  private closed = false;

  constructor(url: string) {
    const ctx = this.ctx;
    const bus = ctx.createGain();
    const limiter = ctx.createDynamicsCompressor();
    limiter.threshold.value = -8;
    limiter.ratio.value = 6;
    bus.connect(limiter).connect(this.output);
    this.meter.fftSize = 512;
    this.voice.connect(this.meter);
    const vocal = ctx.createGain();
    this.voice.connect(vocal);
    this.monitor.gain.value = 0;
    vocal.connect(this.monitor).connect(ctx.destination);
    vocal.connect(bus);
    const reverb = ctx.createConvolver();
    const response = ctx.createBuffer(1, Math.floor(ctx.sampleRate * 1.4), ctx.sampleRate);
    const samples = response.getChannelData(0);
    for (let i = 0; i < samples.length; i++) {
      samples[i] = (Math.random() * 2 - 1) * (1 - i / samples.length) ** 3;
    }
    reverb.buffer = response;
    this.voice.connect(reverb).connect(this.wet).connect(vocal);
    if (url) {
      if (!url.startsWith('blob:')) this.audio.crossOrigin = 'anonymous';
      this.audio.src = url;
      ctx.createMediaElementSource(this.audio).connect(this.accompaniment);
      this.accompaniment.connect(bus);
      this.accompaniment.connect(ctx.destination);
    }
  }

  async open(onLost: () => void) {
    await this.ctx.resume();
    if (this.closed) return;
    const input = await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: false },
      video: false,
    });
    if (this.closed) {
      input.getTracks().forEach(t => t.stop());
      return;
    }
    this.input = input;
    input.getAudioTracks()[0].onended = onLost;
    this.ctx.createMediaStreamSource(input).connect(this.voice);
  }

  adjust(mic: number, music: number, reverb: number, listen: boolean, muted: boolean) {
    if (this.closed) return;
    this.input?.getAudioTracks().forEach(t => { t.enabled = !muted; });
    this.voice.gain.value = muted ? 0 : mic / 100;
    this.accompaniment.gain.value = music / 100;
    this.wet.gain.value = reverb / 100;
    this.monitor.gain.value = listen ? 0.7 : 0;
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    this.audio.onended = this.audio.onerror = null;
    this.audio.pause();
    this.audio.removeAttribute('src');
    this.audio.load();
    this.input?.getTracks().forEach(t => { t.onended = null; t.stop(); });
    this.output.stream.getTracks().forEach(t => t.stop());
    void this.ctx.close();
  }
}
