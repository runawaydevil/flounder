package main

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"fmt"
	"html/template"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"io/ioutil"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"git.sr.ht/~aw/gmi2html"
	feeds "git.sr.ht/~aw/gorilla-feeds"

	"github.com/alexwennerberg/flounder/stats"
	"github.com/alexwennerberg/rrdmetrics"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/hostrouter"
	"github.com/go-chi/httplog/v2"
	"github.com/gorilla/sessions"
	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/bcrypt"
)

var t *template.Template
var SessionStore *sessions.CookieStore
var serverStats *stats.Stats

//go:embed templates/* templates/static/*
var viewBundle embed.FS

func loadTemplates() *template.Template {
	views, err := template.New("main").Funcs(
		template.FuncMap{
			"urlencode": func(s string) string {
				// Only need to escape spaces to make gemini links not break
				return strings.Replace(s, " ", "%20", -1)
			},

			"timeago":  timeago,
			"unixTime": time.Unix,
			"parent":   path.Dir, "hasSuffix": strings.HasSuffix,
			"safeGeminiURL": func(u string) template.URL {
				if strings.HasPrefix(u, "gemini://") {
					return template.URL(u)
				}
				return ""
			}}).ParseFS(viewBundle, "templates/*.html", "templates/*.gmi", "templates/static/*")
	if err != nil {
		panic(err)
	}
	return views
}

func serveHTML(w http.ResponseWriter, r *http.Request, name string, info map[string]any) {
	info["Config"] = c
	info["BuildCommit"] = BuildCommit
	user := getAuthUser(r)
	info["AuthUser"] = user
	err := t.ExecuteTemplate(w, name+".html", info)
	if err != nil {
		slog.Error("server error", "error", err)
		w.Write([]byte("<h1>TEMPLATE ERROR</h1>"))
	}
}

func errorPage(w http.ResponseWriter, r *http.Request, code int, message string) {
	tmpl := make(map[string]any)
	w.WriteHeader(code)
	tmpl["StatusCode"] = code
	tmpl["HTTPError"] = http.StatusText(code)
	tmpl["ErrorDetail"] = message
	serveHTML(w, r, "error", tmpl)
}

func serverError(w http.ResponseWriter, r *http.Request, err error) {
	fmt.Println(err)
	errorPage(w, r, http.StatusInternalServerError, "")
}

func forbiddenError(w http.ResponseWriter, r *http.Request) {
	errorPage(w, r, http.StatusForbidden, "")
}

func allUsersHandler(w http.ResponseWriter, r *http.Request) {
	allUsers, err := getActiveUserNames(true)
	if err != nil {
		serverError(w, r, err)
		return
	}
	tmpl := make(map[string]any)
	tmpl["Users"] = allUsers
	serveHTML(w, r, "allusers", tmpl)
}

func staticHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "max-age=604800")
	http.ServeFileFS(w, r, viewBundle, "templates/static"+r.URL.Path)
}

func rootHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	var admin bool
	if user != nil {
		admin = user.Admin
	}
	indexFiles, err := getUpdatedFiles(admin, "")
	if err != nil {
		serverError(w, r, err)
		return
	}
	allUsers, err := getActiveUserNames(false)
	if err != nil {
		serverError(w, r, err)
		return
	}
	tmpl := make(map[string]any)
	tmpl["Files"] = indexFiles
	tmpl["Users"] = allUsers
	serveHTML(w, r, "index", tmpl)

}

