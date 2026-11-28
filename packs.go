package main

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const ftbAPI = "https://api.feed-the-beast.com/v1/modpacks/public/modpack/"
const curseForgeAPI = "https://api.curseforge.com/v1/"

type numericID int64

func (n *numericID) UnmarshalJSON(value []byte) error {
	text := strings.Trim(string(value), "\"")
	if text == "" || text == "null" {
		*n = 0
		return nil
	}
	id, err := strconv.ParseInt(text, 10, 64)
	*n = numericID(id)
	return err
}

type cfEntry struct {
	Project numericID `json:"projectID"`
	File    numericID `json:"fileID"`
	Needed  *bool     `json:"required"`
}

type cfManifest struct {
	Name, Version, Author, ManifestType string
	ManifestVersion                     int
	Overrides                           *string
	Files                               []cfEntry
	Minecraft                           struct {
		Version        string
		RecommendedRAM numericID `json:"recommendedRam"`
		ModLoaders     []struct {
			ID      string
			Primary bool
		}
	}
}

type mrEntry struct {
	Path      string
	Downloads []string
	FileSize  int64
	Hashes    struct{ SHA512 string }
	Env       struct{ Client string }
}

type mrManifest struct {
	Game, Name, VersionID string
	FormatVersion         int
	Dependencies          map[string]string
	Files                 []mrEntry
}

type modpack struct {
	archive                          *zip.ReadCloser
	kind, prefix, title, version     string
	minecraft, loader, loaderVersion string
	ramMiB                           int
	curseforge                       cfManifest
	modrinth                         mrManifest
}

func (p *modpack) fileCount() int {
	if p.kind == "CurseForge" {
		return len(p.curseforge.Files)
	}
	return len(p.modrinth.Files)
}

func manifestKind(name string) string {
	switch name {
	case "manifest.json":
		return "CurseForge"
	case "modrinth.index.json":
		return "Modrinth"
	default:
		return ""
	}
}

func readZipMember(entry *zip.File, limit int64) ([]byte, error) {
	if entry.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("文件超出读取限制 %s", entry.Name)
	}
	reader, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

func openPack(file string) (*modpack, error) {
	archive, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	pack, err := parsePack(archive.File)
	if err != nil {
		archive.Close()
		return nil, err
	}
	pack.archive = archive
	return pack, nil
}

func parsePack(entries []*zip.File) (*modpack, error) {
	var root, wrapped []*zip.File
	for _, entry := range entries {
		if entry.FileInfo().IsDir() || manifestKind(path.Base(entry.Name)) == "" {
			continue
		}
		switch strings.Count(entry.Name, "/") {
		case 0:
			root = append(root, entry)
		case 1:
			wrapped = append(wrapped, entry)
		}
	}
	if len(root) == 0 {
		root = wrapped
	}
	if len(root) != 1 {
		return nil, fmt.Errorf("没有找到唯一的 CurseForge 或 Modrinth 整合包清单")
	}
	entry := root[0]
	content, err := readZipMember(entry, 16*1024*1024)
	if err != nil {
		return nil, err
	}
	p := &modpack{kind: manifestKind(path.Base(entry.Name)), prefix: strings.TrimSuffix(entry.Name, path.Base(entry.Name))}
	if p.kind == "CurseForge" {
		m := &p.curseforge
		if err := decodeJSON(content, m); err != nil {
			return nil, err
		}
		if m.ManifestType != "minecraftModpack" || m.ManifestVersion != 1 {
			return nil, fmt.Errorf("不支持此 CurseForge 清单格式")
		}
		p.title, p.version, p.minecraft, p.ramMiB = m.Name, m.Version, m.Minecraft.Version, int(m.Minecraft.RecommendedRAM)
		for _, loader := range m.Minecraft.ModLoaders {
			if p.loader == "" || loader.Primary {
				p.loader, p.loaderVersion, _ = strings.Cut(loader.ID, "-")
			}
			if loader.Primary {
				break
			}
		}
	} else {
		m := &p.modrinth
		if err := decodeJSON(content, m); err != nil {
			return nil, err
		}
		if m.Game != "minecraft" || m.FormatVersion != 1 {
			return nil, fmt.Errorf("不支持此 Modrinth 清单格式")
		}
		p.title, p.version, p.minecraft = m.Name, m.VersionID, m.Dependencies["minecraft"]
		for key, value := range m.Dependencies {
			if key != "minecraft" {
				if p.loader != "" {
					return nil, fmt.Errorf("整合包指定了多个加载器")
				}
				p.loader, p.loaderVersion = strings.TrimSuffix(key, "-loader"), value
			}
		}
	}
	return p, nil
}

type filePair struct{ project, file numericID }

