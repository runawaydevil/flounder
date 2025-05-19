package main

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var DB *sql.DB

func initializeDB() {
	var err error
	DB, err = sql.Open("sqlite3", c.DBFile)
	if err != nil {
		log.Fatal(err)
	}
	createTablesIfDNE()
}

// returns nil if login OK, err otherwise
// log in with email or username
func checkLogin(name string, password string) (string, bool, error) {
	row := DB.QueryRow("SELECT username, password_hash, active, admin FROM user where username = $1 OR email = $1", name)
	var db_password []byte
	var username string
	var active bool
	var isAdmin bool
	err := row.Scan(&username, &db_password, &active, &isAdmin)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return username, isAdmin, fmt.Errorf("Username or email '" + name + "' does not exist")
		} else {
			return username, isAdmin, err
		}
	}
	if db_password != nil && !active {
		return username, isAdmin, fmt.Errorf("Your account is not active yet. Pending admin approval")
	}
	if bcrypt.CompareHashAndPassword(db_password, []byte(password)) == nil {
		return username, isAdmin, nil
	} else {
		return username, isAdmin, fmt.Errorf("Invalid password")
	}
}

type File struct { // also folders
	Creator     string
	Name        string // includes folder
	UpdatedTime time.Time
	TimeAgo     string
	IsText      bool
	Children    []File
	Host        string
}

func fileFromPath(fullPath string) File {
	info, _ := os.Stat(fullPath)
	creatorFolder := getCreator(fullPath)
	updatedTime := info.ModTime()
	return File{
		Name:        getLocalPath(fullPath),
		Creator:     path.Base(creatorFolder),
		UpdatedTime: updatedTime,
		TimeAgo:     timeago(updatedTime),
		Host:        c.Host,
	}

}

type User struct {
	ID int
	Username  string
	Email     string
	Active    bool
	Admin     bool
	CreatedAt int64 // timestamp
	Reference string
	Domain    string
}

// kinda hacky
func getActiveUserNames(all bool) ([]string, error) {
	var rows *sql.Rows
	var err error
	if all {
		rows, err = DB.Query(`SELECT username from user WHERE active is true`)
	} else {
		rows, err = DB.Query(`SELECT username from user WHERE active is true order by random() limit 10`)
	}
	if err != nil {
		return nil, err
	}
	var users []string
	for rows.Next() {
		var user string
		err = rows.Scan(&user)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}

	return users, nil
}

var domains map[string]string

func refreshDomainMap() error {
	domains = make(map[string]string)
	rows, err := DB.Query(`SELECT domain, username from user WHERE domain != ""`)
	if err != nil {
		log.Println(err)
		return err
	}
	for rows.Next() {
		var domain string
		var username string
		err = rows.Scan(&domain, &username)
		if err != nil {
			return err
		}
		domains[domain] = username
	}
	return nil
}

