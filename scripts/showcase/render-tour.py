#!/usr/bin/env python3
"""Encode stationary 1080p frames and an original music-only soundtrack."""
import concurrent.futures
import json
from pathlib import Path
import subprocess
import sys

root = Path(__file__).resolve().parents[2]
work = root / 'dist/showcase-film'
scenes = json.loads((work / 'scenes.json').read_text())
duration = sum(scene['duration'] for scene in scenes)
music = work / 'background-music.wav'
subprocess.run([sys.executable, str(root / 'scripts/showcase/music.py'), str(music), '--duration', str(duration)], check=True)

def encode(item):
    index, scene = item
    filters = 'format=yuv420p'
    # No image transforms, cursor effects, or moving transitions between UI shots.
    if index == 0:
        filters += ',fade=t=in:st=0:d=0.5'
    if index == len(scenes) - 1:
        filters += f",fade=t=out:st={scene['duration']-0.7}:d=0.7"
    subprocess.run(['ffmpeg', '-hide_banner', '-loglevel', 'error', '-y', '-loop', '1', '-framerate', '24',
                    '-i', str(work / f'scene-{index}.png'), '-t', str(scene['duration']), '-vf', filters,
                    '-c:v', 'libx264', '-threads', '3', '-preset', 'veryfast', '-tune', 'stillimage', '-crf', '17',
                    '-an', str(work / f'segment-{index}.mp4')], check=True)
    print(f'Encoded shot {index+1}/{len(scenes)}', flush=True)

with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
    list(pool.map(encode, enumerate(scenes)))
(work / 'segments.txt').write_text(''.join(f"file 'segment-{index}.mp4'\n" for index in range(len(scenes))))
subprocess.run(['ffmpeg', '-hide_banner', '-loglevel', 'error', '-y', '-f', 'concat', '-safe', '0',
                '-i', str(work / 'segments.txt'), '-i', str(music), '-map', '0:v:0', '-map', '1:a:0',
                '-t', str(duration), '-c:v', 'copy', '-af', 'loudnorm=I=-23:TP=-2:LRA=7', '-c:a', 'aac', '-b:a', '192k',
                '-movflags', '+faststart', str(root / 'docs/assets/silo-bins-showcase.mp4')], check=True)
print(f'Rendered {duration}s, 1920×1080, 24 fps; instrumental background music only.')
