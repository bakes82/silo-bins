#!/usr/bin/env python3
"""Original instrumental background bed. No speech, clicks, noise, or UI effects."""
import argparse
import math
import wave
from pathlib import Path
import numpy as np

parser = argparse.ArgumentParser()
parser.add_argument('output', type=Path)
parser.add_argument('--duration', type=float, required=True)
args = parser.parse_args()
rate = 44100
count = round(args.duration * rate)
mix = np.zeros((count, 2), dtype=np.float32)
beat = 60 / 84
bar = beat * 4
chords = [(48, 55, 59, 64, 67), (45, 52, 55, 59, 64), (41, 48, 52, 57, 60), (43, 50, 55, 57, 62)]

def add_note(start, duration, midi, gain, pan=0, pad=False):
    lo = max(0, round(start * rate))
    hi = min(count, round((start + duration) * rate))
    if hi <= lo:
        return
    t = np.arange(hi - lo, dtype=np.float32) / rate
    frequency = 440 * 2 ** ((midi - 69) / 12)
    attack = 0.9 if pad else 0.07
    release = 1.2 if pad else 0.7
    envelope = np.minimum(t / attack, 1) * np.minimum((duration - t) / release, 1)
    envelope = np.maximum(envelope, 0) ** 1.3
    if not pad:
        envelope *= np.exp(-t * 1.1)
    for channel, detune in enumerate((0.999, 1.001)):
        tone = np.sin(2 * np.pi * frequency * detune * t)
        tone += (0.08 if pad else 0.22) * np.sin(4 * np.pi * frequency * detune * t) * np.exp(-t * 0.6)
        channel_gain = math.sqrt((1 + (pan if channel else -pan)) / 2)
        mix[lo:hi, channel] += gain * channel_gain * envelope * tone

for index in range(math.ceil(args.duration / (bar * 2))):
    start = index * bar * 2
    chord = chords[index % len(chords)]
    for voice, note in enumerate(chord):
        add_note(start, bar * 2 + 1.1, note, 0.035, (voice - 2) * 0.18, pad=True)
    add_note(start, bar * 2, chord[0] - 12, 0.05, pad=True)
    # A quiet, regular melodic phrase; timing is musical, never tied to UI actions.
    for step, degree in enumerate((2, 3, 4, 3, 1, 2, 4, 2)):
        add_note(start + beat * step, 2.4, chord[degree] + 12, 0.035 if step % 2 == 0 else 0.023, math.sin(step) * 0.3)

for seconds, gain in ((0.36, 0.16), (0.73, 0.08)):
    delay = round(seconds * rate)
    mix[delay:] += mix[:-delay, ::-1].copy() * gain
fade = np.minimum(np.arange(count) / (rate * 3), 1) * np.minimum((count - 1 - np.arange(count)) / (rate * 5), 1)
mix *= fade[:, None]
peak = float(np.max(np.abs(mix)))
mix *= min(1, 0.35 / max(peak, 0.0001))
args.output.parent.mkdir(parents=True, exist_ok=True)
with wave.open(str(args.output), 'wb') as wav:
    wav.setnchannels(2)
    wav.setsampwidth(2)
    wav.setframerate(rate)
    wav.writeframes((mix * 32767).astype('<i2').tobytes())
print(f'Original music only: {args.duration:g}s stereo, peak {20 * math.log10(float(np.max(np.abs(mix)))):.1f} dBFS')
