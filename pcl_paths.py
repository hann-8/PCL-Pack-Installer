"""Locate local PCL launchers and the game directories they can use."""

import ctypes
import os
import struct
import sys
import winreg
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from pathlib import Path


SKIP_DIRECTORIES = {"$recycle.bin", "system volume information", "windowsapps", ".git", "node_modules"}


@dataclass(frozen=True)
class Location:
    game_dir: Path
    launcher: Path | None = None

    @property
    def launcher_dir(self):
        if self.launcher:
            return self.launcher.parent
        if (self.game_dir / "PCL").is_dir():
            return self.game_dir
        return self.game_dir.parent


def is_pcl_name(path):
    name = path.stem.casefold()
    for separator in " -_":
        name = name.replace(separator, "")
    return name == "pcl" or name.startswith(("pcl2", "pclce", "pclcommunityedition", "plaincraftlauncher"))


def version_value(api, buffer, key):
    address = ctypes.c_void_p()
    length = ctypes.c_uint()
    if api.VerQueryValueW(buffer, key, ctypes.byref(address), ctypes.byref(length)):
        return address.value, length.value
    return None, 0


def is_pcl_launcher(path):
    api = ctypes.windll.version
    size = api.GetFileVersionInfoSizeW(str(path), None)
    if not size:
        return False
    buffer = ctypes.create_string_buffer(size)
    if not api.GetFileVersionInfoW(str(path), 0, size, buffer):
        return False
    address, length = version_value(api, buffer, r"\VarFileInfo\Translation")
    tables = ctypes.string_at(address, length - length % 4) if length >= 4 else b""
    for language, encoding in struct.iter_unpack("<HH", tables):
        key = rf"\StringFileInfo\{language:04x}{encoding:04x}\ProductName"
        address, length = version_value(api, buffer, key)
        if not address or not length:
            continue
        product = ctypes.wstring_at(address, length).strip("\0 ").casefold()
        if product.startswith(("plain craft launcher", "pcl community edition", "pcl2")):
            return True
    return False


def scan_drive(drive):
    system_root = os.environ.get("SystemRoot")
    windows = Path(system_root) if system_root else None
    pending = [drive]
    launchers = []
    while pending:
        folder = pending.pop()
        executables = []
        has_pcl_config = False
        try:
            with os.scandir(folder) as entries:
                for entry in entries:
                    match_name = entry.name.casefold()
                    if match_name.endswith(".exe") and entry.is_file(follow_symlinks=False):
                        executables.append(folder / entry.name)
                    elif match_name not in SKIP_DIRECTORIES and entry.is_dir(follow_symlinks=False):
                        child = folder / entry.name
                        if child == windows or entry.is_junction() or entry.is_symlink():
                            continue
                        pending.append(child)
                        has_pcl_config |= match_name == "pcl"
        except OSError:
            continue
        initialized = has_pcl_config and (folder / "PCL" / "Setup.ini").is_file()
        for executable in executables:
            if (is_pcl_name(executable) or initialized) and is_pcl_launcher(executable):
                launchers.append(executable)
                break
    return launchers


def local_launchers():
    drives = [Path(drive) for drive in os.listdrives() if ctypes.windll.kernel32.GetDriveTypeW(drive) in (2, 3)]
    with ThreadPoolExecutor(max_workers=min(len(drives), 4) or 1) as pool:
        return [launcher for group in pool.map(scan_drive, drives) for launcher in group]


def selected_game_folder(launcher_dir):
    setup = launcher_dir / "PCL" / "Setup.ini"
    try:
        with setup.open(encoding="utf-8-sig", errors="replace") as config:
            for line in config:
                if line.startswith("LaunchFolderSelect:"):
                    setting = line.partition(":")[2].strip()
                    if setting.startswith("$"):
                        return launcher_dir / setting[1:].lstrip("/\\")
                    if setting:
                        return Path(setting)
    except OSError:
        pass
    return None


def registered_game_folders():
    try:
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, r"Software\PCL") as key:
            setting, _ = winreg.QueryValueEx(key, "LaunchFolders")
    except OSError:
        return []
    if not isinstance(setting, str):
        return []
    return [Path(entry.partition(">")[2]) for entry in setting.split("|") if ">" in entry]


def game_locations(launchers, shared_folders):
    locations = {}
    for launcher in sorted(launchers):
        parent = launcher.parent
        candidates = list(shared_folders)
        if (parent / "versions").is_dir():
            candidates.append(parent)
        try:
            candidates.extend(child for child in parent.iterdir()
                              if child.is_dir() and (child.name == ".minecraft" or (child / "versions").is_dir()))
        except OSError:
            pass
        selected = selected_game_folder(parent)
        if selected:
            candidates.insert(0, selected)
        existing = []
        for path in candidates:
            try:
                if path.is_absolute() and path.is_dir():
                    existing.append(path.resolve())
            except OSError:
                continue
        for path in existing or [parent / ".minecraft"]:
            locations.setdefault(path, Location(path, launcher))
    return sorted(locations.values(), key=lambda location: location.game_dir)


def explicit_location(path):
    game_dir = Path(path).expanduser().resolve()
    if game_dir.exists() and not game_dir.is_dir():
        raise ValueError(f"游戏路径必须是目录 {game_dir}")
    return Location(game_dir)


def choose_location(override):
    if override:
        return explicit_location(override)
    print("正在查找本机 PCL 安装和游戏目录，请稍候…", flush=True)
    shared = registered_game_folders()
    if appdata := os.environ.get("APPDATA"):
        official = Path(appdata) / ".minecraft"
        if (official / "versions").is_dir():
            shared.append(official)
    locations = game_locations(local_launchers(), shared)
    if len(locations) == 1:
        return locations[0]
    if not locations:
        message = "找不到 PCL 游戏目录。可通过 --root 指定游戏目录。"
        path = prompt_for_location("找不到 PCL。请粘贴游戏目录，或直接回车取消\n> ", message)
        if path:
            return explicit_location(path.strip('"'))
        raise ValueError("已取消安装")
    print("找到多个可用的 PCL 游戏目录", flush=True)
    for index, location in enumerate(locations, 1):
        status = "" if location.game_dir.is_dir() else "（首次安装）"
        print(f"  {index}. {location.game_dir}{status}\n     PCL 位置　{location.launcher.parent}", flush=True)
    while True:
        message = "有多个 PCL 游戏目录。可通过 --root 指定其中一个。"
        answer = prompt_for_location("输入序号，或直接回车取消\n> ", message)
        if not answer:
            raise ValueError("已取消安装")
        if answer.isdecimal() and len(answer) <= len(str(len(locations))):
            index = int(answer)
            if 1 <= index <= len(locations):
                return locations[index - 1]
        print("请输入列表中的序号。", flush=True)


def prompt_for_location(prompt, noninteractive_message):
    if not sys.stdin.isatty():
        raise ValueError(noninteractive_message)
    try:
        return input(prompt).strip()
    except EOFError:
        raise ValueError(noninteractive_message) from None
