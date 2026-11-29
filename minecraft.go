package main

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

const mojangManifest = "https://launchermeta.mojang.com/mc/game/version_manifest_v2.json"
const mavenCentral = "https://repo.maven.apache.org/maven2/"

var sha1Pattern = regexp.MustCompile("^[a-fA-F0-9]{40}$")

type versionDocument map[string]json.RawMessage

func field[T any](document versionDocument, key string) (T, error) {
	var value T
	if raw := document[key]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &value); err != nil {
			return value, fmt.Errorf("%s · %w", key, err)
		}
	}
	return value, nil
}

type artifact struct {
	ID, Path, URL, SHA1 string
	Size                int64
}

type library struct {
	Name, URL, SHA1 string
	Rules           []struct {
		Action   string
		Features map[string]bool
		OS       struct{ Name, Arch, Version string }
	}
	Natives   map[string]string
	Downloads *struct {
		Artifact    *artifact
		Classifiers map[string]artifact
	}
}

func (lib library) allowedOnWindows() bool {
	if len(lib.Rules) == 0 {
		return true
	}
	arch := "x86_64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	allowed := false
	for _, rule := range lib.Rules {
		if (rule.OS.Name != "" && rule.OS.Name != "windows") || len(rule.Features) != 0 || (rule.OS.Arch != "" && rule.OS.Arch != arch) {
			continue
		}
		if rule.OS.Version != "" {
			matched, err := regexp.MatchString(rule.OS.Version, windowsVersion)
			if err != nil || !matched {
				continue
			}
		}
		allowed = rule.Action == "allow"
	}
	return allowed
}

func mavenPath(coordinate string) (string, error) {
	components, extension, _ := strings.Cut(coordinate, "@")
	parts := strings.Split(components, ":")
	if len(parts) < 3 || len(parts) > 4 {
		return "", fmt.Errorf("无效的 Maven 坐标 %s", coordinate)
	}
	if extension == "" {
		extension = "jar"
	}
	classifier := ""
	if len(parts) == 4 {
		classifier = "-" + parts[3]
	}
	return fmt.Sprintf("%s/%s/%s/%s-%s%s.%s", strings.ReplaceAll(parts[0], ".", "/"), parts[1], parts[2], parts[1], parts[2], classifier, extension), nil
}

func libraryDownloads(document versionDocument, root, libraryDir, reuse string, allPlatforms, includeLocal bool) ([]download, error) {
	libraries, err := field[[]library](document, "libraries")
	if err != nil {
		return nil, err
	}
	var items []download
	for _, lib := range libraries {
		if !allPlatforms && !lib.allowedOnWindows() {
			continue
		}
		var parts []artifact
		if lib.Downloads == nil {
			path, err := mavenPath(lib.Name)
			if err != nil {
				return nil, err
			}
			repo := lib.URL
			if repo == "" {
				repo = "https://libraries.minecraft.net/"
			}
			parts = append(parts, artifact{Path: path, URL: strings.TrimRight(repo, "/") + "/" + path, SHA1: lib.SHA1})
		} else {
			if lib.Downloads.Artifact != nil {
				parts = append(parts, *lib.Downloads.Artifact)
			}
			native := strings.ReplaceAll(lib.Natives["windows"], "${arch}", "64")
			if data, ok := lib.Downloads.Classifiers[native]; native != "" && ok {
				parts = append(parts, data)
			}
		}
		for _, part := range parts {
			if part.URL == "" && !includeLocal {
				continue
			}
			relative, err := relativePath(part.Path)
			if err != nil || relative == "" {
				return nil, fmt.Errorf("无效的游戏库路径 %q", part.Path)
			}
			item := download{root: root, target: filepath.Join(libraryDir, relative), urls: []string{part.URL}, size: part.Size, checksum: part.SHA1}
			if address, err := url.Parse(part.URL); err == nil && part.SHA1 != "" {
				switch address.Hostname() {
				case "maven.neoforged.net", "maven.minecraftforge.net", "maven.fabricmc.net":
					item.urls = append(item.urls, mavenCentral+filepath.ToSlash(relative))
				}
			}
			if reuse != "" {
				item.reuse = filepath.Join(reuse, relative)
			}
			items = append(items, item)
		}
	}
	return items, nil
}

