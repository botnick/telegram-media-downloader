package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseSpeechServer(t *testing.T) {
	env := map[string]string{"TGDL_DATA_DIR": "/d"}
	parse := func(args ...string) (speechServerOptions, error) {
		return parseSpeechServer(args, func(k string) string { return env[k] }, 6)
	}
	o, err := parse()
	if err != nil || o.port != 3100 || o.threads != 6 || o.pack != "all" || o.dir != filepath.Join("/d", "speech-server") {
		t.Fatalf("%+v %v", o, err)
	}
	env["PORT"], env["TGDL_SPEECH_LANGUAGES"], env["TGDL_SPEECH_THREADS"] = "3000", "th-en", "2"
	if o, err = parse("--port", "4000"); err != nil || o.port != 4000 || o.threads != 2 || o.pack != "th-en" {
		t.Errorf("%+v %v", o, err)
	}
	for _, args := range [][]string{{"--port", "x"}, {"--threads", "0"}, {"--languages", "fr"}, {"more"}, {"--nothing"}} {
		if _, err := parse(args...); err == nil {
			t.Errorf("%v is taken", args)
		}
	}
	env["TGDL_SPEECH_KEY"] = "short"
	if _, err := parse(); err == nil {
		t.Error("a short key is taken")
	}
}

func TestSpeechKeyIsKept(t *testing.T) {
	o := speechServerOptions{dir: filepath.Join(t.TempDir(), "new")}
	first, err := speechKey(o)
	if err != nil || len(first) < 20 {
		t.Fatal(first, err)
	}
	if again, err := speechKey(o); err != nil || again != first {
		t.Errorf("%q then %q: %v", first, again, err)
	}
	if info, err := os.Stat(filepath.Join(o.dir, "key")); err != nil || info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Error("others can read the key")
	}
	o.key = "from-outside"
	if key, _ := speechKey(o); key != "from-outside" {
		t.Error(key)
	}
}