type packageFile struct {
	Path, Name, URL, SHA1 string
	Size                  int64
	Mirrors               []string
	Hashes                struct{ SHA256 string }
	ServerOnly            bool
	CurseForge            struct{ Project, File numericID }
}

func (p *modpack) ftbFiles(ctx context.Context, d *downloader, pinnedID int64) (map[filePair]packageFile, error) {
	ids := []int64{pinnedID}
	if pinnedID == 0 {
		var result struct{ Packs []int64 }
		if err := d.json(ctx, ftbAPI+"search/5?term="+url.QueryEscape(p.title), nil, "", "", &result); err != nil {
			return nil, err
		}
		ids = result.Packs
	}
	files := make(map[filePair]packageFile)
	for _, id := range ids {
		var pack struct {
			Name     string
			Versions []struct {
				Name string
				ID   int64
			}
		}
		base := fmt.Sprintf("%s%d", ftbAPI, id)
		if err := d.json(ctx, base, nil, "", "", &pack); err != nil {
			return nil, err
		}
		if !strings.EqualFold(pack.Name, p.title) {
			continue
		}
		for _, v := range pack.Versions {
			if v.Name != p.version {
				continue
			}
			fmt.Printf("FTB 官方清单 · %s %s\n", p.title, p.version)
			var release struct{ Files []packageFile }
			if err := d.json(ctx, fmt.Sprintf("%s/%d", base, v.ID), nil, "", "", &release); err != nil {
				return nil, err
			}
			for _, file := range release.Files {
				key := filePair{file.CurseForge.Project, file.CurseForge.File}
				if key.project != 0 && key.file != 0 && !file.ServerOnly {
					files[key] = file
				}
			}
			return files, nil
		}
	}
	return files, nil
}

func curseForgeFiles(ctx context.Context, d *downloader, refs []filePair, key string) (map[filePair]packageFile, error) {
	var projects, ids []numericID
	for _, ref := range refs {
		projects = append(projects, ref.project)
		ids = append(ids, ref.file)
	}
	slices.Sort(projects)
	projects = slices.Compact(projects)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	folders := map[int]string{6: "mods", 12: "resourcepacks", 6552: "shaderpacks"}
	categories := make(map[numericID]string)
	for chunk := range slices.Chunk(projects, 50) {
		var response struct {
			Data []struct {
				ID      numericID
				ClassID int
			}
		}
		if err := d.json(ctx, curseForgeAPI+"mods", map[string][]numericID{"modIds": chunk}, key, "", &response); err != nil {
			return nil, err
		}
		for _, item := range response.Data {
			categories[item.ID] = folders[item.ClassID]
		}
	}
	resolved := make(map[filePair]packageFile)
	for chunk := range slices.Chunk(ids, 50) {
		var response struct {
			Data []struct {
				ID, ModID             numericID
				FileName, DownloadURL string
				FileLength            int64
				Hashes                []struct {
					Algo  int
					Value string
				}
			}
		}
		if err := d.json(ctx, curseForgeAPI+"mods/files", map[string][]numericID{"fileIds": chunk}, key, "", &response); err != nil {
			return nil, err
		}
		for _, item := range response.Data {
			folder := categories[item.ModID]
			if item.DownloadURL == "" || folder == "" {
				continue
			}
			file := packageFile{Path: folder, URL: item.DownloadURL, Name: item.FileName, Size: item.FileLength}
			for _, hash := range item.Hashes {
				if hash.Algo == 1 {
					file.SHA1 = hash.Value
					break
				}
			}
			resolved[filePair{item.ModID, item.ID}] = file
		}
	}
	return resolved, nil
}

func payloadPath(name string) (string, error) {
	relative, err := relativePath(name)
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(relative, string(filepath.Separator))
	if relative == "" || strings.EqualFold(first, "pcl") {
		return "", fmt.Errorf("整合包使用了保留路径 %q", name)
	}
	return relative, nil
}