func jarProfiles(file string) (versionDocument, versionDocument, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, nil, err
	}
	defer z.Close()
	result := make(map[string]versionDocument)
	for _, entry := range z.File {
		if entry.Name != "install_profile.json" && entry.Name != "version.json" {
			continue
		}
		data, err := readZipMember(entry, 16*1024*1024)
		if err != nil {
			return nil, nil, err
		}
		var doc versionDocument
		if err := decodeJSON(data, &doc); err != nil {
			return nil, nil, err
		}
		result[entry.Name] = doc
	}
	if len(result) != 2 {
		return nil, nil, fmt.Errorf("加载器需要提供现代客户端安装清单")
	}
	return result["install_profile.json"], result["version.json"], nil
}

func checkLoaderBase(child versionDocument, minecraft string) error {
	version, err := field[string](child, "inheritsFrom")
	if err != nil || version != minecraft {
		return fmt.Errorf("加载器与整合包指定的 Minecraft 版本不一致")
	}
	return nil
}

func downloadLoaderInstaller(ctx context.Context, d *downloader, pack *modpack, stage string) (string, error) {
	version := pack.loaderVersion
	address := fmt.Sprintf("https://maven.neoforged.net/releases/net/neoforged/neoforge/%s/neoforge-%s-installer.jar", version, version)
	if pack.loader == "forge" {
		coordinate := pack.minecraft + "-" + version
		address = fmt.Sprintf("https://maven.minecraftforge.net/net/minecraftforge/forge/%s/forge-%s-installer.jar", coordinate, coordinate)
	}
	jar := filepath.Join(stage, pack.loader+"-installer.jar")
	item := download{root: stage, target: jar, urls: []string{address}}
	var moduleErr error
	if pack.loader == "neoforge" {
		// The BMCLAPI Maven mirror carries Gradle metadata but not the .sha1 sidecar.
		moduleURL := strings.TrimSuffix(address, "-installer.jar") + ".module"
		moduleErr = d.read(ctx, downloadSources([]string{moduleURL}, true), nil, "", 1024*1024, func(data []byte) error {
			var module struct {
				Component struct{ Group, Module, Version string }
				Variants  []struct {
					Files []struct {
						Name, URL, SHA256 string
						Size              int64
					}
				}
			}
			if err := decodeJSON(data, &module); err != nil {
				return err
			}
			filename := "neoforge-" + version + "-installer.jar"
			if module.Component.Group == "net.neoforged" && module.Component.Module == "neoforge" && module.Component.Version == version {
				for _, variant := range module.Variants {
					for _, file := range variant.Files {
						_, err := checksumHash(file.SHA256)
						if file.Name == filename && file.URL == filename && file.Size > 0 && len(file.SHA256) == 64 && err == nil {
							item.size, item.checksum = file.Size, file.SHA256
							return nil
						}
					}
				}
			}
			return fmt.Errorf("Gradle 元数据缺少对应安装器的 SHA-256")
		})
		if moduleErr == nil {
			moduleErr = d.fetch(ctx, item)
			if moduleErr == nil {
				return jar, nil
			}
		}
	}
	item.size = 0
	err := d.read(ctx, downloadSources([]string{address + ".sha1"}, true), nil, "", 1024, func(data []byte) error {
		words := strings.Fields(string(data))
		if len(words) == 0 || !sha1Pattern.MatchString(words[0]) {
			return fmt.Errorf("加载器安装器的校验值无效")
		}
		item.checksum = words[0]
		return nil
	})
	if err != nil {
		return "", errors.Join(moduleErr, err)
	}
	if err := d.fetch(ctx, item); err != nil {
		return "", errors.Join(moduleErr, err)
	}
	return jar, nil
}

