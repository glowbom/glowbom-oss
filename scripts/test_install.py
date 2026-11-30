import io
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
import zipfile


INSTALLER = Path(__file__).with_name("install.sh")
REPO = "https://github.com/glowbom/glowbom-oss"
CLI = b"#!/bin/sh\nprintf 'release CLI\\n'\n"


def archive(path, files):
    with tarfile.open(path, "w:gz") as bundle:
        for name, contents in files.items():
            entry = tarfile.TarInfo(name)
            entry.size = len(contents)
            bundle.addfile(entry, io.BytesIO(contents))


class InstallerTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.home = self.root / "user's home"
        self.commands = self.root / "commands"
        self.commands.mkdir()
        self.urls = self.root / "urls"
        self.env = {
            "HOME": str(self.home),
            "PATH": f"{self.commands}:/usr/bin:/bin",
            "SHELL": "/bin/sh",
            "FIXTURES": str(self.root),
            "FIXTURE_TAG": "v1.0.0",
            "FIXTURE_OS": "Linux",
        }
        self.write_command("uname", """case "$1" in -s) echo "$FIXTURE_OS";; -m) echo arm64;; esac""")
        self.write_command("curl", """while [ "$#" -gt 0 ]; do
  case "$1" in
    https://*) url=$1 ;;
    -o) shift; output=$1 ;;
  esac
  shift
done
printf '%s\\n' "$url" >> "$FIXTURES/urls"
case "$url" in
  */releases/latest) printf '%s/tag/%s' "${url%/latest}" "$FIXTURE_TAG";;
  */archive/refs/tags/*.tar.gz) cp "$FIXTURES/source.tgz" "$output";;
  */glowbom-*.tar.gz) cp "$FIXTURES/cli.tgz" "$output";;
  */glowbom-*.zip) cp "$FIXTURES/cli.zip" "$output";;
  *) exit 1;;
esac""")
        self.write_command("sudo", 'echo "installer invoked sudo" >&2; exit 1')
        archive(self.root / "cli.tgz", {"glowbom": CLI})
        archive(self.root / "source.tgz", {
            "glowbom-release/backend/go.mod": b"module backend",
            "glowbom-release/cli/go.mod": b"module cli",
            "glowbom-release/web/package.json": b"{}",
        })
        with zipfile.ZipFile(self.root / "cli.zip", "w") as bundle:
            bundle.writestr("glowbom.exe", b"Windows CLI fixture")

    def write_command(self, name, body):
        path = self.commands / name
        path.write_text("#!/bin/sh\nset -eu\n" + body + "\n")
        path.chmod(0o755)

    def install(self, *args, check=True):
        result = subprocess.run(
            ["/bin/sh", INSTALLER, *args], cwd=self.root, env=self.env,
            text=True, capture_output=True,
        )
        if check:
            self.assertEqual(result.returncode, 0, result.stderr)
        return result

    def test_release_install_upgrade_and_failed_retry(self):
        first = self.install()
        entry = self.home / ".local/bin/glowbom"
        old = entry.resolve(strict=True)
        self.assertEqual(subprocess.check_output([entry], text=True), "release CLI\n")
        self.assertTrue((old.parent / "web/package.json").is_file())
        self.assertEqual(self.urls.read_text().splitlines(), [
            f"{REPO}/releases/latest",
            f"{REPO}/releases/download/v1.0.0/glowbom-linux-arm64.tar.gz",
            f"{REPO}/archive/refs/tags/v1.0.0.tar.gz",
        ])
        hint = next(line.strip() for line in first.stdout.splitlines() if "export PATH=" in line)
        located = subprocess.check_output(["sh", "-c", hint + "; command -v glowbom"], env=self.env, text=True)
        self.assertEqual(located.strip(), str(entry))
        self.assertFalse((self.home / ".profile").exists())
        self.assertFalse((self.home / ".zshrc").exists())

        self.install()
        self.assertEqual(entry.resolve(), old)
        self.assertEqual(len(self.urls.read_text().splitlines()), 4)
        self.env["FIXTURE_TAG"] = "v1.0.1"
        self.install()
        newer = entry.resolve(strict=True)
        self.assertNotEqual(newer, old)
        self.assertTrue(old.is_file())

        self.env["FIXTURE_TAG"] = "v1.0.2"
        (self.root / "source.tgz").write_bytes(b"truncated")
        self.assertNotEqual(self.install(check=False).returncode, 0)
        self.assertEqual(entry.resolve(), newer)
        self.assertEqual(sorted(newer.parent.parent.iterdir()), sorted([old.parent, newer.parent]))

    def test_path_precedence_custom_dirs_and_darwin(self):
        self.env.update(GLOWBOM_INSTALL_DIR=str(self.root / "custom bin"),
                        GLOWBY_INSTALL_DIR=str(self.root / "unused"),
                        XDG_DATA_HOME=str(self.root / "other data"), FIXTURE_OS="Darwin")
        self.write_command("glowbom", "exit 0")
        self.env["PATH"] += ":" + self.env["GLOWBOM_INSTALL_DIR"]
        result = self.install()
        self.assertIn("export PATH=", result.stdout)
        self.assertFalse((self.root / "unused").exists())
        entry = Path(self.env["GLOWBOM_INSTALL_DIR"]) / "glowbom"
        self.assertTrue(entry.resolve(strict=True).is_relative_to(self.root / "other data/glowbom/oss"))
        self.assertEqual(entry.resolve().name, ".glowbom-launch")
        self.assertEqual(subprocess.check_output([entry], text=True), "release CLI\n")
        self.assertIn("/glowbom-darwin-arm64.tar.gz", self.urls.read_text())
        self.env["PATH"] = self.env["GLOWBOM_INSTALL_DIR"] + ":" + self.env["PATH"]
        self.assertNotIn("export PATH=", self.install().stdout)

    def test_mac_release_with_symlink_discovery_keeps_direct_binary_link(self):
        self.env["FIXTURE_OS"] = "Darwin"
        archive(self.root / "cli.tgz", {"glowbom": b'''#!/bin/sh
target=$(/usr/bin/readlink "$0")
printf '  [ok]    Glowbom OSS checkout (%s)\n' "${target%/*}"
'''})
        self.install()
        self.assertEqual((self.home / ".local/bin/glowbom").resolve(strict=True).name, "glowbom")

    def test_windows_and_legacy_install_directory(self):
        directory = self.root / "windows bin"
        self.env.update(GLOWBY_INSTALL_DIR=str(directory), FIXTURE_OS="MSYS_NT-10.0")
        self.install()
        self.assertEqual((directory / "glowbom.exe").read_bytes(), b"Windows CLI fixture")
        self.assertFalse((self.home / ".local/share/glowbom/oss").exists())

    def test_invalid_destination_keeps_existing_file(self):
        invalid = self.root / "not a directory"
        invalid.write_text("untouched")
        self.env["GLOWBOM_INSTALL_DIR"] = str(invalid)
        self.assertNotEqual(self.install(check=False).returncode, 0)
        self.assertEqual(invalid.read_text(), "untouched")
        self.assertFalse(self.urls.exists())

    @unittest.skipIf(os.geteuid() == 0, "requires ordinary user permissions")
    def test_unwritable_destination_stops_before_downloading(self):
        directory = self.root / "read only"
        directory.mkdir(mode=0o500)
        self.addCleanup(directory.chmod, 0o700)
        self.env["GLOWBOM_INSTALL_DIR"] = str(directory)
        result = self.install(check=False)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Choose a writable GLOWBOM_INSTALL_DIR", result.stderr)
        self.assertFalse(self.urls.exists())


if __name__ == "__main__":
    unittest.main()
