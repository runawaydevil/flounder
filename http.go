package main

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"io/ioutil"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	gmi "git.sr.ht/~adnano/go-gemini"
	feeds "git.sr.ht/~aw/gorilla-feeds"
	"github.com/gorilla/handlers"
	"github.com/gorilla/sessions"
	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/bcrypt"
)

var t *template.Template
var SessionStore *sessions.CookieStore

func renderDefaultError(w http.ResponseWriter, statusCode int) {
	errorMsg := http.StatusText(statusCode)
	renderError(w, errorMsg, statusCode)
}

func serverError(w http.ResponseWriter, err error) {
	log.Print(err)
	renderDefaultError(w, 500)
}

func renderError(w http.ResponseWriter, errorMsg string, statusCode int) {
	data := struct {
		StatusCode int
		ErrorMsg   string
		Config     Config
	}{statusCode, errorMsg, c}
	w.WriteHeader(statusCode)
	err := t.ExecuteTemplate(w, "error.html", data)
	if err != nil { // Shouldn't happen probably
		http.Error(w, errorMsg, statusCode)
	}
}

func allUsersHandler(w http.ResponseWriter, r *http.Request) {
	allUsers, err := getActiveUserNames(true)
	if err != nil {
		serverError(w, err)
		return
	} else {
		w.Write([]byte(strings.Join(allUsers, "\n")))
	}
}

func rootHandler(w http.ResponseWriter, r *http.Request) {
	// serve everything inside static directory
	if r.URL.Path != "/" {
		fileName := path.Join(c.TemplatesDirectory, "static", cleanPath(r.URL.Path))
		_, err := os.Stat(fileName)
		if err != nil {
			renderDefaultError(w, http.StatusNotFound)
			return
		}
		http.ServeFile(w, r, fileName) // TODO better error handling
		return
	}

	user := getAuthUser(r)
	indexFiles, err := getUpdatedFiles(user.IsAdmin, "")
	if err != nil {
		serverError(w, err)
		return
	}
	allUsers, err := getActiveUserNames(false)
	if err != nil {
		serverError(w, err)
		return
	}
	data := struct {
		Config   Config
		AuthUser AuthUser
		Files    []*File
		Users    []string
		IsZoe    bool	
	}{c, user, indexFiles, allUsers, user.Username == "zoe"}
	err = t.ExecuteTemplate(w, "index.html", data)
	if err != nil {
		serverError(w, err)
		return
	}
}

func updatesHandler(w http.ResponseWriter, r *http.Request) {
	// user
	authUser := getAuthUser(r)
	var username string
	if strings.HasSuffix(r.URL.Path, "atom.xml") {
		username = cleanPath(r.URL.Path[len("/updates/") : len(r.URL.Path)-len("atom.xml")])[1:]
		w.Header().Set("Content-Type", "application/atom+xml")
		// build atom feed
		files, err := getUpdatedFiles(authUser.IsAdmin, username)
		if err != nil {
			serverError(w, err)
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
		res, err := feed.ToAtom()
		if err != nil {
			serverError(w, err)
			return
		}
		io.Copy(w, strings.NewReader(res))
		return
	} else {
		username = cleanPath(r.URL.Path[len("/updates/"):])[1:]
	}
	files, err := getUpdatedFiles(authUser.IsAdmin, username)
	if err != nil {
		serverError(w, err)
		return
	}
	data := struct {
		Config   Config
		AuthUser AuthUser
		User     string
		Files    []*File
	}{c, authUser, username, files}
	err = t.ExecuteTemplate(w, "updates.html", data)
	if err != nil {
		serverError(w, err)
		return
	}
}

func editFileHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.LoggedIn {
		renderDefaultError(w, http.StatusForbidden)
		return
	}
	fileName := cleanPath(r.URL.Path[len("/edit/"):])
	filePath := path.Join(c.FilesDirectory, user.Username, fileName)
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
			log.Println(err)
			renderError(w, err.Error(), http.StatusBadRequest)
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
			log.Println(err)
			renderError(w, err.Error(), http.StatusBadRequest)
			return
		}
		if isText { // Cant edit binary files here
			err = ioutil.WriteFile(filePath, fileBytes, 0644)
			if err != nil {
				log.Println(err)
				renderError(w, err.Error(), http.StatusBadRequest)
			}
		}
		if newName != fileName {
			newPath := path.Join(c.FilesDirectory, user.Username, newName)
			os.MkdirAll(path.Dir(newPath), os.ModePerm)
			os.Rename(filePath, newPath)
			fileName = newName
			filePath = newPath
			alert += " and renamed"
		}
	}

	err := checkIfValidFile(user.Username, filePath, nil)
	if err != nil {
		log.Println(err)
		renderError(w, err.Error(), http.StatusBadRequest)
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
		serverError(w, err)
		return
	}
	data := struct {
		FileName string
		FileText string
		Config   Config
		AuthUser AuthUser
		Host     string
		IsText   bool
		IsGemini bool
		IsGemlog bool
		Alert    string
		Warnings []string
	}{fileName[1:], // remove starting slash
		string(fileBytes), c, user, c.Host, isText, isGemini(fileName), strings.HasPrefix(fileName, "gemlog"), alert, warnings}
	err = t.ExecuteTemplate(w, "edit_file.html", data)
	if err != nil {
		serverError(w, err)
		return
	}
}

func uploadFilesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		user := getAuthUser(r)
		if !user.LoggedIn {
			renderDefaultError(w, http.StatusForbidden)
			return
		}
		r.ParseMultipartForm(10 << 6) // why does this not work
		file, fileHeader, err := r.FormFile("file")
		if err != nil {
			log.Println(err)
			renderError(w, "No file selected. Please go back and select a file.", http.StatusBadRequest)
			return
		}
		fileName := cleanPath(fileHeader.Filename)
		defer file.Close()
		dest, _ := ioutil.ReadAll(file)
		err = checkIfValidFile(user.Username, fileName, dest)
		if err != nil {
			log.Println(err)
			renderError(w, err.Error(), http.StatusBadRequest)
			return
		}
		destPath := path.Join(c.FilesDirectory, user.Username, fileName)

		f, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE, 0644)
		if err != nil {
			serverError(w, err)
			return
		}
		defer f.Close()
		io.Copy(f, bytes.NewReader(dest))
	}
	http.Redirect(w, r, "/my_site", http.StatusSeeOther)
}

type AuthUser struct {
	LoggedIn          bool
	Username          string
	IsAdmin           bool
	ImpersonatingUser string // used if impersonating
}

func getAuthUser(r *http.Request) AuthUser {
	session, _ := SessionStore.Get(r, "cookie-session")
	user, ok := session.Values["auth_user"].(string)
	impers, _ := session.Values["impersonating_user"].(string)
	isAdmin, _ := session.Values["admin"].(bool)
	return AuthUser{
		LoggedIn:          ok,
		Username:          user,
		IsAdmin:           isAdmin,
		ImpersonatingUser: impers,
	}
}

func mySiteHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.LoggedIn {
		renderDefaultError(w, http.StatusForbidden)
		return
	}
	// check auth
	userFolder := getUserDirectory(user.Username)
	files, _ := getMyFilesRecursive(userFolder, user.Username)
	currentDate := time.Now().Format("2006-01-02")
	data := struct {
		Config      Config
		Files       []File
		AuthUser    AuthUser
		CurrentDate string
	}{c, files, user, currentDate}
	_ = t.ExecuteTemplate(w, "my_site.html", data)
}

func myAccountHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	authUser := user.Username
	if !user.LoggedIn {
		renderDefaultError(w, http.StatusForbidden)
		return
	}
	me, _ := getUserByName(user.Username)
	type pageData struct {
		Config   Config
		AuthUser AuthUser
		MyUser   *User
		Errors   []string
	}
	data := pageData{c, user, me, nil}

	if r.Method == "GET" {
		err := t.ExecuteTemplate(w, "me.html", data)
		if err != nil {
			serverError(w, err)
			return
		}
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
			} else {
				session, _ := SessionStore.Get(r, "cookie-session")
				session.Values["auth_user"] = newUsername
				session.Save(r, w)
			}
		}
		// reset auth
		user = getAuthUser(r)
		data.Errors = errors
		data.AuthUser = user
		data.MyUser.Email = newEmail
		data.MyUser.Domain = newDomain
		_ = t.ExecuteTemplate(w, "me.html", data)
	}
}

