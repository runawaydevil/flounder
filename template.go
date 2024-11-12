package main

import (
	"embed"
	"html/template"
	"path"
	"strings"
	"time"
)

//go:embed views/*
var viewBundle embed.FS

var views *template.Template

func loadTemplates() *template.Template {
	views, err := template.New("main").Funcs(template.FuncMap{
		"unixTime": time.Unix,
		"timeago":  timeago,
		"parent":   path.Dir, "hasSuffix": strings.HasSuffix,
		"safeGeminiURL": func(u string) template.URL {
			if strings.HasPrefix(u, "gemini://") {
				return template.URL(u)
			}
			return ""
		},
	}).ParseFS(viewBundle, "views/*.html")
	if err != nil {
		panic(err)
	}
	return views
}
