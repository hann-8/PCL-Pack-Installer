package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
)

const releaseVersion = "0.3.0"
const installStagePrefix = ".pcl-pack-"

var versionPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._+-]{0,79}$")

type installOptions struct {
	source, root, name, java, reuse string
	output                          string
	ftbID                           int64
	inspect, version                bool
	offline, exportOffline          bool
}

func parseOptions(args []string) (installOptions, error) {
	var opts installOptions
	flags := flag.NewFlagSet("PCL-Pack-Installer", flag.ContinueOnError)
	flags.StringVar(&opts.root, "root", "", "直接使用指定的 PCL 游戏目录")
	flags.StringVar(&opts.name, "name", "", "PCL 版本列表中显示的名称")
	flags.StringVar(&opts.java, "java", "", "覆盖 Forge 或 NeoForge 自动找到的 java.exe")
	flags.StringVar(&opts.reuse, "reuse-files", "", "从本地实例目录复用校验值匹配的文件")
	flags.Int64Var(&opts.ftbID, "ftb-pack", 0, "FTB 官方整合包 ID")
	flags.BoolVar(&opts.inspect, "inspect", false, "查看整合包和目标目录")
	flags.BoolVar(&opts.version, "version", false, "显示版本")
	flags.BoolVar(&opts.offline, "offline", false, "导入已解压的离线包 PackData 目录")
	flags.BoolVar(&opts.exportOffline, "export-offline", false, "把已安装的独立版本导出为一键离线 ZIP")
	flags.StringVar(&opts.output, "output", "", "离线导出 ZIP 的输出路径")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法  PCL-Pack-Installer.exe [整合包 ZIP / MRPACK 或原版版本号] [选项]")
		flags.PrintDefaults()
	}
	// Keep the ZIP-first command line supported by drag and drop and earlier releases.
	var switches []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			switches = append(switches, arg)
			name, _, assigned := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			if !assigned {
				switch name {
				case "root", "name", "java", "reuse-files", "ftb-pack", "output":
					if i+1 < len(args) {
						i++
						switches = append(switches, args[i])
					}
				}
			}
			continue
		}
		if opts.source != "" {
			return opts, fmt.Errorf("只能指定一个整合包或 Minecraft 版本号")
		}
		opts.source = arg
	}
	err := flags.Parse(switches)
	return opts, err
}

func validName(name string) error {
	if name == "" || name == "." || name == ".." || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") ||
		strings.ContainsAny(name, "\\/:<>\"|?*") || strings.IndexFunc(name, func(r rune) bool { return r < 32 }) >= 0 {
		return fmt.Errorf("无效的 Windows 文件名 %q", name)
	}
	base := strings.ToUpper(strings.TrimSpace(strings.SplitN(name, ".", 2)[0]))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return fmt.Errorf("Windows 保留文件名 %q", name)
	}
	if (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && strings.Contains("123456789¹²³", base[3:]) && len([]rune(base[3:])) == 1 {
		return fmt.Errorf("Windows 保留文件名 %q", name)
	}
	return nil
}

func relativePath(text string) (string, error) {
	text = strings.ReplaceAll(text, "\\", "/")
	if strings.HasPrefix(text, "/") {
		return "", fmt.Errorf("无效的相对路径 %q", text)
	}
	var parts []string
	for _, part := range strings.Split(text, "/") {
		if part == "" || part == "." {
			continue
		}
		if err := validName(part); err != nil {
			return "", err
		}
		parts = append(parts, part)
	}
	return filepath.Join(parts...), nil
}

func versionPart(text string) error {
	if !versionPattern.MatchString(text) {
		return fmt.Errorf("无效的版本号 %q", text)
	}
	return validName(text)
}