func archiveHandler(w http.ResponseWriter, r *http.Request) {
	authUser := getAuthUser(r)
	if !authUser.LoggedIn {
		renderDefaultError(w, http.StatusForbidden)
		return
	}
	if r.Method == "GET" {
		userFolder := getUserDirectory(authUser.Username)
		err := zipit(userFolder, w)
		if err != nil {
			serverError(w, err)
			return
		}

	}
}
func loginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		// show page
		data := struct {
			Error  string
			Config Config
		}{"", c}
		err := t.ExecuteTemplate(w, "login.html", data)
		if err != nil {
			serverError(w, err)
			return
		}
	} else if r.Method == "POST" {
		r.ParseForm()
		name := strings.ToLower(r.Form.Get("username"))
		password := r.Form.Get("password")
		username, isAdmin, err := checkLogin(name, password)
		if err == nil {
			log.Println("logged in")
			session, _ := SessionStore.Get(r, "cookie-session")
			session.Values["auth_user"] = username
			session.Values["admin"] = isAdmin
			session.Save(r, w)
			http.Redirect(w, r, "/my_site", http.StatusSeeOther)
			return
		} else {
			data := struct {
				Error  string
				Config Config
			}{err.Error(), c}
			w.WriteHeader(401)
			err := t.ExecuteTemplate(w, "login.html", data)
			if err != nil {
				serverError(w, err)
				return
			}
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
	if r.Method == "GET" {
		data := struct {
			Errors []string
			Config Config
		}{nil, c}
		err := t.ExecuteTemplate(w, "register.html", data)
		if err != nil {
			serverError(w, err)
			return
		}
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
		_, err = os.Stat(getUserDirectory(username))
		if !os.IsNotExist(err) {
			// Don't allow user to create account if folder dne
			errors = append(errors, "Invalid username")
		}
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), 8) // TODO handle error
		if err != nil {
			serverError(w, err)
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
			data := struct {
				Config Config
				Errors []string
			}{c, errors}
			w.WriteHeader(400)
			t.ExecuteTemplate(w, "register.html", data)
		} else {
			data := struct {
				Config  Config
				Message string
				Title   string
			}{c, "Registration complete! The server admin will approve your request before you can log in.", "Registration Complete"}
			t.ExecuteTemplate(w, "message.html", data)
		}
	}
}

func deleteFileHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.LoggedIn {
		renderDefaultError(w, http.StatusForbidden)
		return
	}
	filePath := safeGetFilePath(user.Username, r.URL.Path[len("/delete/"):])
	if r.Method == "POST" {
		os.Remove(filePath) // TODO handle error
	}
	http.Redirect(w, r, "/my_site", http.StatusSeeOther)
}

func adminHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if !user.IsAdmin {
		renderDefaultError(w, http.StatusForbidden)
		return
	}
	allUsers, err := getUsers()
	if err != nil {
		log.Println(err)
		renderDefaultError(w, http.StatusInternalServerError)
		return
	}
	data := struct {
		Users    []User
		AuthUser AuthUser
		Config   Config
	}{allUsers, user, c}
	err = t.ExecuteTemplate(w, "admin.html", data)
	if err != nil {
		serverError(w, err)
		return
	}
}

