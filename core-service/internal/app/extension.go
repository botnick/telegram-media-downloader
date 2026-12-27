package app

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/version"
	"github.com/botnick/telegram-media-downloader/core-service/internal/webassets"
)

// extensionZip packs the browser extension with this server's version and
// only the manifest keys its browser knows.
func extensionZip(browser string) ([]byte, error) {
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	err := fs.WalkDir(webassets.Extension, "extension", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(name) == ".plugin" {
			return err
		}
		data, err := fs.ReadFile(webassets.Extension, name)
		if err != nil {
			return err
		}
		if path.Base(name) == "manifest.json" {
			var manifest map[string]any
			if err := json.Unmarshal(data, &manifest); err != nil {
				return err
			}
			manifest["version"] = version.AppVersion
			background := manifest["background"].(map[string]any)
			if browser == "firefox" {
				delete(background, "service_worker")
				delete(manifest, "minimum_chrome_version")
			} else {
				delete(background, "scripts")
				delete(manifest, "browser_specific_settings")
			}
			if data, err = json.MarshalIndent(manifest, "", "  "); err != nil {
				return err
			}
		}
		// In a folder of its own, so unpacking it anywhere stays tidy.
		w, err := z.Create("tgdl-" + name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err == nil {
		err = z.Close()
	}
	return out.Bytes(), err
}

func (a *App) handleExtension(w http.ResponseWriter, r *http.Request) {
	browser := "chrome"
	if r.URL.Query().Get("for") == "firefox" {
		browser = "firefox"
	}
	data, err := extensionZip(browser)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Could not pack the extension")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="tgdl-extension-`+browser+`.zip"`)
	_, _ = w.Write(data)
}

// The same button for browsers without the extension, run by a userscript
// manager such as Tampermonkey, Violentmonkey or Userscripts (Safari).
const userscriptHead = `// ==UserScript==
// @name         Save to Telegram Media Downloader
// @namespace    https://github.com/botnick/telegram-media-downloader
// @version      {version}
// @description  Sends a Telegram post to your own Telegram Media Downloader server.
// @match        https://web.telegram.org/*
// @match        https://t.me/*
// @grant        GM_xmlhttpRequest
// @grant        GM_getValue
// @grant        GM_setValue
// @grant        GM_registerMenuCommand
// @connect      *
// @run-at       document-idle
// ==/UserScript==
`

const userscriptGlue = `
// The userscript's side of what background.js does in the extension.
function tgdlRequest(url, options) {
    return new Promise((resolve, reject) => {
        GM_xmlhttpRequest({
            url,
            method: options.method,
            headers: options.headers,
            data: options.body,
            anonymous: true,
            timeout: 130000,
            onload: (r) => {
                let data = null;
                try { data = JSON.parse(r.responseText); } catch { /* not ours */ }
                resolve({ status: r.status, data });
            },
            onerror: reject,
            ontimeout: reject,
        });
    });
}
function tgdlConnect() {
    const text = prompt(tgdlText('help'), '');
    if (text === null) return false;
    const connection = tgdlClient.parse(text);
    if (!connection) return alert(tgdlText('BAD_PASTE')), false;
    GM_setValue('connection', connection);
    return true;
}
async function tgdlSend(message) {
    if (!GM_getValue('connection')) {
        // Ask when a post is saved, not while the mouse passes over one.
        if (message.type !== 'save' || !tgdlConnect()) return { ok: false, code: 'NOT_CONNECTED' };
    }
    return tgdlClient.ask(tgdlRequest, GM_getValue('connection'), message);
}
if (window.top === window) GM_registerMenuCommand(tgdlText('connect'), tgdlConnect);
`

func (a *App) handleUserscript(w http.ResponseWriter, _ *http.Request) {
	var out strings.Builder
	out.WriteString(strings.Replace(userscriptHead, "{version}", version.AppVersion, 1))
	out.WriteString("(() => {\n'use strict';\n")
	for _, name := range []string{"strings.js", "client.js", "", "posts.js", "button.js"} {
		if name == "" {
			out.WriteString(userscriptGlue)
			continue
		}
		data, err := fs.ReadFile(webassets.Extension, "extension/"+name)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Could not build the userscript")
			return
		}
		out.Write(data)
	}
	out.WriteString("})();\n")
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(out.String()))
}

// handlePlugin serves the plugin for exteraGram and AyuGram on Android with
// the words of the browser button.
func (a *App) handlePlugin(w http.ResponseWriter, _ *http.Request) {
	plugin, err := pluginSource()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Could not build the plugin")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="tgdl_save.plugin"`)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(plugin))
}

func pluginSource() (string, error) {
	source, err := fs.ReadFile(webassets.Extension, "extension/tgdl.plugin")
	if err != nil {
		return "", err
	}
	strs, err := fs.ReadFile(webassets.Extension, "extension/strings.js")
	if err != nil {
		return "", err
	}
	texts := map[string]map[string]string{}
	language := ""
	for line := range strings.SplitSeq(string(strs), "\n") {
		if m := stringsLanguage.FindStringSubmatch(line); m != nil {
			language = m[1]
			texts[language] = map[string]string{}
			continue
		}
		if language == "" {
			continue
		}
		for _, m := range stringsEntry.FindAllStringSubmatch(line, -1) {
			texts[language][m[1]] = strings.ReplaceAll(m[2], `\'`, "'")
		}
	}
	// JSON with only strings in it is Python too.
	raw, err := json.MarshalIndent(texts, "", "    ")
	if err != nil {
		return "", err
	}
	return strings.NewReplacer("{version}", version.AppVersion, "{texts}", string(raw)).Replace(string(source)), nil
}

var (
	stringsLanguage = regexp.MustCompile(`^ {8}(\w\w): \{$`)
	stringsEntry    = regexp.MustCompile(`(\w+): '((?:[^'\\]|\\')*)'`)
)
