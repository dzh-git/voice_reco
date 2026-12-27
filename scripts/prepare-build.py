"""Build-time only: fetch official toolchain archives into .build-tools."""
import concurrent.futures
import hashlib
import json
from pathlib import Path
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]
DEST = ROOT / '.build-tools'
DEST.mkdir(exist_ok=True)

def fetch(url, name, sha=None):
    path = DEST / name
    if not path.exists():
        print('Fetching ' + name, flush=True)
        with urllib.request.urlopen(url, timeout=120) as src, path.with_suffix(path.suffix+'.part').open('wb') as out:
            while chunk := src.read(1024 * 1024):
                out.write(chunk)
        path.with_suffix(path.suffix+'.part').replace(path)
    if sha and hashlib.sha256(path.read_bytes()).hexdigest() != sha:
        raise RuntimeError('SHA256 mismatch: ' + name)
    print('Ready ' + name, flush=True)
    return path

if __name__ == '__main__':
    jobs = [
        ('https://go.dev/dl/go1.26.10.windows-amd64.zip', 'go.zip', '7ecd2d7260e82c59bcbd7f1077a07cee2dea607295b858df67195a1e4e09629b'),
        ('https://github.com/skeeto/w64devkit/releases/download/v2.11.0/w64devkit-x64-2.11.0.7z.exe', 'w64devkit.7z.exe', None),
        ('https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17.tar.bz2', 'sensevoice.tar.bz2', None),
        ('https://github.com/k2-fsa/sherpa-onnx/releases/download/v1.12.24/sherpa-onnx-v1.12.24-cuda-12.x-cudnn-9.x-win-x64-cuda.tar.bz2', 'sherpa-cuda.tar.bz2', None),
        ('https://raw.githubusercontent.com/microsoft/onnxruntime/v1.23.1/LICENSE', 'onnxruntime-LICENSE.txt', None),
    ]
    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
        for result in pool.map(lambda args: fetch(*args), jobs):
            pass
    if not (DEST / 'go' / 'bin' / 'go.exe').exists():
        with zipfile.ZipFile(DEST / 'go.zip') as archive:
            archive.extractall(DEST)
    print('Build archives downloaded; Go extracted.', flush=True)
