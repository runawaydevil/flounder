package main

import (
	"bytes"
	"context"
	"embed"
	"io"
	"log"
	"mime"
	"path"
	"strings"
	"text/template"
	"time"

	gmi "git.sr.ht/~adnano/go-gemini"
)

//go:embed templates/*.gmi
var geminiTemplates embed.FS

func getContentType(fileName string) string {
	if isGemini(fileName) {
		return "text/gemini"
	}
	contentType := mime.TypeByExtension(path.Ext(fileName))
	if contentType == "" {
		return "application/octet-stream"
	}
	return contentType
}

func generateGemfeedPage(user string) string {
	feed := generateFeedFromUser(user)
	if feed == nil {
		return ""
	}
	
	tmpl, err := template.New("gemfeed.gmi").Funcs(
		template.FuncMap{
			"urlencode": func(s string) string {
				return strings.Replace(s, " ", "%20", -1)
			},
		}).ParseFS(geminiTemplates, "templates/gemfeed.gmi")
	if err != nil {
		log.Printf("Error loading gemfeed template: %v", err)
		return ""
	}
	
	data := struct {
		Host        string
		Title       string
		FeedEntries []FeedEntry
	}{c.Host, feed.Title, feed.Entries}
	var buff bytes.Buffer
	tmpl.Execute(&buff, data)
	return buff.String()
}

func generateDirectoryPage(userName, dirPath string) string {
	files, err := getFilesInDirectory(userName, dirPath)
	if err != nil {
		log.Printf("Error getting directory listing for %s/%s: %v", userName, dirPath, err)
		return ""
	}
	if len(files) == 0 {
		return ""
	}

	// Load templates properly
	tmpl, err := template.New("folder.gmi").Funcs(
		template.FuncMap{
			"urlencode": func(s string) string {
				return strings.Replace(s, " ", "%20", -1)
			},
		}).ParseFS(geminiTemplates, "templates/folder.gmi")
	if err != nil {
		log.Printf("Error loading folder template: %v", err)
		return ""
	}

	var buff bytes.Buffer
	data := struct {
		Host   string
		Folder string
		Files  []File
	}{c.Host, dirPath, files}

	err = tmpl.Execute(&buff, data)
	if err != nil {
		log.Printf("Error executing folder template: %v", err)
		return ""
	}
	return buff.String()
}

func gmiIndex(w gmi.ResponseWriter, r *gmi.Request) {
	t, err := template.ParseFS(geminiTemplates, "templates/index.gmi")
	if err != nil {
		log.Fatal(err)
	}
	files, err := getUpdatedFiles(false, "")
	if err != nil {
		log.Println(err)
		w.WriteHeader(gmi.StatusTemporaryFailure, "Server Error")
		return
	}
	users, err := getActiveUserNames(false)
	if err != nil {
		log.Println(err)
		w.WriteHeader(gmi.StatusTemporaryFailure, "Server Error")
		return
	}
	data := struct {
		Host      string
		SiteTitle string
		Files     []*File
		Users     []string
	}{
		Host:      c.Host,
		SiteTitle: "flounder",
		Files:     files,
		Users:     users,
	}
	t.Execute(w, data)
}

func gmiPage(_ context.Context, w gmi.ResponseWriter, r *gmi.Request) {
	// redundant
	hostname := strings.SplitN(c.Host, ":", 2)[0]
	if r.URL.Host == hostname {
		gmiIndex(w, r)
		return
	}
	var userName string
	custom := domains[r.URL.Host]
	if custom != "" {
		userName = custom
	} else {
		userName = cleanPath(strings.Split(r.URL.Host, ".")[0])[1:] // clean probably unnecessary
	}
	// Preserve trailing slash for directory detection
	hasTrailingSlash := strings.HasSuffix(r.URL.Path, "/")
	fileName := cleanPath(r.URL.Path)
	if hasTrailingSlash && fileName != "/" {
		fileName = fileName + "/"
	}
	if strings.HasPrefix(fileName, "/"+HiddenFolder) {
		w.WriteHeader(gmi.StatusNotFound, "Not found")
		return
	}

	// Handle directory requests (paths ending with /)
	if strings.HasSuffix(fileName, "/") || fileName == "" {
		// First try to find index.gmi in the directory
		var indexFile string
		if fileName == "" || fileName == "/" {
			indexFile = "index.gmi"
		} else {
			indexFile = strings.TrimPrefix(fileName, "/") + "index.gmi"
		}

		if fileExistsInDB(userName, indexFile) {
			fileContent, _, err := serveFileFromDB(userName, indexFile)
			if err == nil {
				w.WriteHeader(gmi.StatusSuccess, "text/gemini")
				w.Write(fileContent)
				return
			}
		}

		// No index.gmi found, generate directory listing
		dirPath := strings.TrimPrefix(strings.TrimSuffix(fileName, "/"), "/")
		directoryContent := generateDirectoryPage(userName, dirPath)
		if directoryContent != "" {
			w.WriteHeader(gmi.StatusSuccess, "text/gemini")
			io.Copy(w, strings.NewReader(directoryContent))
			return
		}
	}

	// Handle special cases
	if fileName == "/gemlog" {
		// Check if gemlog/index.gmi exists in database
		if !fileExistsInDB(userName, "gemlog/index.gmi") {
			w.WriteHeader(gmi.StatusSuccess, "text/gemini")
			io.Copy(w, strings.NewReader(generateGemfeedPage(userName)))
			return
		}
		fileName = "/gemlog/index.gmi"
	} else if fileName == "/gemlog/atom.xml" {
		// Check if the atom file exists in database
		if !fileExistsInDB(userName, "gemlog/atom.xml") {
			w.WriteHeader(gmi.StatusSuccess, "application/atom+xml")
			feed := generateFeedFromUser(userName)
			if feed == nil {
				w.WriteHeader(gmi.StatusTemporaryFailure, "Feed generation failed")
				return
			}
			atomString := feed.toAtomFeed()
			io.Copy(w, strings.NewReader(atomString))
			return
		}
	}

	// Serve file from database
	dbFileName := strings.TrimPrefix(fileName, "/")
	fileContent, _, err := serveFileFromDB(userName, dbFileName)
	if err != nil {
		w.WriteHeader(gmi.StatusNotFound, "Not found")
		return
	}

	w.WriteHeader(gmi.StatusSuccess, getContentType(dbFileName))
	w.Write(fileContent)
}

var certificates = CertStore{}

func runGeminiServer() {
	log.Println("Starting gemini server")
	var err error
	var server gmi.Server
	server.ReadTimeout = 1 * time.Minute
	server.WriteTimeout = 2 * time.Minute

	// One-time migration from filesystem cert store
	if err := certificates.MigrateFromDir("certs"); err != nil {
		log.Printf("Certificate migration warning: %v", err)
	}

	err = certificates.Load()
	if err != nil {
		log.Fatal(err)
	}

	hostname := strings.SplitN(c.Host, ":", 2)[0]
	certificates.Register("*." + hostname)
	certificates.Register(hostname)
	for k, _ := range domains {
		certificates.Register(k)
	}
	server.GetCertificate = certificates.Get

	var mux gmi.Mux

	mux.HandleFunc("/", gmiPage)
	server.Handler = gmi.LoggingMiddleware(&mux)

	err = server.ListenAndServe(context.Background())
	if err != nil {
		log.Fatal(err)
	}
}
