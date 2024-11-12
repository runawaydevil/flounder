package main

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/ioutil"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	gmi "git.sr.ht/~adnano/go-gemini"
	feeds "git.sr.ht/~aw/gorilla-feeds"
	"github.com/go-chi/httplog/v2"
	"github.com/gorilla/sessions"
	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/bcrypt"
)

var t *template.Template
var SessionStore *sessions.CookieStore

func serverError(w http.ResponseWriter, r *http.Request, err error) {
	l := httplog.LogEntry(r.Context())
	*l = *l.With(httplog.ErrAttr(err))
	errorPage(w, r, http.StatusInternalServerError, "")
}

func errorPage(w http.ResponseWriter, r *http.Request, code int, message string) {
	tmpl := make(map[string]any)
	w.WriteHeader(code)
	tmpl["Error"] = strconv.Itoa(code) + " " + http.StatusText(code) + " " + message
	serveHTML(w, r, "error", tmpl)
}

func tooManyRequests(w http.ResponseWriter, r *http.Request) {
	errorPage(w, r, http.StatusTooManyRequests, "Slow down!")
}

func notFound(w http.ResponseWriter, r *http.Request) {
	errorPage(w, r, http.StatusNotFound, "")
}

func unauthorized(w http.ResponseWriter, r *http.Request) {
	errorPage(w, r, http.StatusUnauthorized, "You are not authorized to perform this action, sorry!")
}

func serveHTML(w http.ResponseWriter, r *http.Request, name string, info map[string]any) {
	l := httplog.LogEntry(r.Context())
	info["Config"] = config
	info["Version"] = SoftwareVersion
	info["CurrentDate"] = time.Now().Format("2006-01-02")
	// info["CSRFToken"] = GetCSRF(r) TODO
	var title = "flounder"
	if info["Subtitle"] != nil {
		title = info["Subtitle"].(string) + " - " + title
	} else if name != "index" {
		title = name + " - " + title
	}
	info["Title"] = title
	info["Host"] = Host
	err := views.ExecuteTemplate(w, name+".html", info)
	if err != nil {
		*l = *l.With(httplog.ErrAttr(err))
		w.Write([]byte("<h1>TEMPLATE ERROR</h1>"))
	}
}

func serveAsset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "max-age=604800")
	http.ServeFileFS(w, r, viewBundle, "views"+r.URL.Path)
}

func allUsersHandler(w http.ResponseWriter, r *http.Request) {
	allUsers, err := getActiveUserNames(true)
	if err != nil {
		serverError(w, r, err)
		return
	} else {
		w.Write([]byte(strings.Join(allUsers, "\n")))
	}
}

func rootHandler(w http.ResponseWriter, r *http.Request) {
	// serve everything inside static directory
	if r.URL.Path != "/" {
	}

	user := getAuthUser(r)
	indexFiles, err := getRecentFiles(user.IsAdmin)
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
	if strings.HasSuffix(r.URL.Path, "atom.xml") {
		username = cleanPath(r.URL.Path[len("/updates/") : len(r.URL.Path)-len("atom.xml")])[1:]
		w.Header().Set("Content-Type", "application/atom+xml")
		// build atom feed
		files, err := getUserRecentFiles(username, authUser.IsAdmin)
		if err != nil {
			serverError(w, r, err)
			return
		}
		baseURL := "//" + username + "." + Host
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
		res, err := feed.ToAtom()
		if err != nil {
			serverError(w, r, err)
			return
		}
		io.Copy(w, strings.NewReader(res))
		return
	} else {
		username = cleanPath(r.URL.Path[len("/updates/"):])[1:]
	}
	files, err := getUserRecentFiles(username, authUser.IsAdmin)
	if err != nil {
		serverError(w, r, err)
		return
	}
	tmpl := make(map[string]any)
	tmpl["Files"] = files
	serveHTML(w, r, "updates", tmpl)
}

func editFileHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.LoggedIn {
		unauthorized(w, r)
		return
	}
	fileName := cleanPath(r.URL.Path[len("/edit/"):])
	filePath := path.Join(user.Username, fileName)
	isText := isTextFile(filePath)
	alert := ""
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
		err := checkIfValidFile(user.Username, filePath, fileBytes)
		if err != nil {
			errorPage(w, r, http.StatusBadRequest, err.Error())
			return
		}
		sfl := getSchemedFlounderLinkLines(strings.NewReader(fileText))
		if len(sfl) > 0 {
			warnings = append(warnings, "Warning! Some of your links to pages use schemas. This means that they may break when viewed in Gemini or over HTTPS. Plase remove gemini: or https: from the start of these links:\n")
			for _, l := range sfl {
				warnings = append(warnings, l)
			}
		}
		// create directories if dne
		os.MkdirAll(path.Dir(filePath), os.ModePerm)
		newName := cleanPath(r.Form.Get("rename"))
		err = checkIfValidFile(user.Username, newName, fileBytes)
		if err != nil {
			errorPage(w, r, http.StatusBadRequest, err.Error())
			return
		}
		if isText { // Cant edit binary files here
			err = ioutil.WriteFile(filePath, fileBytes, 0644)
			if err != nil {
				errorPage(w, r, http.StatusBadRequest, err.Error())
			}
		}
		if newName != fileName {
			newPath := path.Join(user.Username, newName)
			fileName = newName
			filePath = newPath
			alert += " and renamed"
		}
	}

	err := checkIfValidFile(user.Username, filePath, nil)
	if err != nil {
		errorPage(w, r, http.StatusBadRequest, err.Error())
		return
	}
	// Create directories if dne
	f, err := os.OpenFile(filePath, os.O_RDONLY, 0644)
	var fileBytes []byte
	if os.IsNotExist(err) || !isText {
		fileBytes = []byte{}
		err = nil
	} else {
		defer f.Close()
		fileBytes, err = ioutil.ReadAll(f)
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	tmpl := make(map[string]any)
	tmpl["FileName"] = fileName[1:] // remove starting slash
	tmpl["FileText"] = string(fileBytes)
	tmpl["IsText"] = isText
	tmpl["IsGemini"] = isGemini(fileName)
	tmpl["IsGemlog"] = strings.HasPrefix(fileName, "gemlog")
	tmpl["Alert"] = alert
	tmpl["Warnings"] = warnings
	serveHTML(w, r, "edit_file", tmpl)
}

func uploadFilesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		user := getAuthUser(r)
		if !user.LoggedIn {
			unauthorized(w, r)
			return
		}
		r.ParseMultipartForm(10 << 6) // why does this not work
		file, fileHeader, err := r.FormFile("file")
		if err != nil {
			errorPage(w, r, http.StatusBadRequest, "No file selected. Please go back and select a file.")
			return
		}
		fileName := cleanPath(fileHeader.Filename)
		defer file.Close()
		dest, _ := ioutil.ReadAll(file)
		err = checkIfValidFile(user.Username, fileName, dest)
		if err != nil {
			errorPage(w, r, http.StatusBadRequest, err.Error())
			return
		}
		destPath := fileName

		f, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE, 0644)
		if err != nil {
			serverError(w, r, err)
			return
		}
		defer f.Close()
		io.Copy(f, bytes.NewReader(dest))
	}
	http.Redirect(w, r, "/my_site", http.StatusSeeOther)
}

type AuthUser struct {
	LoggedIn          bool
	ID                int
	Username          string
	IsAdmin           bool
	ImpersonatingUser string // used if impersonating
}

func getAuthUser(r *http.Request) AuthUser {
	session, _ := SessionStore.Get(r, "cookie-session")
	user, ok := session.Values["auth_username"].(string)
	uid, _ := session.Values["auth_userid"].(int)
	impers, _ := session.Values["impersonating_user"].(string)
	isAdmin, _ := session.Values["admin"].(bool)
	return AuthUser{
		LoggedIn:          ok,
		Username:          user,
		ID:                uid,
		IsAdmin:           isAdmin,
		ImpersonatingUser: impers,
	}
}

func mySiteHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	tmpl := make(map[string]any)
	if !user.LoggedIn {
		unauthorized(w, r)
		return
	}
	files, err := getMyFiles(user.ID)
	if err != nil {
		// TODO
	}
	tmpl["Files"] = files
	serveHTML(w, r, "my_site", tmpl)
}

func myAccountHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	authUser := user.Username
	if !user.LoggedIn {
		unauthorized(w, r)
		return
	}
	me, _ := getUserByName(user.Username)
	tmpl := make(map[string]any)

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
				errors = append(errors, "Could not rename user")
			} else {
				session, _ := SessionStore.Get(r, "cookie-session")
				session.Values["auth_user"] = newUsername
				session.Save(r, w)
			}
		}
		// reset auth
		user = getAuthUser(r)
		tmpl["Errors"] = errors
		tmpl["AuthUser"] = user
		me.Email = newEmail
		me.Domain = newDomain
		tmpl["MyUser"] = me
		serveHTML(w, r, "me", tmpl)
	}
}