func installLoader(ctx context.Context, d *downloader, p *modpack, base versionDocument, stage string, location pclLocation, java string) (versionDocument, error) {
	v := p.loaderVersion
	if err := versionPart(v); err != nil {
		return nil, err
	}
	var api string
	switch p.loader {
	case "fabric":
		api = "https://meta.fabricmc.net/v2/versions/loader/"
	case "quilt":
		api = "https://meta.quiltmc.org/v3/versions/loader/"
	}
	if api != "" {
		var profile versionDocument
		address := api + p.minecraft + "/" + v + "/profile/json"
		err := d.read(ctx, downloadSources([]string{address}, true), nil, "", 16*1024*1024, func(data []byte) error {
			var candidate versionDocument
			if err := decodeJSON(data, &candidate); err != nil {
				return err
			}
			if err := checkLoaderBase(candidate, p.minecraft); err != nil {
				return err
			}
			profile = candidate
			return nil
		})
		return profile, err
	}
	jar, err := downloadLoaderInstaller(ctx, d, p, stage)
	if err != nil {
		return nil, err
	}
	installation, profile, err := jarProfiles(jar)
	if err != nil {
		return nil, err
	}
	if err := checkLoaderBase(profile, p.minecraft); err != nil {
		return nil, err
	}
	staged := filepath.Join(stage, "libraries")
	shared := filepath.Join(location.gameDir, "libraries")
	var inputs []download
	for i, doc := range []versionDocument{installation, profile, base} {
		items, err := libraryDownloads(doc, stage, staged, shared, i == 0, i == 0)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, items...)
	}
	if err := d.fetchAll(ctx, "加载器和游戏库", inputs); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(stage, "launcher_profiles.json"), []byte("{\"profiles\":{}}\n"), 0644); err != nil {
		return nil, err
	}
	fmt.Printf("运行官方 %s %s 安装器\n", p.loader, v)
	installCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	command := exec.CommandContext(installCtx, java, "-Djava.awt.headless=true", "-jar", jar, "--installClient", stage, "--offline")
	command.Dir = stage
	output, err := command.CombinedOutput()
	if installCtx.Err() != nil {
		return nil, installCtx.Err()
	}
	id, idErr := field[string](profile, "id")
	if idErr != nil || validName(id) != nil {
		return nil, fmt.Errorf("加载器返回无效版本名称")
	}
	generated := filepath.Join(stage, "versions", id, id+".json")
	if err != nil || !regularFile(generated) {
		lines := strings.Split(strings.TrimSpace(string(output)), "\n")
		return nil, fmt.Errorf("%s 安装失败\n%s", p.loader, strings.Join(lines[max(0, len(lines)-18):], "\n"))
	}
	var derived []download
	err = filepath.WalkDir(staged, func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(file), ".jar") {
			return nil
		}
		relative, err := filepath.Rel(staged, file)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		sum, err := hashFile(file, sha1.New())
		if err != nil {
			return err
		}
		derived = append(derived, download{root: location.gameDir, target: filepath.Join(shared, relative), reuse: file, size: info.Size(), checksum: sum})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := d.fetchAll(ctx, "同步加载器库", derived); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(generated)
	if err != nil {
		return nil, err
	}
	err = decodeJSON(data, &profile)
	return profile, err
}

func coordinateKey(raw json.RawMessage) string {
	var data struct{ Name string }
	_ = json.Unmarshal(raw, &data)
	parts := strings.Split(data.Name, ":")
	if len(parts) < 3 {
		return data.Name
	}
	return strings.Join(append(parts[:2:2], parts[3:]...), ":")
}

