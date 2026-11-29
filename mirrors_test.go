package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

type downloadTestTransport func(*http.Request) (*http.Response, error)

func (transport downloadTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestNeoForgeInstallerUsesMirroredDigestAndFallsBackAfterMismatch(t *testing.T) {
	source := "21.1.265"
	coordinate := "net/neoforged/neoforge/" + source + "/neoforge-" + source
	contents := "expected installer"
	sum := sha256.Sum256([]byte(contents))
	module := fmt.Sprintf(`{"component":{"group":"net.neoforged","module":"neoforge","version":%q},"variants":[{"files":[{"name":"neoforge-%s-installer.jar","url":"neoforge-%s-installer.jar","sha256":"%x","size":%d}]}]}`, source, source, source, sum, len(contents))
	bmclModule := bmclAPI + "/maven/" + coordinate + ".module"
	bmclJar := bmclAPI + "/maven/" + coordinate + "-installer.jar"
	ustcJar := ustcMaven + coordinate + "-installer.jar"
	var requests []string
	transport := downloadTestTransport(func(request *http.Request) (*http.Response, error) {
		address := request.URL.String()
		requests = append(requests, address)
		var result string
		switch address {
		case bmclModule:
			result = module
		case bmclJar:
			result = strings.Repeat("X", len(contents))
		case ustcJar:
			result = contents
		default:
			t.Fatalf("unexpected network request %s", address)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(result))}, nil
	})
	downloader := newDownloader()
	downloader.client.Transport = transport
	downloader.mirrorClient.Transport = transport
	pack := &modpack{loader: "neoforge", loaderVersion: source}
	file, err := downloadLoaderInstaller(context.Background(), downloader, pack, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != contents {
		t.Fatalf("incorrect installer (%s, %v)", got, err)
	}
	if !slices.Equal(requests, []string{bmclModule, bmclJar, ustcJar}) {
		t.Fatalf("unexpected download order %v", requests)
	}
}
