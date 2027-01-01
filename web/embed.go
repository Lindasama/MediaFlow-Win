// Package web bundles the offline console with the Windows executable.
package web

import (
	"bytes"
	"embed"
	"sync"
	"text/template"
)

//go:embed login.html *.css *.js *.LICENSE pages/*.js services/*.js components/*.js styles/*.css themes/studio-cel.png themes/archive-night.png
var Assets embed.FS

//go:embed index.html pages/*.html
var templates embed.FS

// Console assembles only embedded templates. User data is rendered by Vue.
// Use custom delimiters so Vue expressions survive without HTML escaping.
var Console = sync.OnceValues(func() ([]byte, error) {
	t, err := template.New("index.html").Delims("<!--{", "}-->").ParseFS(templates, "index.html", "pages/*.html")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "index.html", nil); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
})