func getUserByName(username string) (*User, error) {
	var user User
	row := DB.QueryRow(`SELECT id, username, email, active, admin, created_at, reference, domain from user WHERE username = ?`, username)
	err := row.Scan(&user.ID, &user.Username, &user.Email, &user.Active, &user.Admin, &user.CreatedAt, &user.Reference, &user.Domain)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func getUsers() ([]User, error) {
	rows, err := DB.Query(`SELECT username, email, active, admin, created_at, reference, domain from user ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	var users []User
	for rows.Next() {
		var user User
		err = rows.Scan(&user.Username, &user.Email, &user.Active, &user.Admin, &user.CreatedAt, &user.Reference, &user.Domain)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, nil
}

func checkAuth(user string, password string) error {
	var actualPass []byte
	row := DB.QueryRow("SELECT password_hash FROM user where username = ?", user)
	err := row.Scan(&actualPass)
	if err != nil {
		return err
	}
	err = bcrypt.CompareHashAndPassword(actualPass, []byte(password))
	return err
}
func activateUser(username string) error {
	// Not ideal here
	row := DB.QueryRow("SELECT email FROM user where username = ?", username)
	var email string
	err := row.Scan(&email)
	if err != nil {
		return err
	}
	_, err = DB.Exec("UPDATE user SET active = true WHERE username = ?", username)
	if err != nil {
		// TODO verify 1 row updated
		return err
	}
	baseIndex := fmt.Sprintf("# Welcome to %s!\n\n", c.SiteTitle) +
		`## About
Welcome to an ultra-lightweight platform for making and sharing small websites. You can get started by editing this page -- remove this content and replace it with whatever you like! It will be live at <your-name>.` + c.Host + ` -- You can go there right now to see what this page currently looks like. Here is a link to a page which will give you more information about using this site:
=> //admin.flounder.online

And here's a guide to the text format that this site uses to create pages. These pages are converted into HTML so they can be displayed in a web browser.
=> //admin.flounder.online/gemini_text_guide.gmi

Have fun!`
	// Redundant cleanPath call just in case.
	username = cleanPath(username)[1:]
	os.Mkdir(path.Join(c.FilesDirectory, username), os.ModePerm)
	ioutil.WriteFile(path.Join(c.FilesDirectory, username, "index.gmi"), []byte(baseIndex), 0644)
	os.Mkdir(path.Join(c.FilesDirectory, username), os.ModePerm)
	if c.SMTPUsername != "" {
		// TODO move into work queue
		SendEmail(email, fmt.Sprintf("Welcome to %s!", c.SiteTitle), fmt.Sprintf(`
Hi %s, Welcome to %s! You can now log into your account at
https://%s/login -- For more information about
using this site, check out https://admin.flounder.online/

Let me know if you have any questions, and have fun!`, username, c.SiteTitle, c.Host))
	}
	return nil
}
func renameUser(oldUsername string, newUsername string) error {
	err := isOkUsername(newUsername)
	if err != nil {
		return err
	}
	res, err := DB.Exec("UPDATE user set username = ? WHERE username = ?", newUsername, oldUsername)
	if err != nil {
		return err
	}
	rowsAffected, err := res.RowsAffected()
	if rowsAffected != 1 {
		return fmt.Errorf("No User updated %s %s", oldUsername, newUsername)
	} else if err != nil {
		return err
	}
	userFolder := path.Join(c.FilesDirectory, oldUsername)
	newUserFolder := path.Join(c.FilesDirectory, newUsername)
	err = os.Rename(userFolder, newUserFolder)
	if err != nil {
		// This would be bad. User in broken, insecure state.
		// TODO some sort of better handling?
		return err
	}
	log.Printf("Changed username from %s to %s", oldUsername, newUsername)
	return nil
}

func deleteUser(username string) error {
	_, err := DB.Exec("DELETE FROM user WHERE username = $1", username)
	if err != nil {
		return err
	}
	username = cleanPath(username)
	err = os.RemoveAll(path.Join(c.FilesDirectory, username))
	if err != nil {
		// bad state
		return err
	}
	log.Println("Deleted user", username)
	return nil
}

// admin tells you whether to show hidden files etc
// make sure user is a clean string
func getUpdatedFiles(admin bool, user string) ([]*File, error) { // TODO cache this function
	result := []*File{}
	dir := c.FilesDirectory
	if user != "" {
		dir = path.Join(dir, user)
	}
	err := filepath.Walk(dir, func(thepath string, info os.FileInfo, err error) error {
		if err != nil {
			log.Printf("Failure accessing a path %q: %v\n", thepath, err)
			return err // think about
		}
		if info.Name() == "bl4kers" {
			// Lazy hack
			return filepath.SkipDir
		}
		if !admin && info.IsDir() && info.Name() == HiddenFolder {
			return filepath.SkipDir
		}
		// make this do what it should
		if !info.IsDir() && !(strings.HasPrefix(info.Name(), HiddenFolder) && !admin) {
			res := fileFromPath(thepath)
			result = append(result, &res)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].UpdatedTime.After(result[j].UpdatedTime)
	})
	// if many in a row, truncate
	if user == "" {
		newResult := []*File{}
		for _, f := range result {
			var already bool
			// slow hack
			for _, ff := range newResult {
				if ff.Creator == f.Creator {
					already = true
					break
				}
			}
			if !already {
				newResult = append(newResult, f)
			}
		}
		result = newResult
	}

	if len(result) > 50 {
		result = result[:50]
	}
	return result, nil
} // todo clean up paths

func getMyFilesRecursive(p string, creator string) ([]File, error) {
	result := []File{}
	files, err := ioutil.ReadDir(p)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		fullPath := path.Join(p, file.Name())
		f := fileFromPath(fullPath)
		f.IsText = isTextFile(fullPath)
		if file.IsDir() {
			f.Children, err = getMyFilesRecursive(path.Join(p, file.Name()), creator)
		}
		result = append(result, f)
	}
	return result, nil
}

func newFile(authorid int, name string, content []byte) error {
	_, err := DB.Exec("insert into files(authorid,name,content) values (?,?,?)",authorid,name,content)
	return err
}

func updateFile(id, name, content string) error {
	_, err := DB.Exec("update file set name=?, content=? where id = ?)",name, content, id)
	return err
}

type FileDB struct {
	ID int
	AuthorID int
	Name string
	Content []byte
	Created time.Time
	Updated time.Time
}
func getFileByID(id int) (*FileDB, error) {
	var f FileDB
	row := DB.QueryRow("select id,authorid,name,content,created,updated where id = ?",id)
	err := row.Scan(&f.ID, &f.AuthorID, &f.Name, &f.Content, &f.Created, &f.Updated)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// TODO
func getFileByName(author, name string) (File, error) {
	return File{}, nil
}

func createTablesIfDNE() {
	_, err := DB.Exec(`CREATE TABLE if not exists user (
  id INTEGER PRIMARY KEY NOT NULL,
  username TEXT NOT NULL UNIQUE,
  email TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  reference TEXT NOT NULL default "",
  active boolean NOT NULL DEFAULT false,
  admin boolean NOT NULL DEFAULT false,
  created_at INTEGER DEFAULT (strftime('%s', 'now')),
  domain TEXT NOT NULL default ""
);

create table if not exists file (
id integer primary key,
authorid integer not null,
name text not null,
content text,
created datetime default current_timestamp,
updated datetime default current_timestamp
);

create table if not exists config (
key text unique,
value text
);

create index if not exists fnidx on file(name);
create index if not exists unidx on user(username);

pragma journal_mode = wal;
pragma busy_timeout = 5000;
pragma synchronous = normal;
pragma cache_size = 1000000000;
pragma temp_store = memory;
`)

	// TODO move to config
	_, err = DB.Exec(`CREATE TABLE IF NOT EXISTS cookie_key (
  value TEXT NOT NULL
);`)
	if err != nil {
		log.Fatal(err)
	}
}

// Generate a cryptographically secure key for the cookie store
func generateCookieKeyIfDNE() []byte {
	rows, err := DB.Query("SELECT value FROM cookie_key LIMIT 1")
	defer rows.Close()
	if err != nil {
		log.Fatal(err)
	}
	if rows.Next() {
		var cookie []byte
		err := rows.Scan(&cookie)
		if err != nil {
			log.Fatal(err)
		}
		return cookie
	} else {
		k := make([]byte, 32)
		_, err := io.ReadFull(rand.Reader, k)
		if err != nil {
			log.Fatal(err)
		}
		_, err = DB.Exec("insert into cookie_key values (?)", k)
		if err != nil {
			log.Fatal(err)
		}
		return k
	}
}
