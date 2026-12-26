"""The icons must be the right size, and the iPhone icon must have no alpha channel (App Store Connect refuses one)."""
import struct
import unittest
import zlib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def header(path):
    data = path.read_bytes()
    assert data[:8] == b"\x89PNG\r\n\x1a\n", f"{path} is not a PNG"
    width, height, depth, color, _, _, _ = struct.unpack(">IIBBBBB", data[16:29])
    return data, width, height, depth, color


def first_pixel(data, color):
    """The first pixel of an 8-bit RGB or RGBA picture (any filter gives the raw bytes for the first pixel)."""
    pos, idat = 8, b""
    while pos < len(data):
        (length,) = struct.unpack(">I", data[pos:pos + 4])
        if data[pos + 4:pos + 8] == b"IDAT":
            idat += data[pos + 8:pos + 8 + length]
        pos += 12 + length
    row = zlib.decompressobj().decompress(idat, 8)
    return tuple(row[1:1 + (3 if color == 2 else 4)])


class IconTests(unittest.TestCase):
    def assert_size(self, relative, size):
        _, w, h, _, _ = header(ROOT / relative)
        self.assertEqual((w, h), (size, size), relative)

    def test_master(self):
        self.assert_size("assets/logo/photopack-logo.png", 1254)

    def test_iphone_icon_has_no_alpha_and_a_cream_corner(self):
        data, w, h, depth, color = header(ROOT / "app/iosApp/PhotoPack/Assets.xcassets/AppIcon.appiconset/AppIcon.png")
        self.assertEqual((w, h), (1024, 1024))
        self.assertEqual((depth, color), (8, 2), "must be 8-bit RGB, without an alpha channel")
        self.assertNotIn(b"tRNS", data)
        self.assertEqual(first_pixel(data, color), (0xF9, 0xF2, 0xE6))

    def test_package_icons(self):
        self.assert_size("spk/package/spk/PACKAGE_ICON.PNG", 72)
        self.assert_size("spk/package/spk/PACKAGE_ICON_256.PNG", 256)

    def test_android_icons(self):
        res = "app/androidApp/src/main/res/mipmap-"
        for density, factor in (("mdpi", 1), ("hdpi", 1.5), ("xhdpi", 2), ("xxhdpi", 3), ("xxxhdpi", 4)):
            self.assert_size(f"{res}{density}/ic_launcher.png", round(48 * factor))
            self.assert_size(f"{res}{density}/ic_launcher_foreground.png", round(108 * factor))

    def test_app_and_web_copies(self):
        self.assert_size("app/shared/src/commonMain/composeResources/drawable/photopack_logo.png", 512)
        self.assert_size("server/web/static/logo.png", 512)
        self.assert_size("server/web/static/apple-touch-icon.png", 180)


if __name__ == "__main__":
    unittest.main()
