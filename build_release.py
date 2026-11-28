"""Build the Windows x64 portable bundle from a verified Python distribution."""

import hashlib
import io
import tempfile
import urllib.request
import zipfile
from pathlib import Path

from install import VERSION


PROJECT = "PCL-Pack-Installer"
SOURCE = Path(__file__).resolve().parent
PYTHON_VERSION = "3.13.17"
PYTHON_URL = (
    f"https://www.python.org/ftp/python/{PYTHON_VERSION}/"
    f"python-{PYTHON_VERSION}-embed-amd64.zip"
)
PYTHON_SHA256 = "9e35319bffedab8b36ad44d8f377cb4f1733bcec257a0b6d04d94f01486ddb38"
PORTABLE_FILES = ("Start.cmd", "install.py", "pcl_paths.py", "README.md", "LICENSE")


def bundle_file(archive, relative, contents):
    entry = zipfile.ZipInfo(f"{PROJECT}/{relative}")
    entry.compress_type = zipfile.ZIP_DEFLATED
    archive.writestr(entry, contents)


def main():
    with urllib.request.urlopen(PYTHON_URL, timeout=45) as response:
        content = response.read()
    if hashlib.sha256(content).hexdigest() != PYTHON_SHA256:
        raise SystemExit("The official Python archive failed SHA-256 verification.")

    output = SOURCE / "dist"
    output.mkdir(exist_ok=True)
    destination = output / f"{PROJECT}-v{VERSION}-windows-x64.zip"
    with tempfile.TemporaryDirectory(prefix=".build-", dir=output) as stage:
        bundled = Path(stage) / destination.name
        with zipfile.ZipFile(bundled, "w") as archive, zipfile.ZipFile(io.BytesIO(content)) as runtime:
            for filename in PORTABLE_FILES:
                data = (SOURCE / filename).read_bytes().replace(b"\r\n", b"\n")
                if filename.endswith(".cmd"):
                    data = data.replace(b"\n", b"\r\n")
                bundle_file(archive, filename, data)
            for member in runtime.infolist():
                if not member.is_dir():
                    data = runtime.read(member)
                    if member.filename.endswith("._pth"):
                        # The embedded interpreter needs the application directory for pcl_paths.
                        data = data.rstrip() + b"\r\n..\r\n"
                    bundle_file(archive, "runtime/" + member.filename, data)
        bundled.replace(destination)

    with destination.open("rb") as archive:
        checksum = hashlib.file_digest(archive, "sha256").hexdigest()
    destination.with_suffix(".zip.sha256").write_text(f"{checksum}  {destination.name}\n", encoding="ascii")
    print(destination)
    print(checksum)


if __name__ == "__main__":
    main()