func updatesHandler(w http.ResponseWriter, r *http.Request) {
	// user
	authUser := getAuthUser(r)
	var username string
	var admin bool
	if authUser != nil {
		admin = authUser.Admin
	}
	if strings.HasSuffix(r.URL.Path, "atom.xml") {
		username = cleanPath(r.URL.Path[len("/updates/") : len(r.URL.Path)-len("atom.xml")])[1:]
	} else {
		username = cleanPath(r.URL.Path[len("/updates/"):])[1:]
	}

	// Check if user exists
	if username != "" {
		_, err := getUserByName(username)
		if err != nil {
			errorPage(w, r, http.StatusNotFound, "User not found")
			return
		}
	}

	if strings.HasSuffix(r.URL.Path, "atom.xml") {
		w.Header().Set("Content-Type", "application/atom+xml")
		// build atom feed
		files, err := getUpdatedFiles(admin, username)
		if err != nil {
			serverError(w, r, err)
			return
		}
		baseURL := "//" + username + "." + c.Host
		feed := feeds.Feed{
			Title:  username + "'s updated files",
			Author: &feeds.Author{Name: username},
			Link:   &feeds.Link{Href: baseURL},
		}
		feed.Items = []*feeds.Item{}
		for _, file := range files {
			feed.Items = append(feed.Items, &feeds.Item{
				Title:   file.Name,
				Link:    &feeds.Link{Href: baseURL + "/" + file.Name},
				Created: file.UpdatedTime, // actually updated. kinda funky
			})
		}
		feed.Updated = latestFeedTime(feed.Items)
		res, err := feed.ToAtom()
		if err != nil {
			serverError(w, r, err)
			return
		}
		io.Copy(w, strings.NewReader(res))
		return
	}

	files, err := getUpdatedFiles(admin, username)
	if err != nil {
		serverError(w, r, err)
		return
	}
	tmpl := make(map[string]any)
	tmpl["Files"] = files
	tmpl["User"] = username
	serveHTML(w, r, "updates", tmpl)
}

// TODO clean up this crapola
func editFileHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	fileName := strings.TrimPrefix(cleanPath(r.URL.Path[len("/edit/"):]), "/")
	alert := ""
	var fileID int
	var warnings []string

	if r.Method == "POST" {
		// get post body
		alert = "saved"
		r.ParseForm()
		fileText := r.Form.Get("file_text")
		// Web form by default gives us CR LF newlines.
		// Unix files use just LF
		fileText = strings.ReplaceAll(fileText, "\r\n", "\n")
		fileBytes := []byte(fileText)
		fileBytes = bytes.Trim(fileBytes, "\xef\xbb\xbf") // Remove BOM
		
		// For binary files (like images), preserve original content when renaming
		newName := strings.TrimPrefix(cleanPath(r.Form.Get("rename")), "/")
		if newName == "" {
			newName = fileName
		}
		
		// If this is a rename operation on a binary file, use original content
		if newName != fileName {
			existingFile, err := getFileByName(user.Username, fileName)
			if err == nil && !isTextFileDB(fileName, existingFile.Content) {
				fileBytes = existingFile.Content
			}
		}
		err := checkIfValidFile(user.Username, fileName, fileBytes)
		if err != nil {
			errorPage(w, r, http.StatusBadRequest, err.Error())
			return
		}
		sfl := getSchemedFlounderLinkLines(strings.NewReader(fileText))
		if len(sfl) > 0 {
			warnings = append(warnings, "Warning! Some of your links to pages use schemas. This means that they may break when viewed in Gemini or over HTTPS. Please remove gemini: or https: from the start of these links:\n")
			for _, l := range sfl {
				warnings = append(warnings, l)
			}
		}
		err = checkIfValidFile(user.Username, newName, fileBytes)
		if err != nil {
			errorPage(w, r, http.StatusBadRequest, err.Error())
			return
		}

		// Check if file exists, update or create accordingly
		existingFile, err := getFileByName(user.Username, fileName)
		if err != nil {
			// File doesn't exist, create new
			err = newFile(user.ID, newName, fileBytes)
			if err != nil {
				errorPage(w, r, http.StatusBadRequest, err.Error())
				return
			}
		} else {
			// File exists, update it
			if newName != fileName {
				// Delete old file
				err = deleteFile(existingFile.ID)
				if err != nil {
					errorPage(w, r, http.StatusBadRequest, err.Error())
					return
				}
				// If a file with the new name already exists, delete it first
				if destFile, err := getFileByName(user.Username, newName); err == nil {
					deleteFile(destFile.ID)
				}
				err = newFile(user.ID, newName, fileBytes)
				if err != nil {
					errorPage(w, r, http.StatusBadRequest, err.Error())
					return
				}
			} else {
				// Update existing file
				err = updateFile(existingFile.ID, newName, fileBytes)
				if err != nil {
					errorPage(w, r, http.StatusBadRequest, err.Error())
					return
				}
			}
		}
		fileName = newName
	}

	// Get file content for display
	var fileBytes []byte
	var isText bool
	existingFile, err := getFileByName(user.Username, fileName)
	if err != nil {
		// File doesn't exist, create empty content
		fileBytes = []byte{}
		isText = true
	} else {
		fileBytes = existingFile.Content
		isText = isTextFileDB(fileName, fileBytes)
	}

	var tmpl = make(map[string]any)
	tmpl["FileID"] = fileID
	tmpl["FileName"] = strings.TrimPrefix(fileName, "/")
	tmpl["FileText"] = string(fileBytes)
	tmpl["IsText"] = isText
	tmpl["IsGemini"] = isGemini(fileName)
	tmpl["IsGemlog"] = strings.HasPrefix(fileName, "gemlog")
	tmpl["Alert"] = alert
	tmpl["Warnings"] = warnings
	serveHTML(w, r, "edit_file", tmpl)
}