// Server a user's file
// TODO replace with gemini proxy
// Here be dragons
func userFile(w http.ResponseWriter, r *http.Request) {
	var userName string
	// stop annoying bots
	count := strings.Count(r.Host, ".")
	if count > 2 {
		http.Error(w, "", 000)
		return 
	}
	custom := domains[r.Host]
	if custom != "" {
		userName = custom
	} else {
		userName = cleanPath(strings.Split(r.Host, ".")[0])[1:] // Clean probably unnecessary
	}
	unescaped, err := url.QueryUnescape(r.URL.Path)
	if err != nil {
		serverError(w, err)
		return
	}
	p := cleanPath(unescaped)
	fmt.Println(p)
	var isDir bool
	fullPath := path.Join(c.FilesDirectory, userName, p) // TODO rename filepath
	stat, err := os.Stat(fullPath)
	if stat != nil {
		isDir = stat.IsDir()
	}
	if strings.HasSuffix(p, "index.gmi") {
		http.Redirect(w, r, path.Dir(p), http.StatusMovedPermanently)
		return
	}

	if strings.HasPrefix(p, "/"+HiddenFolder) {
		renderDefaultError(w, http.StatusForbidden)
		return
	}
	if r.URL.Path == "/gemlog/atom.xml" && os.IsNotExist(err) {
		w.Header().Set("Content-Type", "application/atom+xml")
		// TODO set always somehow
		feed := generateFeedFromUser(userName)
		atomString := feed.toAtomFeed()
		io.Copy(w, strings.NewReader(atomString))
		return
	}

	var geminiContent string
	fullStat, err := os.Stat(path.Join(fullPath, "index.gmi"))
	if isDir {
		// redirect slash
		if !strings.HasSuffix(r.URL.Path, "/") {
			http.Redirect(w, r, p+"/", http.StatusSeeOther)
		}
		if os.IsNotExist(err) {
			if p == "/gemlog" {
				geminiContent = generateGemfeedPage(userName)
			} else {
				geminiContent = generateFolderPage(fullPath)
			}
		} else {
			fullPath = path.Join(fullPath, "index.gmi")
		}
		if fullStat != nil {
			stat = fullStat // wonky
		}
	}
	if geminiContent == "" && os.IsNotExist(err) {
		renderDefaultError(w, http.StatusNotFound)
		return
	}
	// Dumb content negotiation
	_, raw := r.URL.Query()["raw"]
	acceptsGemini := strings.Contains(r.Header.Get("Accept"), "text/gemini")
	if !raw && !acceptsGemini && (isGemini(fullPath) || geminiContent != "") {
		var htmlDoc ConvertedGmiDoc
		if geminiContent == "" {
			file, _ := os.Open(fullPath)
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
		data := struct {
			SiteBody  template.HTML
			PageTitle string
			URI       *url.URL
			GeminiURI *url.URL
			Config    Config
		}{template.HTML(htmlDoc.Content), htmlDoc.Title, &uri, &uri, c}
		buff := bytes.NewBuffer([]byte{})
		err = t.ExecuteTemplate(buff, "user_page.html", data)
		if err != nil {
			serverError(w, err)
			return
		}
		breader := bytes.NewReader(buff.Bytes())
		http.ServeContent(w, r, "", stat.ModTime(), breader)
	} else {
		http.ServeFile(w, r, fullPath)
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
				log.Println(err)
				renderDefaultError(w, http.StatusInternalServerError)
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
	data := struct {
		Config   Config
		AuthUser AuthUser
		Error    string
	}{c, user, ""}
	if r.Method == "GET" {
		err := t.ExecuteTemplate(w, "reset_pass.html", data)
		if err != nil {
			serverError(w, err)
			return
		}
	} else if r.Method == "POST" {
		r.ParseForm()
		enteredCurrPass := r.Form.Get("password")
		password1 := r.Form.Get("new_password1")
		password2 := r.Form.Get("new_password2")
		if password1 != password2 {
			data.Error = "New passwords do not match"
		} else if len(password1) < 6 {
			data.Error = "Password is too short"
		} else {
			err := checkAuth(user.Username, enteredCurrPass)
			if err == nil {
				hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password1), 8)
				if err != nil {
					serverError(w, err)
					return
				}
				_, err = DB.Exec("update user set password_hash = ? where username = ?", hashedPassword, user.Username)
				if err != nil {
					serverError(w, err)
					return
				}
				log.Printf("User %s reset password", user.Username)
				http.Redirect(w, r, "/me", http.StatusSeeOther)
				return
			} else {
				data.Error = "That's not your current password"
			}
		}
		err := t.ExecuteTemplate(w, "reset_pass.html", data)
		if err != nil {
			serverError(w, err)
			return
		}
	}
}

