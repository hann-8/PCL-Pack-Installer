package main

import "strings"

const (
	bmclAPI     = "https://bmclapi2.bangbang93.com"
	ustcMaven   = "https://mirrors.ustc.edu.cn/bmclapi/"
	aliyunMaven = "https://maven.aliyun.com/repository/central/"
)

type downloadSource struct {
	url    string
	mirror bool
}

func downloadSources(addresses []string, useMirrors bool) []downloadSource {
	var sources []downloadSource
	seen := make(map[string]bool)
	add := func(address string, mirror bool) {
		if address != "" && !seen[address] {
			seen[address] = true
			sources = append(sources, downloadSource{address, mirror})
		}
	}
	if useMirrors {
		for _, address := range addresses {
			for _, mirror := range mirrorURLs(address) {
				add(mirror, true)
			}
		}
	}
	for _, address := range addresses {
		add(address, false)
	}
	return sources
}

func mirrorURLs(address string) []string {
	for _, prefix := range []string{
		"https://launchermeta.mojang.com/",
		"https://launcher.mojang.com/",
		"https://piston-meta.mojang.com/",
		"https://piston-data.mojang.com/",
	} {
		if suffix, ok := strings.CutPrefix(address, prefix); ok {
			return []string{bmclAPI + "/" + suffix}
		}
	}
	if suffix, ok := strings.CutPrefix(address, "https://resources.download.minecraft.net/"); ok {
		return []string{bmclAPI + "/assets/" + suffix}
	}
	if suffix, ok := strings.CutPrefix(address, "https://meta.fabricmc.net/"); ok {
		return []string{bmclAPI + "/fabric-meta/" + suffix}
	}
	for _, prefix := range []string{
		"https://libraries.minecraft.net/",
		"https://maven.neoforged.net/releases/",
		"https://maven.minecraftforge.net/",
		"https://files.minecraftforge.net/maven/",
		"https://maven.fabricmc.net/",
		"https://maven.quiltmc.org/repository/release/",
	} {
		if suffix, ok := strings.CutPrefix(address, prefix); ok {
			return []string{bmclAPI + "/maven/" + suffix, ustcMaven + suffix}
		}
	}
	for _, prefix := range []string{mavenCentral, "https://repo1.maven.org/maven2/"} {
		if suffix, ok := strings.CutPrefix(address, prefix); ok {
			return []string{aliyunMaven + suffix}
		}
	}
	return nil
}