func mergedProfile(base, child versionDocument, name string) (versionDocument, error) {
	result := make(versionDocument, len(base)+len(child))
	for key, value := range base {
		result[key] = value
	}
	for key, value := range child {
		switch key {
		case "id", "inheritsFrom", "jar", "arguments", "libraries":
		default:
			result[key] = value
		}
	}
	if len(child) != 0 {
		if child["arguments"] != nil {
			old, err := field[map[string][]json.RawMessage](base, "arguments")
			if err != nil {
				return nil, err
			}
			extra, err := field[map[string][]json.RawMessage](child, "arguments")
			if err != nil {
				return nil, err
			}
			merged := map[string][]json.RawMessage{}
			for _, kind := range []string{"game", "jvm"} {
				merged[kind] = append(append([]json.RawMessage{}, old[kind]...), extra[kind]...)
			}
			result["arguments"], err = json.Marshal(merged)
			if err != nil {
				return nil, err
			}
		} else if child["minecraftArguments"] != nil {
			delete(result, "arguments")
		}
		baseLibraries, err := field[[]json.RawMessage](base, "libraries")
		if err != nil {
			return nil, err
		}
		childLibraries, err := field[[]json.RawMessage](child, "libraries")
		if err != nil {
			return nil, err
		}
		replaced := make(map[string]bool)
		for _, lib := range childLibraries {
			replaced[coordinateKey(lib)] = true
		}
		libraries := slices.Clone(childLibraries)
		for _, lib := range baseLibraries {
			if !replaced[coordinateKey(lib)] {
				libraries = append(libraries, lib)
			}
		}
		result["libraries"], err = json.Marshal(libraries)
		if err != nil {
			return nil, err
		}
	}
	result["id"], _ = json.Marshal(name)
	result["clientVersion"] = base["id"]
	return result, nil
}

func assetIndexDownload(base versionDocument, root string) (download, error) {
	index, err := field[artifact](base, "assetIndex")
	if err != nil {
		return download{}, err
	}
	if err := validName(index.ID); err != nil {
		return download{}, fmt.Errorf("游戏版本缺少有效的资源索引")
	}
	file := filepath.Join(root, "assets", "indexes", index.ID+".json")
	return download{root: root, target: file, urls: []string{index.URL}, size: index.Size, checksum: index.SHA1}, nil
}

func assetDownloads(base versionDocument, root string, indexData []byte) ([]download, error) {
	var assetIndex struct {
		Objects map[string]struct {
			Hash string
			Size int64
		}
	}
	if err := decodeJSON(indexData, &assetIndex); err != nil {
		return nil, err
	}
	assets := filepath.Join(root, "assets")
	items := make([]download, 0, len(assetIndex.Objects)+1)
	for _, entry := range assetIndex.Objects {
		if !sha1Pattern.MatchString(entry.Hash) {
			return nil, fmt.Errorf("资源清单的哈希值无效")
		}
		hash := strings.ToLower(entry.Hash)
		items = append(items, download{
			root: root, target: filepath.Join(assets, "objects", hash[:2], hash),
			urls: []string{"https://resources.download.minecraft.net/" + hash[:2] + "/" + hash},
			size: entry.Size, checksum: hash,
		})
	}
	logging, err := field[struct{ Client struct{ File artifact } }](base, "logging")
	if err != nil {
		return nil, err
	}
	if file := logging.Client.File; file.ID != "" {
		if err := validName(file.ID); err != nil {
			return nil, err
		}
		items = append(items, download{root: root, target: filepath.Join(assets, "log_configs", file.ID), urls: []string{file.URL}, size: file.Size, checksum: file.SHA1})
	}
	return items, nil
}

func prepareAssets(ctx context.Context, d *downloader, base versionDocument, root string) error {
	index, err := assetIndexDownload(base, root)
	if err != nil {
		return err
	}
	if err := d.fetch(ctx, index); err != nil {
		return err
	}
	data, err := os.ReadFile(index.target)
	if err != nil {
		return err
	}
	items, err := assetDownloads(base, root, data)
	if err != nil {
		return err
	}
	return d.fetchAll(ctx, "游戏资源", items)
}

func writeProfile(document versionDocument, filename string) error {
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filename, append(data, '\n'), 0644)
}