func (p *modpack) downloads(ctx context.Context, d *downloader, instance string, opts installOptions) ([]download, error) {
	var list []download
	if p.kind == "Modrinth" {
		for _, file := range p.modrinth.Files {
			if file.Env.Client == "unsupported" {
				continue
			}
			part, err := payloadPath(file.Path)
			if err != nil {
				return nil, err
			}
			if len(file.Hashes.SHA512) != 128 {
				return nil, fmt.Errorf("Modrinth 文件缺少有效的 SHA-512 %s", part)
			}
			item := download{root: instance, target: filepath.Join(instance, part), urls: file.Downloads, size: file.FileSize, checksum: file.Hashes.SHA512}
			if opts.reuse != "" {
				item.reuse = filepath.Join(opts.reuse, part)
			}
			list = append(list, item)
		}
		return list, nil
	}
	resolved := make(map[filePair]packageFile)
	if len(p.curseforge.Files) > 0 && (opts.ftbID != 0 || strings.Contains(strings.ToLower(p.curseforge.Author), "ftb") || strings.HasPrefix(p.title, "FTB ")) {
		var err error
		resolved, err = p.ftbFiles(ctx, d, opts.ftbID)
		if err != nil {
			return nil, err
		}
	}
	var pending []filePair
	for _, ref := range p.curseforge.Files {
		key := filePair{ref.Project, ref.File}
		if file := resolved[key]; file.URL == "" && len(file.Mirrors) == 0 {
			pending = append(pending, key)
		}
	}
	if key := os.Getenv("CURSEFORGE_API_KEY"); key != "" && len(pending) != 0 {
		supplement, err := curseForgeFiles(ctx, d, pending, key)
		if err != nil {
			return nil, err
		}
		for pair, file := range supplement {
			resolved[pair] = file
		}
	}
	var unavailable []string
	for _, ref := range p.curseforge.Files {
		file := resolved[filePair{ref.Project, ref.File}]
		if file.URL == "" && len(file.Mirrors) == 0 {
			id := fmt.Sprintf("%d/%d", ref.Project, ref.File)
			if ref.Needed == nil || *ref.Needed {
				unavailable = append(unavailable, id)
			} else {
				fmt.Println("可选文件缺少下载链接 ·", id)
			}
			continue
		}
		if err := validName(file.Name); err != nil {
			return nil, err
		}
		part, err := payloadPath(file.Path + "/" + file.Name)
		if err != nil {
			return nil, err
		}
		checksum := file.Hashes.SHA256
		if checksum == "" {
			checksum = file.SHA1
		}
		item := download{root: instance, target: filepath.Join(instance, part), urls: append(slices.Clone(file.Mirrors), file.URL), size: file.Size, checksum: checksum, protectExisting: true}
		if opts.reuse != "" && checksum != "" {
			item.reuse = filepath.Join(opts.reuse, part)
		}
		list = append(list, item)
	}
	if len(unavailable) > 0 {
		return nil, fmt.Errorf("有 %d 个 CurseForge 必需文件缺少官方下载链接\n项目 ID/文件 ID %s\n非 FTB 包可使用自己的 CURSEFORGE_API_KEY，或用 CurseForge App 导入",
			len(unavailable), strings.Join(unavailable[:min(12, len(unavailable))], ", "))
	}
	return list, nil
}

func (p *modpack) extractOverrides(ctx context.Context, instance string) error {
	folders := []string{"overrides", "client-overrides"}
	if p.kind == "CurseForge" {
		folders = []string{"overrides"}
		if p.curseforge.Overrides != nil {
			folders = []string{*p.curseforge.Overrides}
		}
	}
	dirs := make(map[string]bool)
	total := 0
	for _, folder := range folders {
		if folder == "" {
			continue
		}
		part, err := relativePath(folder)
		if err != nil {
			return err
		}
		prefix := p.prefix
		if part != "" {
			prefix += filepath.ToSlash(part) + "/"
		}
		for _, entry := range p.archive.File {
			name, ok := strings.CutPrefix(entry.Name, prefix)
			if !ok || entry.FileInfo().IsDir() || part == "" && name == "manifest.json" {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			head, _, _ := strings.Cut(strings.ReplaceAll(name, "\\", "/"), "/")
			if strings.EqualFold(head, "pcl") {
				continue
			}
			if entry.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("整合包包含符号链接 %s", name)
			}
			relative, err := payloadPath(name)
			if err != nil {
				return err
			}
			target := filepath.Join(instance, relative)
			dir := filepath.Dir(target)
			if !dirs[dir] {
				if err := os.MkdirAll(dir, 0755); err != nil {
					return err
				}
				dirs[dir] = true
			}
			if err := extractMember(entry, target); err != nil {
				return fmt.Errorf("%s · %w", name, err)
			}
			total++
		}
	}
	fmt.Printf("解压整合包配置和内置文件 · %d 项\n", total)
	return nil
}

func extractMember(entry *zip.File, target string) error {
	source, err := entry.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	_, copyErr := copyData(out, source)
	if closeErr := out.Close(); copyErr == nil {
		copyErr = closeErr
	}
	return copyErr
}

func (p *modpack) prepare(ctx context.Context, d *downloader, instance string, opts installOptions) error {
	items, err := p.downloads(ctx, d, instance, opts)
	if err != nil {
		return err
	}
	if p.kind == "CurseForge" {
		if err := p.extractOverrides(ctx, instance); err != nil {
			return err
		}
	}
	if err := d.fetchAll(ctx, "整合包文件", items); err != nil {
		return err
	}
	if p.kind == "Modrinth" {
		return p.extractOverrides(ctx, instance)
	}
	return nil
}
