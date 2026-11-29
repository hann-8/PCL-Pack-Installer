# PCL Pack Installer

给 Plain Craft Launcher（PCL）用的 Windows x64 便携安装器。它查找本机的 PCL 游戏目录，准备 Minecraft Java 原版、加载器和整合包文件，再生成 PCL 可以启动的独立版本。

便携包内的 `PCL-Pack-Installer.exe` 可直接在 Windows 上运行。用 PCL 启动游戏时需要对应版本的 Java。

## 快速开始

1. 下载并解压 `PCL-Pack-Installer-v*-windows-x64.zip`。便携工具可以放在任意位置。 [下载便携版](https://github.com/hann-8/PCL-Pack-Installer/releases/latest)
2. **把下载的整合包 `.zip` 原样拖到 `Start.cmd` 上。** 例如 `ftb-oceanblock-2-1.23.0.zip`，里面通常有 `manifest.json` 和 `overrides/`。
3. 工具自动扫描本机 PCL 游戏目录。只有一个目标时直接使用，有多个目标时在终端输入对应序号。
4. 安装完成后打开 PCL 的「版本选择」，选中新版本并启动。整合包按名称和版本号创建独立目录。

推荐放法如下，其中 `Tools` 只是方便收纳。

```text
PCL2/
├─ Plain Craft Launcher 2.exe
├─ .minecraft/
└─ Tools/
   └─ PCL-Pack-Installer/
      ├─ Start.cmd
      └─ PCL-Pack-Installer.exe
```

## 安装到哪套 PCL

安装器扫描可访问的本地固定盘和可移动盘，读取 PCL 启动器产品信息、已选游戏目录和自定义目录配置。不同启动器共用同一游戏目录时，该目录只列出一次。扫描跳过系统目录、回收站、常见依赖缓存和目录链接。

每个选项显示游戏目录和对应的启动器位置。列表为空时可以粘贴游戏目录。网络盘、特殊目录或自动化调用可用 `--root` 直接指定游戏目录。

## 支持的输入

| 输入 | 文件来源 |
| --- | --- |
| Minecraft Java 版本号 | Mojang 的版本清单、客户端、依赖库和资源 |
| FTB 发布的 CurseForge ZIP | 读取 ZIP 的项目和文件 ID，与 FTB 同版本的官方清单匹配 |
| 其他 CurseForge ZIP | 使用自己的 `CURSEFORGE_API_KEY` 读取公开下载元数据。缺少必需文件时，按提示从作者下载页或 CurseForge App 获取 |
| Modrinth `.mrpack` | 使用索引中的下载地址和校验值，应用客户端覆盖文件 |

支持清单中明确指定的 Fabric、Quilt、Forge 或 NeoForge 版本。Forge 和 NeoForge 在安装阶段需要运行官方客户端安装器。工具根据 Minecraft 版本选择所需的 Java 主版本，优先检查目标 PCL 的日志、`JAVA_HOME`、`PATH` 和 Windows 注册表，再递归查找常见安装目录及可访问的本地磁盘。解压到自定义目录的 Java 也能自动找到。需要手动选择时，可用 `--java` 传入完整的 `java.exe` 路径。

原版、Fabric、Quilt 的安装及 `--inspect` 无需查找或运行 Java。

同名版本保留已有目录。如需并存，用 `--name` 为新实例指定另一个名称。

## 国内下载镜像

在线安装默认优先使用 BMCLAPI、中国科大镜像和阿里云 Maven 镜像下载受支持的 Minecraft 资源、加载器和依赖库，并按文件校验值检查内容。镜像缺文件、连接失败或校验不符时，工具会尝试其他来源。NeoForge 安装器可用镜像的 Gradle 元数据进行 SHA-256 校验。 [BMCLAPI](https://bmclapidoc.bangbang93.com/) · [中国科大镜像](https://mirrors.ustc.edu.cn/) · [阿里云 Maven 镜像](https://developer.aliyun.com/mirror/maven/)

FTB、CurseForge 和 Modrinth 的模组按各自清单提供的下载地址取得。国内镜像的覆盖取决于具体文件。

## 导出和导入离线包

准备好一个使用独立启动配置的现代版本后，可在便携工具目录用 PowerShell 导出完整快照。将版本目录和输出路径改成你电脑上的实际位置。

```powershell
.\PCL-Pack-Installer.exe 'D:\Games\PCL\.minecraft\versions\整合包版本' --export-offline --output 'D:\Downloads\离线安装包.zip'
```

离线 ZIP 内置 `Install.cmd`、便携安装器、客户端 JAR、该版本引用的游戏库及资源，以及实例的模组、配置和资源包。解压整个 ZIP 后双击 `Install.cmd`，选定 PCL 游戏目录。工具在本地校验并复制文件。游戏启动仍由 PCL 和适配的 Java 负责。

快照从版本文件和共用目录提取安装所需的内容。存档、服务器列表、日志、账号数据和启动器记录留在原机。完整游戏快照适用于个人备份与迁移。分享游戏文件需满足其许可条件。 [Minecraft EULA](https://www.minecraft.net/en-us/eula)

用 Codex 安装或打包时可使用项目技能。 [整合包安装和打包流程](https://github.com/hann-8/PCL-Pack-Installer/blob/codex-skill/skills/pcl-modpack-install/references/pack-sharing.md)

## 命令行

`.mrpack` 也可拖到 `Start.cmd`。双击 `Start.cmd` 则可以粘贴整合包路径或输入原版版本号。需要指定目标等选项时，在工具目录打开 PowerShell。

```powershell
# 显示整合包内容和安装目标
.\Start.cmd 'D:\Downloads\整合包.zip' --inspect

# 直接安装到指定的游戏目录
.\Start.cmd 'D:\Downloads\整合包.zip' --root 'D:\Games\PCL\.minecraft'

# 安装原版
.\Start.cmd '1.21.1'
```

用 `--help` 查看 `--name`、`--java`、`--ftb-pack` 和 `--reuse-files` 等参数。脚本可以直接调用 `PCL-Pack-Installer.exe` 来读取退出码。

## 构建便携包

使用 Go 1.25 或更新版本在 Windows 上构建。在源码目录运行下面的命令，脚本会在 `dist` 生成 Windows x64 便携 ZIP 和校验文件。

```powershell
go test ./...
.\build_release.ps1
```

校验下载文件时，可用 `Get-FileHash -Algorithm SHA256` 计算 ZIP 哈希，对照 Release 里的 `.sha256` 文件。

## Codex 技能

Codex 可以通过 `pcl-modpack-install` 调用便携安装器。把下面这行发给 Codex 安装技能。 [技能目录](skills/pcl-modpack-install)

```text
$skill-installer https://github.com/hann-8/PCL-Pack-Installer/tree/codex-skill/skills/pcl-modpack-install
```

安装后可附上整合包，发送「用 `$pcl-modpack-install` 帮我装进 PCL」。

## 项目与许可证

本项目是独立工具。PCL 负责账号登录、版本选择和游戏启动。 [PCL 上游项目](https://github.com/Meloong-Git/PCL)

本项目源码使用 MIT 许可证。便携包中的 Go 许可证见 `LICENSE-Go.txt`。 [MIT 许可证](LICENSE)
