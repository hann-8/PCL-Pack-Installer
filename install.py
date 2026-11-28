"""Download a Minecraft Java version or import a modpack into PCL on Windows."""

import argparse
import hashlib
import json
import os
import platform
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile
from concurrent.futures import ThreadPoolExecutor, as_completed
from contextlib import ExitStack
from dataclasses import dataclass
from pathlib import Path

from pcl_paths import choose_location


VERSION = "0.1.0"
MOJANG_MANIFEST = "https://launchermeta.mojang.com/mc/game/version_manifest_v2.json"
FTB_API = "https://api.feed-the-beast.com/v1/modpacks/public/modpack/"
CURSEFORGE_API = "https://api.curseforge.com/v1/"
MAVEN_CENTRAL = "https://repo.maven.apache.org/maven2/"
USER_AGENT = f"PCL Pack Installer/{VERSION} (Minecraft modpack installation)"
WINDOWS_ARCH = {"AMD64": "x86_64", "ARM64": "arm64"}


def relative_path(text):
    parts = text.replace("\\", "/").split("/")
    if not parts[0] or any(part == ".." or os.path.isreserved(part) for part in parts if part):
        raise ValueError(f"无效的文件路径 {text}")
    return Path(*(part for part in parts if part not in ("", ".")))


def path_inside(root, relative):
    path = root / relative
    if not path.resolve().is_relative_to(root.resolve()):
        raise ValueError(f"路径超出目标目录 {path}")
    return path


def name_part(text):
    if len(relative_path(text).parts) != 1 or text != Path(text).name or text == ".":
        raise ValueError(f"无效的名称 {text}")
    return text


def version_part(text):
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._+-]{0,79}", text):
        raise ValueError(f"无效的版本号 {text}")
    return name_part(text)


class HttpsOnly(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, request, fp, code, msg, headers, new_url):
        if urllib.parse.urlsplit(new_url).scheme != "https":
            raise ValueError("下载地址尝试重定向到非 HTTPS 连接")
        return super().redirect_request(request, fp, code, msg, headers, new_url)


def open_url(url, *, payload=None, api_key=None):
    if urllib.parse.urlsplit(url).scheme != "https":
        raise ValueError("下载地址必须使用 HTTPS")
    headers = {"User-Agent": USER_AGENT}
    body = None
    if payload is not None:
        headers["Content-Type"] = "application/json"
        body = json.dumps(payload).encode()
    request = urllib.request.Request(url, headers=headers, data=body)
    if api_key:
        request.add_unredirected_header("x-api-key", api_key)
    return urllib.request.build_opener(HttpsOnly()).open(request, timeout=25)


def get_json(url, *, payload=None, api_key=None, sha1=None):
    for attempt in range(3):
        try:
            with open_url(url, payload=payload, api_key=api_key) as response:
                data = response.read(32 * 1024 * 1024 + 1)
            if len(data) > 32 * 1024 * 1024:
                raise ValueError("元数据超出大小限制")
            if sha1 and hashlib.sha1(data).hexdigest() != sha1:
                raise ValueError("版本元数据校验失败")
            return json.loads(data)
        except OSError as exc:
            if attempt == 2 or (isinstance(exc, urllib.error.HTTPError) and exc.code not in (429, 500, 502, 503, 504)):
                raise
            time.sleep(1 + attempt)


def digest(path, algorithm="sha1"):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, algorithm).hexdigest()


@dataclass(frozen=True)
class Download:
    path: Path
    urls: tuple[str, ...]
    size: int | None = None
    checksum: str | None = None
    algorithm: str = "sha1"
    reuse: Path | None = None
    protect_existing: bool = False

    def valid(self, path):
        if not path.is_file() or (self.size is not None and path.stat().st_size != self.size):
            return False
        if self.checksum:
            return digest(path, self.algorithm) == self.checksum.lower()
        return path.stat().st_size > 0 and (path.suffix != ".jar" or zipfile.is_zipfile(path))