// unused atm
func proxyFinger(w http.ResponseWriter, r *http.Request) {
	// Create connection
	var output string
	var errStr string
	if r.Method == "POST" {
		r.ParseForm()
		query := r.Form.Get("query")
		args := strings.Split(query, "@")
		if len(args) != 2 {
			errStr = "Not enough args"
			goto render
		}
		// get data
		conn, err := net.DialTimeout("tcp", args[1]+":79", time.Second*60)
		if err != nil {
			errStr = "Error calling service"
			goto render
		}
		data := make([]byte, 16000) // 16kb
		defer conn.Close()
		conn.Write([]byte(args[0] + "\r\n"))
		_, err = conn.Read(data)
		if err != nil {
			errStr = "Error calling service"
			goto render
		}
		data = bytes.Trim(data, "\x00")
		output = string(data)
	}
render:
	if errStr != "" {
		w.WriteHeader(500) // lazy
	}
	d := struct {
		Output string
		Error  string
	}{output, errStr}
	t.ExecuteTemplate(w, "fingerproxy.html", d)
}

func adminUserHandler(w http.ResponseWriter, r *http.Request) {
	user := getAuthUser(r)
	if r.Method == "POST" {
		if !user.IsAdmin {
			renderDefaultError(w, http.StatusForbidden)
			return
		}
		components := strings.Split(r.URL.Path, "/")
		if len(components) < 5 {
			renderError(w, "Invalid action", http.StatusBadRequest)
			return
		}
		userName := components[3]
		action := components[4]
		var err error
		if action == "activate" {
			err = activateUser(userName)
		} else if action == "impersonate" {
			if user.ImpersonatingUser != "" {
				// Don't allow nested impersonation
				renderError(w, "Cannot nest impersonation, log out from impersonated user first.", 400)
				return
			}
			session, _ := SessionStore.Get(r, "cookie-session")
			session.Values["auth_user"] = userName
			session.Values["impersonating_user"] = user.Username
			session.Save(r, w)
			log.Printf("User %s impersonated %s", user.Username, userName)
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		if err != nil {
			log.Println(err)
			renderDefaultError(w, http.StatusInternalServerError)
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
	if domain == c.Host || strings.HasSuffix(domain, "."+c.Host) {
		w.Write([]byte(domain))
	}
	http.Error(w, "Not Found", 404)
}

func proxyGemini(w http.ResponseWriter, r *http.Request) {
	errorMsg := "proxy.flounder.online has been deprecated. Consider using another gemini proxy"
	renderError(w, errorMsg, 410)
}

func runHTTPServer() {
	log.Printf("Running http server with hostname %s on port %d.", c.Host, c.HttpPort)
	var err error
	t = template.New("main").Funcs(template.FuncMap{
		"unixTime": time.Unix,
		"parent":   path.Dir, "hasSuffix": strings.HasSuffix,
		"safeGeminiURL": func(u string) template.URL {
			if strings.HasPrefix(u, "gemini://") {
				return template.URL(u)
			}
			return ""
		}})
	t, err = t.ParseGlob(path.Join(c.TemplatesDirectory, "*.html"))
	if err != nil {
		log.Fatal(err)
	}
	serveMux := http.NewServeMux()

	s := strings.SplitN(c.Host, ":", 2)
	hostname := s[0]

	serveMux.HandleFunc(hostname+"/", rootHandler)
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

	wrapped := handlers.CustomLoggingHandler(log.Writer(), serveMux, logFormatter)

	// Deprecated
	serveMux.HandleFunc("proxy."+hostname+"/", proxyGemini)

	serveMux.HandleFunc("/", userFile)

	srv := &http.Server{
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
		Addr:         fmt.Sprintf(":%d", c.HttpPort),
		Handler:      wrapped,
	}
	log.Fatal(srv.ListenAndServe())
}
