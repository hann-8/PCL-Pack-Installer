# 项目交接

当前版本为 v0.3.0。PCL Pack Installer 是 Windows x64 便携安装器，支持为 PCL 在线安装原版或整合包，也可导出和导入已安装版本的完整离线快照。

- `Start.cmd` 是在线拖拽入口。下载逻辑在 `download.go` 和 `mirrors.go`。优先尝试 BMCLAPI、中国科大和阿里云 Maven 镜像。NeoForge 安装器优先使用 Gradle 元数据校验 SHA-256，其他来源按清单和 Maven 校验文件回退。
- `offline.go` 从现代独立版本导出 ZIP，包含 `Install.cmd`、便携 EXE 和带 SHA-256 清单的 `PackData`。导入复用同一套 PCL 目录发现和分阶段安装。导出包括版本引用的库和资源，以及按 FML 参数定位的 NeoForge 或 Forge 生成库。完整快照保存在本地，项目 Release 发布工具。
- `build_release.ps1` 使用 Go 构建单 EXE 并生成 Windows x64 ZIP 和 SHA-256 文件。宿主机和联机包共用同一个发行版。
- `java_windows.go` 为 Forge 和 NeoForge 选择所需主版本的 Java。依次使用 PCL 记录、环境变量和注册表，再递归查找安装目录和可访问的本地磁盘。原版、Fabric、Quilt 和 `--inspect` 跳过 Java 检测。
- v0.3.0 单元测试和便携包构建通过。NeoForge 21.1.265 的镜像 JAR、镜像 Gradle 元数据和上游 SHA-256 一致。FTB OceanBlock 2 1.23.0 离线快照的 9,154 个文件均已校验，含来源实例的 316 个模组、NeoForge 客户端运行库和简体中文配置。游戏启动待用户实机确认。
- 修改后执行 `go test ./...`，再按改动选择实际 ZIP、PCL 目录查找或加载器安装检查。按 `AGENTS.md` 提交及推送。更新发行版本时同步 `releaseVersion`、标签和 Release。

仓库为 `hann-8/PCL-Pack-Installer`。发布包和下载校验值见 GitHub 的 Release 页面。

## Codex 技能发布

`codex-skill` 分支的 `skills/pcl-modpack-install` 是公开发行源。技能使用便携 EXE 和各电脑实际的游戏路径。`references/pack-sharing.md` 保留了同款整合包 ZIP 和联机一键包的打包流程。修改技能后使用 `skill-creator` 的 `quick_validate.py` 检查目录，再用技能安装器试装此分支。
