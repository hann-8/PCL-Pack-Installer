# 项目交接

当前版本为 v0.1.0。PCL Pack Installer 是一个独立的 Windows x64 便携工具，负责发现 PCL 游戏目录、下载依赖并生成可启动的 Minecraft Java 版本。

- `install.py` 处理清单、下载、加载器和实例写入。`pcl_paths.py` 扫描本地磁盘并按 PCL 设置解析游戏目录。不同启动器共用的游戏路径只列一次。
- `Start.cmd` 是便携入口。`build_release.py` 从官方嵌入式 Python 归档构建发布 ZIP 和 SHA-256 文件。Git 跟踪源码和文档，便携 ZIP 由 Release 提供。
- 验证记录包括 PCL 2.99.0.1 的 FTB OceanBlock 2 1.23.0 完整安装与版本列表检查，以及正式包的解包、版本号、清单检查。自动发现和多目录菜单已经在有四个候选目录的 Windows 主机上验证。
- 修改路径发现时运行 `python -X utf8 -m unittest discover -s tests`，再从 PCL 目录之外运行 `install.py` 的 `--inspect` 检查候选和所选结果。更新版本时同步 `install.py` 的 `VERSION`、Git 标签和 Release。

仓库为 `hann-8/PCL-Pack-Installer`。发布包和下载校验值见 GitHub 的 Release 页面。

## Codex 技能发布

`codex-skill` 分支的 `skills/pcl-modpack-install` 是公开发行源。技能使用便携 EXE 和各电脑实际的游戏路径。`references/pack-sharing.md` 保留了同款整合包 ZIP 和联机一键包的打包流程。修改技能后使用 `skill-creator` 的 `quick_validate.py` 检查目录，再用技能安装器试装此分支。