func stripEXIF(data []byte, fileName string) ([]byte, error) {
	ext := strings.ToLower(path.Ext(fileName))

	// Only process image files
	if ext != ".jpg" && ext != ".jpeg" && ext != ".png" {
		return data, nil
	}

	// Decode the image
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data, err // Return original data if can't decode
	}

	// Re-encode the image without EXIF data
	var buf bytes.Buffer
	switch ext {
	case ".jpg", ".jpeg":
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95})
	case ".png":
		err = png.Encode(&buf, img)
	}

	if err != nil {
		return data, err // Return original data if can't encode
	}

	return buf.Bytes(), nil
}

func uploadFilesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		user := getAuthUser(r)
		err := r.ParseMultipartForm(10 << 20) // 10 MB
		if err != nil {
			errorPage(w, r, http.StatusBadRequest, "Could not parse upload")
			return
		}
		files := r.MultipartForm.File["file"]
		if len(files) == 0 {
			errorPage(w, r, http.StatusBadRequest, "No file selected. Please go back and select a file.")
			return
		}
		for _, fileHeader := range files {
			file, err := fileHeader.Open()
			if err != nil {
				log.Println(err)
				continue
			}
			fileName := strings.TrimPrefix(cleanPath(fileHeader.Filename), "/")
			dest, _ := ioutil.ReadAll(file)
			file.Close()

			// Strip EXIF data from images
			dest, err = stripEXIF(dest, fileName)
			if err != nil {
				log.Printf("Warning: Failed to strip EXIF from %s: %v", fileName, err)
			}

			err = checkIfValidFile(user.Username, fileName, dest)
			if err != nil {
				errorPage(w, r, http.StatusBadRequest, err.Error())
				return
			}

			// Store file in database
			err = newFile(user.ID, fileName, dest)
			if err != nil {
				serverError(w, r, err)
				return
			}
		}
	}
	http.Redirect(w, r, "/my_site", http.StatusSeeOther)
}

func mySiteHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	// check auth
	files, _ := getMyFilesRecursive("", user.Username)
	treeFiles := buildFileTree(files)
	tmpl := map[string]any{}
	tmpl["Files"] = treeFiles
	tmpl["CurrentDate"] = time.Now().Format("2006-01-02")
	serveHTML(w, r, "my_site", tmpl)
}

func myAccountHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	authUser := user.Username
	// TODO cleanup
	me := user
	type pageData struct {
		Config   Config
		AuthUser User
		MyUser   *User
		Errors   []string
	}
	data := pageData{c, *user, me, nil}

	tmpl := map[string]any{}
	if r.Method == "GET" {
		serveHTML(w, r, "me", tmpl)
		return
	} else if r.Method == "POST" {
		r.ParseForm()
		newUsername := r.Form.Get("username")
		errors := []string{}
		newEmail := r.Form.Get("email")
		newDomain := r.Form.Get("domain")
		newUsername = strings.ToLower(newUsername)
		var err error
		_, exists := domains[newDomain]
		if newDomain != me.Domain && !exists {
			_, err = DB.Exec("update user set domain = ? where username = ?", newDomain, me.Username) // TODO use transaction
			if err != nil {
				errors = append(errors, err.Error())
			} else {
				certificates.Register(newDomain)
				refreshDomainMap()
				log.Printf("Changed domain for %s from %s to %s", authUser, me.Domain, newDomain)
			}
		}
		if newEmail != me.Email {
			_, err = DB.Exec("update user set email = ? where username = ?", newEmail, me.Username)
			if err != nil {
				// TODO better error not sql
				errors = append(errors, err.Error())
			} else {
				log.Printf("Changed email for %s from %s to %s", authUser, me.Email, newEmail)
			}
		}
		if newUsername != authUser {
			// Rename User
			err = renameUser(authUser, newUsername)
			if err != nil {
				log.Println(err)
				errors = append(errors, "Could not rename user")
			}
		}
		// reset auth
		user = getAuthUser(r)
		data.Errors = errors
		data.AuthUser = *user
		data.MyUser.Email = newEmail
		data.MyUser.Domain = newDomain
		_ = t.ExecuteTemplate(w, "me.html", data)
	}
}

func archiveHandler(w http.ResponseWriter, r *http.Request) {
	authUser := getAuthUser(r)
	if r.Method == "GET" {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", "attachment; filename=\"flounder-archive.zip\"")
		err := createDatabaseZip(authUser.ID, w)
		if err != nil {
			serverError(w, r, err)
			return
		}
	}
}

func loginHandler(w http.ResponseWriter, r *http.Request) {
	if user := getAuthUser(r); user != nil {
		http.Redirect(w, r, "/my_site", http.StatusSeeOther)
		return
	}
	tmpl := map[string]any{}
	if r.Method == "GET" {
		serveHTML(w, r, "login", tmpl)
	} else if r.Method == "POST" {
		r.ParseForm()
		name := strings.ToLower(r.Form.Get("username"))
		password := r.Form.Get("password")
		uid, err := checkLogin(name, password)
		if err == nil {
			session, _ := SessionStore.Get(r, "cookie-session")
			session.Values["uid"] = uid
			session.Save(r, w)
			http.Redirect(w, r, "/", http.StatusSeeOther)
		} else {
			tmpl["Error"] = err.Error()
			w.WriteHeader(401)
			serveHTML(w, r, "login", tmpl)
		}
	}
}

func logoutHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	session, _ := SessionStore.Get(r, "cookie-session")
	session.Options.MaxAge = -1
	session.Save(r, w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

const ok = "-0123456789abcdefghijklmnopqrstuvwxyz"

// TODO improve this
var bannedUsernames = []string{"www", "lists", "metrics"}

func registerHandler(w http.ResponseWriter, r *http.Request) {
	if user := getAuthUser(r); user != nil {
		http.Redirect(w, r, "/my_site", http.StatusSeeOther)
		return
	}
	tmpl := map[string]any{}
	if r.Method == "GET" {
		tmpl["Invite"] = r.URL.Query().Get("invite")
		serveHTML(w, r, "register", tmpl)
	} else if r.Method == "POST" {
		r.ParseForm()
		email := strings.ToLower(r.Form.Get("email"))
		password := r.Form.Get("password")
		errors := []string{}
		if r.Form.Get("password") != r.Form.Get("password2") {
			errors = append(errors, "Passwords don't match")
		}
		if len(password) < 6 {
			errors = append(errors, "Password is too short")
		}
		username := strings.ToLower(r.Form.Get("username"))
		err := isOkUsername(username)
		if err != nil {
			errors = append(errors, err.Error())
		}
		// Check if user already exists in database
		_, err = getUserByName(username)
		if err == nil {
			// User already exists
			errors = append(errors, "Username already exists")
		}
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), 8) // TODO handle error
		if err != nil {
			serverError(w, r, err)
			return
		}
		reference := r.Form.Get("reference")
		inviteCode := strings.TrimSpace(r.Form.Get("invite"))
		var invite *Invite
		if inviteCode != "" {
			invite, err = getInvite(inviteCode)
			if err != nil || invite.UsedBy.Valid {
				errors = append(errors, "Invalid or already used invite code")
				invite = nil
			}
		}
		active := invite != nil
		if len(errors) == 0 {
			var result sql.Result
			result, err = DB.Exec("insert into user (username, email, password_hash, reference, active) values ($1, $2, $3, $4, $5)", username, email, string(hashedPassword), reference, active)
			if err != nil {
				errors = append(errors, "Username or email is already used")
			} else if active {
				userID, _ := result.LastInsertId()
				_ = useInvite(inviteCode, userID)
				_ = activateUser(username)
				session, _ := SessionStore.Get(r, "cookie-session")
				session.Values["uid"] = int(userID)
				session.Save(r, w)
			}
		}
		if len(errors) > 0 {
			tmpl["Errors"] = errors
			w.WriteHeader(400)
			serveHTML(w, r, "register", tmpl)
		} else if active {
			http.Redirect(w, r, "/my_site", http.StatusSeeOther)
			return
		} else {
			tmpl["Message"] = "Registration complete! The server admin will approve your request before you can log in."
			tmpl["Title"] = "Registration Complete"
			serveHTML(w, r, "message", tmpl)
		}
	}
}

func deleteFileHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	fileName := strings.TrimPrefix(cleanPath(r.URL.Path[len("/delete/"):]), "/")
	if r.Method == "POST" {
		// Get file from database and delete it
		file, err := getFileByName(user.Username, fileName)
		if err == nil {
			err = deleteFile(file.ID)
			if err != nil {
				log.Printf("Error deleting file %s for user %s: %v", fileName, user.Username, err)
			}
		}
	}
	http.Redirect(w, r, "/my_site", http.StatusSeeOther)
}

func adminHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.Admin {
		forbiddenError(w, r)
		return
	}
	allUsers, err := getUsers()
	if err != nil {
		serverError(w, r, err)
		return
	}
	invites, err := getInvites()
	if err != nil {
		serverError(w, r, err)
		return
	}
	tmpl := map[string]any{}
	tmpl["Users"] = allUsers
	tmpl["Invites"] = invites
	session, _ := SessionStore.Get(r, "cookie-session")
	if flashes := session.Flashes(); len(flashes) > 0 {
		session.Save(r, w)
		tmpl["Flash"] = flashes[0]
	}
	serveHTML(w, r, "admin", tmpl)
}

func userGenerateInviteHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	code, err := generateUserInvite(user.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	link := "https://" + c.Host + "/register?invite=" + code
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte(link))
}

func adminInviteHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.Admin {
		forbiddenError(w, r)
		return
	}
	if r.Method == "POST" {
		code, err := createInvite(user.ID)
		session, _ := SessionStore.Get(r, "cookie-session")
		if err != nil {
			session.AddFlash("Error creating invite: " + err.Error())
		} else {
			session.AddFlash("New invite link: https://" + c.Host + "/register?invite=" + code)
		}
		session.Save(r, w)
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	}
}

func adminStatsHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.Admin {
		forbiddenError(w, r)
		return
	}
	if r.Method == "POST" {
		serverStats.Refresh()
		http.Redirect(w, r, "/admin/stats", http.StatusSeeOther)
		return
	}
	period := r.URL.Query().Get("period")
	if period != "7d" {
		period = "24h"
	}
	tmpl := map[string]any{}
	tmpl["Period"] = period
	graphs := serverStats.Graphs(period)
	type graphData struct{ SVG template.HTML }
	var gd []graphData
	for _, g := range graphs {
		gd = append(gd, graphData{template.HTML(g.SVG)})
	}
	tmpl["Graphs"] = gd
	serveHTML(w, r, "admin_stats", tmpl)
}

