"""Extract the actual SFX EXE, verify its manifest, and run offline inference."""
import hashlib
import json
import os
from pathlib import Path
import struct
import subprocess
import uuid

ROOT = Path(__file__).resolve().parents[1]
PACKAGE = ROOT / 'dist/VoiceSnap-Offline-Portable-x64.exe'
VERIFY = ROOT / '.build-tools' / ('portable-check-' + uuid.uuid4().hex)

if __name__ == '__main__':
    with PACKAGE.open('rb') as stream:
        assert stream.read(2) == b'MZ', 'Package is not a Windows executable'
        stream.seek(0x3c)
        offset = struct.unpack('<I', stream.read(4))[0]
        stream.seek(offset)
        assert stream.read(4) == b'PE\x00\x00'
        # The stock 7-Zip GUI SFX is x86 even in its x64 distribution.
        # It runs on Windows x64; the extracted application must be AMD64.
        assert struct.unpack('<H', stream.read(2))[0] in (0x14c, 0x8664)
    expected = Path(str(PACKAGE) + '.sha256').read_text().split()[0]
    with PACKAGE.open('rb') as stream:
        assert hashlib.file_digest(stream, 'sha256').hexdigest() == expected
    startup = subprocess.STARTUPINFO()
    startup.dwFlags |= subprocess.STARTF_USESHOWWINDOW
    startup.wShowWindow = 0
    print('Running the self-extracting EXE into a fresh test folder...', flush=True)
    subprocess.run([str(PACKAGE), '-y', '-o' + str(VERIFY)], check=True,
                   startupinfo=startup, creationflags=subprocess.CREATE_NO_WINDOW,
                   timeout=240)
    app = VERIFY / 'VoiceSnap-Offline'
    with (app / 'voicesnap-offline.exe').open('rb') as stream:
        stream.seek(0x3c)
        offset = struct.unpack('<I', stream.read(4))[0]
        stream.seek(offset + 4)
        assert struct.unpack('<H', stream.read(2))[0] == 0x8664
    entries = (app / 'SHA256SUMS.txt').read_text(encoding='utf-8-sig').splitlines()
    for row in entries:
        expected, name = row.split('  ', 1)
        path = (app / name).resolve()
        assert path.is_relative_to(app.resolve()), 'Invalid manifest path'
        with path.open('rb') as stream:
            assert hashlib.file_digest(stream, 'sha256').hexdigest() == expected, name
    forbidden = {'config.json', 'history.json', 'app.log', 'errors.log', 'Pending', 'Background', 'Daily', 'capture.partial'}
    forbidden.update({'MeetingInbox', 'MeetingCapture', 'MeetingJobs', 'MeetingState',
                      'Meetings', 'BackgroundState', 'ready.json', 'company-local'})
    assert not any(p.suffix.lower() in {'.pcm', '.wav', '.srt', '.vtt', '.request'}
                   for p in app.rglob('*')), 'Meeting or pending data included in package'
    assert not any(path.name in forbidden for path in app.rglob('*'))
    assert not any(app.rglob('????-??-??.md')), 'Daily transcript included in package'
    wav = next((ROOT / '.build-tools/sensevoice').rglob('zh.wav'))
    env = os.environ.copy()
    env['VOICESNAP_PROVIDER'] = 'cpu'
    env['LOCALAPPDATA'] = str(VERIFY / 'test-user')
    env['PATH'] = os.environ.get('SystemRoot', r'C:\Windows') + r'\System32'
    result = subprocess.run([str(app / 'voicesnap-offline.exe'), '--self-test', str(wav)],
                            cwd=VERIFY, env=env, capture_output=True, check=True,
                            startupinfo=startup, creationflags=subprocess.CREATE_NO_WINDOW,
                            timeout=60)
    assert b'PASS: local recognition;' in result.stdout, 'Inference did not report success'
    assert not (VERIFY / 'test-user/VoiceSnap').exists(), 'Self-test wrote personal data'
    record = {
        'package': str(PACKAGE),
        'size_bytes': PACKAGE.stat().st_size,
        'verified_files': len(entries),
        'actual_sfx_extraction': 'PASS',
        'private_configuration_and_logs_excluded': 'PASS',
        'daily_transcripts_excluded_and_self_test_does_not_save': 'PASS',
        'relocated_offline_cpu_recognition': 'PASS',
        'verification_folder': str(VERIFY),
        'scope': 'Current PC, fresh folder, local WAV; another physical PC and NVIDIA GPU are not tested.',
    }
    (ROOT / 'dist/VoiceSnap-Offline-Portable-x64.verification.json').write_text(
        json.dumps(record, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps(record, ensure_ascii=False, indent=2))
