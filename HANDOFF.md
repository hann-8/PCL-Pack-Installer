# 项目交接

当前版本为 v0.2.1。PCL Pack Installer 是 Windows x64 便携安装器，可发现 PCL 游戏目录并生成 Minecraft Java 原版或整合包实例。

- `main.go` 处理参数和安装流程，`paths_windows.go` 发现 PCL，`packs.go` 解析 ZIP 与 MRPACK，`minecraft.go` 准备原版和加载器，`download.go` 处理连接复用、校验和镜像重试。
- `Start.cmd` 是拖拽入口。`build_release.ps1` 使用 Go 构建单 EXE 并生成 Windows x64 ZIP 和 SHA-256 文件。安装流程并行准备整合包文件与游戏本体，校验结束后创建 PCL 实例目录。
- `java_windows.go` 为 Forge 和 NeoForge 选择所需主版本的 Java。依次使用 PCL 记录、环境变量和注册表，再递归查找安装目录和可访问的本地磁盘。原版、Fabric、Quilt 和 `--inspect` 跳过 Java 检测。
- v0.2.1 的单元测试和便携包构建已完成，完整安装待实机试装。v0.2.0 已验证原版 1.21.1 和 FTB OceanBlock 2 1.23.0 汉化联机包。联机包与来源实例的 316 个模组文件逐项 SHA-256 一致。
- 修改后执行 `go test ./...`，再按改动选择实际 ZIP、PCL 目录查找或加载器安装检查。按 `AGENTS.md` 提交及推送。更新发行版本时同步 `releaseVersion`、标签和 Release。

仓库为 `hann-8/PCL-Pack-Installer`。发布包和下载校验值见 GitHub 的 Release 页面。

## Codex 技能发布

`codex-skill` 分支的 `skills/pcl-modpack-install` 是公开发行源。技能使用便携 EXE 和各电脑实际的游戏路径。`references/pack-sharing.md` 保留了同款整合包 ZIP 和联机一键包的打包流程。修改技能后使用 `skill-creator` 的 `quick_validate.py` 检查目录，再用技能安装器试装此分支。
