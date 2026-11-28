# 制作同款联机整合包

以下流程适用于已经安装的 CurseForge ZIP 实例。目标是让朋友得到相同的 Minecraft、加载器、模组文件和用户确认要分享的整合包配置。

## 固定来源

1. 读取原始 ZIP 的 `manifest.json`，对照已安装实例的版本 JSON。保留 `minecraft.version`、加载器主版本、包版本、推荐内存和 `overrides/` 基线。
2. 用对应版本的公开清单将 CurseForge 项目 ID 和文件 ID 对到文件路径和官方校验值。FTB 包可用同名同版本的 FTB 清单。逐项比较当前实例的模组文件，确认实际使用了哪些依赖以及哪些已被汉化补丁替换。
3. 在原始 `overrides/` 上覆盖实际安装的汉化文件，沿用补丁安装时选定的文件。对确实有嵌入替换的模组，将其放进 `overrides/mods/`，并从 `manifest.json` 的 `files` 去掉对应的那条文件记录。其余依赖保留原 ID，供安装器从上游按精确版本下载。
4. 只收录整合包本身和用户选定的配置。语言与资源包状态可以从当前实例的 `options.txt` 选取 `lang` 和资源包字段。房主的存档和玩家账号由各自电脑保管。

## 生成给朋友的文件

优先生成一份直接可安装的 `.zip`，根目录包含 `manifest.json` 和 `overrides/`。已有 PCL Pack Installer 的朋友可以把它原样拖到 `Start.cmd`。原包名称和版本继续与上游对应，安装显示名称可通过 `--name` 指定。

需要附带工具时，在外层 ZIP 里同时放入上述整合包 ZIP、项目 Release 的便携安装器和 `Install.cmd`。用 Release 的 SHA-256 校验工具包。`Install.cmd` 通过相对自身目录的路径调用 `PCL-Pack-Installer.exe`，把内层整合包 ZIP 路径传给它。保留 PCL 目录自动发现，给联机实例取一个独立名称。Forge 和 NeoForge 包随附 v0.2.1 或更新的安装器，由工具自动查找 Java。说明中写清 Windows、PCL 和所需的 Java 主版本，朋友解压后双击 `Install.cmd`。

## 校验与交付

- 用 `--inspect` 确认直接拖拽的 ZIP 能识别。对一键包，解压后用 `Install.cmd --inspect` 查看相同的版本和加载器。
- 条件允许时，在独立游戏目录完整安装一遍。可用 `--reuse-files` 复用现有实例中 SHA 匹配的依赖，避免重复下载。比对模组文件名与 SHA-256，核对实际的加载器以及汉化资源包和语言选项。
- 将验证过的文件交给用户。需要说明怎么联机时，让房主在现有存档中选择「对局域网开放」，朋友用同款实例直接连接房主在共用网络上的 IP 和游戏显示的端口。
