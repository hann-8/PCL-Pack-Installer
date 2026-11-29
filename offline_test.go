package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportOfflinePackCopiesLocalFilesWithNewInstanceName(t *testing.T) {
	dataDir := t.TempDir()
	source := map[string]string{
		"instance/client.jar":          "test client",
		"instance/profile.json":        `{"id":"Example","mainClass":"example.Main"}`,
		"instance/mods/sample.jar":     "test mod",
		"assets/objects/ab/abcdef":     "test asset",
		"libraries/example/sample.jar": "test library",
	}
	manifest := offlineManifest{FormatVersion: 1, Name: "Example", Java: 21}
	for relative, contents := range source {
		file := filepath.Join(dataDir, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))
		manifest.Files = append(manifest.Files, offlineFile{Path: relative, Size: int64(len(contents)), SHA256: sum})
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, offlineManifestName), data, 0644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	opts := installOptions{source: dataDir, root: root, name: "Example LAN", offline: true}
	if err := importOfflinePack(context.Background(), bufio.NewReader(strings.NewReader("")), opts); err != nil {
		t.Fatal(err)
	}
	for target, expected := range map[string]string{
		"versions/Example LAN/Example LAN.jar": source["instance/client.jar"],
		"versions/Example LAN/mods/sample.jar": source["instance/mods/sample.jar"],
		"assets/objects/ab/abcdef":             source["assets/objects/ab/abcdef"],
		"libraries/example/sample.jar":         source["libraries/example/sample.jar"],
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(target)))
		if err != nil || string(data) != expected {
			t.Fatalf("%s was not imported (%s, %v)", target, data, err)
		}
	}
	data, err = os.ReadFile(filepath.Join(root, "versions", opts.name, opts.name+".json"))
	var profile struct{ ID string }
	if err != nil || decodeJSON(data, &profile) != nil || profile.ID != opts.name {
		t.Fatalf("incorrect profile name (%s, %v)", data, err)
	}
}

func TestOfflineExportIncludesNeoForgeRuntimeOutsideLibraryList(t *testing.T) {
	root := t.TempDir()
	files := []string{
		"libraries/net/neoforged/neoforge/21.1.265/neoforge-21.1.265-client.jar",
		"libraries/net/neoforged/neoforge/21.1.265/neoforge-21.1.265-universal.jar",
		"libraries/net/minecraft/client/1.21.1-20240808.144430/client-1.21.1-20240808.144430-extra.jar",
	}
	for _, relative := range files {
		filename := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte("test"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var profile versionDocument
	data := `{"arguments":{"game":["--fml.neoForgeVersion","21.1.265","--fml.mcVersion","1.21.1","--fml.neoFormVersion","20240808.144430"]}}`
	if err := decodeJSON([]byte(data), &profile); err != nil {
		t.Fatal(err)
	}
	items, err := offlineLoaderLibraries(root, profile)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != len(files) {
		t.Fatalf("got %d runtime files, want %d", len(items), len(files))
	}
	for i, file := range files {
		if items[i].target != filepath.Join(root, filepath.FromSlash(file)) {
			t.Fatalf("unexpected runtime file %s", items[i].target)
		}
	}
}