func prepareGame(ctx context.Context, d *downloader, location pclLocation, stage, instance, name, minecraft string, pack *modpack, explicitJava string) (int, error) {
	var record artifact
	sources := downloadSources([]string{mojangManifest}, true)
	err := d.read(ctx, sources, nil, "", 32*1024*1024, func(data []byte) error {
		var catalog struct{ Versions []artifact }
		if err := decodeJSON(data, &catalog); err != nil {
			return err
		}
		for _, entry := range catalog.Versions {
			if entry.ID == minecraft && entry.URL != "" && sha1Pattern.MatchString(entry.SHA1) {
				record = entry
				return nil
			}
		}
		return fmt.Errorf("版本清单没有 Minecraft %s", minecraft)
	})
	if err != nil {
		return 0, err
	}
	var base versionDocument
	if err := d.json(ctx, record.URL, nil, "", record.SHA1, &base); err != nil {
		return 0, err
	}
	game, err := field[struct{ Client artifact }](base, "downloads")
	if err != nil {
		return 0, err
	}
	java, err := field[struct{ MajorVersion int }](base, "javaVersion")
	if err != nil {
		return 0, err
	}
	if java.MajorVersion == 0 {
		java.MajorVersion = 8
	}
	var javaPath string
	runsInstaller := pack != nil && (pack.loader == "neoforge" || pack.loader == "forge")
	if runsInstaller {
		javaPath, err = javaFor(ctx, java.MajorVersion, location, explicitJava)
		if err != nil {
			return 0, err
		}
		fmt.Printf("安装使用 Java %d · %s\n", java.MajorVersion, javaPath)
	}
	jar := download{root: instance, target: filepath.Join(instance, name+".jar"), urls: []string{game.Client.URL}, size: game.Client.Size, checksum: game.Client.SHA1}
	candidates, _ := filepath.Glob(filepath.Join(location.gameDir, "versions", "*", "*.jar"))
	for _, candidate := range candidates {
		if jar.matches(candidate) {
			jar.reuse = candidate
			break
		}
	}
	if err := d.fetch(ctx, jar); err != nil {
		return 0, err
	}
	var child versionDocument
	if pack != nil && pack.loader != "" {
		if runsInstaller {
			vanilla := filepath.Join(stage, "versions", minecraft)
			if err := os.MkdirAll(vanilla, 0755); err != nil {
				return 0, err
			}
			if err := writeProfile(base, filepath.Join(vanilla, minecraft+".json")); err != nil {
				return 0, err
			}
			stageCopy := download{root: stage, target: filepath.Join(vanilla, minecraft+".jar"), size: jar.size, checksum: jar.checksum, reuse: jar.target}
			if err := d.fetch(ctx, stageCopy); err != nil {
				return 0, err
			}
		}
		child, err = installLoader(ctx, d, pack, base, stage, location, javaPath)
		if err != nil {
			return 0, err
		}
		if err := checkLoaderBase(child, minecraft); err != nil {
			return 0, err
		}
	}
	profile, err := mergedProfile(base, child, name)
	if err != nil {
		return 0, err
	}
	libraries, err := libraryDownloads(profile, location.gameDir, filepath.Join(location.gameDir, "libraries"), "", false, false)
	if err != nil {
		return 0, err
	}
	if err := d.fetchAll(ctx, "启动所需游戏库", libraries); err != nil {
		return 0, err
	}
	if err := prepareAssets(ctx, d, base, location.gameDir); err != nil {
		return 0, err
	}
	err = writeProfile(profile, filepath.Join(instance, name+".json"))
	return java.MajorVersion, err
}

func writeIsolation(instance string, pack *modpack) error {
	lines := "VersionArgumentIndie:1\nVersionArgumentIndieV2:True\n"
	if pack != nil && pack.ramMiB > 0 {
		gib := float64(pack.ramMiB) / 1024
		var slider float64
		switch {
		case gib <= 1.5:
			slider = (gib - 0.3) * 10
		case gib <= 8:
			slider = (gib-1.5)*2 + 12
		case gib <= 16:
			slider = gib - 8 + 25
		default:
			slider = (gib-16)/2 + 33
		}
		lines += fmt.Sprintf("VersionRamType:1\nVersionRamCustom:%d\n", max(0, min(int(math.RoundToEven(slider)), 49)))
	}
	folder := filepath.Join(instance, "PCL")
	if err := os.Mkdir(folder, 0755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(folder, "Setup.ini"), []byte(lines), 0644)
}