// Server a user's file from database
func userFile(w http.ResponseWriter, r *http.Request) {
	var userName string

	custom := domains[r.Host]
	if custom != "" {
		userName = custom
	} else {
		userName = cleanPath(strings.Split(r.Host, ".")[0])[1:] // Clean probably unnecessary
	}
	unescaped, err := url.QueryUnescape(r.URL.Path)
	if err != nil {
		serverError(w, r, err)
		return
	}
	// Preserve trailing slash for directory detection
	hasTrailingSlash := strings.HasSuffix(unescaped, "/")
	p := cleanPath(unescaped)
	if hasTrailingSlash && p != "/" {
		p = p + "/"
	}

	// Handle special redirects
	if strings.HasSuffix(p, "index.gmi") {
		http.Redirect(w, r, path.Dir(p), http.StatusMovedPermanently)
		return
	}

	if strings.HasPrefix(p, "/"+HiddenFolder) {
		forbiddenError(w, r)
		return
	}

	// Handle special gemlog atom feed
	if r.URL.Path == "/gemlog/atom.xml" {
		if !fileExistsInDB(userName, strings.TrimPrefix(p, "/")) {
			w.Header().Set("Content-Type", "application/atom+xml")
			feed := generateFeedFromUser(userName)
			atomString := feed.toAtomFeed()
			io.Copy(w, strings.NewReader(atomString))
			return
		}
	}

	var geminiContent string
	var modTime time.Time

	// First try to get the requested file
	fileName := strings.TrimPrefix(p, "/")
	if fileName == "" {
		fileName = "index.gmi"
	}

	fileContent, fileModTime, err := serveFileFromDB(userName, fileName)

	var indexFile string
	// If file doesn't exist, try special cases
	if err != nil {
		// Try index.gmi for directory requests
		if p == "/" || strings.HasSuffix(p, "/") {
			dirPath := strings.TrimPrefix(strings.TrimSuffix(p, "/"), "/")
			if dirPath == "" {
				indexFile = "index.gmi"
			} else {
				indexFile = dirPath + "/index.gmi"
			}
			fileContent, fileModTime, err = serveFileFromDB(userName, indexFile)

			// If no index.gmi, generate directory listing
			if err != nil {
				geminiContent = generateDirectoryPage(userName, dirPath)
				if geminiContent != "" {
					modTime = time.Now()
					err = nil // Clear error since we have content
				}
			} else {
				modTime = fileModTime
			}
		}

		// If still no file found, try special pages
		if err != nil {
			if p == "/gemlog" {
				geminiContent = generateGemfeedPage(userName)
				if geminiContent == "" {
					errorPage(w, r, http.StatusNotFound, "")
					return
				}
				modTime = time.Now()
			} else {
				errorPage(w, r, http.StatusNotFound, "")
				return
			}
		}
	} else {
		modTime = fileModTime
	}

	// Content negotiation
	_, raw := r.URL.Query()["raw"]
	acceptsGemini := strings.Contains(r.Header.Get("Accept"), "text/gemini")

	if !raw && !acceptsGemini && (isGemini(fileName) || geminiContent != "" || indexFile != "") {
		var htmlDoc string
		if geminiContent == "" {
			reader := gmi2html.NewReader(strings.NewReader(string(fileContent)))
			reader.InlineImages = true
			htmlDoc = reader.HTMLString()
		} else {
			reader := gmi2html.NewReader(strings.NewReader(geminiContent))
			reader.InlineImages = true
			htmlDoc = reader.HTMLString()
		}
		hostname := strings.Split(r.Host, ":")[0]
		uri := url.URL{
			Scheme: "gemini",
			Host:   hostname,
			Path:   p,
		}
		data := struct {
			SiteBody  template.HTML
			PageTitle string
			URI       *url.URL
			GeminiURI *url.URL
			Config    Config
		}{template.HTML(htmlDoc), userName + p, &uri, &uri, c}
		buff := bytes.NewBuffer([]byte{})
		err = t.ExecuteTemplate(buff, "user_page.html", data)
		if err != nil {
			serverError(w, r, err)
			return
		}
		breader := bytes.NewReader(buff.Bytes())
		http.ServeContent(w, r, "", modTime, breader)
	} else {
		// Serve the raw file content
		if geminiContent != "" {
			fileContent = []byte(geminiContent)
		}
		breader := bytes.NewReader(fileContent)
		http.ServeContent(w, r, fileName, modTime, breader)
	}
}

func deleteAccountHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if r.Method == "POST" {
		r.ParseForm()
		validate := r.Form.Get("validate-delete")
		if validate == user.Username {
			err := deleteUser(user.Username)
			if err != nil {
				serverError(w, r, err)
				return
			}
			logoutHandler(w, r)
		} else {
			http.Redirect(w, r, "/me", http.StatusSeeOther)
		}
	}
}

func resetPasswordHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	tmpl := make(map[string]any)
	if r.Method == "GET" {
		serveHTML(w, r, "reset_pass", tmpl)
		return
	} else if r.Method == "POST" {
		r.ParseForm()
		enteredCurrPass := r.Form.Get("password")
		password1 := r.Form.Get("new_password1")
		password2 := r.Form.Get("new_password2")
		if password1 != password2 {
			tmpl["Error"] = "New passwords do not match"
		} else if len(password1) < 6 {
			tmpl["Error"] = "Password is too short"
		} else {
			err := checkAuth(user.Username, enteredCurrPass)
			if err == nil {
				hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password1), 8)
				if err != nil {
					serverError(w, r, err)
					return
				}
				_, err = DB.Exec("update user set password_hash = ? where username = ?", hashedPassword, user.Username)
				if err != nil {
					serverError(w, r, err)
					return
				}
				log.Printf("User %s reset password", user.Username)
				http.Redirect(w, r, "/me", http.StatusSeeOther)
				return
			} else {
				tmpl["Error"] = "That's not your current password"
			}
		}
		serveHTML(w, r, "reset_pass", tmpl)
	}
}

func searchHandler(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if query == "" {
		errorPage(w, r, http.StatusBadRequest, "Search query cannot be empty")
		return
	}

	// Search for files containing the query text
	searchResults, err := searchFiles(query)
	if err != nil {
		serverError(w, r, err)
		return
	}

	tmpl := make(map[string]any)
	tmpl["Query"] = query
	tmpl["Results"] = searchResults
	serveHTML(w, r, "search", tmpl)
}

func aboutHandler(w http.ResponseWriter, r *http.Request) {
	tmpl := make(map[string]any)
	tmpl["StartTime"] = StartTime
	var c int
	row := DB.QueryRow("SELECT count(1) FROM user where active is true")
	err := row.Scan(&c)
	if err != nil {
		serverError(w, r, err)
		return
	}
	tmpl["UserCount"] = c
	serveHTML(w, r, "about", tmpl)
}

func adminUserHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if r.Method == "POST" {
		if !user.Admin {
			forbiddenError(w, r)
			return
		}
		components := strings.Split(r.URL.Path, "/")
		if len(components) < 5 {
			errorPage(w, r, http.StatusBadRequest, "Invalid Action")
			return
		}
		userName := components[3]
		action := components[4]
		var err error
		if action == "activate" {
			err = activateUser(userName)
		} else if action == "delete" {
			err = deleteUser(userName)
		} else if action == "reset-password" {
			newpass := randStringRunes(10)
			hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newpass), 8)
			if err != nil {
				serverError(w, r, err)
				return
			}
			_, err = DB.Exec("update user set password_hash = ? where username = ?", hashedPassword, userName)
			if err != nil {
				serverError(w, r, err)
				return
			}
			session, _ := SessionStore.Get(r, "cookie-session")
			session.AddFlash("New password for " + userName + ": " + newpass)
			session.Save(r, w)
			http.Redirect(w, r, "/admin", http.StatusSeeOther)
			return
		}
		if err != nil {
			serverError(w, r, err)
			return
		}
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	}
}

func checkDomainHandler(w http.ResponseWriter, r *http.Request) {
	domain := r.URL.Query().Get("domain")
	if domain != "" && domains[domain] != "" {
		w.Write([]byte(domain))
		return
	}
	errorPage(w, r, http.StatusNotFound, "")
}

type keytype struct{}

var authkey keytype

func UserChecker(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, _ := SessionStore.Get(r, "cookie-session")
		id, _ := session.Values["uid"].(int)
		user, err := getUserByID(id)
		if err != nil {
		}
		ctx := context.WithValue(r.Context(), authkey, user)
		r = r.WithContext(ctx)
		handler.ServeHTTP(w, r)
	})
}

