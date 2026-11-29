package main

import (
	_ "embed"
	"net/http"
)

//go:embed brand.css
var brandCSS []byte

//go:embed cart.js
var cartJS []byte

//go:embed menu-photos.png
var menuPhotos []byte

func serveBrandAsset(w http.ResponseWriter, path string) bool {
	var body []byte
	var content string
	switch path {
	case "/assets/brand.css":
		body, content = brandCSS, "text/css; charset=utf-8"
	case "/assets/cart.js":
		body, content = cartJS, "application/javascript; charset=utf-8"
	case "/assets/menu-photos.png":
		body, content = menuPhotos, "image/png"
	default:
		return false
	}
	w.Header().Set("Content-Type", content)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write(body)
	return true
}
