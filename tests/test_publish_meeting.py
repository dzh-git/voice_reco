import json
from pathlib import Path
import tempfile
import unittest
import wave

from scripts.publish_meeting import publish

DEMO = Path(__file__).resolve().parents[1] / "examples/meeting/demo/meeting.vtt"
START = "2026-12-27T09:30:00+08:00"


class PublishTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.inbox = self.root / "inbox"

    def test_subtitles_and_retry(self):
        tracks = [("transcript", DEMO, 0)]
        path = publish(self.inbox, "demo", START, tracks)
        saved = path.read_bytes()
        manifest = json.loads(saved)
        self.assertEqual(manifest["started_at"], START)
        self.assertEqual((path.parent / manifest["tracks"][0]["path"]).read_bytes(), DEMO.read_bytes())
        with self.assertRaises(FileExistsError):
            publish(self.inbox, "demo", START, tracks)
        self.assertEqual(saved, path.read_bytes())

    def test_invalid_input_unpublished(self):
        for key, date, tracks in (
            ("../escape", START, [("transcript", DEMO, 0)]),
            ("CON", START, [("transcript", DEMO, 0)]),
            ("date", "2026-12-27", [("transcript", DEMO, 0)]),
            ("bad", START, [("mixed", DEMO, 0)]),
            ("negative", START, [("transcript", DEMO, -1)]),
            ("mix", START, [("transcript", DEMO, 0), ("mic", DEMO, 0)]),
        ):
            with self.assertRaises(ValueError):
                publish(self.inbox, key, date, tracks)
        self.assertFalse(list(self.root.rglob("ready.json")))

    def test_two_tracks_and_offset(self):
        mic, remote = self.root / "1.wav", self.root / "2.wav"
        for path in (mic, remote):
            with wave.open(str(path), "wb") as f:
                f.setparams((1, 2, 16000, 0, "NONE", "not compressed"))
                f.writeframes(bytes(3200))
        with self.assertRaises(ValueError):
            publish(self.inbox, "test", START, [("mic", mic, 0), ("remote", mic, 1)])
        path = publish(self.inbox, "test", START, [("mic", mic, 0), ("remote", remote, 280)])
        self.assertEqual(json.loads(path.read_bytes())["tracks"][1]["offset_ms"], 280)
        self.assertTrue(mic.exists() and remote.exists())
