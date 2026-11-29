package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const offlineFolder = "PCL-Offline-Pack/"
const offlineManifestName = "pcl-offline.json"

type offlineFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type offlineManifest struct {
	FormatVersion int           `json:"formatVersion"`
	Name          string        `json:"name"`
	Java          int           `json:"java"`
	Files         []offlineFile `json:"files"`
}

var offlineInstanceFolders = []string{
	"mods", "config", "defaultconfigs", "resourcepacks", "shaderpacks", "datapacks", "data",
	"kubejs", "scripts", "patchouli_books", "fancymenu_data", "global_packs",
	"buildguide", "moonlight-global-datapacks", "esm", "vaultpatcher",
}

func importOfflinePack(ctx context.Context, input *bufio.Reader, opts installOptions) error {
	if opts.source == "" {
		return fmt.Errorf("请指定解压后的 PackData 目录")
	}
	dataDir, err := filepath.EvalSymlinks(opts.source)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(dataDir, offlineManifestName))
	if err != nil {
		return fmt.Errorf("读取离线包清单 · %w", err)
	}
	var manifest offlineManifest
	if err := decodeJSON(data, &manifest); err != nil {
		return err
	}
	if manifest.FormatVersion != 1 || validName(manifest.Name) != nil || manifest.Java <= 0 {
		return fmt.Errorf("离线包清单不受支持")
	}
	name := manifest.Name
	if opts.name != "" {
		name = opts.name
	}
	if err := validName(name); err != nil {
		return err
	}
	location, err := chooseLocation(ctx, opts.root, input)
	if err != nil {
		return err
	}
	fmt.Printf("离线包 · %s · %d 个文件\nPCL 版本目录 · %s\n", manifest.Name, len(manifest.Files), filepath.Join(location.gameDir, "versions", name))
	if opts.inspect {
		return nil
	}
	return installAt(ctx, location, name, func(location pclLocation, _, instance string) (int, error) {
		items, err := offlineCopies(manifest, dataDir, location.gameDir, instance, name)
		if err != nil {
			return 0, err
		}
		// Offline items only carry a local source path and a checksum.
		local := &downloader{dirs: make(map[string]bool)}
		if err := local.fetchAll(ctx, "导入本地游戏文件", items); err != nil {
			return 0, err
		}
		profilePath := filepath.Join(instance, name+".json")
		data, err := os.ReadFile(profilePath)
		if err != nil {
			return 0, err
		}
		var profile versionDocument
		if err := decodeJSON(data, &profile); err != nil {
			return 0, err
		}
		if manifest.Name != name {
			profile["id"], _ = json.Marshal(name)
			if err := writeProfile(profile, profilePath); err != nil {
				return 0, err
			}
		}
		return manifest.Java, writeIsolation(instance, nil)
	})
}

func offlineCopies(manifest offlineManifest, dataDir, root, instance, name string) ([]download, error) {
	files := make([]download, 0, len(manifest.Files))
	seen := make(map[string]bool)
	client, profile := false, false
	for _, file := range manifest.Files {
		relative, err := relativePath(file.Path)
		if err != nil || relative == "" || filepath.ToSlash(relative) != file.Path {
			return nil, fmt.Errorf("离线包文件路径无效 %q", file.Path)
		}
		if file.Size < 0 || len(file.SHA256) != 64 {
			return nil, fmt.Errorf("离线包文件缺少大小或 SHA-256 %s", file.Path)
		}
		if _, err := checksumHash(file.SHA256); err != nil {
			return nil, fmt.Errorf("%s · %w", file.Path, err)
		}
		section, rest, ok := strings.Cut(file.Path, "/")
		if !ok || rest == "" {
			return nil, fmt.Errorf("离线包文件路径无效 %q", file.Path)
		}
		targetRoot, targetPath := root, relative
		switch section {
		case "instance":
			targetRoot = instance
			switch rest {
			case "client.jar":
				targetPath, client = name+".jar", true
			case "profile.json":
				targetPath, profile = name+".json", true
			default:
				folder, child, _ := strings.Cut(rest, "/")
				if rest != "options.txt" && (child == "" || !slices.Contains(offlineInstanceFolders, strings.ToLower(folder))) {
					return nil, fmt.Errorf("离线包实例路径无效 %s", rest)
				}
				targetPath = filepath.FromSlash(rest)
			}
		case "assets":
			category, file, _ := strings.Cut(rest, "/")
			if file == "" || !slices.Contains([]string{"objects", "indexes", "log_configs"}, category) {
				return nil, fmt.Errorf("离线包资源路径无效 %s", rest)
			}
		case "libraries":
		default:
			return nil, fmt.Errorf("离线包目录不受支持 %s", section)
		}
		target := filepath.Join(targetRoot, targetPath)
		key := strings.ToLower(target)
		if seen[key] {
			return nil, fmt.Errorf("离线包含重复目标 %s", file.Path)
		}
		seen[key] = true
		source, err := inside(dataDir, relative)
		if err != nil {
			return nil, err
		}
		files = append(files, download{root: targetRoot, target: target, reuse: source, size: file.Size, checksum: file.SHA256, protectExisting: true})
	}
	if !client || !profile {
		return nil, fmt.Errorf("离线包缺少客户端或版本配置")
	}
	return files, nil
}

