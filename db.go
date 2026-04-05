package main

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"io"
	"log"
	mrand "math/rand"
	"mime"
	"path"
	"strings"
	"time"
	"unicode/utf8"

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

func checkLogin(name string, password string) (int, error) {
	row := DB.QueryRow("SELECT id, password_hash FROM user where username = $1 OR email = $1", name)
	var db_password []byte
	var id int
	err := row.Scan(&id, &db_password)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return id, fmt.Errorf("Username or email '" + name + "' does not exist")
		} else {
			return id, err
		}
	}
	if bcrypt.CompareHashAndPassword(db_password, []byte(password)) == nil {
		return id, nil
	} else {
		return id, fmt.Errorf("Invalid password")
	}
}

var letterRunes = []rune("abcdefgh0123456789")

func randStringRunes(n int) string {
	b := make([]rune, n)
	for i := range b {
		// TODO crypto rand
		b[i] = letterRunes[mrand.Intn(len(letterRunes))]
	}
	return string(b)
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

type User struct {
	ID           int
	Username     string
	Email        string
	Active       bool
	Admin        bool
	CreatedAt    int64 // timestamp
	Reference    string
	Domain       string
	InvitedBy    sql.NullString
	InviteTokens int
}

// kinda hacky
func getActiveUserNames(all bool) ([]string, error) {
	var rows *sql.Rows
	var err error
	if all {
		rows, err = DB.Query(`SELECT username from user WHERE active is true ORDER BY username`)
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
func getUserByID(id int) (*User, error) {
	var user User
	row := DB.QueryRow(`SELECT id, username, email, active, admin, reference, domain, invite_tokens from user WHERE id = ?`, id)
	err := row.Scan(&user.ID, &user.Username, &user.Email, &user.Active, &user.Admin, &user.Reference, &user.Domain, &user.InviteTokens)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func getUserByName(username string) (*User, error) {
	var user User
	row := DB.QueryRow(`SELECT id, username, email, active, admin, reference, domain, invite_tokens from user WHERE username = ?`, username)
	err := row.Scan(&user.ID, &user.Username, &user.Email, &user.Active, &user.Admin, &user.Reference, &user.Domain, &user.InviteTokens)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func getUsers() ([]User, error) {
	rows, err := DB.Query(`
		SELECT u.username, u.email, u.active, u.admin, u.created_at, u.reference, u.domain, inviter.username
		FROM user u
		LEFT JOIN invites i ON i.used_by = u.id
		LEFT JOIN user inviter ON inviter.id = i.created_by
		ORDER BY u.created_at DESC`)
	if err != nil {
		return nil, err
	}
	var users []User
	for rows.Next() {
		var user User
		err = rows.Scan(&user.Username, &user.Email, &user.Active, &user.Admin, &user.CreatedAt, &user.Reference, &user.Domain, &user.InvitedBy)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, nil
}

type Invite struct {
	Code      string
	CreatedBy string
	CreatedAt int64
	UsedBy    sql.NullString
	UsedAt    sql.NullInt64
}

func createInvite(createdByUserID int) (string, error) {
	b := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	code := fmt.Sprintf("%x", b)
	_, err := DB.Exec("insert into invites (code, created_by) values (?, ?)", code, createdByUserID)
	return code, err
}

func getInvite(code string) (*Invite, error) {
	inv := &Invite{}
	row := DB.QueryRow(`SELECT code, used_by, created_at FROM invites WHERE code = ?`, code)
	err := row.Scan(&inv.Code, &inv.UsedBy, &inv.CreatedAt)
	if err != nil {
		return nil, err
	}
	if time.Unix(inv.CreatedAt, 0).Add(30 * 24 * time.Hour).Before(time.Now()) {
		return nil, fmt.Errorf("invite expired")
	}
	return inv, nil
}

func useInvite(code string, userID int64) error {
	_, err := DB.Exec("UPDATE invites SET used_by = ?, used_at = strftime('%s', 'now') WHERE code = ?", userID, code)
	return err
}

func generateUserInvite(userID int) (string, error) {
	tx, err := DB.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var tokens int
	err = tx.QueryRow("SELECT invite_tokens FROM user WHERE id = ?", userID).Scan(&tokens)
	if err != nil {
		return "", err
	}
	if tokens <= 0 {
		return "", fmt.Errorf("no invite tokens remaining")
	}
	b := make([]byte, 16)
	if _, err = io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	code := fmt.Sprintf("%x", b)
	_, err = tx.Exec("INSERT INTO invites (code, created_by) VALUES (?, ?)", code, userID)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec("UPDATE user SET invite_tokens = invite_tokens - 1 WHERE id = ?", userID)
	if err != nil {
		return "", err
	}
	return code, tx.Commit()
}

func getInvites() ([]Invite, error) {
	rows, err := DB.Query(`
		SELECT i.code, u.username, i.created_at, uu.username, i.used_at
		FROM invites i
		JOIN user u ON i.created_by = u.id
		LEFT JOIN user uu ON i.used_by = uu.id
		ORDER BY i.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var invites []Invite
	for rows.Next() {
		var inv Invite
		err := rows.Scan(&inv.Code, &inv.CreatedBy, &inv.CreatedAt, &inv.UsedBy, &inv.UsedAt)
		if err != nil {
			return nil, err
		}
		invites = append(invites, inv)
	}
	return invites, nil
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
	baseIndex := fmt.Sprintf("# Welcome to %s!\n\n", "flounder") +
		`## About
Welcome to an ultra-lightweight platform for making and sharing small websites. You can get started by editing this page -- remove this content and replace it with whatever you like! It will be live at <your-name>.` + c.Host + ` -- You can go there right now to see what this page currently looks like. Here is a link to a page which will give you more information about using this site:
=> //admin.flounder.online

And here's a guide to the text format that this site uses to create pages. These pages are converted into HTML so they can be displayed in a web browser.
=> //admin.flounder.online/gemini_text_guide.gmi

Have fun!`
	// Redundant cleanPath call just in case.
	username = cleanPath(username)[1:]

	// Get user ID to store the file
	user, err := getUserByName(username)
	if err != nil {
		return err
	}

	// Create index.gmi file in database instead of filesystem
	err = newFile(user.ID, "index.gmi", []byte(baseIndex))
	if err != nil {
		return err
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
	log.Printf("Changed username from %s to %s", oldUsername, newUsername)
	return nil
}

func deleteUser(username string) error {
	user, err := getUserByName(username)
	if err != nil {
		return err
	}

	// Delete user's files from database
	err = deleteUserFiles(user.ID)
	if err != nil {
		return err
	}

	_, err = DB.Exec("DELETE FROM user WHERE username = $1", username)
	if err != nil {
		return err
	}

	log.Println("Deleted user", username)
	return nil
}

// admin tells you whether to show hidden files etc
// make sure user is a clean string
func getUpdatedFiles(admin bool, user string) ([]*File, error) { // TODO cache this function
	result := []*File{}

	var query string
	var args []interface{}

	if user != "" {
		// Get files for specific user
		userObj, err := getUserByName(user)
		if err != nil {
			return nil, err
		}
		query = "SELECT f.name, f.updated, u.username FROM files f JOIN user u ON f.authorid = u.id WHERE f.authorid = ? ORDER BY f.updated DESC"
		args = []interface{}{userObj.ID}
	} else {
		// Get recent files from all users
		query = "SELECT f.name, f.updated, u.username FROM files f JOIN user u ON f.authorid = u.id WHERE u.active = true ORDER BY f.updated DESC"
		args = []interface{}{}
	}

	// Add hidden file filter if not admin
	if !admin {
		if user != "" {
			query = "SELECT f.name, f.updated, u.username FROM files f JOIN user u ON f.authorid = u.id WHERE f.authorid = ? AND f.name NOT LIKE '" + HiddenFolder + "%' ORDER BY f.updated DESC"
		} else {
			query = "SELECT f.name, f.updated, u.username FROM files f JOIN user u ON f.authorid = u.id WHERE u.active = true AND f.name NOT LIKE '" + HiddenFolder + "%' ORDER BY f.updated DESC"
		}
	}

	rows, err := DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var fileName string
		var updatedTime time.Time
		var creator string

		err = rows.Scan(&fileName, &updatedTime, &creator)
		if err != nil {
			return nil, err
		}

		file := File{
			Creator:     creator,
			Name:        fileName,
			UpdatedTime: updatedTime,
			TimeAgo:     timeago(updatedTime),
			Host:        c.Host,
		}
		result = append(result, &file)
	}

	// If getting files for all users, limit to one file per user
	if user == "" {
		newResult := []*File{}
		seen := make(map[string]bool)
		for _, f := range result {
			if !seen[f.Creator] {
				newResult = append(newResult, f)
				seen[f.Creator] = true
			}
		}
		result = newResult
	}

	if len(result) > 50 {
		result = result[:50]
	}
	return result, nil
}

func getMyFilesRecursive(p string, creator string) ([]File, error) {
	// This function is now used to get files for a user from database
	// The p parameter is ignored as we're using database now
	user, err := getUserByName(creator)
	if err != nil {
		return nil, err
	}

	files, err := getUserFiles(user.ID)
	if err != nil {
		return nil, err
	}

	result := []File{}
	for _, file := range files {
		f := File{
			Creator:     creator,
			Name:        file.Name,
			UpdatedTime: file.Updated,
			TimeAgo:     timeago(file.Updated),
			IsText:      isTextFileDB(file.Name, file.Content),
			Host:        c.Host,
		}
		result = append(result, f)
	}
	return result, nil
}

func newFile(authorid int, name string, content []byte) error {
	_, err := DB.Exec("insert into files(authorid,name,content) values (?,?,?)", authorid, name, content)
	return err
}

func newFileWithTimestamps(authorid int, name string, content []byte, created, updated time.Time) error {
	_, err := DB.Exec("insert into files(authorid,name,content,created,updated) values (?,?,?,?,?)", authorid, name, content, created, updated)
	return err
}

func updateFile(id int, name string, content []byte) error {
	_, err := DB.Exec("update files set name=?, content=?, updated=current_timestamp where id = ?", name, content, id)
	return err
}

type FileDB struct {
	ID       int
	AuthorID int
	Name     string
	Content  []byte
	Created  time.Time
	Updated  time.Time
}

func getFileByName(author, name string) (*FileDB, error) {
	user, err := getUserByName(author)
	if err != nil {
		return nil, err
	}
	var f FileDB
	row := DB.QueryRow("select id,authorid,name,content,created,updated from files where authorid = ? and name = ?", user.ID, name)
	err = row.Scan(&f.ID, &f.AuthorID, &f.Name, &f.Content, &f.Created, &f.Updated)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func getUserFiles(authorID int) ([]*FileDB, error) {
	rows, err := DB.Query("select id,authorid,name,content,created,updated from files where authorid = ? order by name", authorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var files []*FileDB
	for rows.Next() {
		var f FileDB
		err = rows.Scan(&f.ID, &f.AuthorID, &f.Name, &f.Content, &f.Created, &f.Updated)
		if err != nil {
			return nil, err
		}
		files = append(files, &f)
	}
	return files, nil
}

func deleteFile(id int) error {
	_, err := DB.Exec("delete from files where id = ?", id)
	return err
}

func deleteUserFiles(authorID int) error {
	_, err := DB.Exec("delete from files where authorid = ?", authorID)
	return err
}

// Get files in a "directory" by matching path prefix
func getFilesInDirectory(authorName, dirPath string) ([]File, error) {
	user, err := getUserByName(authorName)
	if err != nil {
		return nil, err
	}

	// Normalize directory path
	dirPath = strings.Trim(dirPath, "/")
	if dirPath != "" {
		dirPath = dirPath + "/"
	}

	var query string
	var args []interface{}

	if dirPath == "" {
		// Root directory - get files that don't contain "/"
		query = "SELECT name, updated FROM files WHERE authorid = ? AND name NOT LIKE '%/%' ORDER BY name"
		args = []interface{}{user.ID}
	} else {
		// Subdirectory - get files that start with dirPath
		query = "SELECT name, updated FROM files WHERE authorid = ? AND name LIKE ? ORDER BY name"
		args = []interface{}{user.ID, dirPath + "%"}
	}

	rows, err := DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var files []File
	for rows.Next() {
		var fileName string
		var updatedTime time.Time

		err = rows.Scan(&fileName, &updatedTime)
		if err != nil {
			return nil, err
		}

		file := File{
			Creator:     authorName,
			Name:        fileName,
			UpdatedTime: updatedTime,
			TimeAgo:     timeago(updatedTime),
			Host:        c.Host,
		}
		files = append(files, file)
	}

	return files, nil
}

// Helper function to serve file content from database
func serveFileFromDB(authorName, fileName string) ([]byte, time.Time, error) {
	file, err := getFileByName(authorName, fileName)
	if err != nil {
		return nil, time.Time{}, err
	}
	return file.Content, file.Updated, nil
}

// Helper function to check if file exists in database
func fileExistsInDB(authorName, fileName string) bool {
	_, err := getFileByName(authorName, fileName)
	return err == nil
}

// Check if content is text (similar to isTextFile but for database content)
func isTextFileDB(fileName string, content []byte) bool {
	// First check by extension
	if strings.HasPrefix(mime.TypeByExtension(path.Ext(fileName)), "text") {
		return true
	}

	// Then check content
	const max = 1024
	checkBytes := content
	if len(content) > max {
		checkBytes = content[:max]
	}

	for i, c := range string(checkBytes) {
		if i+utf8.UTFMax > len(checkBytes) {
			break
		}
		if c == 0xFFFD || c < ' ' && c != '\n' && c != '\t' && c != '\f' {
			return false
		}
	}
	return true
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

create table if not exists files (
id integer primary key,
authorid integer not null,
name text not null,
content blob,
created datetime default current_timestamp,
updated datetime default current_timestamp,
unique(authorid, name)
);

create table if not exists config (
key text unique,
value text
);

create table if not exists certificates (
id integer primary key,
scope text not null unique,
cert_data blob not null,
private_key_data blob not null,
created_at datetime default current_timestamp,
expires_at datetime not null
);

create table if not exists invites (
  code text primary key not null,
  created_by integer not null references user(id),
  created_at integer default (strftime('%s', 'now')),
  used_by integer references user(id),
  used_at integer
);

create index if not exists fnidx on files(name);
create index if not exists faidx on files(authorid);
create index if not exists unidx on user(username);
create index if not exists files_updated_idx on files(updated desc);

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
	// migrations
	_, _ = DB.Exec(`ALTER TABLE user ADD COLUMN invite_tokens INTEGER NOT NULL DEFAULT 0`)
}

// Generate a cryptographically secure key for the cookie store
type SearchResult struct {
	Creator     string
	Name        string
	UpdatedTime time.Time
	TimeAgo     string
	Context     string
	Host        string
}

func searchFiles(query string) ([]SearchResult, error) {
	// Use LIKE query to search file content
	searchPattern := "%" + query + "%"
	
	sqlQuery := `
		SELECT f.name, f.content, f.updated, u.username 
		FROM files f 
		JOIN user u ON f.authorid = u.id 
		WHERE u.active = true 
		AND CAST(f.content AS TEXT) LIKE ? 
		AND f.name NOT LIKE '` + HiddenFolder + `%'
		ORDER BY f.updated DESC
		LIMIT 50
	`
	
	rows, err := DB.Query(sqlQuery, searchPattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var results []SearchResult
	for rows.Next() {
		var fileName string
		var content []byte
		var updatedTime time.Time
		var creator string
		
		err = rows.Scan(&fileName, &content, &updatedTime, &creator)
		if err != nil {
			return nil, err
		}
		
		// Extract context around the search term (about 100 characters)
		contentStr := string(content)
		context := extractContext(contentStr, query, 100)
		
		result := SearchResult{
			Creator:     creator,
			Name:        fileName,
			UpdatedTime: updatedTime,
			TimeAgo:     timeago(updatedTime),
			Context:     context,
			Host:        c.Host,
		}
		results = append(results, result)
	}
	
	return results, nil
}

func extractContext(content, query string, contextLength int) string {
	// Convert to lowercase for case-insensitive search
	lowerContent := strings.ToLower(content)
	lowerQuery := strings.ToLower(query)
	
	// Find the first occurrence of the query
	pos := strings.Index(lowerContent, lowerQuery)
	if pos == -1 {
		// If not found (shouldn't happen), return beginning of content
		if len(content) > contextLength {
			return content[:contextLength] + "..."
		}
		return content
	}
	
	// Calculate start and end positions for context
	start := pos - contextLength/2
	if start < 0 {
		start = 0
	}
	
	end := pos + len(query) + contextLength/2
	if end > len(content) {
		end = len(content)
	}
	
	context := content[start:end]
	
	// Add ellipsis if we truncated
	if start > 0 {
		context = "..." + context
	}
	if end < len(content) {
		context = context + "..."
	}
	
	return context
}

func getConfigValue(key string) (string, error) {
	var value string
	err := DB.QueryRow("SELECT value FROM config WHERE key = ?", key).Scan(&value)
	return value, err
}

func setConfigValue(key, value string) error {
	_, err := DB.Exec("INSERT INTO config(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = ?", key, value, value)
	return err
}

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
