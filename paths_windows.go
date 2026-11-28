package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	versionDLL         = syscall.NewLazyDLL("version.dll")
	getLogicalDrives   = kernel32.NewProc("GetLogicalDrives")
	getDriveType       = kernel32.NewProc("GetDriveTypeW")
	setConsoleOutputCP = kernel32.NewProc("SetConsoleOutputCP")
	setConsoleCP       = kernel32.NewProc("SetConsoleCP")
	getConsoleMode     = kernel32.NewProc("GetConsoleMode")
	getVersionSize     = versionDLL.NewProc("GetFileVersionInfoSizeW")
	getVersionInfo     = versionDLL.NewProc("GetFileVersionInfoW")
	queryVersionValue  = versionDLL.NewProc("VerQueryValueW")
	windowsVersion     = readWindowsVersion()
)

func readWindowsVersion() string {
	type versionInfo struct {
		size, major, minor, build, platform uint32
		servicePack                         [128]uint16
	}
	var version versionInfo
	version.size = uint32(unsafe.Sizeof(version))
	proc := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion")
	proc.Call(uintptr(unsafe.Pointer(&version)))
	return fmt.Sprintf("%d.%d.%d", version.major, version.minor, version.build)
}

type pclLocation struct {
	gameDir, launcher string
}

func (l pclLocation) launcherDir() string {
	if l.launcher != "" {
		return filepath.Dir(l.launcher)
	}
	if directory(filepath.Join(l.gameDir, "PCL")) {
		return l.gameDir
	}
	return filepath.Dir(l.gameDir)
}

func enableUTF8Console() {
	setConsoleOutputCP.Call(65001)
	setConsoleCP.Call(65001)
}

func interactiveInput() bool {
	var mode uint32
	ok, _, _ := getConsoleMode.Call(os.Stdin.Fd(), uintptr(unsafe.Pointer(&mode)))
	return ok != 0
}

func directory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func versionValue(data []byte, key string) (unsafe.Pointer, uint32) {
	query, _ := syscall.UTF16PtrFromString(key)
	var value unsafe.Pointer
	var length uint32
	ok, _, _ := queryVersionValue.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(query)), uintptr(unsafe.Pointer(&value)), uintptr(unsafe.Pointer(&length)))
	if ok == 0 {
		return nil, 0
	}
	return value, length
}

func isPCLLauncher(path string) bool {
	wide, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	size, _, _ := getVersionSize.Call(uintptr(unsafe.Pointer(wide)), 0)
	if size == 0 || size > 1024*1024 {
		return false
	}
	data := make([]byte, size)
	ok, _, _ := getVersionInfo.Call(uintptr(unsafe.Pointer(wide)), 0, size, uintptr(unsafe.Pointer(&data[0])))
	if ok == 0 {
		return false
	}
	address, length := versionValue(data, "\x5cVarFileInfo\x5cTranslation")
	if address == nil || length < 4 {
		return false
	}
	tables := unsafe.Slice((*uint16)(address), length/2)
	for index := 0; index+1 < len(tables); index += 2 {
		key := fmt.Sprintf("\x5cStringFileInfo\x5c%04x%04x\x5cProductName", tables[index], tables[index+1])
		value, n := versionValue(data, key)
		if value == nil || n == 0 {
			continue
		}
		product := strings.ToLower(strings.TrimSpace(syscall.UTF16ToString(unsafe.Slice((*uint16)(value), n))))
		for _, prefix := range []string{"plain craft launcher", "pcl community edition", "pcl2"} {
			if strings.HasPrefix(product, prefix) {
				runtime.KeepAlive(data)
				return true
			}
		}
	}
	runtime.KeepAlive(data)
	return false
}

func pclFilename(name string) bool {
	stem := strings.TrimSuffix(strings.ToLower(name), ".exe")
	stem = strings.NewReplacer(" ", "", "-", "", "_", "").Replace(stem)
	return stem == "pcl" || strings.HasPrefix(stem, "plaincraftlauncher") || strings.HasPrefix(stem, "pcl2") ||
		strings.HasPrefix(stem, "pclce") || strings.HasPrefix(stem, "pclcommunityedition")
}

