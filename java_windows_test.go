package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestScanJavaFindsNestedInstallation(t *testing.T) {
	programFiles := t.TempDir()
	home := filepath.Join(programFiles, "OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2", "jdk-21.0.13.1+2")
	path := filepath.Join(home, "bin", "java.exe")
	library := filepath.Join(home, "bin", "server", "jvm.dll")
	if err := os.MkdirAll(filepath.Dir(library), 0755); err != nil {
		t.Fatal(err)
	}
	for file, contents := range map[string]string{
		path: "", library: "", filepath.Join(home, "release"): "JAVA_VERSION=\"21.0.13.1\"\n",
	} {
		if err := os.WriteFile(file, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	verify := func(candidate string) bool {
		if candidate != path {
			t.Fatalf("unexpected Java executable %q", candidate)
		}
		return true
	}
	if got := scanJava(context.Background(), programFiles, 21, verify); got != path {
		t.Fatalf("nested Java installation not found, got %q", got)
	}
	if got := scanJava(context.Background(), programFiles, 17, verify); got != "" {
		t.Fatalf("selected a wrong Java version: %q", got)
	}
}
