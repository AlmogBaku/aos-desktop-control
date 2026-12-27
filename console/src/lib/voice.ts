// The person's voice while they record, in pieces that end at a pause. Each piece is a whole audio
// file, small enough for one tool call.

const MIN_MS = 12_000;
const MAX_MS = 28_000;
const PAUSE_MS = 500;
const QUIET = 0.012; // of full volume
const LOOK_MS = 100;

const TYPES = ["audio/webm", "audio/mp4", "audio/ogg"];

export interface Voice {
  /** Resolves when the last piece has been sent. */
  stop(): Promise<void>;
}

/**
 * Listens until stop. send gets each piece and when it began, in milliseconds from the call.
 * It throws when the person or the browser refuses the microphone.
 */
export async function listen(send: (at: number, mime: string, audio: string) => Promise<unknown>): Promise<Voice> {
  const stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true } });
  const type = TYPES.find((t) => MediaRecorder.isTypeSupported(t));
  if (!type) {
    stream.getTracks().forEach((t) => t.stop());
    throw new Error("no audio format");
  }
  const began = Date.now();
  const sent: Promise<unknown>[] = [];
  const sound = new AudioContext();
  const meter = sound.createAnalyser();
  sound.createMediaStreamSource(stream).connect(meter);
  const wave = new Float32Array(meter.fftSize);

  let recorder: MediaRecorder;
  let since = 0;
  let spoke = false;
  let quiet = 0;
  const next = () => {
    recorder = new MediaRecorder(stream, { mimeType: type, audioBitsPerSecond: 32_000 });
    [since, spoke, quiet] = [Date.now(), false, 0];
    recorder.start();
  };
  const cut = () =>
    new Promise<void>((done) => {
      const [at, worth] = [since - began, spoke]; // silence is not worth sending
      recorder.ondataavailable = (e) => {
        if (worth) sent.push(base64(e.data).then((audio) => send(at, type, audio)).catch(() => {}));
      };
      recorder.onstop = () => done();
      recorder.stop();
    });
  next();
  const look = setInterval(() => {
    meter.getFloatTimeDomainData(wave);
    const loud = Math.sqrt(wave.reduce((sum, v) => sum + v * v, 0) / wave.length) > QUIET;
    if (loud) spoke = true;
    quiet = loud ? 0 : quiet + LOOK_MS;
    const long = Date.now() - since;
    if (long > MAX_MS || (long > MIN_MS && quiet >= PAUSE_MS)) {
      void cut();
      next();
    }
  }, LOOK_MS);

  return {
    stop: async () => {
      clearInterval(look);
      await cut();
      stream.getTracks().forEach((t) => t.stop());
      void sound.close();
      await Promise.all(sent);
    },
  };
}

function base64(b: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).split(",")[1] ?? "");
    r.onerror = () => reject(r.error);
    r.readAsDataURL(b);
  });
}