func ask(reader *bufio.Reader, prompt string) (string, error) {
	fmt.Print(prompt)
	value, err := reader.ReadString('\n')
	if err != nil && value == "" {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func run(ctx context.Context, args []string) error {
	opts, err := parseOptions(args)
	if err != nil {
		return err
	}
	if opts.version {
		fmt.Printf("PCL Pack Installer %s\n", releaseVersion)
		return nil
	}
	reader := bufio.NewReader(os.Stdin)
	if opts.exportOffline {
		if opts.offline || opts.inspect || opts.source == "" || opts.output == "" {
			return fmt.Errorf("导出时请指定版本目录、--export-offline、--output 及可选的 --name")
		}
		return exportOfflinePack(ctx, opts.source, opts.output, opts.name)
	}
	if opts.offline {
		return importOfflinePack(ctx, reader, opts)
	}
	if opts.source == "" {
		opts.source, err = ask(reader, "把整合包 ZIP 拖到窗口，或输入原版 Minecraft 版本号，然后回车\n> ")
		if err != nil {
			return err
		}
	}
	source := strings.Trim(strings.TrimSpace(opts.source), "\"")
	if source == "" {
		return nil
	}
	minecraft := source
	name := source
	var pack *modpack
	if info, statErr := os.Stat(source); statErr == nil && !info.IsDir() {
		pack, err = openPack(source)
		if err != nil {
			return err
		}
		defer pack.archive.Close()
		minecraft = pack.minecraft
		name = strings.TrimSpace(pack.title + " " + pack.version)
		switch pack.loader {
		case "", "fabric", "quilt", "forge", "neoforge":
		default:
			return fmt.Errorf("暂不支持加载器 %s", pack.loader)
		}
	}
	if pack == nil && (strings.ContainsAny(source, "/\\") || strings.EqualFold(filepath.Ext(source), ".zip") || strings.EqualFold(filepath.Ext(source), ".mrpack")) {
		return fmt.Errorf("找不到整合包文件 %s", source)
	}
	if err := versionPart(minecraft); err != nil {
		return err
	}
	if opts.name != "" {
		name = opts.name
	}
	if err := validName(name); err != nil {
		return err
	}
	location, err := chooseLocation(ctx, opts.root, reader)
	if err != nil {
		return err
	}
	target := filepath.Join(location.gameDir, "versions", name)
	if pack != nil {
		fmt.Printf("%s · %s %s · %d 条文件记录\n", pack.kind, pack.title, pack.version, pack.fileCount())
		if pack.loader != "" {
			fmt.Printf("加载器 · %s %s\n", pack.loader, pack.loaderVersion)
		}
	}
	fmt.Printf("Minecraft · %s\nPCL 版本目录 · %s\n", minecraft, target)
	if opts.inspect {
		return nil
	}
	return installAt(ctx, location, name, func(location pclLocation, stage, instance string) (int, error) {
		fmt.Println("下载源 · BMCLAPI、中国科大镜像、阿里云 Maven 优先，失败时回退上游")
		java, err := prepareInstance(ctx, newDownloader(), location, stage, instance, name, minecraft, pack, opts)
		if err != nil {
			return 0, err
		}
		return java, writeIsolation(instance, pack)
	})
}

func installAt(ctx context.Context, location pclLocation, name string, prepare func(pclLocation, string, string) (int, error)) error {
	target := filepath.Join(location.gameDir, "versions", name)
	if err := checkNewTarget(target); err != nil {
		return err
	}
	if err := os.MkdirAll(location.gameDir, 0755); err != nil {
		return err
	}
	gameRoot, err := filepath.EvalSymlinks(location.gameDir)
	if err != nil {
		return err
	}
	location.gameDir = gameRoot
	target, err = inside(gameRoot, filepath.Join("versions", name))
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(gameRoot, installStagePrefix)
	if err != nil {
		return err
	}
	// Only this run's staging directory is removed on failure or success.
	defer os.RemoveAll(stage)
	instance := filepath.Join(stage, "instance")
	if err := os.Mkdir(instance, 0755); err != nil {
		return err
	}
	java, err := prepare(location, stage, instance)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkNewTarget(target); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	if err := os.Rename(instance, target); err != nil {
		return err
	}
	fmt.Printf("安装完成 · %s\n启动所需 Java · %d\n", target, java)
	return nil
}

func prepareInstance(ctx context.Context, d *downloader, location pclLocation, stage, instance, name, minecraft string, pack *modpack, opts installOptions) (int, error) {
	if pack == nil {
		return prepareGame(ctx, d, location, stage, instance, name, minecraft, nil, opts.java)
	}
	// Modpack files and the verified game profile have separate staging directories.
	game := filepath.Join(stage, "game")
	if err := os.Mkdir(game, 0755); err != nil {
		return 0, err
	}
	type result struct {
		java int
		err  error
	}
	stageCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	prepared := make(chan result, 1)
	go func() {
		java, err := prepareGame(stageCtx, d, location, stage, game, name, minecraft, pack, opts.java)
		if err != nil {
			cancel()
		}
		prepared <- result{java, err}
	}()
	packErr := pack.prepare(stageCtx, d, instance, opts)
	if packErr != nil {
		cancel()
	}
	ready := <-prepared
	if ready.err != nil && !errors.Is(ready.err, context.Canceled) {
		return 0, ready.err
	}
	if packErr != nil {
		return 0, packErr
	}
	if ready.err != nil {
		return 0, ready.err
	}
	for _, suffix := range []string{".json", ".jar"} {
		file := name + suffix
		target := filepath.Join(instance, file)
		if err := checkNewTarget(target); err != nil {
			return 0, fmt.Errorf("整合包占用了游戏版本文件 %s", file)
		}
		if err := os.Rename(filepath.Join(game, file), target); err != nil {
			return 0, err
		}
	}
	return ready.java, nil
}

func checkNewTarget(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return fmt.Errorf("目标版本已存在。可通过 --name 另取名称")
}

func main() {
	enableUTF8Console()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "安装失败 ·", err)
		os.Exit(1)
	}
}