func archiveHandler(w http.ResponseWriter, r *http.Request) {
	authUser := getAuthUser(r)
	if !authUser.LoggedIn {
		unauthorized(w, r)
		return
	}
	var err error
	if r.Method == "GET" {
		// TODO ZIP
		if err != nil {
			serverError(w, r, err)
			return
		}

	}
}
func loginHandler(w http.ResponseWriter, r *http.Request) {
	tmpl := make(map[string]any)
	if r.Method == "GET" {
		serveHTML(w, r, "login", tmpl)
		return
	} else if r.Method == "POST" {
		r.ParseForm()
		name := strings.ToLower(r.Form.Get("username"))
		password := r.Form.Get("password")
		uid, username, isAdmin, err := checkLogin(name, password)
		if err == nil {
			session, _ := SessionStore.Get(r, "cookie-session")
			session.Values["auth_username"] = username
			session.Values["auth_userid"] = uid
			session.Values["admin"] = isAdmin
			session.Save(r, w)
			http.Redirect(w, r, "/my_site", http.StatusSeeOther)
			return
		} else {
			tmpl["Error"] = err.Error()
			w.WriteHeader(401)
			serveHTML(w, r, "login", tmpl)
			return
		}
	}
}

func logoutHandler(w http.ResponseWriter, r *http.Request) {
	session, _ := SessionStore.Get(r, "cookie-session")
	impers, ok := session.Values["impersonating_user"].(string)
	if ok {
		session.Values["auth_user"] = impers
		session.Values["impersonating_user"] = nil // TODO expire this automatically
		// session.Values["admin"] = nil // TODO fix admin
	} else {
		session.Options.MaxAge = -1
	}
	session.Save(r, w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

const ok = "-0123456789abcdefghijklmnopqrstuvwxyz"

// TODO improve this
var bannedUsernames = []string{"www", "proxy", "mtg", "lists", "grafana"}

func registerHandler(w http.ResponseWriter, r *http.Request) {
	tmpl := make(map[string]any)
	if r.Method == "GET" {
		serveHTML(w, r, "register", tmpl)
		return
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
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), 8) // TODO handle error
		if err != nil {
			serverError(w, r, err)
			return
		}
		reference := r.Form.Get("reference")
		if len(errors) == 0 {
			_, err = DB.Exec("insert into user (username, email, password_hash, reference) values ($1, $2, $3, $4)", username, email, string(hashedPassword), reference)
			if err != nil {
				errors = append(errors, "Username or email is already used")
			}
		}
		if len(errors) > 0 {
			tmpl["Errors"] = errors
			serveHTML(w, r, "register", tmpl)
		} else {
			tmpl["Message"] = "Registration complete! The server admin will approve your request before you can log in."
			tmpl["Title"] = "Registration Complete"
			serveHTML(w, r, "message", tmpl)
		}
	}
}

func deleteFileHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.LoggedIn {
		unauthorized(w, r)
		return
	}
	if r.Method == "POST" {
		err := deleteFile(user.ID, "TODO")
		if err != nil {
			// TODO
		}
	}
	http.Redirect(w, r, "/my_site", http.StatusSeeOther)
}

func adminHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.IsAdmin {
		unauthorized(w, r)
		return
	}
	allUsers, err := getUsers()
	if err != nil {
		serverError(w, r, err)
		return
	}
	var tmpl = make(map[string]any)
	tmpl["Users"] = allUsers
	serveHTML(w, r, "admin", tmpl)
}

// Server a user's file
// TODO replace with gemini proxy
// Here be dragons
func userFile(w http.ResponseWriter, r *http.Request) {
	var userName string
	// stop annoying bots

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
	p := cleanPath(unescaped)
	var isDir bool
	if strings.HasSuffix(p, "index.gmi") {
		http.Redirect(w, r, path.Dir(p), http.StatusMovedPermanently)
		return
	}

	if strings.HasPrefix(p, "/"+HiddenFolder) {
		unauthorized(w, r)
		return
	}
	if r.URL.Path == "/gemlog/atom.xml" && os.IsNotExist(err) {
		w.Header().Set("Content-Type", "application/atom+xml")
		// TODO set always somehow
		// feed, err := generateFeedFromUser(userName)
		// if err != nil {
		// serverError(err)
		// return
		// }
		// atomString := feed.toAtomFeed()
		// io.Copy(w, strings.NewReader(atomString))
		return
	}

	var geminiContent string
	if isDir {
		// redirect slash
		if !strings.HasSuffix(r.URL.Path, "/") {
			http.Redirect(w, r, p+"/", http.StatusSeeOther)
		}
		if os.IsNotExist(err) {
			if p == "/gemlog" {
				// geminiContent = generateGemfeedPage(userName)
			} else {
				// geminiContent = generateFolderPage(p)
			}
		}
	}
	if geminiContent == "" && os.IsNotExist(err) {
		notFound(w, r)
		return
	}
	// Dumb content negotiation
	_, raw := r.URL.Query()["raw"]
	acceptsGemini := strings.Contains(r.Header.Get("Accept"), "text/gemini")
	tmpl := make(map[string]any)
	if !raw && !acceptsGemini && (isGemini(p) || geminiContent != "") {
		var htmlDoc ConvertedGmiDoc
		if geminiContent == "" {
			file, _ := os.Open(p)
			parse, _ := gmi.ParseText(file)
			htmlDoc = textToHTML(nil, parse)
			defer file.Close()
		} else {
			parse, _ := gmi.ParseText(strings.NewReader(geminiContent))
			htmlDoc = textToHTML(nil, parse)
		}
		hostname := strings.Split(r.Host, ":")[0]
		uri := url.URL{
			Scheme: "gemini",
			Host:   hostname,
			Path:   p,
		}
		if htmlDoc.Title == "" {
			htmlDoc.Title = userName + p
		}
		tmpl["SiteBody"] = template.HTML(htmlDoc.Content)
		tmpl["PageTitle"] = htmlDoc.Title
		tmpl["URI"] = &uri
		tmpl["GeminiURI"] = &uri
		serveHTML(w, r, "user_page", tmpl)
	} else {
		// TODO serveContent
		http.ServeFile(w, r, p)
	}
}

func deleteAccountHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if r.Method == "POST" {
		r.ParseForm()
		validate := r.Form.Get("validate-delete")
		if validate == user.Username {
			err := deleteUser(user.ID)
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
		err := t.ExecuteTemplate(w, "reset_pass", tmpl)
		if err != nil {
			serverError(w, r, err)
			return
		}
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
		err := t.ExecuteTemplate(w, "reset_pass", tmpl)
		if err != nil {
			serverError(w, r, err)
			return
		}
	}
}

func adminUserHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if r.Method == "POST" {
		if !user.IsAdmin {
			unauthorized(w, r)
			return
		}
		components := strings.Split(r.URL.Path, "/")
		if len(components) < 5 {
			errorPage(w, r, http.StatusBadRequest, "Invalid action")
			return
		}
		userName := components[3]
		action := components[4]
		var err error
		if action == "activate" {
			err = activateUser(1) // TODO
		} else if action == "impersonate" {
			if user.ImpersonatingUser != "" {
				// Don't allow nested impersonation
				serverError(w, r, errors.New("Cannot nest impersonation, log out from impersonated user first."))
				return
			}
			session, _ := SessionStore.Get(r, "cookie-session")
			session.Values["auth_user"] = userName
			session.Values["impersonating_user"] = user.Username
			session.Save(r, w)
			log.Printf("User %s impersonated %s", user.Username, userName)
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		} else if action == "reset-password" {
			// TODO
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
	notFound(w, r)
}

func runHTTPServer() {
	log.Printf("Running http server")
	// TODO remove mux
	serveMux := http.NewServeMux()

	s := strings.SplitN(Host, ":", 2)
	hostname := s[0]

	serveMux.HandleFunc(hostname+"/", rootHandler)
	serveMux.HandleFunc(hostname+"/style.css", serveAsset)
	serveMux.HandleFunc(hostname+"/robots.txt", serveAsset)
	serveMux.HandleFunc(hostname+"/my_site", mySiteHandler)
	serveMux.HandleFunc(hostname+"/me", myAccountHandler)
	serveMux.HandleFunc(hostname+"/my_site/flounder-archive.zip", archiveHandler)
	serveMux.HandleFunc(hostname+"/admin", adminHandler)
	serveMux.HandleFunc(hostname+"/edit/", editFileHandler)
	serveMux.HandleFunc(hostname+"/updates/", updatesHandler)
	serveMux.HandleFunc(hostname+"/allusers", allUsersHandler)
	serveMux.HandleFunc(hostname+"/upload", uploadFilesHandler)
	serveMux.Handle(hostname+"/login", limit(http.HandlerFunc(loginHandler)))
	serveMux.Handle(hostname+"/register", limit(http.HandlerFunc(registerHandler)))
	serveMux.HandleFunc(hostname+"/logout", logoutHandler)
	serveMux.HandleFunc(hostname+"/delete/", deleteFileHandler)
	serveMux.HandleFunc(hostname+"/delete-account", deleteAccountHandler)
	serveMux.HandleFunc(hostname+"/reset-password", resetPasswordHandler)

	// Used by Caddy
	serveMux.HandleFunc(hostname+"/check-domain", checkDomainHandler)

	// admin commands
	serveMux.HandleFunc(hostname+"/admin/user/", adminUserHandler)

	serveMux.HandleFunc("/", userFile)

	srv := &http.Server{
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
		Addr:         fmt.Sprintf(":%d", HttpPort),
		Handler:      serveMux,
	}
	log.Fatal(srv.ListenAndServe())
}