func LoginRequired(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := getAuthUser(r)
		if u == nil || !u.Active {
			forbiddenError(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	})
}

func getAuthUser(r *http.Request) *User {
	user, _ := r.Context().Value(authkey).(*User)
	return user
}

func runHTTPServer() {
	log.Printf("Running http server with hostname %s on port %d.", c.Host, c.HttpPort)
	logger := httplog.NewLogger("fishbb", httplog.Options{
		LogLevel:        slog.LevelDebug,
		Concise:         true,
		RequestHeaders:  false,
		ResponseHeaders: false,
	})
	t = loadTemplates()

	_rrd := rrdmetrics.NewCollector("metrics.rrd")
	r := chi.NewRouter()
	r.Use(_rrd.HTTPMetric("total"))
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(httplog.RequestLogger(logger))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Security-Policy", "default-src 'self' "+c.Host+" *."+c.Host+"; script-src 'self' 'unsafe-inline'; img-src *; style-src 'self' "+c.Host+" *."+c.Host)
			next.ServeHTTP(w, r)
		})
	})

	base := chi.NewRouter()
	rrd := _rrd.NewChiCollector(base)
	base.Use(rrd.RouteMetrics())
	base.Use(UserChecker)
	base.HandleFunc("/", rootHandler)
	// TODO make this just work
	base.HandleFunc("/style.css", staticHandler)
	base.HandleFunc("/favicon.ico", staticHandler)
	base.HandleFunc("/robots.txt", staticHandler)
	base.HandleFunc("/about", aboutHandler)
	base.Group(func(r chi.Router) {
		r.Use(LoginRequired)
		r.HandleFunc("/my_site", mySiteHandler)
		r.HandleFunc("/me", myAccountHandler)
		r.HandleFunc("/my_site/flounder-archive.zip", archiveHandler)
		r.HandleFunc("/admin", adminHandler)
		r.HandleFunc("/admin/stats", adminStatsHandler)
		r.HandleFunc("/edit/*", editFileHandler)
		// TODO split out -- requires flash
		// base.HandleFunc("/save-file", saveFileHandler)
		r.HandleFunc("/upload", uploadFilesHandler)
		r.HandleFunc("/delete/*", deleteFileHandler)
		r.HandleFunc("/delete-account", deleteAccountHandler)
		r.HandleFunc("/reset-password", resetPasswordHandler)
		// admin commands
		r.HandleFunc("/admin/user/*", adminUserHandler)
		r.HandleFunc("/admin/invites/create", adminInviteHandler)
		r.HandleFunc("/me/generate-invite", userGenerateInviteHandler)
	})

	base.HandleFunc("/logout", logoutHandler)
	base.HandleFunc("/search", searchHandler)
	base.HandleFunc("/allusers", allUsersHandler)
	base.HandleFunc("/updates/{username}", updatesHandler)
	base.HandleFunc("/updates/{username}/*", updatesHandler)
	base.Handle("/login", limit(http.HandlerFunc(loginHandler)))
	base.Handle("/register", limit(http.HandlerFunc(registerHandler)))

	// Used by Caddy
	base.HandleFunc("/check-domain", checkDomainHandler)

	// 404 fallback for unmatched routes
	base.NotFound(func(w http.ResponseWriter, r *http.Request) {
		errorPage(w, r, http.StatusNotFound, "")
	})

	sub := chi.NewRouter()
	sub.Use(_rrd.HTTPMetric("subdomain"))
	sub.HandleFunc("/*", userFile)

	hr := hostrouter.New()
	hr.Map(c.Host, base)
	hr.Map("*", sub)
	err := rrd.Run()
	if err != nil {
		log.Fatal(err)
	}
	serverStats = stats.New("metrics.rrd")
	serverStats.Run()
	// TODO figure out why it doesnt interact with hostrouter
	r.Mount("/", hr)
	srv := &http.Server{
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
		Addr:         fmt.Sprintf(":%d", c.HttpPort),
		Handler:      r,
	}
	log.Fatal(srv.ListenAndServe())
}
