"""Publish one complete local export for VoiceSnap. Python 3.11+, no network."""
import argparse
from datetime import datetime
import json
import os
from pathlib import Path, PureWindowsPath
import re
import shutil
import tempfile
import wave


def validate(path, kind):
    if str(path).startswith(("\\\\", "//")) or not path.is_file() or path.is_symlink():
        raise ValueError("expected a local regular file")
    ext = path.suffix.lower()
    if kind == "transcript":
        if ext not in {".txt", ".vtt", ".srt"} or path.stat().st_size > 16 << 20:
            raise ValueError("expected a TXT, VTT or SRT up to 16 MiB")
        content = path.read_text(encoding="utf-8-sig")
        if not content.strip() or "\x00" in content or (ext != ".txt" and "-->" not in content):
            raise ValueError("empty or invalid transcript")
    else:
        if ext != ".wav":
            raise ValueError("convert to WAV first")
        with wave.open(str(path), "rb") as f:
            if f.getparams()[:3] != (1, 2, 16000) or not f.getnframes():
                raise ValueError("expected 16 kHz, mono PCM16 WAV")
    return kind + ext


def publish(inbox, meeting_id, started_at, tracks):
    """tracks is [(source, local_path, offset_ms)]. Reuse stable IDs across retries."""
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_-]{0,95}", meeting_id) or PureWindowsPath(meeting_id).is_reserved():
        raise ValueError("invalid meeting ID")
    if not re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)", started_at):
        raise ValueError("expected RFC3339 started_at with time zone")
    datetime.fromisoformat(started_at)
    kinds = sorted(kind for kind, _, _ in tracks)
    if kinds not in (["transcript"], ["mixed"], ["mic"], ["remote"], ["mic", "remote"]):
        raise ValueError("choose transcript, mixed WAV, or mic/remote WAV tracks")
    inbox = Path(inbox)
    if str(inbox).startswith(("\\\\", "//")):
        raise ValueError("inbox must be local")
    inbox.mkdir(parents=True, exist_ok=True)
    target = inbox / meeting_id
    if target.exists():
        raise FileExistsError("ID already published, existing meeting unchanged")
    manifest = {"version": 1, "id": meeting_id, "started_at": started_at, "tracks": []}
    with tempfile.TemporaryDirectory(dir=inbox) as tmp:
        # The scanner only looks one level deep. Publish all files in a single rename.
        folder = Path(tmp) / "complete"
        folder.mkdir()
        for kind, path, offset in tracks:
            if type(offset) is not int or not 0 <= offset <= 604800000:
                raise ValueError("offset_ms out of range")
            path = Path(path)
            name = validate(path, kind)
            if manifest["tracks"] and path.samefile(tracks[0][1]):
                raise ValueError("mic and remote must be different files")
            before = path.stat()
            shutil.copyfile(path, folder / name)
            after = path.stat()
            if (before.st_size, before.st_mtime_ns) != (after.st_size, after.st_mtime_ns):
                raise ValueError("export still changing")
            manifest["tracks"].append({"source": kind, "path": name, "offset_ms": offset})
        (folder / "ready.json").write_text(json.dumps(manifest, indent=2), encoding="utf-8")
        folder.rename(target)
    return target / "ready.json"


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--id", required=True)
    p.add_argument("--started-at", required=True, help="2026-12-27T09:30:00+08:00")
    p.add_argument("--inbox", type=Path, help="override the local inbox for tests")
    for kind in ("transcript", "mixed", "mic", "remote"):
        p.add_argument("--" + kind, type=Path)
    for kind in ("mic", "remote"):
        p.add_argument("--" + kind + "-offset-ms", type=int, default=0)
    args = p.parse_args()
    tracks = [(kind, getattr(args, kind), getattr(args, kind + "_offset_ms", 0))
              for kind in ("transcript", "mixed", "mic", "remote") if getattr(args, kind)]
    inbox = args.inbox or Path(os.environ["LOCALAPPDATA"]) / "VoiceSnap" / "MeetingInbox"
    try:
        publish(inbox, args.id, args.started_at, tracks)
    except (ValueError, wave.Error, EOFError, OSError) as exc:
        p.error(str(exc) if isinstance(exc, (ValueError, FileExistsError)) else type(exc).__name__)
    print("Published ready.json")


if __name__ == "__main__":
    main()
