package app

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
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
		if err != nil || d.IsDir() {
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