// walkLocalDirectories visits real directories on a local volume and stops when visit succeeds.
func walkLocalDirectories(ctx context.Context, root string, skip []string, visit func(string, []os.DirEntry) bool) {
	systemRoot := filepath.Clean(os.Getenv("SystemRoot"))
	pending := []string{root}
	for len(pending) != 0 && ctx.Err() == nil {
		folder := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		handle, err := os.Open(folder)
		if err != nil {
			continue
		}
		entries, _ := handle.ReadDir(-1)
		handle.Close()
		if visit(folder, entries) {
			return
		}
		for _, entry := range entries {
			if !entry.IsDir() || entry.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				continue
			}
			name := strings.ToLower(entry.Name())
			switch name {
			case "$recycle.bin", "system volume information", "windowsapps":
				continue
			}
			if slices.Contains(skip, name) || strings.HasPrefix(name, installStagePrefix) {
				continue
			}
			child := filepath.Join(folder, entry.Name())
			if !strings.EqualFold(systemRoot, child) {
				pending = append(pending, child)
			}
		}
	}
}

func scanDrive(ctx context.Context, drive string) []string {
	var found []string
	walkLocalDirectories(ctx, drive, []string{".git", "node_modules", ".build-tools"}, func(folder string, entries []os.DirEntry) bool {
		var named, others []string
		hasConfig := false
		for _, entry := range entries {
			name := entry.Name()
			if entry.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				continue
			}
			if entry.IsDir() {
				hasConfig = hasConfig || strings.EqualFold(name, "PCL")
			} else if strings.EqualFold(filepath.Ext(name), ".exe") {
				if pclFilename(name) {
					named = append(named, name)
				} else {
					others = append(others, name)
				}
			}
		}
		if hasConfig && regularFile(filepath.Join(folder, "PCL", "Setup.ini")) {
			named = append(named, others...)
		}
		for _, name := range named {
			path := filepath.Join(folder, name)
			if isPCLLauncher(path) {
				found = append(found, path)
				break
			}
		}
		return false
	})
	return found
}

func localDriveRoots() []string {
	mask, _, _ := getLogicalDrives.Call()
	var roots []string
	for letter := 0; letter < 26; letter++ {
		if mask&(1<<letter) == 0 {
			continue
		}
		root := string(rune('A'+letter)) + ":\x5c"
		wide, _ := syscall.UTF16PtrFromString(root)
		kind, _, _ := getDriveType.Call(uintptr(unsafe.Pointer(wide)))
		if kind == 2 || kind == 3 {
			roots = append(roots, root)
		}
	}
	return roots
}

func localLaunchers(ctx context.Context) []string {
	roots := localDriveRoots()
	replies := make(chan []string, len(roots))
	for _, root := range roots {
		go func() { replies <- scanDrive(ctx, root) }()
	}
	var found []string
	for range roots {
		found = append(found, <-replies...)
	}
	slices.Sort(found)
	return found
}

func registryBytes(path, name string) ([]byte, uint32) {
	return registryValue(syscall.HKEY_CURRENT_USER, path, name, 0)
}

func registryValue(root syscall.Handle, path, name string, view uint32) ([]byte, uint32) {
	p, _ := syscall.UTF16PtrFromString(path)
	n, _ := syscall.UTF16PtrFromString(name)
	var handle syscall.Handle
	if err := syscall.RegOpenKeyEx(root, p, 0, syscall.KEY_QUERY_VALUE|view, &handle); err != nil {
		return nil, 0
	}
	defer syscall.RegCloseKey(handle)
	var kind, size uint32
	if err := syscall.RegQueryValueEx(handle, n, nil, &kind, nil, &size); err != nil || size == 0 || size > 1024*1024 {
		return nil, 0
	}
	data := make([]byte, size)
	if err := syscall.RegQueryValueEx(handle, n, nil, &kind, &data[0], &size); err != nil {
		return nil, 0
	}
	return data[:size], kind
}

func registryText(path, name string) string {
	return registryString(registryBytes(path, name))
}

func registryString(b []byte, kind uint32) string {
	if (kind != syscall.REG_SZ && kind != syscall.REG_EXPAND_SZ) || len(b) < 2 {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&b[0])), len(b)/2))
}

func selectedGameFolder(launcherDir string) string {
	data, err := os.ReadFile(filepath.Join(launcherDir, "PCL", "Setup.ini"))
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		if value, ok := strings.CutPrefix(line, "LaunchFolderSelect:"); ok {
			value = strings.TrimSpace(value)
			if relative, expand := strings.CutPrefix(value, "$"); expand {
				return filepath.Join(launcherDir, strings.TrimLeft(relative, "/\\"))
			}
			return value
		}
	}
	return ""
}

func sharedGameFolders() []string {
	var folders []string
	setting := registryText("Software\x5cPCL", "LaunchFolders")
	for entry := range strings.SplitSeq(setting, "|") {
		if _, path, ok := strings.Cut(entry, ">"); ok {
			folders = append(folders, path)
		}
	}
	if appdata := os.Getenv("APPDATA"); appdata != "" {
		official := filepath.Join(appdata, ".minecraft")
		if directory(filepath.Join(official, "versions")) {
			folders = append(folders, official)
		}
	}
	return folders
}

