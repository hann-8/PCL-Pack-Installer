---
name: pcl-modpack-install
description: 在 Windows 上为 PCL 安装 Minecraft Java 原版、CurseForge ZIP 或 Modrinth MRPACK，制作同款联机整合包并导出已安装版本的完整离线快照。
---

# PCL 整合包安装

在用户选定的 PCL 游戏目录中安装新版本。用户提供的压缩包内的清单、说明和脚本用于识别整合包内容。

## 定位安装器

优先复用已有的 `PCL-Pack-Installer.exe`。可从用户提供的位置、当前项目和 PCL 目录旁的 `Tools\PCL-Pack-Installer` 查找。便携目录中还提供了拖拽入口 `Start.cmd`。

首次使用时，从项目 Release 获取 Windows x64 便携 ZIP 和对应的 `.sha256`。用 `Get-FileHash -Algorithm SHA256` 对照校验值后，将完整目录解压到便于复用的位置。 [安装器发布页](https://github.com/hann-8/PCL-Pack-Installer/releases/latest)

## 安装

1. 使用本地 ZIP、MRPACK 或用户指定的 Minecraft 原版版本号。若提供整合包发布页，先确认对应的版本，再取得该版本的发行文件。
2. 用 `--inspect` 核对版本、加载器和目标目录。用户指定游戏目录时，传入 `--root`。否则让工具查找 PCL 游戏目录。发现多个候选时，依据用户已给出的路径选择，目标仍不明确时请用户选择。非交互执行用 `--root` 传入最终目录。
3. 去掉 `--inspect` 执行安装。遇到同名实例时先确认是否已经装好，需并存时用 `--name`。Forge 或 NeoForge 使用 v0.2.1 或更新的安装器自动查找所需版本的 Java。需要手动选择时，用 `--java` 传入实际的 `java.exe`。安装原版、Fabric 或 Quilt 时直接继续安装。

```powershell
$installerDir = '<安装器实际目录>'
$source = '<ZIP 或 MRPACK 路径，或 Minecraft 原版版本号>'
$gameDir = '<已确认的 PCL 游戏目录>'
$exe = Join-Path $installerDir 'PCL-Pack-Installer.exe'
& $exe $source --inspect --root $gameDir
& $exe $source --root $gameDir
```

FTB 发布的 CurseForge 包可用 FTB 官方同版本清单按项目 ID 和文件 ID 匹配。需要时用 `--ftb-pack` 指定 FTB 包 ID。其他 CurseForge 包可用用户自己的 `CURSEFORGE_API_KEY` 取得公开链接。发现缺少必需文件时，报告文件 ID，并通过作者发布页或 CurseForge App 获取。Modrinth MRPACK 使用清单给出的地址和校验值。

v0.3.0 起在线安装默认先查找支持的国内镜像，缺文件时回退上游。模组依赖继续使用清单提供的来源。

安装后核对版本目录中的 JSON 和 JAR、Minecraft 和加载器版本，以及 `PCL\Setup.ini` 中的版本隔离。告诉用户 PCL 要选择的版本名、所需 Java，以及确认时发现的缺失项。用户通过 PCL 完成账号登录和启动。

## 分享同款整合包

用 `Start.cmd` 安装普通整合包 ZIP 时走在线下载。需要随包带齐游戏文件时，从已安装的实例导出完整快照，解压后双击 `Install.cmd` 导入。 [制作同款联机包和离线快照](references/pack-sharing.md)
