// Package web embeds the monitoring dashboard so the API serves it from the
// same process and port. The dashboard is plain HTML, CSS and ES modules.
package web

import (
	"embed"
	"io/fs"
	"path"
	"strings"

	"github.com/gofiber/fiber/v2"
)

//go:embed dashboard/index.html dashboard/login.html dashboard/app.css dashboard/pages.css dashboard/js/*.js dashboard/js/pages/*.js
var files embed.FS

var root = mustSub(files, "dashboard")

func mustSub(f fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
}

// Page serves one embedded dashboard file, such as login.html, without a path prefix.
func Page(name string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ct, ok := contentTypes[path.Ext(name)]
		if !ok {
			return c.SendStatus(fiber.StatusNotFound)
		}
		data, err := fs.ReadFile(root, name)
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}
		c.Set(fiber.HeaderContentType, ct)
		c.Set(fiber.HeaderCacheControl, "no-cache")
		return c.Send(data)
	}
}

// Handler serves the embedded dashboard files under prefix (e.g. "/dashboard").
// Only files that were embedded can be read; anything else is a 404.
func Handler(prefix string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		rel := strings.TrimPrefix(c.Path(), prefix)
		rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
		if rel == "" {
			rel = "index.html"
		}
		ct, ok := contentTypes[path.Ext(rel)]
		if !ok {
			return c.SendStatus(fiber.StatusNotFound)
		}
		data, err := fs.ReadFile(root, rel)
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}
		c.Set(fiber.HeaderContentType, ct)
		c.Set(fiber.HeaderCacheControl, "no-cache")
		return c.Send(data)
	}
}