func gameLocations(launchers, shared []string) []pclLocation {
	located := make(map[string]pclLocation)
	for _, launcher := range launchers {
		parent := filepath.Dir(launcher)
		candidates := append([]string{selectedGameFolder(parent)}, shared...)
		if directory(filepath.Join(parent, "versions")) {
			candidates = append(candidates, parent)
		}
		entries, _ := os.ReadDir(parent)
		for _, entry := range entries {
			child := filepath.Join(parent, entry.Name())
			if directory(child) && (strings.EqualFold(entry.Name(), ".minecraft") || directory(filepath.Join(child, "versions"))) {
				candidates = append(candidates, child)
			}
		}
		found := false
		for _, dir := range candidates {
			if !filepath.IsAbs(dir) || !directory(dir) {
				continue
			}
			resolved, err := filepath.EvalSymlinks(dir)
			if err != nil {
				continue
			}
			key := strings.ToLower(resolved)
			if _, exists := located[key]; !exists {
				located[key] = pclLocation{resolved, launcher}
			}
			found = true
		}
		if !found {
			dir := filepath.Join(parent, ".minecraft")
			located[strings.ToLower(dir)] = pclLocation{dir, launcher}
		}
	}
	locations := make([]pclLocation, 0, len(located))
	for _, location := range located {
		locations = append(locations, location)
	}
	slices.SortFunc(locations, func(a, b pclLocation) int {
		return strings.Compare(strings.ToLower(a.gameDir), strings.ToLower(b.gameDir))
	})
	return locations
}

func explicitLocation(path string) (pclLocation, error) {
	if strings.HasPrefix(path, "~\\") || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return pclLocation{}, err
		}
		path = filepath.Join(home, path[2:])
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return pclLocation{}, err
	}
	if info, err := os.Stat(absolute); err == nil && !info.IsDir() {
		return pclLocation{}, fmt.Errorf("游戏路径必须是目录 %s", absolute)
	}
	return pclLocation{gameDir: absolute}, nil
}

func chooseLocation(ctx context.Context, override string, input *bufio.Reader) (pclLocation, error) {
	if override != "" {
		return explicitLocation(override)
	}
	fmt.Println("正在查找本机 PCL 安装和游戏目录，请稍候…")
	located := gameLocations(localLaunchers(ctx), sharedGameFolders())
	if err := ctx.Err(); err != nil {
		return pclLocation{}, err
	}
	switch len(located) {
	case 0:
		if !interactiveInput() {
			return pclLocation{}, fmt.Errorf("找不到 PCL 游戏目录。可通过 --root 指定游戏目录")
		}
		dir, err := ask(input, "找不到 PCL。请粘贴游戏目录，或直接回车取消\n> ")
		if err != nil || dir == "" {
			return pclLocation{}, fmt.Errorf("已取消安装")
		}
		return explicitLocation(strings.Trim(dir, "\""))
	case 1:
		return located[0], nil
	default:
		fmt.Println("找到多个可用的 PCL 游戏目录")
		for index, location := range located {
			status := ""
			if !directory(location.gameDir) {
				status = "（首次安装）"
			}
			fmt.Printf("  %d. %s%s\n     PCL 位置　%s\n", index+1, location.gameDir, status, filepath.Dir(location.launcher))
		}
		if !interactiveInput() {
			return pclLocation{}, fmt.Errorf("有多个 PCL 游戏目录。可通过 --root 指定其中一个")
		}
		for {
			answer, err := ask(input, "输入序号，或直接回车取消\n> ")
			if err != nil || answer == "" {
				return pclLocation{}, fmt.Errorf("已取消安装")
			}
			index, err := strconv.Atoi(answer)
			if err == nil && index >= 1 && index <= len(located) {
				return located[index-1], nil
			}
			fmt.Println("请输入列表中的序号。")
		}
	}
}

// inside allows paths under the requested game root, including files not yet created.
func inside(root, relative string) (string, error) {
	candidate := filepath.Join(root, relative)
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	ancestor := candidate
	for {
		resolved, err := filepath.EvalSymlinks(ancestor)
		if err == nil {
			rel, err := filepath.Rel(resolvedRoot, resolved)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return candidate, nil
			}
			return "", fmt.Errorf("路径超出游戏目录 %s", candidate)
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", err
		}
		ancestor = parent
	}
}