def fetch(item):
    if item.valid(item.path):
        return
    if item.protect_existing and item.path.exists():
        raise ValueError("与包内已有文件的内容冲突")
    item.path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=item.path.parent, suffix=item.path.suffix, delete=False) as temp:
        partial = Path(temp.name)
    try:
        if item.reuse and item.valid(item.reuse):
            shutil.copyfile(item.reuse, partial)
            partial.replace(item.path)
            return
        reason = "没有可用的下载地址"
        for url in filter(None, dict.fromkeys(item.urls)):
            for attempt in range(2):
                try:
                    with open_url(url) as response, partial.open("wb") as output:
                        shutil.copyfileobj(response, output, length=512 * 1024)
                    if not item.valid(partial):
                        raise ValueError("文件大小或校验值不符")
                    partial.replace(item.path)
                    return
                except (ValueError, OSError) as exc:
                    reason = f"{urllib.parse.urlsplit(url).hostname} {exc}"
                    if isinstance(exc, urllib.error.HTTPError) and exc.code in (401, 403, 404, 410):
                        break
                    if attempt == 0:
                        time.sleep(0.5)
        raise ValueError(reason)
    finally:
        partial.unlink(missing_ok=True)


def fetch_all(label, downloads):
    unique = {}
    for item in downloads:
        key = str(item.path).casefold()
        if key in unique and unique[key] != item:
            raise ValueError(f"多个文件使用了同一目标路径 {item.path.name}")
        unique[key] = item
    total = len(unique)
    if not total:
        return
    print(f"{label} · 共 {total} 项", flush=True)
    failures = []
    with ThreadPoolExecutor(max_workers=12) as pool:
        pending = {pool.submit(fetch, item): item.path for item in unique.values()}
        for completed, job in enumerate(as_completed(pending), 1):
            try:
                job.result()
            except (ValueError, OSError) as exc:
                failures.append(f"{pending[job].name} · {exc}")
            if completed == total or completed % max(25, total // 10) == 0:
                print(f"  已处理 {completed}/{total}", flush=True)
    if failures:
        raise ValueError(f"{label}有 {len(failures)} 项失败\n" + "\n".join(failures[:8]))


@dataclass
class Pack:
    kind: str
    metadata: dict
    archive: zipfile.ZipFile
    prefix: str
    minecraft: str
    loader: str
    loader_version: str
    title: str
    version: str
    ram_mib: int = 0


def read_pack(archive):
    names = {"manifest.json": "CurseForge", "modrinth.index.json": "Modrinth"}
    manifests = [i for i in archive.infolist() if i.filename in names]
    if not manifests:
        manifests = [
            i for i in archive.infolist()
            if i.filename.count("/") == 1 and i.filename.split("/")[-1] in names
        ]
    if len(manifests) != 1 or manifests[0].file_size > 16 * 1024 * 1024:
        raise ValueError("没有找到唯一的 CurseForge 或 Modrinth 整合包清单")
    entry = manifests[0]
    prefix = entry.filename.rsplit("/", 1)[0] + "/" if "/" in entry.filename else ""
    kind = names[entry.filename.split("/")[-1]]
    data = json.loads(archive.read(entry).decode("utf-8-sig"))
    if kind == "CurseForge":
        if data.get("manifestType") != "minecraftModpack" or data.get("manifestVersion") != 1:
            raise ValueError("不支持此 CurseForge 清单格式")
        mc = data["minecraft"]
        choices = mc.get("modLoaders", [])
        primary = next((item for item in choices if item.get("primary")), choices[0] if choices else None)
        loader, _, loader_version = primary["id"].partition("-") if primary else ("", "", "")
        return Pack(kind, data, archive, prefix, mc["version"], loader, loader_version,
                    data["name"], data.get("version", ""), int(mc.get("recommendedRam", 0)))
    if data.get("game") != "minecraft" or data.get("formatVersion") != 1:
        raise ValueError("不支持此 Modrinth 清单格式")
    dependencies = data["dependencies"]
    loaders = [(key.removesuffix("-loader"), value) for key, value in dependencies.items() if key != "minecraft"]
    if len(loaders) > 1:
        raise ValueError("整合包指定了多个加载器")
    loader, loader_version = loaders[0] if loaders else ("", "")
    return Pack(kind, data, archive, prefix, dependencies["minecraft"], loader, loader_version,
                data["name"], data.get("versionId", ""))


def ftb_files(pack, pack_id):
    if pack_id is None:
        query = urllib.parse.urlencode({"term": pack.title})
        ids = get_json(FTB_API + "search/5?" + query).get("packs", [])
    else:
        ids = [pack_id]
    for candidate in ids:
        info = get_json(FTB_API + str(int(candidate)))
        if info.get("name", "").casefold() != pack.title.casefold():
            continue
        version = next((item for item in info["versions"] if item["name"] == pack.version), None)
        if not version:
            continue
        print(f"FTB 官方清单 · {pack.title} {pack.version}", flush=True)
        metadata = get_json(f"{FTB_API}{int(candidate)}/{int(version['id'])}")
        files = {}
        for entry in metadata["files"]:
            reference = entry.get("curseforge") or {}
            if reference.get("project") and reference.get("file") and not entry.get("serveronly"):
                files[(str(reference["project"]), str(reference["file"]))] = entry
        return files
    return {}


def curseforge_api_files(references, api_key):
    destinations = {6: "mods", 12: "resourcepacks", 6552: "shaderpacks"}
    projects = sorted({int(project) for project, _ in references})
    files = sorted({int(file) for _, file in references})
    categories = {}
    for start in range(0, len(projects), 50):
        result = get_json(CURSEFORGE_API + "mods", payload={"modIds": projects[start:start + 50]},
                          api_key=api_key)
        categories.update((p["id"], destinations.get(p.get("classId"))) for p in result["data"])
    resolved = {}
    for start in range(0, len(files), 50):
        result = get_json(CURSEFORGE_API + "mods/files", payload={"fileIds": files[start:start + 50]},
                          api_key=api_key)
        for file in result["data"]:
            folder = categories.get(file["modId"])
            if file.get("downloadUrl") and folder:
                sha1 = next((h["value"] for h in file["hashes"] if h["algo"] == 1), None)
                resolved[(str(file["modId"]), str(file["id"]))] = {
                    "path": folder, "name": file["fileName"], "size": file["fileLength"],
                    "url": file["downloadUrl"], "sha1": sha1,
                }
    return resolved


def pack_downloads(pack, instance, ftb_id, reuse):
    if pack.kind == "Modrinth":
        for item in pack.metadata["files"]:
            if (item.get("env") or {}).get("client") == "unsupported":
                continue
            dest = payload_path(item["path"])
            candidate = path_inside(reuse, dest) if reuse else None
            yield Download(path_inside(instance, dest), tuple(item["downloads"]), item.get("fileSize"),
                           item["hashes"]["sha512"], "sha512", reuse=candidate)
        return
    refs = {(str(f["projectID"]), str(f["fileID"])): f.get("required", True)
            for f in pack.metadata["files"]}
    resolved = {}
    if ftb_id or "ftb" in pack.metadata.get("author", "").casefold() or pack.title.startswith("FTB "):
        resolved = ftb_files(pack, ftb_id)
    missing = {key for key in refs if not resolved.get(key, {}).get("url")}
    if missing and (api_key := os.environ.get("CURSEFORGE_API_KEY")):
        resolved.update(curseforge_api_files(missing, api_key))
    required = [f"{project}/{file}" for (project, file), needed in refs.items()
                if needed and not resolved.get((project, file), {}).get("url")]
    if required:
        sample = ", ".join(required[:12])
        raise ValueError(f"有 {len(required)} 个 CurseForge 必需文件缺少官方下载链接\n"
                         f"项目 ID/文件 ID {sample}\n"
                         "非 FTB 包可使用自己的 CURSEFORGE_API_KEY，或用 CurseForge App 导入。")
    for key, needed in refs.items():
        item = resolved.get(key, {})
        if not item.get("url"):
            print(f"可选文件缺少下载链接 · {key[0]}/{key[1]}")
            continue
        sha256 = (item.get("hashes") or {}).get("sha256")
        checksum = sha256 or item.get("sha1")
        dest = payload_path(item["path"] + "/" + name_part(item["name"]))
        candidate = path_inside(reuse, dest) if reuse and checksum else None
        yield Download(path_inside(instance, dest), (*item.get("mirrors", []), item["url"]),
                       item.get("size"), checksum, "sha256" if sha256 else "sha1",
                       reuse=candidate, protect_existing=True)


def payload_path(text):
    path = relative_path(text)
    if not path.parts or path.parts[0].casefold() == "pcl":
        raise ValueError(f"整合包清单使用了保留路径 {text}")
    return path


def extract_overrides(pack, instance):
    folders = [pack.metadata.get("overrides", "overrides")] if pack.kind == "CurseForge" else [
        "overrides", "client-overrides"
    ]
    folders = [relative_path(folder).as_posix() for folder in folders if folder]
    total = 0
    for folder in folders:
        prefix = pack.prefix + (folder + "/" if folder != "." else "")
        for entry in pack.archive.infolist():
            if entry.is_dir() or not entry.filename.startswith(prefix):
                continue
            name = entry.filename.removeprefix(prefix)
            if folder == "." and name == "manifest.json":
                continue
            if re.split(r"[/\\]", name, maxsplit=1)[0].casefold() == "pcl":
                continue
            if stat.S_ISLNK(entry.external_attr >> 16):
                raise ValueError(f"整合包包含符号链接 {name}")
            path = path_inside(instance, payload_path(name))
            path.parent.mkdir(parents=True, exist_ok=True)
            with pack.archive.open(entry) as source, path.open("wb") as output:
                shutil.copyfileobj(source, output)
            total += 1
    print(f"解压整合包配置和内置文件 · {total} 项", flush=True)


def artifact(root, path, metadata, *, reuse=None, alternatives=()):
    return Download(path_inside(root, relative_path(path)), (metadata["url"], *alternatives),
                    metadata.get("size"), metadata.get("sha1"), reuse=reuse)


def windows_library(rules):
    if not rules:
        return True
    allowed = False
    arch = WINDOWS_ARCH.get(platform.machine().upper(), platform.machine())
    for rule in rules:
        system = rule.get("os", {})
        if system.get("name", "windows") != "windows" or rule.get("features"):
            continue
        if system.get("arch", arch) != arch:
            continue
        if system.get("version") and not re.search(system["version"], platform.version()):
            continue
        allowed = rule["action"] == "allow"
    return allowed


def maven_path(coordinate):
    components, _, extension = coordinate.partition("@")
    group, artifact_id, version, *classifier = components.split(":")
    suffix = f"-{classifier[0]}" if classifier else ""
    return f"{group.replace('.', '/')}/{artifact_id}/{version}/{artifact_id}-{version}{suffix}.{extension or 'jar'}"


def library_downloads(libraries, root, reuse=None, *, installer=False):
    for library in libraries:
        if not installer and not windows_library(library.get("rules")):
            continue
        downloads = library.get("downloads")
        if downloads is None:
            path = maven_path(library["name"])
            repo = library.get("url", "https://libraries.minecraft.net/").rstrip("/")
            downloads = {"artifact": {"path": path, "url": repo + "/" + path, "sha1": library.get("sha1")}}
        parts = [downloads["artifact"]] if "artifact" in downloads else []
        native = (library.get("natives") or {}).get("windows")
        if native:
            native = native.replace("${arch}", "64")
            if native in downloads.get("classifiers", {}):
                parts.append(downloads["classifiers"][native])
        for part in parts:
            path = part["path"]
            if not part.get("url") and not installer:
                continue
            mirrors = ()
            if part.get("sha1") and urllib.parse.urlsplit(part.get("url", "")).hostname in (
                "maven.neoforged.net", "maven.minecraftforge.net", "maven.fabricmc.net"
            ):
                mirrors = (MAVEN_CENTRAL + path,)
            candidate = path_inside(reuse, relative_path(path)) if reuse else None
            yield artifact(root, path, part, reuse=candidate, alternatives=mirrors)


def java_for(major, launcher_dir, explicit):
    if explicit:
        candidates = [explicit]
    else:
        candidates = []
        log = launcher_dir / "PCL" / "Log1.txt"
        if log.is_file():
            for line in log.read_text(encoding="utf-8-sig", errors="replace").splitlines():
                if match := re.search(rf"\[ModJava\] - Java {major}\b.*?[：:](.+)", line):
                    candidates.append(str(Path(match[1].strip()) / "java.exe"))
        if home := os.environ.get("JAVA_HOME"):
            candidates.append(str(Path(home) / "bin" / "java.exe"))
        if on_path := shutil.which("java"):
            candidates.append(on_path)
    for candidate in dict.fromkeys(candidates):
        path = Path(candidate).expanduser().resolve()
        if not path.is_file():
            continue
        result = subprocess.run([str(path), "-version"], capture_output=True, text=True,
                                errors="replace", timeout=12)
        if result.returncode == 0 and re.search(rf'\bversion "(?:1\.)?{major}(?:[."+-])', result.stderr + result.stdout):
            return path
    raise ValueError(f"找不到 Java {major}。请通过 --java 指定对应的 java.exe。")


def install_loader(pack, base, stage, location, java_path):
    loader = pack.loader
    version = version_part(pack.loader_version)
    if loader == "fabric":
        return get_json(f"https://meta.fabricmc.net/v2/versions/loader/{pack.minecraft}/{version}/profile/json")
    if loader == "quilt":
        return get_json(f"https://meta.quiltmc.org/v3/versions/loader/{pack.minecraft}/{version}/profile/json")
    if loader == "neoforge":
        url = f"https://maven.neoforged.net/releases/net/neoforged/neoforge/{version}/neoforge-{version}-installer.jar"
    else:
        coordinate = f"{pack.minecraft}-{version}"
        url = f"https://maven.minecraftforge.net/net/minecraftforge/forge/{coordinate}/forge-{coordinate}-installer.jar"
    java = java_for(base.get("javaVersion", {}).get("majorVersion", 8), location.launcher_dir, java_path)
    jar = stage / f"{loader}-installer.jar"
    with open_url(url + ".sha1") as response:
        checksum = response.read(128).decode().strip().split()[0]
    if not re.fullmatch(r"[a-fA-F0-9]{40}", checksum):
        raise ValueError("加载器安装器的校验值无效")
    fetch(Download(jar, (url,), checksum=checksum))
    with zipfile.ZipFile(jar) as archive:
        installation = json.loads(archive.read("install_profile.json"))
        profile = json.loads(archive.read("version.json"))
    if profile.get("inheritsFrom") != pack.minecraft:
        raise ValueError("加载器与整合包指定的 Minecraft 版本不一致")
    staged_libraries = stage / "libraries"
    shared_libraries = location.game_dir / "libraries"
    inputs = list(library_downloads(installation["libraries"], staged_libraries, shared_libraries,
                                   installer=True))
    inputs += list(library_downloads(profile["libraries"], staged_libraries, shared_libraries))
    inputs += list(library_downloads(base["libraries"], staged_libraries, shared_libraries))
    fetch_all("加载器和游戏库", inputs)
    (stage / "launcher_profiles.json").write_text('{"profiles":{}}\n', encoding="utf-8")
    print(f"运行官方 {loader} {version} 安装器", flush=True)
    result = subprocess.run([str(java), "-Djava.awt.headless=true", "-jar", str(jar),
                             "--installClient", str(stage), "--offline"],
                            cwd=stage, capture_output=True, encoding="utf-8", errors="replace",
                            timeout=300)
    profile_id = name_part(profile["id"])
    generated = stage / "versions" / profile_id / (profile_id + ".json")
    if result.returncode != 0 or not generated.is_file():
        details = (result.stdout + "\n" + result.stderr).splitlines()
        raise ValueError(f"{loader} 安装失败\n" + "\n".join(details[-18:]))
    for path in staged_libraries.rglob("*.jar"):
        target = path_inside(shared_libraries, path.relative_to(staged_libraries))
        fetch(Download(target, (), path.stat().st_size, digest(path), reuse=path))
    return json.loads(generated.read_bytes())


def merged_profile(base, child, name):
    result = dict(base)
    if child:
        for key, value in child.items():
            if key not in ("id", "inheritsFrom", "jar", "arguments", "libraries"):
                result[key] = value
        if "arguments" in child:
            result["arguments"] = {
                key: base.get("arguments", {}).get(key, []) + child["arguments"].get(key, [])
                for key in ("game", "jvm")
            }
        elif "minecraftArguments" in child:
            result.pop("arguments", None)
        def coordinate_key(library):
            parts = library["name"].split(":")
            return (*parts[:2], *parts[3:])
        overrides = {coordinate_key(lib) for lib in child.get("libraries", [])}
        result["libraries"] = child.get("libraries", []) + [
            lib for lib in base["libraries"] if coordinate_key(lib) not in overrides
        ]
    result.update(id=name, clientVersion=base["id"])
    return result


def prepare_game(location, stage, instance, name, minecraft, pack, java_path):
    root = location.game_dir
    versions = get_json(MOJANG_MANIFEST)["versions"]
    record = next((entry for entry in versions if entry["id"] == minecraft), None)
    if record is None:
        raise ValueError(f"Mojang 官方清单没有 Minecraft {minecraft}")
    base = get_json(record["url"], sha1=record["sha1"])
    client = base["downloads"]["client"]
    jar = instance / (name + ".jar")
    match = next((path for path in (root / "versions").glob("*/*.jar")
                  if path.stat().st_size == client["size"] and digest(path) == client["sha1"]), None)
    fetch(artifact(instance, jar.name, client, reuse=match))
    child = None
    if pack and pack.loader:
        vanilla = stage / "versions" / minecraft
        vanilla.mkdir(parents=True)
        (vanilla / (minecraft + ".json")).write_text(json.dumps(base), encoding="utf-8")
        shutil.copyfile(jar, vanilla / (minecraft + ".jar"))
        child = install_loader(pack, base, stage, location, java_path)
        if child.get("inheritsFrom") != minecraft:
            raise ValueError("加载器要求的 Minecraft 版本不一致")
    profile = merged_profile(base, child, name)
    fetch_all("启动所需游戏库", library_downloads(profile["libraries"], root / "libraries"))
    assets = root / "assets"
    index = base["assetIndex"]
    local_index = artifact(assets, f"indexes/{name_part(index['id'])}.json", index)
    fetch(local_index)
    objects = json.loads(local_index.path.read_bytes())["objects"]
    downloads = []
    for item in objects.values():
        hash_value = item["hash"]
        if not re.fullmatch(r"[a-f0-9]{40}", hash_value):
            raise ValueError("资源清单的哈希值无效")
        resource = f"{hash_value[:2]}/{hash_value}"
        downloads.append(Download(path_inside(assets, Path("objects") / resource),
                                  (f"https://resources.download.minecraft.net/{resource}",),
                                  item["size"], hash_value))
    if logging := base.get("logging", {}).get("client"):
        downloads.append(artifact(assets, "log_configs/" + name_part(logging["file"]["id"]), logging["file"]))
    fetch_all("游戏资源", downloads)
    (instance / (name + ".json")).write_text(json.dumps(profile, ensure_ascii=False, indent=2) + "\n",
                                            encoding="utf-8")
    return profile


def isolation_settings(instance, pack):
    lines = ["VersionArgumentIndie:1", "VersionArgumentIndieV2:True"]
    if pack and pack.ram_mib:
        gib = pack.ram_mib / 1024
        if gib <= 1.5:
            slider = round((gib - 0.3) * 10)
        elif gib <= 8:
            slider = round((gib - 1.5) * 2 + 12)
        elif gib <= 16:
            slider = round(gib - 8 + 25)
        else:
            slider = round((gib - 16) / 2 + 33)
        lines += ["VersionRamType:1", f"VersionRamCustom:{max(0, min(slider, 49))}"]
    config = instance / "PCL" / "Setup.ini"
    config.parent.mkdir()
    config.write_text("\n".join(lines) + "\n", encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description="安装 Minecraft Java 版或整合包到 PCL")
    parser.add_argument("--version", action="version", version=f"PCL Pack Installer {VERSION}")
    parser.add_argument("source", nargs="?", help="整合包 ZIP、MRPACK 或原版的 Minecraft 版本号")
    parser.add_argument("--root", help="直接使用指定的 PCL 游戏目录并跳过查找")
    parser.add_argument("--name", help="PCL 版本列表中显示的名称")
    parser.add_argument("--java", help="指定加载器安装时使用的 java.exe")
    parser.add_argument("--ftb-pack", type=int, help="可选的 FTB 官方整合包 ID")
    parser.add_argument("--reuse-files", type=Path, help="从本地实例目录复用校验值匹配的文件")
    parser.add_argument("--inspect", action="store_true", help="只读取清单和显示目标，不下载或写入")
    args = parser.parse_args()
    source = args.source or input("拖入整合包 ZIP / MRPACK，或输入 Minecraft 原版版本号，然后回车\n> ")
    source = source.strip().strip('"')
    if not source:
        return
    with ExitStack() as stack:
        path = Path(source).expanduser()
        pack = None
        if path.is_file():
            pack = read_pack(stack.enter_context(zipfile.ZipFile(path)))
        elif path.suffix.lower() in (".zip", ".mrpack") or "/" in source or "\\" in source:
            raise ValueError(f"找不到整合包文件 {path}")
        minecraft = version_part(pack.minecraft if pack else source)
        if pack and pack.loader not in ("", "fabric", "quilt", "forge", "neoforge"):
            raise ValueError(f"暂不支持加载器 {pack.loader}")
        default_name = " ".join(filter(None, (pack.title, pack.version))) if pack else minecraft
        name = name_part(args.name or default_name)
        location = choose_location(args.root)
        root = location.game_dir
        target = path_inside(root, Path("versions") / name)
        if pack:
            print(f"{pack.kind} · {pack.title} {pack.version} · {len(pack.metadata['files'])} 条文件记录")
            if pack.loader:
                print(f"加载器 · {pack.loader} {pack.loader_version}")
        print(f"Minecraft · {minecraft}\nPCL 版本目录 · {target}", flush=True)
        if args.inspect:
            return
        if target.exists():
            raise ValueError("目标版本已存在。可通过 --name 另取名称。")
        target.parent.mkdir(parents=True, exist_ok=True)
        stage = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix=".pcl-pack-", dir=root)))
        instance = stage / "instance"
        instance.mkdir()
        if pack:
            downloads = list(pack_downloads(pack, instance, args.ftb_pack, args.reuse_files))
            if pack.kind == "CurseForge":
                extract_overrides(pack, instance)
            fetch_all("整合包文件", downloads)
            if pack.kind == "Modrinth":
                extract_overrides(pack, instance)
        for ext in (".json", ".jar"):
            if (instance / (name + ext)).exists():
                raise ValueError(f"整合包占用了游戏版本文件 {name}{ext}")
        profile = prepare_game(location, stage, instance, name, minecraft, pack, args.java)
        isolation_settings(instance, pack)
        if target.exists():
            raise ValueError("安装期间出现了同名版本。请另取名称。")
        instance.rename(target)
        print(f"安装完成 · {target}", flush=True)
        print(f"启动所需 Java · {profile.get('javaVersion', {}).get('majorVersion', 8)}", flush=True)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        print("\n已取消安装", file=sys.stderr)
        sys.exit(130)
    except (ValueError, KeyError, TypeError, OSError, EOFError, zipfile.BadZipFile, subprocess.SubprocessError) as exc:
        print(f"安装失败 · {exc}", file=sys.stderr)
        sys.exit(1)