func offlineGameFiles(root string, profile versionDocument) ([]download, error) {
	index, err := assetIndexDownload(profile, root)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(index.target)
	if err != nil {
		return nil, fmt.Errorf("读取本机资源索引 · %w", err)
	}
	var layout struct {
		Virtual        bool
		MapToResources bool `json:"map_to_resources"`
	}
	if err := decodeJSON(data, &layout); err != nil {
		return nil, err
	}
	if layout.Virtual || layout.MapToResources {
		return nil, fmt.Errorf("离线导出需要使用现代资源目录的版本")
	}
	assets, err := assetDownloads(profile, root, data)
	if err != nil {
		return nil, err
	}
	libraries, err := libraryDownloads(profile, root, filepath.Join(root, "libraries"), "", false, true)
	if err != nil {
		return nil, err
	}
	runtime, err := offlineLoaderLibraries(root, profile)
	if err != nil {
		return nil, err
	}
	files := append(libraries, index)
	files = append(files, assets...)
	return append(files, runtime...), nil
}

// Forge-family launchers locate some installer-generated JARs by coordinates in
// the FML arguments, independently of the library list in the version profile.
func offlineLoaderLibraries(root string, profile versionDocument) ([]download, error) {
	arguments, err := field[struct{ Game []json.RawMessage }](profile, "arguments")
	if err != nil {
		return nil, err
	}
	values := make(map[string]string)
	for index, arg := range arguments.Game {
		var key, value string
		if index+1 < len(arguments.Game) &&
			json.Unmarshal(arg, &key) == nil && strings.HasPrefix(key, "--fml.") &&
			json.Unmarshal(arguments.Game[index+1], &value) == nil {
			values[key] = value
		}
	}
	minecraft := values["--fml.mcVersion"]
	mapping := values["--fml.neoFormVersion"]
	var folders []string
	if neo := values["--fml.neoForgeVersion"]; neo != "" {
		folders = append(folders, "net/neoforged/neoforge/"+neo)
	}
	if forge := values["--fml.forgeVersion"]; forge != "" {
		group := values["--fml.forgeGroup"]
		if group == "" {
			group = "net.minecraftforge"
		}
		folders = append(folders, strings.ReplaceAll(group, ".", "/")+"/forge/"+minecraft+"-"+forge)
		mapping = values["--fml.mcpVersion"]
	}
	if minecraft != "" && mapping != "" {
		folders = append(folders, "net/minecraft/client/"+minecraft+"-"+mapping)
	}
	var files []download
	for _, folder := range folders {
		relative, err := relativePath(folder)
		if err != nil {
			return nil, err
		}
		full := filepath.Join(root, "libraries", relative)
		entries, err := os.ReadDir(full)
		if err != nil {
			return nil, fmt.Errorf("读取加载器运行库 · %w", err)
		}
		current := len(files)
		for _, entry := range entries {
			if entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(entry.Name()), ".jar") {
				files = append(files, download{root: root, target: filepath.Join(full, entry.Name())})
			}
		}
		if len(files) == current {
			return nil, fmt.Errorf("缺少加载器运行库 %s", full)
		}
	}
	return files, nil
}

