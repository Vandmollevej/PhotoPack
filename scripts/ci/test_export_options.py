import contextlib
import io
import os
import plistlib
import tempfile
import unittest

import export_options


class Build(unittest.TestCase):
    def test_the_options_for_a_testflight_upload(self):
        options = export_options.build("1A2B3C4D5E")
        self.assertEqual(
            options,
            {
                "method": "app-store-connect",
                "destination": "upload",
                "teamID": "1A2B3C4D5E",
                "signingStyle": "automatic",
                "uploadSymbols": True,
                "manageAppVersionAndBuildNumber": False,
            },
        )

    def test_a_team_id_must_be_ten_capital_letters_and_digits(self):
        for bad in ("", None, "ABC", "1A2B3C4D5E6", "1a2b3c4d5e", "1A2B3C4D5-", " 1A2B3C4D5", "1A2B3C4D5\n"):
            with self.assertRaises(ValueError, msg=repr(bad)):
                export_options.build(bad)


class Main(unittest.TestCase):
    def test_the_file_is_a_valid_property_list(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "ExportOptions.plist")
            self.assertEqual(export_options.main(["export_options.py", " 1A2B3C4D5E\n", path]), 0)
            with open(path, "rb") as f:
                raw = f.read()
            self.assertTrue(raw.startswith(b"<?xml"), "it is the XML form that Xcode reads")
            loaded = plistlib.loads(raw)
            self.assertEqual(loaded["teamID"], "1A2B3C4D5E")
            self.assertIs(loaded["uploadSymbols"], True)
            self.assertIs(loaded["manageAppVersionAndBuildNumber"], False)

    def test_wrong_use_is_an_error_and_writes_nothing(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "ExportOptions.plist")
            with contextlib.redirect_stderr(io.StringIO()) as err:
                self.assertEqual(export_options.main(["export_options.py", "abc", path]), 2)
                self.assertEqual(export_options.main(["export_options.py"]), 2)
            self.assertFalse(os.path.exists(path))
            self.assertIn("10 capital letters", err.getvalue())
            self.assertNotIn("abc", err.getvalue(), "a wrong value is not echoed")


if __name__ == "__main__":
    unittest.main()
