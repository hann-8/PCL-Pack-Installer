package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestZIPFirstCommandLine(t *testing.T) {
	opts, err := parseOptions([]string{"C:\\Downloads\\海洋方块 2.zip", "--inspect", "--root", "D:\\游戏\\PCL\\.minecraft"})
	if err != nil || !opts.inspect || opts.source != "C:\\Downloads\\海洋方块 2.zip" || opts.root != "D:\\游戏\\PCL\\.minecraft" {
		t.Fatalf("unexpected drag-and-drop options %+v, %v", opts, err)
	}
}

func TestPackManifestFromZIPContents(t *testing.T) {
	for _, sample := range []struct {
		name, manifest, loader string
	}{
		{
			"manifest.json",
			`{"name":"Example","version":"1.0","manifestType":"minecraftModpack","manifestVersion":1,"minecraft":{"version":"1.21.1","recommendedRam":"6144","modLoaders":[{"id":"fabric-0.16.0"},{"id":"neoforge-21.1.265","primary":true}]}}`,
			"neoforge",
		},
		{
			"One Folder/modrinth.index.json",
			`{"name":"Example","versionId":"1.0","game":"minecraft","formatVersion":1,"dependencies":{"minecraft":"1.21.1","fabric-loader":"0.16.0"}}`,
			"fabric",
		},
	} {
		t.Run(sample.name, func(t *testing.T) {
			var data bytes.Buffer
			archive := zip.NewWriter(&data)
			entry, err := archive.Create(sample.name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write([]byte(sample.manifest)); err != nil {
				t.Fatal(err)
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			reader, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
			if err != nil {
				t.Fatal(err)
			}
			pack, err := parsePack(reader.File)
			if err != nil {
				t.Fatal(err)
			}
			if pack.minecraft != "1.21.1" || pack.loader != sample.loader {
				t.Fatalf("unexpected targets %s / %s", pack.minecraft, pack.loader)
			}
		})
	}
}

func TestWindowsOverridePathValidation(t *testing.T) {
	for _, value := range []string{"../outside", "C:/outside", "mods/CON.txt", "mods/x.jar:stream", "PCL/Setup.ini"} {
		if _, err := payloadPath(value); err == nil {
			t.Errorf("accepted unsafe override %q", value)
		}
	}
	if _, err := payloadPath("mods/海洋方块.jar"); err != nil {
		t.Fatal(err)
	}
}

func TestGameLocationsFromTwoLaunchers(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first", "Plain Craft Launcher 2.exe")
	second := filepath.Join(root, "second", "PCL2.exe")
	local := filepath.Join(filepath.Dir(first), ".minecraft")
	custom := filepath.Join(root, "自定义整合包目录")
	for _, dir := range []string{local, custom, filepath.Join(filepath.Dir(second), "PCL")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(second), "PCL", "Setup.ini"), []byte("LaunchFolderSelect:"+custom+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	found := gameLocations([]string{first, second}, []string{custom})
	if len(found) != 2 || found[0].gameDir != local || found[1].gameDir != custom {
		t.Fatalf("unexpected game directories %+v", found)
	}
}

func TestDownloadRejectsBadHashAndUsesNextSource(t *testing.T) {
	data := "expected"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/missing" {
			http.NotFound(w, req)
			return
		}
		fmt.Fprint(w, data)
	}))
	defer server.Close()
	root := t.TempDir()
	target := filepath.Join(root, "mods", "example.dat")
	sum := sha256.Sum256([]byte(data))
	client := newDownloader()
	client.client = server.Client()
	item := download{
		root: root, target: target,
		urls:     []string{server.URL + "/missing", server.URL + "/asset"},
		checksum: hex.EncodeToString(sum[:]), size: int64(len(data)),
	}
	if err := client.fetch(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	item.checksum = hex.EncodeToString(make([]byte, sha256.Size))
	if err := client.fetch(context.Background(), item); err == nil {
		t.Fatal("accepted content with a wrong digest")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != data {
		t.Fatalf("existing file lost during a failed retry (%s, %v)", got, err)
	}
}