type offlineInput struct {
	path, source, checksum string
	size                   int64
	data                   []byte
}

func offlineInstanceInputs(instance string) ([]offlineInput, error) {
	var files []offlineInput
	entries, err := os.ReadDir(instance)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !slices.Contains(offlineInstanceFolders, strings.ToLower(entry.Name())) {
			continue
		}
		err := filepath.WalkDir(filepath.Join(instance, entry.Name()), func(file string, item fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if item.Type().IsRegular() {
				relative, err := filepath.Rel(instance, file)
				if err != nil {
					return err
				}
				files = append(files, offlineInput{path: "instance/" + filepath.ToSlash(relative), source: file})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	options, err := os.ReadFile(filepath.Join(instance, "options.txt"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var kept strings.Builder
	for line := range strings.SplitSeq(string(options), "\n") {
		key, _, _ := strings.Cut(line, ":")
		if slices.Contains([]string{"lang", "resourcePacks", "incompatibleResourcePacks"}, key) {
			kept.WriteString(strings.TrimRight(line, "\r") + "\n")
		}
	}
	if kept.Len() != 0 {
		files = append(files, offlineInput{path: "instance/options.txt", data: []byte(kept.String())})
	}
	return files, nil
}

func exportOfflinePack(ctx context.Context, instance, output, name string) error {
	instance, err := filepath.Abs(instance)
	if err != nil {
		return err
	}
	versions := filepath.Dir(instance)
	current := filepath.Base(instance)
	if !strings.EqualFold(filepath.Base(versions), "versions") || validName(current) != nil {
		return fmt.Errorf("请选择 PCL 游戏目录下 versions 中的独立版本")
	}
	if name == "" {
		name = current
	}
	if err := validName(name); err != nil {
		return err
	}
	profilePath := filepath.Join(instance, current+".json")
	data, err := os.ReadFile(profilePath)
	if err != nil {
		return fmt.Errorf("读取已安装版本 · %w", err)
	}
	var profile versionDocument
	if err := decodeJSON(data, &profile); err != nil {
		return err
	}
	inherited, err := field[string](profile, "inheritsFrom")
	if err != nil || inherited != "" {
		return fmt.Errorf("离线导出需要已经合并为独立版本的启动配置")
	}
	clientJar, err := field[string](profile, "jar")
	if err != nil || (clientJar != "" && clientJar != current) {
		return fmt.Errorf("离线导出需要版本目录中的客户端 JAR")
	}
	java, err := field[struct{ MajorVersion int }](profile, "javaVersion")
	if err != nil {
		return err
	}
	if java.MajorVersion <= 0 {
		java.MajorVersion = 8
	}
	root := filepath.Dir(versions)
	shared, err := offlineGameFiles(root, profile)
	if err != nil {
		return err
	}
	files, err := offlineInstanceInputs(instance)
	if err != nil {
		return err
	}
	client, err := field[struct{ Client artifact }](profile, "downloads")
	if err != nil {
		return err
	}
	delete(profile, "jar")
	profile["id"], _ = json.Marshal(name)
	versionJSON, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return err
	}
	files = append(files,
		offlineInput{path: "instance/profile.json", data: versionJSON},
		offlineInput{path: "instance/client.jar", source: filepath.Join(instance, current+".jar"), checksum: client.Client.SHA1, size: client.Client.Size},
	)
	seen := make(map[string]bool)
	for _, file := range shared {
		relative, err := filepath.Rel(root, file.target)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if !seen[strings.ToLower(relative)] {
			seen[strings.ToLower(relative)] = true
			files = append(files, offlineInput{path: relative, source: file.target, checksum: file.checksum, size: file.size})
		}
	}
	slices.SortFunc(files, func(a, b offlineInput) int { return strings.Compare(a.path, b.path) })
	fmt.Printf("离线导出 · %s · %d 个文件\n", name, len(files))
	manifest := offlineManifest{FormatVersion: 1, Name: name, Java: java.MajorVersion}
	if err := writeOfflinePack(ctx, output, manifest, files); err != nil {
		return err
	}
	fmt.Printf("导出完成 · %s\n", output)
	return nil
}

func writeOfflinePack(ctx context.Context, output string, manifest offlineManifest, files []offlineInput) error {
	file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = file.Close()
		if !ok {
			_ = os.Remove(output)
		}
	}()
	archive := zip.NewWriter(file)
	for _, input := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := writeOfflineMember(archive, offlineFolder+"PackData/"+input.path, input)
		if err != nil {
			return fmt.Errorf("%s · %w", input.path, err)
		}
		manifest.Files = append(manifest.Files, entry)
	}
	list, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	installer, err := os.Executable()
	if err != nil {
		return err
	}
	guide := fmt.Sprintf("\ufeff%s\r\n\r\n在 Windows x64 上解压整个 ZIP，双击 Install.cmd，选择 PCL 游戏目录。\r\n安装会从本地复制游戏文件。完成后在 PCL 中选择 %s 并使用 Java %d 启动。\r\n", manifest.Name, manifest.Name, manifest.Java)
	companion := []offlineInput{
		{path: "PackData/" + offlineManifestName, data: list},
		{path: "Install.cmd", data: []byte(offlineInstallCommand)},
		{path: "使用说明.txt", data: []byte(guide)},
		{path: "Installer/PCL-Pack-Installer.exe", source: installer},
	}
	for _, name := range []string{"LICENSE", "LICENSE-Go.txt"} {
		if filename := filepath.Join(filepath.Dir(installer), name); regularFile(filename) {
			companion = append(companion, offlineInput{path: "Installer/" + name, source: filename})
		}
	}
	for _, input := range companion {
		if _, err := writeOfflineMember(archive, offlineFolder+input.path, input); err != nil {
			return err
		}
	}
	if err := errors.Join(archive.Close(), file.Close()); err != nil {
		return err
	}
	ok = true
	return nil
}

func writeOfflineMember(archive *zip.Writer, name string, input offlineInput) (offlineFile, error) {
	var source io.Reader = bytes.NewReader(input.data)
	if input.source != "" {
		file, err := os.Open(input.source)
		if err != nil {
			return offlineFile{}, err
		}
		defer file.Close()
		source = file
	}
	writer, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		return offlineFile{}, err
	}
	sum := sha256.New()
	var output io.Writer = io.MultiWriter(writer, sum)
	expected, err := checksumHash(input.checksum)
	if err != nil {
		return offlineFile{}, err
	}
	if expected != nil {
		output = io.MultiWriter(output, expected)
	}
	size, err := copyData(output, source)
	if err != nil {
		return offlineFile{}, err
	}
	if input.size > 0 && size != input.size ||
		expected != nil && !strings.EqualFold(input.checksum, hex.EncodeToString(expected.Sum(nil))) {
		return offlineFile{}, fmt.Errorf("本机游戏文件大小或校验值不符")
	}
	return offlineFile{Path: input.path, Size: size, SHA256: hex.EncodeToString(sum.Sum(nil))}, nil
}

const offlineInstallCommand = "@echo off\r\n" +
	"setlocal DisableDelayedExpansion\r\n" +
	"chcp 65001 >nul\r\n" +
	"if not exist \"%~dp0PackData\\pcl-offline.json\" (\r\n" +
	"    echo Extract the entire ZIP before running Install.cmd.\r\n" +
	"    pause\r\n" +
	"    exit /b 1\r\n" +
	")\r\n" +
	"\"%~dp0Installer\\PCL-Pack-Installer.exe\" --offline \"%~dp0PackData\" %*\r\n" +
	"set \"EXIT_CODE=%ERRORLEVEL%\"\r\n" +
	"echo.\r\n" +
	"pause\r\n" +
	"exit /b %EXIT_CODE%\r\n"
