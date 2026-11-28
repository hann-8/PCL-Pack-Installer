# PCL Pack Installer

给 Plain Craft Launcher（PCL）用的 Windows x64 便携安装器。它查找本机的 PCL 游戏目录，准备 Minecraft Java 原版、加载器和整合包文件，再生成 PCL 可以启动的独立版本。

## 快速开始

1. 下载 `PCL-Pack-Installer-v*-windows-x64.zip`，解压整个文件夹。解压到任意位置均可，常用时可放在 PCL 旁边的 `Tools\PCL-Pack-Installer` 下。保留 `Start.cmd` 和 `runtime` 的相对位置。 [下载便携版](https://github.com/hann-8/PCL-Pack-Installer/releases/latest)
2. 把 CurseForge ZIP 或 Modrinth `.mrpack` 拖到 `Start.cmd` 上。也可以双击后粘贴整合包路径，或者输入 `1.21.1` 这样的原版版本号。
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
      ├─ install.py
      ├─ pcl_paths.py
      └─ runtime/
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

支持清单中明确指定的 Fabric、Quilt、Forge 或 NeoForge 版本。Forge 和 NeoForge 需要可用的官方客户端安装器及对应的 Java。工具优先使用目标 PCL 探测到的 Java，也支持 `JAVA_HOME`、`PATH` 和 `--java`。

同名版本保留已有目录。如需并存，用 `--name` 为新实例指定另一个名称。

## 命令行

在解压后的工具目录打开 PowerShell。

```powershell
# 显示整合包内容和安装目标
.\Start.cmd 'D:\Downloads\整合包.zip' --inspect

# 直接安装到指定的游戏目录
.\Start.cmd 'D:\Downloads\整合包.zip' --root 'D:\Games\PCL\.minecraft'

# 安装原版
.\Start.cmd '1.21.1'
```

用 `--help` 查看 `--name`、`--java`、`--ftb-pack` 和 `--reuse-files` 等参数。脚本调用可直接运行 `runtime\python.exe -X utf8 install.py`，便于读取退出码。

## 构建便携包

在 Windows 上使用 Python 3.13，在源码目录执行以下命令。脚本会校验官方嵌入式 Python 的 SHA-256，并在 `dist` 生成便携 ZIP 和校验文件。

```powershell
python -X utf8 -m unittest discover -s tests
python -X utf8 build_release.py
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

本项目源码使用 MIT 许可证。便携包内的 Python 及随附组件使用自身的发行许可证，见包内的 `runtime/LICENSE.txt`。 [MIT 许可证](LICENSE) · [Python 发行页](https://www.python.org/downloads/release/python-31317/)
