package main

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"io"
	"log"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

var DB *sql.DB

var DBPath = "flounder.db"
var Host = "flounder.online"

func initializeDB() {
	var err error
	DB, err = sql.Open("sqlite3", DBPath)
	if err != nil {
		log.Fatal(err)
	}
	createTablesIfDNE()
	PrepareStatements(DB)
}

// returns nil if login OK, err otherwise
// log in with email or username
// TODO return struct
func checkLogin(name string, password string) (int, string, bool, error) {
	row := DB.QueryRow("SELECT id, username, password_hash, active, admin FROM user where username = $1 OR email = $1", name)
	var db_password []byte
	var userid int
	var username string
	var active bool
	var isAdmin bool
	err := row.Scan(&userid, &username, &db_password, &active, &isAdmin)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return userid, username, isAdmin, fmt.Errorf("Username or email '" + name + "' does not exist")
		} else {
			return userid, username, isAdmin, err
		}
	}
	if db_password != nil && !active {
		return userid, username, isAdmin, fmt.Errorf("Your account is not active yet. Pending admin approval")
	}
	if bcrypt.CompareHashAndPassword(db_password, []byte(password)) == nil {
		return userid, username, isAdmin, nil
	} else {
		return userid, username, isAdmin, fmt.Errorf("Invalid password")
	}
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

func createTablesIfDNE() {
	_, err := DB.Exec(`
CREATE TABLE if not exists user (
  id INTEGER PRIMARY KEY,
  username TEXT NOT NULL UNIQUE,
  email TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  reference TEXT NOT NULL default "",
  active boolean NOT NULL DEFAULT false,
  admin boolean NOT NULL DEFAULT false,
  created_at INTEGER DEFAULT current_timestamp,
  domain TEXT NOT NULL default "",
  domain_enabled BOOLEAN NOT NULL DEFAULT false
);

create table if not exists file (
  id integer primary key,
  authorid integer not null,
  filename text not null,
  created datetime default current_timestamp,
  updated datetime default current_timestamp
);

create table if not exists config (
  id integer primary key,
  key text not null unique,
  value text 
);
`)
	if err == nil {
		// on first creation, create admin user with pw admin
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte("admin"), 8) // TODO handle error
		if err != nil {
			log.Fatal(err)
		}
		_, err = DB.Exec(`INSERT OR IGNORE INTO user (username, email, password_hash, admin) values ('admin', 'default@flounder.local', ?, true)`, hashedPassword)
		activateUser(1)
		if err != nil {
			log.Fatal(err)
		}
	} else {
		log.Fatal(err)
	}
}

// Generate a cryptographically secure key for the cookie store
func generateCookieKeyIfDNE() []byte {
	row := stmtGetConfig.QueryRow("cookie_key")
	var cookie []byte
	row.Scan(&cookie) // TODO err handling
	if cookie != nil {
		return cookie
	} else {
		k := make([]byte, 32)
		_, err := io.ReadFull(rand.Reader, k)
		if err != nil {
			log.Fatal(err)
		}
		_, err = stmtUpdateConfig.Exec("cookie_key", k)
		if err != nil {
			log.Fatal(err)
		}
		return k
	}
}

var stmtGetConfig, stmtUpdateConfig, stmtGetRecentFiles *sql.Stmt

func prepare(db *sql.DB, stmt string) *sql.Stmt {
	s, err := db.Prepare(stmt)
	if err != nil {
		panic(err.Error() + stmt)
	}
	return s
}

func PrepareStatements(db *sql.DB) {
	stmtGetConfig = prepare(db, "select value from config where key = ?")
	stmtUpdateConfig = prepare(db, "insert into config(key,value) values(?1,?2) on conflict(key) do update set value = ?2")
	stmtGetRecentFiles = prepare(db, `
		select * from file order by updated desc limit 1000;
`)
}
