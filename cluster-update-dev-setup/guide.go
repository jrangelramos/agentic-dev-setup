package main

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
)

//go:embed docs
var docsFS embed.FS

// Raw HTML is allowed so the guide can embed <video> and <iframe>; the guide is author-controlled.
var markdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(html.WithUnsafe()),
)

// handleGuide renders the guide markdown as HTML. It reads GUIDE_URL when set
// (so the guide can change without a new image), else the embedded docs/GUIDE.md.
func (a *App) handleGuide(w http.ResponseWriter, r *http.Request) {
	src, err := loadGuide()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	var out bytes.Buffer
	if err := markdown.Convert(src, &out); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(out.Bytes())
}

func loadGuide() ([]byte, error) {
	url := os.Getenv("GUIDE_URL")
	if url == "" {
		return docsFS.ReadFile("docs/GUIDE.md")
	}
	res, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: %s", url, res.Status)
	}
	return io.ReadAll(res.Body)
}
