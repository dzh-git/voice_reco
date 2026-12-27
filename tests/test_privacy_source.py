"""Defense-in-depth source checks; runtime behavior is tested with Go too."""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[1]

class PrivacySourceTests(unittest.TestCase):
    def test_no_application_network_implementations(self):
        for project in ('VoiceSnapGo', 'VoiceSnapWin7'):
            for path in (ROOT / project).rglob('*.go'):
                if path.name.endswith('_test.go'):
                    continue
                source = path.read_text(encoding='utf-8')
                self.assertNotRegex(source, r'"net(?:/http)?"|http\.(?:Get|Client)|ShellExecuteW|url\.dll,FileProtocolHandler', str(path))

    def test_no_recognition_logging_or_legacy_history_writes(self):
        for project in ('VoiceSnapGo', 'VoiceSnapWin7'):
            source = (ROOT / project / 'app.go').read_text(encoding='utf-8')
            self.assertNotRegex(source, r'logger\.\w+\("Recognized:|\.history\.Add\(', project)
            history = (ROOT / project / 'internal/history/history.go').read_text(encoding='utf-8')
            self.assertNotRegex(history, r'os\.(?:WriteFile|ReadFile|Create|OpenFile)|json\.(?:Marshal|Unmarshal)', project)

    def test_windows_input_has_no_clipboard_path(self):
        for project in ('VoiceSnapGo', 'VoiceSnapWin7'):
            source = (ROOT / project / 'internal/input/paste_windows.go').read_text(encoding='utf-8')
            self.assertNotRegex(source, r'(?:Open|Get|Set|Empty)Clipboard|GlobalAlloc|vkV\b', project)

if __name__ == '__main__':
    unittest.main()
