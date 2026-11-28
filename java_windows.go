package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	javaVersionOutput  = regexp.MustCompile(`\bversion "([^"\r\n]+)"`)
	javaReleaseVersion = regexp.MustCompile(`(?m)^JAVA_VERSION="([^"\r\n]+)"`)
)

func javaMajor(version string) int {
	version = strings.TrimPrefix(version, "1.")
	if end := strings.IndexAny(version, "._+-"); end >= 0 {
		version = version[:end]
	}
	major, _ := strconv.Atoi(version)
	return major
}

func usableJava(ctx context.Context, path string, major int) bool {
	if ctx.Err() != nil || !regularFile(path) {
		return false
	}
	check, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	command := exec.CommandContext(check, path, "-version")
	command.Dir = filepath.Dir(path)
	output, err := command.CombinedOutput()
	version := javaVersionOutput.FindSubmatch(output)
	return err == nil && len(version) != 0 && javaMajor(string(version[1])) == major
}

func configuredJava(launcherDir string, major int) []string {
	var paths []string
	pattern := regexp.MustCompile(fmt.Sprintf(`\[ModJava\][^\r\n]*?\bJava %d \([^\r\n)]+\)[ \t]*[：:]([^\r\n]+)`, major))
	for i := 1; i <= 5; i++ {
		file := filepath.Join(launcherDir, "PCL", fmt.Sprintf("Log%d.txt", i))
		if log, err := os.ReadFile(file); err == nil {
			for _, match := range pattern.FindAllStringSubmatch(string(log), -1) {
				paths = append(paths, filepath.Join(strings.TrimSpace(match[1]), "java.exe"))
			}
		}
	}
	for _, name := range []string{"JAVA_HOME", "JDK_HOME", "JRE_HOME"} {
		if home := strings.Trim(os.Getenv(name), `"`); filepath.IsAbs(home) {
			paths = append(paths, filepath.Join(home, "bin", "java.exe"))
		}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) {
			paths = append(paths, filepath.Join(dir, "java.exe"))
		}
	}
	return paths
}

func registeredJava(major int) []string {
	var paths []string
	for _, hive := range []syscall.Handle{syscall.HKEY_LOCAL_MACHINE, syscall.HKEY_CURRENT_USER} {
		for _, view := range []uint32{syscall.KEY_WOW64_64KEY, syscall.KEY_WOW64_32KEY} {
			for _, name := range []string{"JDK", "JRE", "Java Development Kit", "Java Runtime Environment"} {
				key, _ := syscall.UTF16PtrFromString(`Software\JavaSoft\` + name)
				var handle syscall.Handle
				if syscall.RegOpenKeyEx(hive, key, 0, syscall.KEY_ENUMERATE_SUB_KEYS|view, &handle) != nil {
					continue
				}
				for index := uint32(0); ; index++ {
					var name [256]uint16
					size := uint32(len(name))
					if syscall.RegEnumKeyEx(handle, index, &name[0], &size, nil, nil, nil, nil) != nil {
						break
					}
					version := syscall.UTF16ToString(name[:size])
					if javaMajor(version) != major {
						continue
					}
					home := registryString(registryValue(handle, version, "JavaHome", view))
					if filepath.IsAbs(home) {
						paths = append(paths, filepath.Join(home, "bin", "java.exe"))
					}
				}
				syscall.RegCloseKey(handle)
			}
		}
	}
	return paths
}

func javaSearchFolders(location pclLocation) []string {
	folders := []string{
		filepath.Join(location.gameDir, "runtime"),
		filepath.Join(location.launcherDir(), "runtime"),
	}
	for _, item := range []struct{ env, suffix string }{
		{"ProgramFiles", ""},
		{"ProgramFiles(x86)", ""},
		{"LOCALAPPDATA", `Programs`},
		{"LOCALAPPDATA", `Microsoft\WinGet\Packages`},
		{"APPDATA", `.minecraft\runtime`},
		{"USERPROFILE", ".jdks"},
		{"USERPROFILE", `.gradle\jdks`},
	} {
		if base := os.Getenv(item.env); filepath.IsAbs(base) {
			folders = append(folders, filepath.Join(base, item.suffix))
		}
	}
	return folders
}

func javaRuntime(bin string, major int) bool {
	home := filepath.Dir(bin)
	if release, err := os.ReadFile(filepath.Join(home, "release")); err == nil {
		version := javaReleaseVersion.FindSubmatch(release)
		if len(version) != 0 && javaMajor(string(version[1])) != major {
			return false
		}
	}
	// Java 8 JDKs can keep the JVM in jre/bin under the installation root.
	for _, folder := range []string{bin, filepath.Join(home, "jre", "bin")} {
		if regularFile(filepath.Join(folder, "server", "jvm.dll")) ||
			regularFile(filepath.Join(folder, "client", "jvm.dll")) {
			return true
		}
	}
	return false
}

func scanJava(ctx context.Context, root string, major int, verify func(string) bool) string {
	var path string
	walkLocalDirectories(ctx, root, nil, func(folder string, entries []os.DirEntry) bool {
		if !strings.EqualFold(filepath.Base(folder), "bin") {
			return false
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !strings.EqualFold(entry.Name(), "java.exe") || !javaRuntime(folder, major) {
				continue
			}
			candidate := filepath.Join(folder, entry.Name())
			if verify(candidate) {
				path = candidate
				return true
			}
		}
		return false
	})
	return path
}

func javaFor(ctx context.Context, major int, location pclLocation, explicit string) (string, error) {
	verify := func(path string) bool { return usableJava(ctx, path, major) }
	if explicit != "" {
		path, err := filepath.Abs(explicit)
		if err == nil && verify(path) {
			return path, nil
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("--java 指定的路径无法运行 Java %d · %s", major, explicit)
	}
	seen := make(map[string]bool)
	for _, candidate := range append(configuredJava(location.launcherDir(), major), registeredJava(major)...) {
		if !filepath.IsAbs(candidate) {
			continue
		}
		path := filepath.Clean(candidate)
		key := strings.ToLower(path)
		if !seen[key] && verify(path) {
			return path, nil
		}
		seen[key] = true
	}
	for _, folder := range javaSearchFolders(location) {
		key := strings.ToLower(folder)
		if !seen[key] {
			if path := scanJava(ctx, folder, major, verify); path != "" {
				return path, nil
			}
			seen[key] = true
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	fmt.Printf("正在从本机磁盘查找 Java %d…\n", major)
	search, cancel := context.WithCancel(ctx)
	defer cancel()
	roots := localDriveRoots()
	replies := make(chan string, len(roots))
	for _, root := range roots {
		go func() {
			replies <- scanJava(search, root, major, func(path string) bool {
				return usableJava(search, path, major)
			})
		}()
	}
	for range roots {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case path := <-replies:
			if path != "" {
				return path, nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("找不到 Java %d。请安装该版本，已有 Java 时也可以用 --java 指定 java.exe", major)
}
