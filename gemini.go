package main

import (
	// 	"bytes"
	// 	"context"
	// 	"io"
	// 	"log"
	// 	"os"
	// 	"path"
	// 	"strings"
	// 	"text/template"
	// 	"time"

	// 	gmi "git.sr.ht/~adnano/go-gemini"
	"git.sr.ht/~adnano/go-gemini/certificate"
)

// var gt *template.Template

// func generateGemfeedPage(user string) string {
// 	u, err := getUserByName(user)
// 	if err != nil {
// 		// TODO
// 	}
// 	feed, err := generateFeedFromUser(*u)
// 	if err != nil {
// 		// TODO
// 	}
// 	data := struct {
// 		Host        string
// 		Title       string
// 		FeedEntries []FeedEntry
// 	}{Host, feed.Title, feed.Entries}
// 	var buff bytes.Buffer
// 	gt.ExecuteTemplate(&buff, "gemfeed.gmi", data)
// 	return buff.String()
// }

// // func generateFolderPage(fullpath string) string {
// // 	files, err := getFileChildren(fullpath)
// // 	if err != nil {
// // 		// todo
// // 	}
// // 	var buff bytes.Buffer
// // 	data := struct {
// // 		Host   string
// // 		Folder string
// // 		Files  []File
// // 	}{c.Host, getLocalPath(fullpath), renderedFiles}
// // 	err := gt.ExecuteTemplate(&buff, "folder.gmi", data)
// // 	if err != nil {
// // 		log.Println(err)
// // 		return ""
// // 	}
// // 	return buff.String()
// // }

// func gmiIndex(w gmi.ResponseWriter, r *gmi.Request) {
// 	t, err := template.ParseFiles("templates/index.gmi")
// 	if err != nil {
// 		log.Fatal(err)
// 	}
// 	files, err := getRecentFiles()
// 	users, err := getActiveUserNames(false)
// 	if err != nil {
// 		log.Println(err)
// 		w.WriteHeader(gmi.StatusTemporaryFailure, "Server Error")
// 	}
// 	data := struct {
// 		Host      string
// 		SiteTitle string
// 		Files     []*File
// 		Users     []string
// 	}{
// 		Host:      c.Host,
// 		SiteTitle: c.SiteTitle,
// 		Files:     files,
// 		Users:     users,
// 	}
// 	t.Execute(w, data)
// }

// func gmiPage(_ context.Context, w gmi.ResponseWriter, r *gmi.Request) {
// 	// redundant
// 	hostname := strings.SplitN(c.Host, ":", 2)[0]
// 	if r.URL.Host == hostname {
// 		gmiIndex(w, r)
// 		return
// 	}
// 	var userName string
// 	custom := domains[r.URL.Host]
// 	if custom != "" {
// 		userName = custom
// 	} else {
// 		userName = cleanPath(strings.Split(r.URL.Host, ".")[0])[1:] // clean probably unnecessary
// 	}
// 	fileName := cleanPath(r.URL.Path)
// 	if strings.HasPrefix(fileName, "/"+HiddenFolder) {
// 		w.WriteHeader(gmi.StatusNotFound, "Not found")
// 		return
// 	}
// 	fullPath := path.Join(c.FilesDirectory, userName, fileName)
// 	if fileName == "/gemlog" { // temp hack
// 		_, err := os.Stat(path.Join(fullPath, "index.gmi"))
// 		if err != nil {
// 			w.WriteHeader(gmi.StatusSuccess, "text/gemini")
// 			io.Copy(w, strings.NewReader(generateGemfeedPage(userName)))
// 			return
// 		}
// 	} else if fileName == "/gemlog/atom.xml" {
// 		_, err := os.Stat(fullPath)
// 		if err != nil {
// 			w.WriteHeader(gmi.StatusSuccess, "application/atom+xml")
// 			feed := generateFeedFromUser(userName)
// 			atomString := feed.toAtomFeed()
// 			io.Copy(w, strings.NewReader(atomString))
// 			return
// 		}
// 	}
// 	if fileName == "" { // mess
// 		fileName = "/"
// 	}

// 	gmi.ServeFile(w, os.DirFS(path.Join(c.FilesDirectory, userName)), fileName)
// }

var certificates = certificate.Store{}

// func runGeminiServer() {
// 	log.Println("Starting gemini server")
// 	var err error
// 	gt = template.New("main").Funcs(template.FuncMap{
// 		"urlencode": func(s string) string {
// 			// Only need to escape spaces to make gemini links not break
// 			return strings.Replace(s, " ", "%20", -1)
// 		},
// 	})
// 	gt, err = gt.ParseGlob(path.Join(c.TemplatesDirectory, "*.gmi"))
// 	if err != nil {
// 		log.Fatal(err)
// 	}
// 	var server gmi.Server
// 	server.ReadTimeout = 1 * time.Minute
// 	server.WriteTimeout = 2 * time.Minute

// 	hostname := strings.SplitN(c.Host, ":", 2)[0]
// 	// is this necc?
// 	err = certificates.Load(c.GeminiCertStore)
// 	if err != nil {
// 		log.Fatal(err)
// 	}
// 	certificates.Register("*." + hostname)
// 	certificates.Register(hostname)
// 	for k, _ := range domains {
// 		certificates.Register(k)
// 	}
// 	server.GetCertificate = certificates.Get

// 	var mux gmi.Mux

// 	mux.HandleFunc("/", gmiPage)
// 	server.Handler = gmi.LoggingMiddleware(&mux)

// 	err = server.ListenAndServe(context.Background())
// 	if err != nil {
// 		log.Fatal(err)
// 	}
// }
