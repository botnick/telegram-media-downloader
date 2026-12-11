package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeStartupEnv(env map[string]string, exeDir, configDir string) startupEnv {
	return startupEnv{
		getenv:     func(k string) string { return env[k] },
		lookupEnv:  func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		executable: func() (string, error) { return filepath.Join(exeDir, "tgdl-server.exe"), nil },
		configDir:  func() (string, error) { return configDir, nil },
		readFile:   os.ReadFile,
	}
}

func TestParseStartupFile(t *testing.T) {
	values, err := parseStartupFile(strings.NewReader("\uFEFF# comment\n\nTGDL_DATA_DIR=D:\\tgdl\\data\nexport PORT = 3100 # dashboard\nTGDL_DOWNLOADS_DIR=\"E:\\My Media\"\nTGDL_TRAY='1'\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"TGDL_DATA_DIR": `D:\tgdl\data`, "PORT": "3100", "TGDL_DOWNLOADS_DIR": `E:\My Media`, "TGDL_TRAY": "1"}
	if len(values) != len(want) {
		t.Fatalf("values %v", values)
	}
	for k, v := range want {
		if values[k] != v {
			t.Errorf("%s=%q want %q", k, values[k], v)
		}
	}
	for _, bad := range []string{"PATH=C:\\x\n", "just words\n", "=1\n", "TGDL_CONFIG=x\n"} {
		if _, err := parseStartupFile(strings.NewReader(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestStartupFileLookupOrderAndEnvironmentWins(t *testing.T) {
	root := t.TempDir()
	exeDir, configDir := filepath.Join(root, "app"), filepath.Join(root, "config")
	userFile := filepath.Join(configDir, "tgdl-server", startupFileName)
	if err := writeStartupFile(userFile, map[string]string{"TGDL_DATA_DIR": "data", "PORT": "3200", "TGDL_TRAY": "1"}); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"PORT": "4000"}
	e := fakeStartupEnv(env, exeDir, configDir)
	set := map[string]string{}
	path, applied, err := e.loadStartupFile(func(k, v string) error { set[k] = v; return nil })
	if err != nil || path != userFile {
		t.Fatalf("path=%q err=%v", path, err)
	}
	// PORT is already in the environment; relative paths follow the file.
	if strings.Join(applied, ",") != "TGDL_DATA_DIR,TGDL_TRAY" || set["TGDL_DATA_DIR"] != filepath.Join(configDir, "tgdl-server", "data") || set["PORT"] != "" {
		t.Fatalf("applied=%v set=%v", applied, set)
	}
	// A portable file next to the executable comes first.
	portable := filepath.Join(exeDir, startupFileName)
	if err := writeStartupFile(portable, map[string]string{"PORT": "3300"}); err != nil {
		t.Fatal(err)
	}
	if path, _, _ := e.loadStartupFile(func(string, string) error { return nil }); path != portable {
		t.Fatalf("portable file not preferred: %s", path)
	}
	// TGDL_CONFIG names the only file; a missing one is an error.
	env["TGDL_CONFIG"] = filepath.Join(root, "missing.env")
	if _, _, err := e.loadStartupFile(func(string, string) error { return nil }); err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing TGDL_CONFIG: %v", err)
	}
	delete(env, "TGDL_CONFIG")
	if err := os.Remove(portable); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(userFile); err != nil {
		t.Fatal(err)
	}
	if path, applied, err := e.loadStartupFile(func(string, string) error { return nil }); path != "" || applied != nil || err != nil {
		t.Fatalf("no file: %q %v %v", path, applied, err)
	}
}

func TestConfigCommandWritesTheUserFile(t *testing.T) {
	root := t.TempDir()
	e := fakeStartupEnv(map[string]string{"PORT": "9999"}, filepath.Join(root, "app"), filepath.Join(root, "config"))
	var out, errOut bytes.Buffer
	if code := configCommand([]string{"set", "TGDL_DATA_DIR=D:/tgdl data", "PORT=3100", "TGDL_TRAY=1"}, e, &out, &errOut); code != 0 {
		t.Fatalf("set=%d %s", code, errOut.String())
	}
	file := filepath.Join(root, "config", "tgdl-server", startupFileName)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `TGDL_DATA_DIR="D:/tgdl data"`) {
		t.Fatalf("file:\n%s", data)
	}
	out.Reset()
	if code := configCommand([]string{"unset", "TGDL_TRAY"}, e, &out, &errOut); code != 0 {
		t.Fatal(errOut.String())
	}
	out.Reset()
	if code := configCommand(nil, e, &out, &errOut); code != 0 {
		t.Fatal(errOut.String())
	}
	shown := out.String()
	if !strings.Contains(shown, file) || !strings.Contains(shown, "TGDL_DATA_DIR=D:/tgdl data") || strings.Contains(shown, "TGDL_TRAY") || !strings.Contains(shown, "PORT=3100   (overridden by the environment)") {
		t.Fatalf("show:\n%s", shown)
	}
	errOut.Reset()
	if code := configCommand([]string{"set", "PATH=x"}, e, &out, &errOut); code != 2 {
		t.Fatalf("PATH accepted: %d", code)
	}
}

func TestConfigCommandCreatesTheFileNamedByTGDLConfig(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "custom", "my.env")
	e := fakeStartupEnv(map[string]string{"TGDL_CONFIG": file}, filepath.Join(root, "app"), filepath.Join(root, "config"))
	var out, errOut bytes.Buffer
	if code := configCommand([]string{"set", "PORT=3100"}, e, &out, &errOut); code != 0 {
		t.Fatalf("set=%d %s", code, errOut.String())
	}
	if data, err := os.ReadFile(file); err != nil || !strings.Contains(string(data), "PORT=3100") {
		t.Fatalf("%s %v", data, err)
	}
}
